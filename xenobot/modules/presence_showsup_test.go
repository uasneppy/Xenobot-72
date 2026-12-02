//go:build testtools

package modules

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reminder"
)

// showsUpSwitch is one of the six Phase 39 admin switches: its apply function, its write seam and how to read it.
type showsUpSwitch struct {
	name  string
	apply func(context.Context, int64, bool, int64) presenceApplyResult
	write *func(context.Context, int64, bool, int64) error
	read  func(presence.Settings) bool
}

func showsUpSwitchTable() []showsUpSwitch {
	return []showsUpSwitch{
		{"react_translate", applyPresenceReactTranslate, &presenceWrites.ReactTranslate, func(s presence.Settings) bool { return s.ReactTranslate }},
		{"react_remind", applyPresenceReactRemind, &presenceWrites.ReactRemind, func(s presence.Settings) bool { return s.ReactRemind }},
		{"react_highlight", applyPresenceReactHighlight, &presenceWrites.ReactHighlight, func(s presence.Settings) bool { return s.ReactHighlight }},
		{"media_banter", applyPresenceMediaBanter, &presenceWrites.MediaBanter, func(s presence.Settings) bool { return s.MediaBanter }},
		{"ritual_morning", applyPresenceRitualMorning, &presenceWrites.RitualMorning, func(s presence.Settings) bool { return s.RitualMorning }},
		{"ritual_night", applyPresenceRitualNight, &presenceWrites.RitualNight, func(s presence.Settings) bool { return s.RitualNight }},
	}
}

// showsUpSeedReminder stores one reminder of a member, acting (claimed by a worker) when acting is true, and
// removes the chat's reminders and media at the end of the test.
func showsUpSeedReminder(t *testing.T, chatID, userID, msgID int64, acting bool) {
	t.Helper()
	t.Cleanup(func() {
		_ = reminder.DeleteChat(context.Background(), chatID)
		_ = presence.DeleteMediaChat(context.Background(), chatID)
	})
	res, err := reminder.Add(context.Background(), reminder.Entry{
		ChatID: chatID, UserID: userID, MessageID: msgID, DueAt: time.Now().Add(time.Hour),
	})
	if err != nil || res != reminder.Added {
		t.Fatalf("reminder.Add = %v, %v", res, err)
	}
	if !acting {
		return
	}
	err = db.DB.Model(&models.ChatReminder{}).
		Where("chat_id = ? AND user_id = ? AND message_id = ?", chatID, userID, msgID).
		Updates(map[string]any{"state": models.ChatReminderActing, "claim_token": "showsup-test-token", "claimed_at": time.Now()}).Error
	if err != nil {
		t.Fatalf("mark the reminder acting: %v", err)
	}
}

func showsUpReminderCount(t *testing.T, chatID int64) int64 {
	t.Helper()
	n, err := reminder.CountChat(context.Background(), chatID)
	if err != nil {
		t.Fatalf("reminder.CountChat: %v", err)
	}
	return n
}

func TestApplyPresenceShowsUp(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("write failed")

	t.Run("each switch is stored, read back and keeps the others", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		switches := showsUpSwitchTable()
		for i, sw := range switches {
			res := sw.apply(ctx, chatID, true, 9)
			if res.Outcome != presenceApplied || res.Settings == nil || !sw.read(*res.Settings) {
				t.Fatalf("%s on: %+v", sw.name, res)
			}
			for _, earlier := range switches[:i] {
				if !earlier.read(*res.Settings) {
					t.Fatalf("%s on cleared %s", sw.name, earlier.name)
				}
			}
		}
		for _, sw := range switches {
			res := sw.apply(ctx, chatID, false, 9)
			if res.Outcome != presenceApplied || res.Settings == nil || sw.read(*res.Settings) {
				t.Fatalf("%s off: %+v", sw.name, res)
			}
		}
		if got := settingsPresenceStored(t, chatID); got.ReactTranslate || got.ReactRemind || got.ReactHighlight ||
			got.MediaBanter || got.RitualMorning || got.RitualNight {
			t.Errorf("stored after every Off = %+v, want all six off", got)
		}
	})

	t.Run("a failed write is presenceSaveFailed and stores nothing", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		for _, sw := range showsUpSwitchTable() {
			chatSwap(t, sw.write, func(context.Context, int64, bool, int64) error { return boom })
			res := sw.apply(ctx, chatID, true, 9)
			if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) || res.Settings != nil {
				t.Errorf("%s with a failing write: %+v", sw.name, res)
			}
			if sw.read(settingsPresenceStored(t, chatID)) {
				t.Errorf("%s was stored although the write failed", sw.name)
			}
		}
	})

	// Phase 39 retention (P39-19): Remind owns the group's reminders. On deletes leftovers first and writes
	// nothing when that delete fails; Off writes the switch first and then deletes.
	reminders := func(t *testing.T) int64 {
		t.Helper()
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		showsUpSeedReminder(t, chatID, 5, 41, false)
		showsUpSeedReminder(t, chatID, 6, 42, true)
		return chatID
	}

	t.Run("remind on deletes leftovers first", func(t *testing.T) {
		chatID := reminders(t)
		res := applyPresenceReactRemind(ctx, chatID, true, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || !res.Settings.ReactRemind {
			t.Fatalf("remind on: %+v", res)
		}
		if n := showsUpReminderCount(t, chatID); n != 0 {
			t.Errorf("leftovers remain after On: %d", n)
		}
	})

	t.Run("remind on with a failing delete writes nothing", func(t *testing.T) {
		chatID := reminders(t)
		chatSwap(t, &chatRemindersDeleteChat, func(context.Context, int64) error { return boom })
		res := applyPresenceReactRemind(ctx, chatID, true, 9)
		if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) || res.Settings != nil {
			t.Fatalf("remind on, failing delete: %+v", res)
		}
		if got := settingsPresenceStored(t, chatID); got.ReactRemind {
			t.Error("the switch was written although the delete failed")
		}
		if n := showsUpReminderCount(t, chatID); n != 2 {
			t.Errorf("a failed delete changed the reminders: %d left, want 2", n)
		}
	})

	t.Run("remind off writes the switch, then deletes", func(t *testing.T) {
		chatID := reminders(t)
		if res := applyPresenceReactRemind(ctx, chatID, true, 9); res.Outcome != presenceApplied {
			t.Fatalf("remind on: %+v", res)
		}
		showsUpSeedReminder(t, chatID, 5, 43, false) // a reaction that landed just before the Off
		res := applyPresenceReactRemind(ctx, chatID, false, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || res.Settings.ReactRemind {
			t.Fatalf("remind off: %+v", res)
		}
		if n := showsUpReminderCount(t, chatID); n != 0 {
			t.Errorf("reminders remain after Off: %d", n)
		}
	})

	t.Run("remind off with a failing delete keeps the written switch", func(t *testing.T) {
		chatID := reminders(t)
		if res := applyPresenceReactRemind(ctx, chatID, true, 9); res.Outcome != presenceApplied {
			t.Fatalf("remind on: %+v", res)
		}
		showsUpSeedReminder(t, chatID, 5, 43, false)
		chatSwap(t, &chatRemindersDeleteChat, func(context.Context, int64) error { return boom })
		res := applyPresenceReactRemind(ctx, chatID, false, 9)
		if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) {
			t.Fatalf("remind off, failing delete: %+v", res)
		}
		if got := settingsPresenceStored(t, chatID); got.ReactRemind {
			t.Error("Off was not written although the delete failed (the switch must be written first)")
		}
	})

	t.Run("the other switches own no data", func(t *testing.T) {
		chatID := reminders(t)
		if _, err := presence.AddMedia(ctx, chatID, presence.MediaItem{Kind: presence.MediaKindGIF, FileID: "file-1", FileUniqueID: "unique-1"}); err != nil {
			t.Fatalf("presence.AddMedia: %v", err)
		}
		for _, sw := range showsUpSwitchTable() {
			if sw.name == "react_remind" {
				continue
			}
			if res := sw.apply(ctx, chatID, true, 9); res.Outcome != presenceApplied {
				t.Fatalf("%s on: %+v", sw.name, res)
			}
			if res := sw.apply(ctx, chatID, false, 9); res.Outcome != presenceApplied {
				t.Fatalf("%s off: %+v", sw.name, res)
			}
		}
		if n := showsUpReminderCount(t, chatID); n != 2 {
			t.Errorf("a switch other than Remind changed the reminders: %d left, want 2", n)
		}
		items, err := presence.ListMedia(ctx, chatID)
		if err != nil || len(items) != 1 {
			t.Errorf("media after the switches = %d, %v, want the one item kept", len(items), err)
		}
	})
}
