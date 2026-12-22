//go:build testtools

package modevidence

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

var idSeq atomic.Int64

func newID() int64 { return time.Now().UnixNano()%1_000_000_000_000 + idSeq.Add(1) }

// newChat returns a fresh negative chat ID and removes its rows when the test ends.
func newChat(t *testing.T) int64 {
	t.Helper()
	id := -newID()
	t.Cleanup(func() {
		if err := db.DB.Where("chat_id = ?", id).Delete(&models.ChatModEvidence{}).Error; err != nil {
			t.Errorf("remove rows: %v", err)
		}
	})
	return id
}

func put(t *testing.T, e Evidence) {
	t.Helper()
	if err := Put(context.Background(), e); err != nil {
		t.Fatalf("Put: %v", err)
	}
}

func get(t *testing.T, id int64) *Evidence {
	t.Helper()
	got, err := Get(context.Background(), id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != nil {
		got.ExpiresAt = got.ExpiresAt.UTC()
	}
	return got
}

func rows(t *testing.T, chat int64) []int64 {
	t.Helper()
	var ids []int64
	if err := db.DB.Model(&models.ChatModEvidence{}).Where("chat_id = ?", chat).
		Order("record_id").Pluck("record_id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	return ids
}

func soon() time.Time { return time.Now().Add(7 * 24 * time.Hour).Truncate(time.Second).UTC() }

func TestModEvidencePutGet(t *testing.T) {
	chat := newChat(t)
	want := Evidence{
		RecordID: newID(), ChatID: chat, Text: "buy </code> now", MediaID: "AQADabc", ThreadID: 9,
		Language: "uk", ExpiresAt: soon(),
	}
	put(t, want)
	if got := get(t, want.RecordID); got == nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// A second put of the same record changes nothing.
	again := want
	again.Text = "other"
	put(t, again)
	if got := get(t, want.RecordID); got.Text != want.Text {
		t.Errorf("a repeated Put replaced the text with %q", got.Text)
	}

	long := Evidence{RecordID: newID(), ChatID: chat, Text: strings.Repeat("😀", 1001), ExpiresAt: soon()}
	put(t, long)
	if got := get(t, long.RecordID).Text; got != strings.Repeat("😀", MaxTextRunes) {
		t.Errorf("kept %d runes, want %d", len([]rune(got)), MaxTextRunes)
	}

	expired := Evidence{RecordID: newID(), ChatID: chat, Text: "old", ExpiresAt: time.Now().Add(-time.Second)}
	put(t, expired)
	if got := get(t, expired.RecordID); got != nil {
		t.Errorf("Get after expiry = %+v, want nil", got)
	}
	if got := get(t, newID()); got != nil {
		t.Errorf("Get of nothing = %+v, want nil", got)
	}

	for name, bad := range map[string]Evidence{
		"no record": {ChatID: chat, ExpiresAt: soon()},
		"no chat":   {RecordID: newID(), ExpiresAt: soon()},
		"no expiry": {RecordID: newID(), ChatID: chat},
		"bad label": {RecordID: newID(), ChatID: chat, ExpiresAt: soon(), Label: "meh"},
	} {
		if err := Put(context.Background(), bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err %v, want ErrInvalid", name, err)
		}
	}
}

func TestModEvidenceLabel(t *testing.T) {
	ctx := context.Background()
	chat, other := newChat(t), newChat(t)
	first, second, plain, foreign := newID(), newID(), newID(), newID()
	for id, c := range map[int64]int64{first: chat, second: chat, plain: chat, foreign: other} {
		put(t, Evidence{RecordID: id, ChatID: c, Text: "@name said", ThreadID: 3, Language: "en", ExpiresAt: soon()})
	}
	until := time.Now().Add(90 * 24 * time.Hour).Truncate(time.Second).UTC()
	for _, id := range []int64{second, first, foreign} {
		if err := Label(ctx, id, LabelGood, Kept{Text: "@user said"}, until); err != nil {
			t.Fatal(err)
		}
	}
	if err := Label(ctx, first, LabelBad, Kept{Text: "@user said", Links: "t.me/…", RepostText: "@name said"}, until); err != nil {
		t.Fatal(err)
	}
	got := get(t, first)
	want := Evidence{
		RecordID: first, ChatID: chat, Text: "@user said", Links: "t.me/…", RepostText: "@name said", ThreadID: 3, Labelled: true,
		Label: LabelBad, Language: "en", ExpiresAt: until,
	}
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("labelled = %+v, want %+v", *got, want)
	}
	for _, label := range []string{"", "spam"} {
		if err := Label(ctx, plain, label, Kept{}, until); !errors.Is(err, ErrInvalid) {
			t.Errorf("Label(%q) = %v, want ErrInvalid", label, err)
		}
	}
	// An expired text is gone and a label does not bring it back.
	gone := newID()
	put(t, Evidence{RecordID: gone, ChatID: chat, Text: "old", ExpiresAt: time.Now().Add(-time.Second)})
	if err := Label(ctx, gone, LabelGood, Kept{Text: "old"}, until); err != nil {
		t.Fatal(err)
	}
	if got := get(t, gone); got != nil {
		t.Errorf("an expired text came back: %+v", got)
	}

	listed := func(after int64, limit int) []int64 {
		t.Helper()
		out, err := ListLabelled(ctx, after, limit)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, e := range out {
			if e.ChatID == chat || e.ChatID == other {
				ids = append(ids, e.RecordID)
			}
		}
		return ids
	}
	all := []int64{first, second, foreign}
	slices.Sort(all)
	if got := listed(all[0]-1, 100); !slices.Equal(got, all) {
		t.Errorf("ListLabelled = %v, want %v", got, all)
	}
	if got := listed(all[0], 100); !slices.Equal(got, all[1:]) {
		t.Errorf("ListLabelled after the first = %v, want %v", got, all[1:])
	}
	if got := listed(all[0]-1, 1); !slices.Equal(got, all[:1]) {
		t.Errorf("ListLabelled limit 1 = %v, want %v", got, all[:1])
	}
	if got := listed(0, 0); got != nil {
		t.Errorf("ListLabelled limit 0 = %v, want none", got)
	}

	if err := DropLabelled(ctx, chat); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, chat); !slices.Equal(got, []int64{plain, gone}) && !slices.Equal(got, []int64{gone, plain}) {
		t.Errorf("rows after DropLabelled = %v, want the unlabelled ones", got)
	}
	if got := rows(t, other); !slices.Equal(got, []int64{foreign}) {
		t.Errorf("DropLabelled touched another chat: %v", got)
	}
}

func TestModEvidenceDeleteExpiredAndRekey(t *testing.T) {
	ctx := context.Background()
	chat, moved := newChat(t), newChat(t)
	now := time.Now().Add(-1000 * time.Hour) // nothing else in the table is this old
	var old []int64
	for range 3 {
		id := newID()
		old = append(old, id)
		put(t, Evidence{RecordID: id, ChatID: chat, ExpiresAt: now.Add(-time.Hour)})
	}
	keep := newID()
	put(t, Evidence{RecordID: keep, ChatID: chat, ExpiresAt: soon()})
	// The Help improve switch does not move with the chat, so neither does a labelled text.
	put(t, Evidence{RecordID: newID(), ChatID: chat, Text: "x", Labelled: true, Label: LabelBad, ExpiresAt: soon()})

	for _, want := range []int64{2, 1, 0} {
		n, err := DeleteExpired(ctx, now, 2)
		if err != nil || n != want {
			t.Fatalf("DeleteExpired = %d, %v, want %d", n, err, want)
		}
	}
	if got := rows(t, chat); len(got) != 2 {
		t.Fatalf("rows = %v, want %d and the labelled one (deleted %v)", got, keep, old)
	}

	if err := Rekey(ctx, chat, moved); err != nil {
		t.Fatal(err)
	}
	if len(rows(t, chat)) != 0 || !slices.Equal(rows(t, moved), []int64{keep}) {
		t.Errorf("after Rekey: old %v, new %v", rows(t, chat), rows(t, moved))
	}
}

func TestModEvidenceRepostOnce(t *testing.T) {
	ctx, chat, id := context.Background(), newChat(t), newID()
	put(t, Evidence{RecordID: id, ChatID: chat, Text: "x", Fingerprint: strings.Repeat("a", 32), ExpiresAt: soon()})
	step := func(name string, move func(context.Context, int64) (bool, error), want bool) {
		t.Helper()
		if got, err := move(ctx, id); err != nil || got != want {
			t.Fatalf("%s = %t, %v, want %t", name, got, err, want)
		}
	}
	step("claim before offer", ClaimRepost, false)
	step("offer", OfferRepost, true)
	step("claim", ClaimRepost, true)
	step("second claim", ClaimRepost, false)
	step("offer after done", OfferRepost, false)
	if err := ReleaseRepost(ctx, id); err != nil {
		t.Fatalf("ReleaseRepost: %v", err)
	}
	step("claim after release", ClaimRepost, true)
	if got := get(t, id); got.Repost != RepostDone || got.Fingerprint != strings.Repeat("a", 32) {
		t.Errorf("evidence = %+v", got)
	}
}

// The text as written is kept only as long as the evidence would have lived unlabelled, and its
// repost goes with it.
func TestModEvidenceRepostTextExpires(t *testing.T) {
	ctx := context.Background()
	chat := newChat(t)
	id := newID()
	put(t, Evidence{RecordID: id, ChatID: chat, Text: "@name said", ExpiresAt: soon()})
	if _, err := OfferRepost(ctx, id); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(90 * 24 * time.Hour)
	if err := Label(ctx, id, LabelGood, Kept{Text: "@user said", RepostText: "@name said"}, until); err != nil {
		t.Fatal(err)
	}
	if _, err := DeleteExpired(ctx, time.Now(), 100); err != nil {
		t.Fatal(err)
	}
	if got := get(t, id); got.RepostText != "@name said" || got.Repost != RepostOffered {
		t.Fatalf("within its life = %+v", got)
	}
	if _, err := DeleteExpired(ctx, time.Now().Add(Life+time.Minute), 100); err != nil {
		t.Fatal(err)
	}
	if got := get(t, id); got == nil || got.RepostText != "" || got.Repost != "" || got.Text != "@user said" {
		t.Fatalf("after its life = %+v", got)
	}
}

// A labelled text older than an ordinary one lives to be keeps no repost, offered or not.
func TestModEvidenceLabelledRepostLife(t *testing.T) {
	ctx := context.Background()
	chat := newChat(t)
	labelled := func() int64 {
		t.Helper()
		id := newID()
		put(t, Evidence{RecordID: id, ChatID: chat, Text: "plain", ExpiresAt: soon()})
		if _, err := OfferRepost(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := Label(ctx, id, LabelGood, Kept{Text: "plain"}, time.Now().Add(90*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
		return id
	}
	swept := labelled()
	if _, err := DeleteExpired(ctx, time.Now().Add(Life+time.Minute), 100); err != nil {
		t.Fatal(err)
	}
	if got := get(t, swept); got.Repost != "" {
		t.Errorf("after the sweep repost = %q, want none", got.Repost)
	}
	old := labelled()
	err := db.DB.Model(&models.ChatModEvidence{}).Where("record_id = ?", old).
		Update("created_at", time.Now().Add(-Life-time.Minute).UTC()).Error
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := ClaimRepost(ctx, old); err != nil || claimed {
		t.Errorf("claim past the life = %t, %v, want refused before any sweep", claimed, err)
	}
}
