//go:build testtools

package blacklists

import (
	"context"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/wordmatch"
)

// TestBlacklistEntryMatchMode proves that a new entry keeps how it matches through the cached and the
// fresh reads, that the older writers store the old meaning, and that the table refuses a mode no entry
// can have.
func TestBlacklistEntryMatchMode(t *testing.T) {
	skipIfNoDb(t)
	ctx := context.Background()
	chatID, _ := timedActionChats(t)

	if err := AddBlacklistContext(ctx, chatID, "old", "warn"); err != nil {
		t.Fatalf("AddBlacklistContext() error = %v", err)
	}
	if got := GetBlacklistSettingsContext(ctx, chatID); len(got) != 1 { // fills the cache
		t.Fatalf("rows before the write = %d, want 1", len(got))
	}
	if err := AddBlacklistEntryContext(ctx, chatID, wordmatch.Entry{Word: "Free Money", Mode: wordmatch.Whole}, "tban", 3600); err != nil {
		t.Fatalf("AddBlacklistEntryContext() error = %v", err)
	}

	want := map[string]int{"old": wordmatch.Anywhere, "free money": wordmatch.Whole}
	check := func(what string, rows []*models.BlacklistSettings) {
		t.Helper()
		if len(rows) != len(want) {
			t.Errorf("%s: %d rows, want %d", what, len(rows), len(want))
		}
		for _, row := range rows {
			if mode, ok := want[row.Word]; !ok || row.MatchMode != mode {
				t.Errorf("%s: %q has mode %d, want %d", what, row.Word, row.MatchMode, mode)
			}
			if row.Word == "free money" && (row.Action != "tban" || row.ActionSecs != 3600) {
				t.Errorf("%s: %q acts with %s/%d, want tban/3600", what, row.Word, row.Action, row.ActionSecs)
			}
		}
	}
	check("cached", GetBlacklistSettingsContext(ctx, chatID))
	listed, err := ListBlacklistEntriesFresh(ctx, chatID)
	if err != nil {
		t.Fatalf("ListBlacklistEntriesFresh() error = %v", err)
	}
	fresh := make([]*models.BlacklistSettings, 0, len(listed))
	for i := range listed {
		fresh = append(fresh, &listed[i])
	}
	check("fresh", fresh)

	for _, id := range []int64{int64(listed[0].ID), int64(listed[1].ID)} {
		entry, removed, err := RemoveBlacklistByID(ctx, chatID, id)
		if mode, ok := want[entry.Word]; err != nil || !removed || !ok || entry.Mode != mode {
			t.Errorf("RemoveBlacklistByID(%d) = %+v, %v, %v, want the entry that went", id, entry, removed, err)
		}
	}
	if err := AddBlacklistEntryContext(ctx, chatID, wordmatch.Entry{Word: "bad", Mode: 3}, "warn", 0); err == nil {
		t.Error("the table stored mode 3, want it refused")
	}
}
