//go:build testtools

package recall

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func recallChat(t *testing.T, delta int64) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 3_000_000_000_000 + delta)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatRecallChunk{})
	})
	return chatID
}

func dimVector(v float32) models.Vector {
	out := make(models.Vector, Dim)
	out[0] = v
	return out
}

func chunkRow(t *testing.T, chatID int64, c Chunk) (int64, bool) {
	t.Helper()
	id, inserted, err := Insert(context.Background(), chatID, c)
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	return id, inserted
}

func TestRecallRepository(t *testing.T) {
	ctx := context.Background()
	chatID := recallChat(t, 1)
	otherChat := recallChat(t, 2)

	c1 := Chunk{ThreadID: 3, FirstMsgID: 10, LastMsgID: 12, MsgIDs: []int64{10, 11, 12},
		UserIDs: []int64{7, 8}, Text: "Alice: meet at six\nBob: ok", Embedding: dimVector(1)}
	id1, inserted := chunkRow(t, chatID, c1)
	if !inserted || id1 == 0 {
		t.Fatalf("first Insert = %d, %v, want a row", id1, inserted)
	}

	// A duplicate range inserts nothing and reports the existing row.
	idAgain, insertedAgain := chunkRow(t, chatID, Chunk{ThreadID: 3, FirstMsgID: 10, LastMsgID: 12,
		MsgIDs: []int64{10}, UserIDs: []int64{7}, Text: "other text"})
	if insertedAgain || idAgain != id1 {
		t.Fatalf("duplicate Insert = %d, %v, want %d, false", idAgain, insertedAgain, id1)
	}

	// NewestLastID is per topic.
	if last, err := NewestLastID(ctx, chatID, 3); err != nil || last != 12 {
		t.Fatalf("NewestLastID(topic 3) = %d, %v", last, err)
	}
	if last, err := NewestLastID(ctx, chatID, 9); err != nil || last != 0 {
		t.Fatalf("NewestLastID(topic 9) = %d, %v", last, err)
	}

	// A newer chunk in the same topic, then candidates newest first.
	chunkRow(t, chatID, Chunk{ThreadID: 3, FirstMsgID: 20, LastMsgID: 21, MsgIDs: []int64{20, 21},
		UserIDs: []int64{8}, Text: "Carol: bring snacks", Embedding: dimVector(2)})
	got, err := Candidates(ctx, chatID, 10)
	if err != nil {
		t.Fatalf("Candidates: %v", err)
	}
	if len(got) != 2 || got[0].FirstMsgID != 20 || got[1].FirstMsgID != 10 {
		t.Fatalf("Candidates order = %+v", got)
	}
	if got[1].Text != c1.Text || len(got[1].Embedding) != Dim || got[1].Embedding[0] != 1 ||
		len(got[1].MsgIDs) != 3 || got[1].UserIDs[1] != 8 {
		t.Fatalf("stored chunk round trip = %+v", got[1])
	}

	// Validation refusals write nothing.
	for name, bad := range map[string]Chunk{
		"long text":       {ThreadID: 3, FirstMsgID: 30, LastMsgID: 30, Text: strings.Repeat("a", MaxTextRunes+1)},
		"empty text":      {ThreadID: 3, FirstMsgID: 31, LastMsgID: 31},
		"bad range":       {ThreadID: 3, FirstMsgID: 32, LastMsgID: 31, Text: "x"},
		"short embedding": {ThreadID: 3, FirstMsgID: 33, LastMsgID: 33, Text: "x", Embedding: models.Vector{1, 2}},
	} {
		if _, _, err := Insert(ctx, chatID, bad); err == nil {
			t.Fatalf("%s: Insert succeeded, want refusal", name)
		}
	}

	// DeleteByUser removes whole chunks holding the member; the other chat's chunk stays.
	chunkRow(t, otherChat, Chunk{ThreadID: 3, FirstMsgID: 10, LastMsgID: 12, MsgIDs: []int64{10},
		UserIDs: []int64{7}, Text: "other chat", Embedding: dimVector(3)})
	removed, err := DeleteByUser(ctx, chatID, 7)
	if err != nil || removed != 1 {
		t.Fatalf("DeleteByUser = %d, %v, want 1, nil", removed, err)
	}
	if got, _ = Candidates(ctx, chatID, 10); len(got) != 1 || got[0].FirstMsgID != 20 {
		t.Fatalf("after DeleteByUser = %+v", got)
	}
	if other, _ := Candidates(ctx, otherChat, 10); len(other) != 1 {
		t.Fatalf("DeleteByUser touched another chat: %+v", other)
	}

	// DeleteByMessage removes chunks holding the message.
	removed, err = DeleteByMessage(ctx, chatID, 21)
	if err != nil || removed != 1 {
		t.Fatalf("DeleteByMessage = %d, %v, want 1, nil", removed, err)
	}
	if got, _ = Candidates(ctx, chatID, 10); len(got) != 0 {
		t.Fatalf("after DeleteByMessage = %+v", got)
	}
}

func TestRecallRepositorySweepAndClamp(t *testing.T) {
	ctx := context.Background()
	chatID := recallChat(t, 3)
	otherChat := recallChat(t, 4)

	// Expired rows go across chats; a failed validation stores nothing to sweep.
	chunkRow(t, chatID, Chunk{ThreadID: 0, FirstMsgID: 1, LastMsgID: 1, Text: "old", Embedding: dimVector(1)})
	chunkRow(t, otherChat, Chunk{ThreadID: 0, FirstMsgID: 1, LastMsgID: 1, Text: "old too", Embedding: dimVector(1)})
	if err := db.DB.Model(&models.ChatRecallChunk{}).Where("chat_id = ?", chatID).
		Update("created_at", time.Now().AddDate(0, 0, -91)).Error; err != nil {
		t.Fatal(err)
	}
	removed, err := DeleteExpiredBefore(ctx, time.Now().AddDate(0, 0, -90))
	if err != nil || removed != 1 {
		t.Fatalf("DeleteExpiredBefore = %d, %v, want 1, nil", removed, err)
	}
	if got, _ := Candidates(ctx, otherChat, 10); len(got) != 1 {
		t.Fatalf("sweep touched a fresh row: %+v", got)
	}

	// The candidate limit clamps at MaxCandidates without erroring on a huge ask.
	got, err := Candidates(ctx, otherChat, 1<<30)
	if err != nil || len(got) != 1 {
		t.Fatalf("Candidates(huge limit) = %d rows, %v", len(got), err)
	}
}

// TestRecallChunkDate holds that a chunk keeps the time its messages were written, and never one in the future.
func TestRecallChunkDate(t *testing.T) {
	chatID := recallChat(t, 9)
	written := time.Now().Add(-72 * time.Hour).UTC().Truncate(time.Second)
	for i, at := range []time.Time{written, {}, time.Now().Add(48 * time.Hour)} {
		id := int64(i + 1)
		chunkRow(t, chatID, Chunk{FirstMsgID: id, LastMsgID: id, MsgIDs: []int64{id}, Text: "A: b", CreatedAt: at})
	}
	got, err := Candidates(context.Background(), chatID, 10)
	if err != nil || len(got) != 3 {
		t.Fatalf("Candidates = %d, %v", len(got), err)
	}
	if !got[2].CreatedAt.Equal(written) {
		t.Errorf("the written time became %v, want %v", got[2].CreatedAt, written)
	}
	for _, c := range got[:2] {
		if d := time.Since(c.CreatedAt); d < -time.Second || d > time.Minute {
			t.Errorf("chunk %d is dated %v, want now", c.FirstMsgID, c.CreatedAt)
		}
	}
}

func TestVectorValueScan(t *testing.T) {
	v := make(models.Vector, Dim)
	v[0], v[1], v[770-3] = -1.5, 0, 42.25
	raw, err := v.Value()
	if err != nil {
		t.Fatal(err)
	}
	data, ok := raw.([]byte)
	if !ok || len(data) != Dim*4 {
		t.Fatalf("Value = %T %v bytes, want %d packed bytes", raw, func() int {
			if b, ok := raw.([]byte); ok {
				return len(b)
			}
			return -1
		}(), Dim*4)
	}
	var back models.Vector
	if err := back.Scan(data); err != nil {
		t.Fatal(err)
	}
	if len(back) != Dim || back[0] != -1.5 || back[1] != 0 || back[Dim-1] != 42.25 {
		t.Fatalf("round trip = %v...%v", back[:2], back[Dim-1:])
	}
	var empty models.Vector
	if err := empty.Scan(nil); err != nil || len(empty) != 0 {
		t.Fatalf("Scan(nil) = %v, %v", empty, err)
	}
	if err := empty.Scan([]byte{1, 2, 3, 4, 5, 6}); err == nil {
		t.Fatal("Scan of 6 bytes succeeded, want refusal")
	}
	if err := empty.Scan(5); err == nil {
		t.Fatal("Scan of an int succeeded, want refusal")
	}
}

func TestDeleteByMessages(t *testing.T) {
	ctx := context.Background()
	chatID, otherChat := recallChat(t, 5), recallChat(t, 6)
	store := func(chat int64, ids ...int64) {
		chunkRow(t, chat, Chunk{FirstMsgID: ids[0], LastMsgID: ids[len(ids)-1], MsgIDs: ids, UserIDs: []int64{7}, Text: "x", Embedding: dimVector(1)})
	}
	left := func(chat int64) []int64 {
		got, err := Candidates(ctx, chat, 10)
		if err != nil {
			t.Fatalf("Candidates: %v", err)
		}
		var first []int64
		for _, c := range got {
			first = append(first, c.FirstMsgID)
		}
		slices.Sort(first)
		return first
	}
	store(chatID, 10, 12)
	store(chatID, 11, 19) // its range meets the messages, but it holds none of them
	store(chatID, 20, 21)
	store(chatID, 30)
	store(otherChat, 12, 20)

	if n, err := DeleteByMessages(ctx, chatID); err != nil || n != 0 {
		t.Errorf("no messages = %d, %v, want nothing", n, err)
	}
	if n, err := DeleteByMessages(ctx, chatID, 20, 12, 15); err != nil || n != 2 {
		t.Errorf("DeleteByMessages = %d, %v, want 2", n, err)
	}
	if got := left(chatID); !slices.Equal(got, []int64{11, 30}) {
		t.Errorf("left %v, want 11 and 30", got)
	}
	if got := left(otherChat); len(got) != 1 {
		t.Error("another chat lost its chunk")
	}
}
