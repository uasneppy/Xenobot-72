//go:build testtools

package grouplore

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// loreChat returns a fresh negative chat ID and removes its row when the test ends.
func loreChat(t *testing.T) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 1_000_000_000_000)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatGroupLore{})
	})
	return chatID
}

func loreRows(t *testing.T, chatID int64) int64 {
	t.Helper()
	var n int64
	if err := db.DB.Model(&models.ChatGroupLore{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

func wantLore(t *testing.T, ctx context.Context, chatID int64, items []string, last int64) {
	t.Helper()
	got, err := Get(ctx, chatID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if strings.Join(got.Items, "\n") != strings.Join(items, "\n") || got.LastLogID != last {
		t.Fatalf("Get = %q/%d, want %q/%d", got.Items, got.LastLogID, items, last)
	}
}

func mustReplace(t *testing.T, ctx context.Context, chatID int64, expected Lore, items []string, last int64, want bool) {
	t.Helper()
	applied, err := ReplaceIf(ctx, chatID, expected, items, last)
	if err != nil {
		t.Fatalf("ReplaceIf: %v", err)
	}
	if applied != want {
		t.Fatalf("ReplaceIf(%+v, %q, %d) applied = %v, want %v", expected, items, last, applied, want)
	}
}

func TestGroupLoreReplaceIf(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	chatID := loreChat(t)

	got, err := Get(ctx, chatID)
	if err != nil || len(got.Items) != 0 || got.LastLogID != 0 {
		t.Fatalf("a chat with no row read %+v, %v", got, err)
	}
	if n := loreRows(t, chatID); n != 0 {
		t.Fatalf("Get created %d rows", n)
	}

	mustReplace(t, ctx, chatID, Lore{}, []string{"a", "b"}, 50, true)
	wantLore(t, ctx, chatID, []string{"a", "b"}, 50)

	mustReplace(t, ctx, chatID, Lore{Items: []string{"a", "b"}, LastLogID: 40}, []string{"c"}, 60, false)
	mustReplace(t, ctx, chatID, Lore{Items: []string{"a"}, LastLogID: 50}, []string{"c"}, 60, false)
	wantLore(t, ctx, chatID, []string{"a", "b"}, 50)
	mustReplace(t, ctx, chatID, Lore{Items: []string{"a", "b"}, LastLogID: 50}, []string{"c"}, 60, true)
	wantLore(t, ctx, chatID, []string{"c"}, 60)

	// An empty list keeps the row with empty items and the new last log ID.
	mustReplace(t, ctx, chatID, Lore{Items: []string{"c"}, LastLogID: 60}, nil, 80, true)
	wantLore(t, ctx, chatID, nil, 80)
	if n := loreRows(t, chatID); n != 1 {
		t.Fatalf("rows after an empty replace = %d, want 1", n)
	}

	// A missing row with a non-zero expected writes nothing.
	other := loreChat(t)
	mustReplace(t, ctx, other, Lore{Items: []string{"x"}, LastLogID: 5}, []string{"y"}, 9, false)
	mustReplace(t, ctx, other, Lore{LastLogID: 5}, []string{"y"}, 9, false)
	if n := loreRows(t, other); n != 0 {
		t.Fatalf("a refused replace wrote %d rows", n)
	}

	if db.DB.Name() != "postgres" {
		return
	}
	t.Run("eight concurrent replaces with one expected apply once", func(t *testing.T) {
		chatID := loreChat(t)
		mustReplace(t, ctx, chatID, Lore{}, []string{"seed"}, 10, true)
		expected := Lore{Items: []string{"seed"}, LastLogID: 10}
		const workers = 8
		var wg sync.WaitGroup
		gate := make(chan struct{})
		results := make([]bool, workers)
		errs := make([]error, workers)
		for i := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				results[i], errs[i] = ReplaceIf(ctx, chatID, expected, []string{fmt.Sprintf("item %d", i)}, int64(100+i))
			}()
		}
		close(gate)
		wg.Wait()
		applied := 0
		for i := range workers {
			if errs[i] != nil {
				t.Fatalf("worker %d: %v", i, errs[i])
			}
			if results[i] {
				applied++
			}
		}
		if applied != 1 {
			t.Fatalf("%d replaces applied, want exactly 1", applied)
		}
	})
}

func TestGroupLoreClearAndDelete(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	chatID := loreChat(t)

	mustReplace(t, ctx, chatID, Lore{}, []string{"c"}, 60, true)
	if err := Clear(ctx, chatID, 70); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	wantLore(t, ctx, chatID, nil, 70)
	// A run that read the list before the Clear never applies.
	mustReplace(t, ctx, chatID, Lore{Items: []string{"c"}, LastLogID: 60}, []string{"d"}, 90, false)
	wantLore(t, ctx, chatID, nil, 70)

	// A lower last log ID never lowers the stored one.
	if err := Clear(ctx, chatID, 10); err != nil {
		t.Fatalf("Clear lower: %v", err)
	}
	wantLore(t, ctx, chatID, nil, 70)

	// Clear of a chat with no row stores the row with the given last log ID.
	fresh := loreChat(t)
	if err := Clear(ctx, fresh, 33); err != nil {
		t.Fatalf("Clear fresh: %v", err)
	}
	wantLore(t, ctx, fresh, nil, 33)
	// A run that read {nil 0} before the Clear of an already empty list does not apply.
	mustReplace(t, ctx, fresh, Lore{}, []string{"late"}, 40, false)

	// DeleteChat removes only that chat's row.
	if err := DeleteChat(ctx, chatID); err != nil {
		t.Fatalf("DeleteChat: %v", err)
	}
	if n := loreRows(t, chatID); n != 0 {
		t.Fatalf("DeleteChat left %d rows", n)
	}
	if n := loreRows(t, fresh); n != 1 {
		t.Fatalf("DeleteChat touched another chat: %d rows", n)
	}

	var many []string
	for i := range MaxItems + 5 {
		many = append(many, strings.Repeat("n", i+1))
	}
	long := strings.Repeat("x", MaxItemRunes+1)
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"cap", many, many[:MaxItems]},
		{"overlong dropped", []string{long, "ok"}, []string{"ok"}},
		{"case repeats once", []string{"Ab", "ab"}, []string{"Ab"}},
		{"newline collapsed", []string{"a\nb"}, []string{"a b"}},
	}
	for _, tc := range cases {
		got := Normalize(tc.in)
		if len(got) != len(tc.want) || strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
			t.Errorf("%s: Normalize = %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := Normalize(many); len(got) != MaxItems {
		t.Errorf("Normalize kept %d of %d, want %d", len(got), len(many), MaxItems)
	}
}
