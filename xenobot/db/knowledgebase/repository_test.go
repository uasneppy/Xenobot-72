//go:build testtools

package knowledgebase

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
)

func kbChat(t *testing.T, delta int64) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 4_000_000_000_000 + delta)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatKBChunk{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatKBDoc{})
	})
	return chatID
}

func dimVector(v float32) models.Vector {
	out := make(models.Vector, recall.Dim)
	out[0] = v
	return out
}

func TestNormalizeDoc(t *testing.T) {
	title, chunks, err := NormalizeDoc("  My   Doc  Title ", []byte("hello world"))
	if err != nil || title != "My Doc Title" || len(chunks) != 1 || chunks[0] != "hello world" {
		t.Fatalf("NormalizeDoc = %q, %v, %v", title, chunks, err)
	}
	for name, tc := range map[string]struct {
		title string
		data  []byte
	}{
		"empty title":    {"   ", []byte("x")},
		"title too long": {strings.Repeat("t", MaxTitleRunes+1), []byte("x")},
		"empty data":     {"ok", nil},
		"blank data":     {"ok", []byte(" \n\t \r\n ")},
		"data too large": {"ok", make([]byte, MaxDocBytes+1)},
		"invalid utf-8":  {"ok", []byte{0xff, 0xfe, 'x'}},
		"cyrillic title": {strings.Repeat("б", MaxTitleRunes+1), []byte("x")},
	} {
		if _, _, err := NormalizeDoc(tc.title, tc.data); err == nil {
			t.Fatalf("%s: NormalizeDoc succeeded, want refusal", name)
		}
	}
	// A 40-rune Cyrillic title is exactly at the cap and passes.
	if _, _, err := NormalizeDoc(strings.Repeat("б", MaxTitleRunes), []byte("x")); err != nil {
		t.Fatalf("40-rune Cyrillic title refused: %v", err)
	}
}

func TestSplitChunks(t *testing.T) {
	if got := SplitChunks("short"); len(got) != 1 || got[0] != "short" {
		t.Fatalf("short text = %v", got)
	}
	text := strings.Repeat("абвгд", 1000) // 5000 runes, multi-byte
	got := SplitChunks(text)
	if len(got) != 4 {
		t.Fatalf("5000 runes made %d chunks, want 4", len(got))
	}
	for i, c := range got[:3] {
		if utf8.RuneCountInString(c) != 1500 || !utf8.ValidString(c) {
			t.Fatalf("chunk %d = %d runes, want 1500 valid", i, utf8.RuneCountInString(c))
		}
	}
	// Overlap: chunk 2 starts where chunk 1's rune 1350 begins.
	if !strings.HasPrefix(got[1], string([]rune(text)[1350:1360])) {
		t.Fatal("chunk 2 does not start 1350 runes in (no overlap)")
	}
	if got[3] != string([]rune(text)[4050:]) {
		t.Fatal("last chunk is not the tail")
	}
	// Exactly one window stays one chunk.
	if got := SplitChunks(strings.Repeat("a", 1500)); len(got) != 1 {
		t.Fatalf("1500 runes made %d chunks, want 1", len(got))
	}
}

// TestKnowledgeBaseLeavesOutBlankChunks (review B21): a window of nothing but whitespace is never a chunk, so a
// document with a long blank tail or gap stores only chunks the embedding call accepts, and a blank document
// stores nothing.
func TestKnowledgeBaseLeavesOutBlankChunks(t *testing.T) {
	for _, blank := range []string{"", "   ", " \n\t\r\n", strings.Repeat(" ", 4000)} {
		if got := SplitChunks(blank); len(got) != 0 {
			t.Fatalf("blank text of %d runes made %d chunks, want none", utf8.RuneCountInString(blank), len(got))
		}
	}
	tail := "the bunker opens at six" + strings.Repeat("\n", 4000)
	if got := SplitChunks(tail); len(got) != 1 || !strings.HasPrefix(got[0], "the bunker opens at six") {
		t.Fatalf("a text with a blank tail made %d chunks, want the one with the words", len(got))
	}
	// Windows: [0,1500) letters, [1350,2850) letters then spaces, [2700,4200) spaces only, [4050,4504) spaces then "tail".
	gap := strings.Repeat("a", 1500) + strings.Repeat(" ", 3000) + "tail"
	got := SplitChunks(gap)
	if len(got) != 3 || !strings.HasSuffix(got[2], "tail") {
		t.Fatalf("a text with a blank gap made %d chunks, want 3 ending in the tail", len(got))
	}
	for i, c := range got {
		if strings.TrimSpace(c) == "" {
			t.Fatalf("chunk %d is blank", i)
		}
	}

	ctx := context.Background()
	chatID := kbChat(t, 7)
	if _, ids, result, err := Add(ctx, chatID, "Blank", []byte(" \n \n "), 1); err == nil || len(ids) != 0 {
		t.Fatalf("Add of a blank document = %v, %v, %v; want it refused", ids, result, err)
	}
	if n, err := Count(ctx, chatID); err != nil || n != 0 {
		t.Fatalf("Count after the refused blank document = %d, %v", n, err)
	}
	_, ids, result, err := Add(ctx, chatID, "Tail", []byte(tail), 1)
	if err != nil || result != Added || len(ids) != 1 {
		t.Fatalf("Add of a document with a blank tail = %v, %v, %v; want one chunk", ids, result, err)
	}
	var rows []models.ChatKBChunk
	if err := db.DB.Where("chat_id = ?", chatID).Find(&rows).Error; err != nil || len(rows) != 1 || strings.TrimSpace(rows[0].Text) == "" {
		t.Fatalf("stored chunk rows = %d, %v; want the one with the words", len(rows), err)
	}
}

func TestKnowledgeBaseRepository(t *testing.T) {
	ctx := context.Background()
	chatID := kbChat(t, 1)
	otherChat := kbChat(t, 2)

	docID, chunkIDs, result, err := Add(ctx, chatID, "Bunker guide", []byte("the bunker is the voice room"), 42)
	if err != nil || result != Added || docID == 0 || len(chunkIDs) != 1 {
		t.Fatalf("Add = %d, %v, %v, %v", docID, chunkIDs, result, err)
	}
	docs, err := List(ctx, chatID)
	if err != nil || len(docs) != 1 || docs[0].Title != "Bunker guide" || docs[0].Bytes != len("the bunker is the voice room") || docs[0].AddedBy != 42 {
		t.Fatalf("List = %+v, %v", docs, err)
	}
	if n, err := Count(ctx, chatID); err != nil || n != 1 {
		t.Fatalf("Count = %d, %v", n, err)
	}

	// Unembedded chunks are not candidates; after SetChunkEmbedding they are.
	if got, _ := Candidates(ctx, chatID); len(got) != 0 {
		t.Fatalf("Candidates before embedding = %+v, want none", got)
	}
	if err := SetChunkEmbedding(ctx, chatID, chunkIDs[0], models.Vector{1, 2}); err == nil {
		t.Fatal("SetChunkEmbedding accepted a 2-vector")
	}
	if err := SetChunkEmbedding(ctx, otherChat, chunkIDs[0], dimVector(1)); err != nil {
		t.Fatal(err)
	}
	if got, _ := Candidates(ctx, chatID); len(got) != 0 {
		t.Fatalf("foreign-chat write landed: %+v", got)
	}
	if err := SetChunkEmbedding(ctx, chatID, chunkIDs[0], dimVector(1)); err != nil {
		t.Fatal(err)
	}
	got, err := Candidates(ctx, chatID)
	if err != nil || len(got) != 1 || got[0].Text != "the bunker is the voice room" || len(got[0].Embedding) != recall.Dim {
		t.Fatalf("Candidates = %+v, %v", got, err)
	}

	// The cap: five more adds fill the chat (one already there), the sixth is Full.
	for i := 0; i < 4; i++ {
		if _, _, result, err := Add(ctx, chatID, "doc", []byte("x"), 1); err != nil || result != Added {
			t.Fatalf("fill Add %d = %v, %v", i, result, err)
		}
	}
	if _, _, result, err := Add(ctx, chatID, "one too many", []byte("x"), 1); err != nil || result != Full {
		t.Fatalf("sixth Add = %v, %v, want Full", result, err)
	}
	if n, _ := Count(ctx, chatID); n != MaxDocs {
		t.Fatalf("Count after cap = %d, want %d", n, MaxDocs)
	}

	// DeleteDoc removes the doc and its chunks; a foreign ID is a no-op false.
	if removed, err := DeleteDoc(ctx, otherChat, docID); err != nil || removed {
		t.Fatalf("foreign DeleteDoc = %v, %v, want false, nil", removed, err)
	}
	if removed, err := DeleteDoc(ctx, chatID, docID); err != nil || !removed {
		t.Fatalf("DeleteDoc = %v, %v", removed, err)
	}
	if got, _ := Candidates(ctx, chatID); len(got) != 0 {
		t.Fatalf("chunks of the deleted doc remain: %+v", got)
	}
	if docs, _ := List(ctx, chatID); len(docs) != MaxDocs-1 {
		t.Fatalf("List after delete = %d docs, want %d", len(docs), MaxDocs-1)
	}
}

func TestKnowledgeBasePending(t *testing.T) {
	ctx := context.Background()
	chatID := kbChat(t, 3)
	_, chunkIDs, _, err := Add(ctx, chatID, "Pending doc", []byte("waits for its embedding"), 1)
	if err != nil || len(chunkIDs) != 1 {
		t.Fatalf("Add = %v, %v", chunkIDs, err)
	}
	has := func() bool {
		rows, err := Pending(ctx, 0, 100000)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.ID == chunkIDs[0] {
				return r.ChatID == chatID && r.Text == "waits for its embedding"
			}
		}
		return false
	}
	if !has() {
		t.Fatal("an unembedded chunk is not pending")
	}
	if err := SetChunkEmbedding(ctx, chatID, chunkIDs[0], dimVector(1)); err != nil {
		t.Fatal(err)
	}
	if has() {
		t.Fatal("an embedded chunk is still pending")
	}
	if rows, err := Pending(ctx, 0, 0); err != nil || len(rows) != 0 {
		t.Fatalf("Pending(0) = %v, %v", rows, err)
	}
}

func TestKnowledgeBaseConcurrentAddsKeepTheCap(t *testing.T) {
	ctx := context.Background()
	chatID := kbChat(t, 4)
	var wg sync.WaitGroup
	var added atomic.Int32
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, result, err := Add(ctx, chatID, "doc", []byte("x"), 1); err == nil && result == Added {
				added.Add(1)
			}
		}()
	}
	wg.Wait()
	if n, _ := Count(ctx, chatID); n != MaxDocs || added.Load() != MaxDocs {
		t.Fatalf("stored %d documents, %d adds reported added, want %d", n, added.Load(), MaxDocs)
	}
}
