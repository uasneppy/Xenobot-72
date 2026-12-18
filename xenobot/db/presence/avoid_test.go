//go:build testtools

package presence

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	utilsCache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

func TestAvoidPhrases(t *testing.T) {
	utilsCache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()

	t.Run("parse and format round trip, dropping unknown actions and malformed lines", func(t *testing.T) {
		list := []AvoidPhrase{{AvoidCut, "as an ai"}, {AvoidRetry, "delve into"}, {AvoidSilent, "кульмінація"}}
		stored := FormatAvoidPhrases(list)
		got := ParseAvoidPhrases(stored)
		if len(got) != 3 || got[0] != list[0] || got[1] != list[1] || got[2] != list[2] {
			t.Fatalf("round trip = %+v", got)
		}
		mixed := "cut\tok phrase\nbogus\tnope\nno tab here\nretry\t\nsilent\tfine"
		got = ParseAvoidPhrases(mixed)
		if len(got) != 2 || got[0].Phrase != "ok phrase" || got[1].Action != AvoidSilent {
			t.Errorf("parse of mixed lines = %+v", got)
		}
		if len(ParseAvoidPhrases("")) != 0 || FormatAvoidPhrases(nil) != "" {
			t.Error("empty is not no phrases")
		}
	})

	t.Run("a phrase is cleaned and bounded", func(t *testing.T) {
		if got, err := NormalizeAvoidPhrase("  as   an \u202eai "); err != nil || got != "as an ai" {
			t.Errorf("clean = %q, %v", got, err)
		}
		for _, bad := range []string{"x", " x ", strings.Repeat("я", 61), "two\nlines", "tab\there", ""} {
			if _, err := NormalizeAvoidPhrase(bad); !errors.Is(err, ErrInvalidValue) {
				t.Errorf("NormalizeAvoidPhrase(%q) = %v, want ErrInvalidValue", bad, err)
			}
		}
		if _, err := NormalizeAvoidPhrase(strings.Repeat("я", 60)); err != nil {
			t.Errorf("60 runes refused: %v", err)
		}
		if _, err := NormalizeAvoidPhrase("say хуйня"); !errors.Is(err, ErrLexicalViolation) {
			t.Errorf("blocked word: %v", err)
		}
	})

	t.Run("invalid lists are refused before any write", func(t *testing.T) {
		chatID := newChat(t)
		many := make([]AvoidPhrase, MaxAvoidPhrases+1)
		for i := range many {
			many[i] = AvoidPhrase{AvoidCut, "phrase " + strings.Repeat("a", i%5+1)}
		}
		if err := SetAvoidPhrases(ctx, chatID, many, 1); !errors.Is(err, ErrListTooMany) {
			t.Errorf("21 entries: %v", err)
		}
		if err := SetAvoidPhrases(ctx, chatID, []AvoidPhrase{{"bogus", "fine phrase"}}, 1); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("unknown action: %v", err)
		}
		if err := SetAvoidPhrases(ctx, chatID, []AvoidPhrase{{AvoidCut, "fine phrase"}, {AvoidCut, "y"}}, 1); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("short phrase: %v", err)
		}
		if err := SetAvoidPhrases(ctx, chatID, []AvoidPhrase{{AvoidCut, "p1zda"}}, 1); !errors.Is(err, ErrLexicalViolation) {
			t.Errorf("blocked phrase: %v", err)
		}
		if rowCount(t, chatID) != 0 {
			t.Fatal("a refused write created a row")
		}
	})

	t.Run("a write stores the list, writes only its column and drops the cache key", func(t *testing.T) {
		chatID := newChat(t)
		if err := SetTone(ctx, chatID, TonePlayful, 1); err != nil {
			t.Fatal(err)
		}
		if _, err := Get(ctx, chatID); err != nil { // fill the cache
			t.Fatal(err)
		}
		if err := SetAvoidPhrases(ctx, chatID, []AvoidPhrase{{AvoidCut, " as  an ai "}, {AvoidRetry, "delve into"}}, 7); err != nil {
			t.Fatal(err)
		}
		s, err := Get(ctx, chatID) // would be stale if the key survived
		if err != nil {
			t.Fatal(err)
		}
		got := s.AvoidPhraseList()
		if len(got) != 2 || got[0] != (AvoidPhrase{AvoidCut, "as an ai"}) || got[1].Phrase != "delve into" {
			t.Errorf("list = %+v", got)
		}
		if s.Tone != TonePlayful {
			t.Errorf("another column was lost: tone %d", s.Tone)
		}
		if err := SetAvoidPhrases(ctx, chatID, nil, 7); err != nil {
			t.Fatal(err)
		}
		s, _ = Get(ctx, chatID)
		if len(s.AvoidPhraseList()) != 0 || s.Tone != TonePlayful {
			t.Errorf("clear = %+v", s)
		}
	})

	t.Run("an old cached value has no phrases and a dirty one is scrubbed on read", func(t *testing.T) {
		oldChat := newChat(t)
		if err := utilsCache.GetMarshal().Set(ctx, CacheKey(oldChat), Settings{Tone: TonePlayful}); err != nil {
			t.Fatal(err)
		}
		s, err := Get(ctx, oldChat)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.AvoidPhraseList()) != 0 {
			t.Errorf("old cache value = %+v", s.AvoidPhraseList())
		}
		dirtyChat := newChat(t)
		dirty := "cut\tgood one\nretry\tp1zda\nsilent\tx\nbogus\tfine phrase"
		if err := utilsCache.GetMarshal().Set(ctx, CacheKey(dirtyChat), Settings{AvoidPhrases: dirty}); err != nil {
			t.Fatal(err)
		}
		s, err = Get(ctx, dirtyChat)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.AvoidPhrases; got != "cut\tgood one" {
			t.Errorf("scrubbed = %q", got)
		}
	})
}

// TestAvoidPhrasesModify: ModifyAvoidPhrases changes the list as it is stored, writes only its column, drops the
// cache key, and writes nothing for a change that declines or a list that does not validate.
func TestAvoidPhrasesModify(t *testing.T) {
	utilsCache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()
	chatID := newChat(t)
	add := func(phrase string) func([]AvoidPhrase) ([]AvoidPhrase, bool) {
		return func(cur []AvoidPhrase) ([]AvoidPhrase, bool) { return append(cur, AvoidPhrase{AvoidCut, phrase}), true }
	}

	if list, written, err := ModifyAvoidPhrases(ctx, chatID, 1, func(cur []AvoidPhrase) ([]AvoidPhrase, bool) {
		if len(cur) != 0 {
			t.Errorf("a chat with no row has %+v", cur)
		}
		return nil, false
	}); err != nil || written || len(list) != 0 || rowCount(t, chatID) != 0 {
		t.Fatalf("a declined change of a chat with no row = %+v, %v, %v", list, written, err)
	}
	if _, _, err := ModifyAvoidPhrases(ctx, chatID, 1, nil); !errors.Is(err, ErrInvalidValue) {
		t.Errorf("a nil change: %v", err)
	}

	if err := SetTone(ctx, chatID, TonePlayful, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := Get(ctx, chatID); err != nil { // fill the cache
		t.Fatal(err)
	}
	list, written, err := ModifyAvoidPhrases(ctx, chatID, 7, add(" as  an ai "))
	if err != nil || !written || len(list) != 1 || list[0] != (AvoidPhrase{AvoidCut, "as an ai"}) {
		t.Fatalf("first add = %+v, %v, %v", list, written, err)
	}
	list, written, err = ModifyAvoidPhrases(ctx, chatID, 7, add("delve into"))
	if err != nil || !written || len(list) != 2 {
		t.Fatalf("second add = %+v, %v, %v", list, written, err)
	}
	s, err := Get(ctx, chatID) // would be stale if the key survived
	if err != nil {
		t.Fatal(err)
	}
	if got := s.AvoidPhraseList(); len(got) != 2 || got[0].Phrase != "as an ai" || got[1].Phrase != "delve into" || s.Tone != TonePlayful {
		t.Errorf("stored = %+v, tone %d", got, s.Tone)
	}

	// The copy handed to mutate is the caller's own: changing it and declining stores nothing.
	list, written, err = ModifyAvoidPhrases(ctx, chatID, 7, func(cur []AvoidPhrase) ([]AvoidPhrase, bool) {
		cur[0].Action = AvoidSilent
		return cur[:1], false
	})
	if err != nil || written || len(list) != 2 || list[0].Action != AvoidCut {
		t.Errorf("a declined change = %+v, %v, %v", list, written, err)
	}
	for name, tc := range map[string]struct {
		mutate func([]AvoidPhrase) ([]AvoidPhrase, bool)
		want   error
	}{
		"a short phrase": {add("y"), ErrInvalidValue},
		"an unknown action": {func(cur []AvoidPhrase) ([]AvoidPhrase, bool) {
			return append(cur, AvoidPhrase{"bogus", "fine phrase"}), true
		}, ErrInvalidValue},
		"blocked wording": {add("p1zda"), ErrLexicalViolation},
		"too many": {func(cur []AvoidPhrase) ([]AvoidPhrase, bool) {
			for i := len(cur); i <= MaxAvoidPhrases; i++ {
				cur = append(cur, AvoidPhrase{AvoidCut, fmt.Sprintf("filler %02d", i)})
			}
			return cur, true
		}, ErrListTooMany},
	} {
		if list, written, err := ModifyAvoidPhrases(ctx, chatID, 7, tc.mutate); !errors.Is(err, tc.want) || written || list != nil {
			t.Errorf("%s = %+v, %v, %v, want %v and nothing written", name, list, written, err, tc.want)
		}
	}
	if s, _ := GetFresh(ctx, chatID); len(s.AvoidPhraseList()) != 2 {
		t.Errorf("a refused change wrote: %+v", s.AvoidPhraseList())
	}
}

// TestAvoidPhrasesModifyKeepsConcurrentChanges: adds, a delete and action changes made at one moment are all
// kept, and concurrent adds stop at the cap, because each ModifyAvoidPhrases reads, changes and writes the list
// under one lock (an advisory lock on PostgreSQL, a package mutex on SQLite). With a read in one statement and a
// whole-list write in another, each of these loses changes.
func TestAvoidPhrasesModifyKeepsConcurrentChanges(t *testing.T) {
	utilsCache.SetupTestMemoryMarshaler(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	chatID := newChat(t)
	stored := func() map[string]string {
		t.Helper()
		s, err := GetFresh(ctx, chatID)
		if err != nil {
			t.Fatalf("GetFresh: %v", err)
		}
		got := map[string]string{}
		for _, p := range s.AvoidPhraseList() {
			got[p.Phrase] = p.Action
		}
		return got
	}
	// together runs every change at one moment and reports how many wrote.
	together := func(changes ...func([]AvoidPhrase) ([]AvoidPhrase, bool)) int {
		t.Helper()
		var (
			wg    sync.WaitGroup
			wrote atomic.Int32
			start = make(chan struct{})
		)
		for i, change := range changes {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, written, err := ModifyAvoidPhrases(ctx, chatID, int64(i+1), change)
				if err != nil {
					t.Errorf("change %d: %v", i, err)
				}
				if written {
					wrote.Add(1)
				}
			}()
		}
		close(start)
		wg.Wait()
		return int(wrote.Load())
	}
	add := func(phrase string) func([]AvoidPhrase) ([]AvoidPhrase, bool) {
		return func(cur []AvoidPhrase) ([]AvoidPhrase, bool) {
			if len(cur) >= MaxAvoidPhrases {
				return nil, false
			}
			return append(cur, AvoidPhrase{AvoidCut, phrase}), true
		}
	}
	setAction := func(phrase, action string) func([]AvoidPhrase) ([]AvoidPhrase, bool) {
		return func(cur []AvoidPhrase) ([]AvoidPhrase, bool) {
			for i := range cur {
				if cur[i].Phrase == phrase {
					cur[i].Action = action
					return cur, true
				}
			}
			return nil, false
		}
	}
	remove := func(phrase string) func([]AvoidPhrase) ([]AvoidPhrase, bool) {
		return func(cur []AvoidPhrase) ([]AvoidPhrase, bool) {
			for i := range cur {
				if cur[i].Phrase == phrase {
					return append(cur[:i], cur[i+1:]...), true
				}
			}
			return nil, false
		}
	}

	// Sixteen adds at one moment to a chat with no row: every phrase is stored.
	const first = 16
	adds := make([]func([]AvoidPhrase) ([]AvoidPhrase, bool), 0, first)
	for i := range first {
		adds = append(adds, add(fmt.Sprintf("phrase %02d", i)))
	}
	if wrote := together(adds...); wrote != first {
		t.Fatalf("%d of %d concurrent adds wrote", wrote, first)
	}
	if got := stored(); len(got) != first {
		t.Fatalf("after %d concurrent adds stored %d phrases: %v", first, len(got), got)
	}

	// A delete, two action changes and an add at one moment: all four are kept.
	if wrote := together(
		remove("phrase 00"),
		setAction("phrase 01", AvoidRetry),
		setAction("phrase 02", AvoidSilent),
		add("new one"),
	); wrote != 4 {
		t.Fatalf("%d of 4 concurrent changes wrote", wrote)
	}
	got := stored()
	if _, kept := got["phrase 00"]; kept || len(got) != first || got["phrase 01"] != AvoidRetry || got["phrase 02"] != AvoidSilent ||
		got["new one"] != AvoidCut || got["phrase 03"] != AvoidCut {
		t.Fatalf("after four concurrent changes stored %v", got)
	}

	// Ten adds at one moment with four places left: four write and the list stops at the cap.
	adds = adds[:0]
	for i := range 10 {
		adds = append(adds, add(fmt.Sprintf("late %02d", i)))
	}
	if wrote, got := together(adds...), stored(); wrote != MaxAvoidPhrases-first || len(got) != MaxAvoidPhrases {
		t.Fatalf("%d late adds wrote and %d phrases are stored, want %d and %d", wrote, len(got), MaxAvoidPhrases-first, MaxAvoidPhrases)
	}
}
