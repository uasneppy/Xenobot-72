//go:build testtools

package presence

import (
	"context"
	"errors"
	"strings"
	"testing"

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
