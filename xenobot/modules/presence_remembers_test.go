//go:build testtools

package modules

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
)

func TestApplyPresenceRemembers(t *testing.T) {
	ctx := context.Background()

	t.Run("each switch is stored and read back", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)

		res := applyPresenceLoreEnabled(ctx, chatID, true, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || !res.Settings.LoreEnabled || res.Settings.FollowupsEnabled {
			t.Fatalf("lore on: %+v", res)
		}
		res = applyPresenceFollowupsEnabled(ctx, chatID, true, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || !res.Settings.FollowupsEnabled || !res.Settings.LoreEnabled {
			t.Fatalf("follow-ups on (lore must stay on): %+v", res)
		}
		res = applyPresenceLoreEnabled(ctx, chatID, false, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || res.Settings.LoreEnabled || !res.Settings.FollowupsEnabled {
			t.Fatalf("lore off: %+v", res)
		}
		res = applyPresenceFollowupsEnabled(ctx, chatID, false, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || res.Settings.FollowupsEnabled || res.Settings.LoreEnabled {
			t.Fatalf("follow-ups off: %+v", res)
		}
	})

	t.Run("a failed write is presenceSaveFailed and reports the error", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		boom := errors.New("write failed")
		chatSwap(t, &presenceWrites.LoreEnabled, func(context.Context, int64, bool, int64) error { return boom })
		chatSwap(t, &presenceWrites.FollowupsEnabled, func(context.Context, int64, bool, int64) error { return boom })

		if res := applyPresenceLoreEnabled(ctx, chatID, true, 9); res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) || res.Settings != nil {
			t.Errorf("lore: %+v", res)
		}
		if res := applyPresenceFollowupsEnabled(ctx, chatID, true, 9); res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) || res.Settings != nil {
			t.Errorf("follow-ups: %+v", res)
		}
	})

	// Phase 38 retention (RET-02): Off deletes the data after the switch is written; On clears leftovers
	// first (so a late writer's row that landed after an Off never resurfaces) and writes nothing when the
	// clear fails.
	lore := func(t *testing.T, chatID int64) grouplore.Lore {
		t.Helper()
		got, err := grouplore.Get(ctx, chatID)
		if err != nil {
			t.Fatalf("grouplore.Get: %v", err)
		}
		return got
	}
	seedLore := func(t *testing.T, chatID int64) {
		t.Helper()
		t.Cleanup(func() { _ = grouplore.DeleteChat(ctx, chatID) })
		if _, err := grouplore.ReplaceIf(ctx, chatID, grouplore.Lore{}, []string{"Fridays are quiz night"}, 1); err != nil {
			t.Fatalf("seed lore: %v", err)
		}
	}
	loreWithRing := func(t *testing.T) int64 {
		t.Helper()
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		_, client := withChatRedis(t)
		entry := chatLogEntry{MessageID: 77, UserID: 5, Name: "Ann", Text: "quiz night is on Friday", At: time.Now().Unix()}
		if err := chatLogRecord(client, chatID, entry); err != nil {
			t.Fatalf("chatLogRecord: %v", err)
		}
		seedLore(t, chatID)
		return chatID
	}
	boom := errors.New("delete failed")

	t.Run("lore on clears stale lore before the switch is written", func(t *testing.T) {
		chatID := loreWithRing(t)
		res := applyPresenceLoreEnabled(ctx, chatID, true, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || !res.Settings.LoreEnabled {
			t.Fatalf("lore on: %+v", res)
		}
		if got := lore(t, chatID); len(got.Items) != 0 || got.LastLogID != 77 {
			t.Errorf("lore after On = %+v, want no items and last_log_id 77", got)
		}
	})

	t.Run("lore on with a failing clear writes nothing", func(t *testing.T) {
		chatID := loreWithRing(t)
		chatSwap(t, &chatLoreClearChat, func(context.Context, int64) error { return boom })
		res := applyPresenceLoreEnabled(ctx, chatID, true, 9)
		if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) || res.Settings != nil {
			t.Fatalf("lore on, failing clear: %+v", res)
		}
		if got := settingsPresenceStored(t, chatID); got.LoreEnabled {
			t.Error("the switch was written although the clear failed")
		}
		if got := lore(t, chatID); len(got.Items) != 1 {
			t.Errorf("a failed clear changed the lore: %+v", got)
		}
	})

	t.Run("lore off writes the switch, then clears", func(t *testing.T) {
		chatID := loreWithRing(t)
		if res := applyPresenceLoreEnabled(ctx, chatID, true, 9); res.Outcome != presenceApplied {
			t.Fatalf("lore on: %+v", res)
		}
		// A writer that passed its checks just before the Off writes once more afterwards.
		if _, err := grouplore.ReplaceIf(ctx, chatID, lore(t, chatID), []string{"A late joke"}, 78); err != nil {
			t.Fatalf("late writer: %v", err)
		}
		res := applyPresenceLoreEnabled(ctx, chatID, false, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || res.Settings.LoreEnabled {
			t.Fatalf("lore off: %+v", res)
		}
		if got := lore(t, chatID); len(got.Items) != 0 || got.LastLogID != 78 {
			t.Errorf("lore after Off = %+v, want no items (last_log_id never lowered)", got)
		}
	})

	t.Run("lore off with a failing clear keeps the written switch", func(t *testing.T) {
		chatID := loreWithRing(t)
		if res := applyPresenceLoreEnabled(ctx, chatID, true, 9); res.Outcome != presenceApplied {
			t.Fatalf("lore on: %+v", res)
		}
		// A writer that passed its checks just before the Off writes once more afterwards.
		if _, err := grouplore.ReplaceIf(ctx, chatID, lore(t, chatID), []string{"A late joke"}, 78); err != nil {
			t.Fatalf("late writer: %v", err)
		}
		chatSwap(t, &chatLoreClearChat, func(context.Context, int64) error { return boom })
		res := applyPresenceLoreEnabled(ctx, chatID, false, 9)
		if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) {
			t.Fatalf("lore off, failing clear: %+v", res)
		}
		if got := settingsPresenceStored(t, chatID); got.LoreEnabled {
			t.Error("Off was not written although the clear failed (the switch must be written first)")
		}
	})

	followups := func(t *testing.T) int64 {
		t.Helper()
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		forgetSeedFollowup(t, chatID, 5, 41, "2026-12-02", false)
		forgetSeedFollowup(t, chatID, 6, 42, "2026-12-03", true)
		return chatID
	}
	count := func(t *testing.T, chatID int64) int64 {
		t.Helper()
		return forgetFollowupCount(t, chatID, 5) + forgetFollowupCount(t, chatID, 6)
	}

	t.Run("follow-ups on deletes leftovers first", func(t *testing.T) {
		chatID := followups(t)
		res := applyPresenceFollowupsEnabled(ctx, chatID, true, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || !res.Settings.FollowupsEnabled {
			t.Fatalf("follow-ups on: %+v", res)
		}
		if n := count(t, chatID); n != 0 {
			t.Errorf("leftovers remain after On: %d", n)
		}
	})

	t.Run("follow-ups on with a failing delete writes nothing", func(t *testing.T) {
		chatID := followups(t)
		chatSwap(t, &chatFollowupsDeleteChat, func(context.Context, int64) error { return boom })
		res := applyPresenceFollowupsEnabled(ctx, chatID, true, 9)
		if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) || res.Settings != nil {
			t.Fatalf("follow-ups on, failing delete: %+v", res)
		}
		if got := settingsPresenceStored(t, chatID); got.FollowupsEnabled {
			t.Error("the switch was written although the delete failed")
		}
	})

	t.Run("follow-ups off writes the switch, then deletes", func(t *testing.T) {
		chatID := followups(t)
		if res := applyPresenceFollowupsEnabled(ctx, chatID, true, 9); res.Outcome != presenceApplied {
			t.Fatalf("follow-ups on: %+v", res)
		}
		forgetSeedFollowup(t, chatID, 5, 43, "2026-12-04", false) // a late writer's row
		res := applyPresenceFollowupsEnabled(ctx, chatID, false, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || res.Settings.FollowupsEnabled {
			t.Fatalf("follow-ups off: %+v", res)
		}
		if n := count(t, chatID); n != 0 {
			t.Errorf("rows remain after Off: %d", n)
		}
	})

	t.Run("follow-ups off with a failing delete keeps the written switch", func(t *testing.T) {
		chatID := followups(t)
		if res := applyPresenceFollowupsEnabled(ctx, chatID, true, 9); res.Outcome != presenceApplied {
			t.Fatalf("follow-ups on: %+v", res)
		}
		forgetSeedFollowup(t, chatID, 5, 43, "2026-12-04", false)
		chatSwap(t, &chatFollowupsDeleteChat, func(context.Context, int64) error { return boom })
		res := applyPresenceFollowupsEnabled(ctx, chatID, false, 9)
		if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) {
			t.Fatalf("follow-ups off, failing delete: %+v", res)
		}
		if got := settingsPresenceStored(t, chatID); got.FollowupsEnabled {
			t.Error("Off was not written although the delete failed")
		}
	})
}

func TestApplyPresenceSummaries(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("delete failed")

	count := func(t *testing.T, chatID int64) int {
		t.Helper()
		s, err := topicsummary.Get(ctx, chatID, 3)
		if err != nil {
			t.Fatalf("topicsummary.Get: %v", err)
		}
		if s.Text == "" {
			return 0
		}
		return 1
	}
	seed := func(t *testing.T, chatID int64) {
		t.Helper()
		t.Cleanup(func() { _ = topicsummary.DeleteChat(ctx, chatID) })
		if _, err := topicsummary.ReplaceIf(ctx, chatID, 3, topicsummary.Summary{}, "Members discussed quizzes.", 12); err != nil {
			t.Fatalf("seed summary: %v", err)
		}
	}

	t.Run("on clears leftovers first", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		seed(t, chatID)
		res := applyPresenceSummariesEnabled(ctx, chatID, true, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || !res.Settings.SummariesEnabled {
			t.Fatalf("summaries on: %+v", res)
		}
		if n := count(t, chatID); n != 0 {
			t.Errorf("leftovers remain after On: %d", n)
		}
	})

	t.Run("on with failing delete writes nothing", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		chatSwap(t, &chatSummariesDeleteChat, func(context.Context, int64) error { return boom })
		res := applyPresenceSummariesEnabled(ctx, chatID, true, 9)
		if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) || res.Settings != nil {
			t.Fatalf("summaries on, failing delete: %+v", res)
		}
		if got := settingsPresenceStored(t, chatID); got.SummariesEnabled {
			t.Error("the switch was written although the delete failed")
		}
	})

	t.Run("off deletes the chat summaries", func(t *testing.T) {
		chatID, other := uniqueModuleChatID(), uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		if res := applyPresenceSummariesEnabled(ctx, chatID, true, 9); res.Outcome != presenceApplied {
			t.Fatalf("summaries on: %+v", res)
		}
		seed(t, chatID)
		seed(t, other)
		res := applyPresenceSummariesEnabled(ctx, chatID, false, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || res.Settings.SummariesEnabled {
			t.Fatalf("summaries off: %+v", res)
		}
		if n := count(t, chatID); n != 0 {
			t.Errorf("rows remain after Off: %d", n)
		}
		if n := count(t, other); n != 1 {
			t.Errorf("Off deleted another chat's summaries: %d", n)
		}
	})

	t.Run("off with failing delete keeps written switch and reports failure", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		if res := applyPresenceSummariesEnabled(ctx, chatID, true, 9); res.Outcome != presenceApplied {
			t.Fatalf("summaries on: %+v", res)
		}
		seed(t, chatID)
		chatSwap(t, &chatSummariesDeleteChat, func(context.Context, int64) error { return boom })
		res := applyPresenceSummariesEnabled(ctx, chatID, false, 9)
		if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) {
			t.Fatalf("summaries off, failing delete: %+v", res)
		}
		if got := settingsPresenceStored(t, chatID); got.SummariesEnabled {
			t.Error("Off was not written although the delete failed")
		}
	})
}
