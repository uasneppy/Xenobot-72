//go:build testtools

package lorebook

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	utilsCache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

func lorebookChat(t *testing.T) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 3_000_000_000_000)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatLorebookEntry{})
	})
	return chatID
}

func TestLorebookRepository(t *testing.T) {
	utilsCache.SetupTestMemoryMarshaler(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	t.Run("Normalize trims, lower-cases, dedupes keys, splits on commas, and refuses every out-of-range bound", func(t *testing.T) {
		norm, err := Normalize(Entry{
			Title:         "  The   Bunker ",
			Keys:          []string{"  Bunker , BUNKER ,  Voice Room  "},
			SecondaryKeys: []string{"discord, Discord"},
			Logic:         LogicAll,
			Content:       "  Means our Discord voice channel. ",
			ChancePct:     75,
			Sticky:        2,
			Cooldown:      5,
			Delay:         10,
			Enabled:       true,
		})
		if err != nil {
			t.Fatalf("Normalize valid: %v", err)
		}
		if norm.Title != "The Bunker" || norm.Content != "Means our Discord voice channel." {
			t.Errorf("cleaned title/content = %+v", norm)
		}
		if !slices.Equal(norm.Keys, []string{"bunker", "voice room"}) {
			t.Errorf("Keys = %v", norm.Keys)
		}
		if !slices.Equal(norm.SecondaryKeys, []string{"discord"}) {
			t.Errorf("SecondaryKeys = %v", norm.SecondaryKeys)
		}

		base := Entry{Title: "ok", Content: "body", ChancePct: 100}
		bad := []struct {
			name string
			mod  func(*Entry)
		}{
			{"empty title", func(e *Entry) { e.Title = "   " }},
			{"title 41 runes", func(e *Entry) { e.Title = strings.Repeat("я", 41) }},
			{"empty content", func(e *Entry) { e.Content = " " }},
			{"content 1001 runes", func(e *Entry) { e.Content = strings.Repeat("а", 1001) }},
			{"key 1 rune", func(e *Entry) { e.Keys = []string{"x"} }},
			{"key 41 runes", func(e *Entry) { e.Keys = []string{strings.Repeat("k", 41)} }},
			{"key newline", func(e *Entry) { e.Keys = []string{"line1\nline2"} }},
			{"11 keys", func(e *Entry) {
				e.Keys = []string{"k1, k2, k3, k4, k5, k6, k7, k8, k9, k10, k11"}
			}},
			{"11 secondary keys", func(e *Entry) {
				e.SecondaryKeys = []string{"s1, s2, s3, s4, s5, s6, s7, s8, s9, s10, s11"}
			}},
			{"logic -1", func(e *Entry) { e.Logic = -1 }},
			{"logic 3", func(e *Entry) { e.Logic = 3 }},
			{"chance 0", func(e *Entry) { e.ChancePct = 0 }},
			{"chance 101", func(e *Entry) { e.ChancePct = 101 }},
			{"sticky -1", func(e *Entry) { e.Sticky = -1 }},
			{"sticky 51", func(e *Entry) { e.Sticky = 51 }},
			{"cooldown -1", func(e *Entry) { e.Cooldown = -1 }},
			{"cooldown 51", func(e *Entry) { e.Cooldown = 51 }},
			{"delay -1", func(e *Entry) { e.Delay = -1 }},
			{"delay 51", func(e *Entry) { e.Delay = 51 }},
		}
		for _, tc := range bad {
			e := base
			tc.mod(&e)
			if _, err := Normalize(e); !errors.Is(err, ErrInvalidEntry) {
				t.Errorf("%s: got %v, want ErrInvalidEntry", tc.name, err)
			}
		}
	})

	t.Run("cap at 50, case-insensitive duplicate title, foreign ID isolation, HasTimed, and cache invalidation", func(t *testing.T) {
		chatID := lorebookChat(t)
		otherChat := lorebookChat(t)

		// Empty read creates nothing and caches empty book; HasTimed is false.
		book, err := Get(ctx, chatID)
		if err != nil || len(book.Entries) != 0 || book.HasTimed {
			t.Fatalf("empty Get = %+v, %v", book, err)
		}

		// Adding drops the cache key.
		res, err := Add(ctx, chatID, Entry{Title: "Bunker", Keys: []string{"bunker"}, Content: "voice room", ChancePct: 100, Enabled: true}, 1)
		if err != nil || res != Added {
			t.Fatalf("Add Bunker = %v, %v", res, err)
		}
		book, err = Get(ctx, chatID)
		if err != nil || len(book.Entries) != 1 || book.HasTimed {
			t.Fatalf("Get after add = %+v, %v (HasTimed should be false)", book, err)
		}

		// Duplicate title in another case returns Duplicate.
		res, err = Add(ctx, chatID, Entry{Title: "bunker", Content: "dup", ChancePct: 100, Enabled: true}, 1)
		if err != nil || res != Duplicate {
			t.Fatalf("Add duplicate = %v, %v, want Duplicate", res, err)
		}

		// Disabled timed entry keeps HasTimed false; enabled timed entry makes HasTimed true.
		id := book.Entries[0].ID
		e := book.Entries[0]
		e.Enabled = false
		e.Sticky = 3
		ok, err := Update(ctx, chatID, e, 2)
		if err != nil || !ok {
			t.Fatalf("Update disabled timed: %v, %v", ok, err)
		}
		book, _ = Get(ctx, chatID)
		if book.HasTimed {
			t.Fatal("HasTimed true for disabled entry")
		}

		e.Enabled = true
		ok, err = Update(ctx, chatID, e, 2)
		if err != nil || !ok {
			t.Fatalf("Update enabled timed: %v, %v", ok, err)
		}
		book, _ = Get(ctx, chatID)
		if !book.HasTimed {
			t.Fatal("HasTimed false for enabled timed entry")
		}

		// Foreign ID isolation: reads nil and deletes/updates nothing.
		if got, err := EntryByID(ctx, otherChat, id); err != nil || got != nil {
			t.Fatalf("foreign EntryByID = %+v, %v, want nil", got, err)
		}
		if deleted, err := DeleteByID(ctx, otherChat, id); err != nil || deleted {
			t.Fatalf("foreign DeleteByID = %v, %v", deleted, err)
		}
		eForeign := e
		eForeign.Content = "hacked"
		if updated, err := Update(ctx, otherChat, eForeign, 9); err != nil || updated {
			t.Fatalf("foreign Update = %v, %v", updated, err)
		}
		if got, err := EntryByID(ctx, chatID, id); err != nil || got == nil || got.Content != "voice room" {
			t.Fatalf("own EntryByID = %+v, %v", got, err)
		}

		// Fill up to MaxEntries (50), then refuse the 51st with Full.
		for i := 2; i <= MaxEntries; i++ {
			res, err := Add(ctx, chatID, Entry{
				Title:     fmt.Sprintf("Entry %02d", i),
				Content:   fmt.Sprintf("Content %d", i),
				ChancePct: 100,
				Enabled:   true,
			}, 1)
			if err != nil || res != Added {
				t.Fatalf("Add #%d = %v, %v", i, res, err)
			}
		}
		if n, err := Count(ctx, chatID); err != nil || n != MaxEntries {
			t.Fatalf("Count = %d, %v, want %d", n, err, MaxEntries)
		}
		res, err = Add(ctx, chatID, Entry{Title: "Entry 51", Content: "over cap", ChancePct: 100, Enabled: true}, 1)
		if err != nil || res != Full {
			t.Fatalf("Add #51 = %v, %v, want Full", res, err)
		}

		// DeleteByID drops cache key and decrements count.
		if deleted, err := DeleteByID(ctx, chatID, id); err != nil || !deleted {
			t.Fatalf("DeleteByID = %v, %v", deleted, err)
		}
		book, _ = Get(ctx, chatID)
		if len(book.Entries) != MaxEntries-1 || book.HasTimed {
			t.Fatalf("after DeleteByID: len=%d HasTimed=%v", len(book.Entries), book.HasTimed)
		}

		// DeleteChat clears only this chat and drops cache.
		if _, err := Add(ctx, otherChat, Entry{Title: "Keep", Content: "stay", ChancePct: 100, Enabled: true}, 1); err != nil {
			t.Fatal(err)
		}
		if err := DeleteChat(ctx, chatID); err != nil {
			t.Fatalf("DeleteChat: %v", err)
		}
		if n, err := Count(ctx, chatID); err != nil || n != 0 {
			t.Fatalf("after DeleteChat count = %d, %v", n, err)
		}
		if n, err := Count(ctx, otherChat); err != nil || n != 1 {
			t.Fatalf("otherChat count = %d, %v", n, err)
		}
	})
}

func TestLorebookConcurrentWritesKeepTheInvariants(t *testing.T) {
	utilsCache.SetupTestMemoryMarshaler(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	chatID := lorebookChat(t)

	// Two adds of one title in different case: exactly one is stored.
	var wg sync.WaitGroup
	var added atomic.Int32
	for _, title := range []string{"Bunker", "bunker", "BUNKER", "bUnKeR"} {
		wg.Add(1)
		go func(title string) {
			defer wg.Done()
			if r, err := Add(ctx, chatID, Entry{Title: title, Content: "x", ChancePct: 100, Enabled: true}, 1); err == nil && r == Added {
				added.Add(1)
			}
		}(title)
	}
	wg.Wait()
	if n, _ := Count(ctx, chatID); n != 1 || added.Load() != 1 {
		t.Fatalf("stored %d entries and %d adds succeeded, want 1 of each", n, added.Load())
	}

	// Fill to the cap with concurrent adds of distinct titles.
	added.Store(0)
	for i := 0; i < MaxEntries+10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if r, err := Add(ctx, chatID, Entry{Title: fmt.Sprintf("entry %d", i), Content: "x", ChancePct: 100, Enabled: true}, 1); err == nil && r == Added {
				added.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if n, _ := Count(ctx, chatID); n != MaxEntries {
		t.Fatalf("stored %d entries, want the cap %d", n, MaxEntries)
	}
}

func TestLorebookModifyKeepsConcurrentFieldEdits(t *testing.T) {
	utilsCache.SetupTestMemoryMarshaler(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	chatID := lorebookChat(t)
	if r, err := Add(ctx, chatID, Entry{Title: "Bunker", Content: "x", ChancePct: 100, Enabled: true}, 1); err != nil || r != Added {
		t.Fatalf("Add = %v %v", r, err)
	}
	book, err := GetFresh(ctx, chatID)
	if err != nil || len(book.Entries) != 1 {
		t.Fatalf("GetFresh = %+v %v", book, err)
	}
	id := book.Entries[0].ID

	var wg sync.WaitGroup
	for _, mutate := range []func(*Entry) bool{
		func(e *Entry) bool { e.ChancePct = 40; return true },
		func(e *Entry) bool { e.Sticky = 3; return true },
		func(e *Entry) bool { e.Delay = 7; return true },
	} {
		wg.Add(1)
		go func(mutate func(*Entry) bool) {
			defer wg.Done()
			if ok, err := Modify(ctx, chatID, id, 1, mutate); err != nil || !ok {
				t.Errorf("Modify = %v %v", ok, err)
			}
		}(mutate)
	}
	wg.Wait()
	got, err := EntryByID(ctx, chatID, id)
	if err != nil || got == nil || got.ChancePct != 40 || got.Sticky != 3 || got.Delay != 7 {
		t.Fatalf("after three concurrent field edits = %+v %v, want all three kept", got, err)
	}
	if ok, err := Modify(ctx, chatID, id, 1, func(*Entry) bool { return false }); ok || !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("Modify with a refusing mutate = %v %v", ok, err)
	}
	if ok, err := Modify(ctx, chatID+1, id, 1, func(*Entry) bool { return true }); ok || err != nil {
		t.Fatalf("Modify of a foreign chat = %v %v, want nothing written", ok, err)
	}
}
