//go:build testtools

package spammarks

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	utilscache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// TestBadFingerprintsCached: the set the watcher reads on every message comes from the cache, holds
// the marks that count and nothing else, and every write of the marks drops it.
func TestBadFingerprintsCached(t *testing.T) {
	utilscache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()
	chat, moved := newChat(t), newChat(t)
	want := func(step string, id int64, prints ...string) {
		t.Helper()
		got, err := BadFingerprints(ctx, id)
		slices.Sort(got)
		if err != nil || !slices.Equal(got, prints) {
			t.Errorf("%s: BadFingerprints = %q, %v, want %q", step, got, err, prints)
		}
	}

	want("no marks", chat)
	seed(t, chat, print32(1), VerdictBad, time.Hour)
	want("a row the repository did not write is not seen: the empty set is cached", chat)

	set(t, chat, print32(2), VerdictBad)
	want("after Set", chat, print32(1), print32(2))
	set(t, chat, print32(2), VerdictGood)
	want("after Set to good", chat, print32(1))

	set(t, chat, print32(5), VerdictBad)
	for _, print := range []string{print32(5), print32(2)} {
		if err := ClearBad(ctx, chat, print); err != nil {
			t.Fatal(err)
		}
	}
	want("after ClearBad", chat, print32(1))
	if verdict, err := Get(ctx, chat, print32(2)); err != nil || verdict != VerdictGood {
		t.Errorf("a good mark after ClearBad = %q, %v, want it kept", verdict, err)
	}

	seed(t, chat, print32(3), VerdictBad, Lifetime+time.Hour)
	set(t, chat, print32(4), VerdictBad)
	want("an expired mark does not count", chat, print32(1), print32(4))

	want("the new chat", moved)
	if err := Rekey(ctx, chat, moved); err != nil {
		t.Fatal(err)
	}
	want("the old chat after Rekey", chat)
	want("the new chat after Rekey", moved, print32(1), print32(4))

	ancient := 4000 * 24 * time.Hour // nothing else in the table is this old
	if err := db.DB.Exec("UPDATE chat_spam_marks SET created_at = ? WHERE chat_id = ? AND fingerprint = ?",
		time.Now().Add(-ancient).UTC(), moved, print32(1)).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := DeleteOlderThan(ctx, time.Now().Add(-ancient+time.Hour), 10); err != nil || n != 1 {
		t.Fatalf("DeleteOlderThan = %d, %v, want 1", n, err)
	}
	want("after DeleteOlderThan", moved, print32(4))
}
