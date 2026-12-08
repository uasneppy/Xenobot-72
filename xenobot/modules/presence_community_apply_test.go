//go:build testtools

package modules

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberactivity"
	"github.com/uasneppy/Xenobot-72/xenobot/db/milestones"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// communitySwitch is one Phase 47 data switch: how to apply it, read it, seed a row of the data it owns and
// count that data, and the delete seam its apply helper calls.
type communitySwitch struct {
	name  string
	apply func(context.Context, int64, bool, int64) presenceApplyResult
	read  func(presence.Settings) bool
	seed  func(t *testing.T, chatID int64)
	count func(t *testing.T, chatID int64) int64
	wipe  *func(context.Context, int64) error
}

func communityCountRows(t *testing.T, model any, chatID int64) int64 {
	t.Helper()
	var n int64
	if err := db.DB.Model(model).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

func communitySwitchTable() []communitySwitch {
	return []communitySwitch{
		{
			name: "birthdays", apply: applyPresenceBirthdaysEnabled,
			read: func(s presence.Settings) bool { return s.BirthdaysEnabled },
			seed: func(t *testing.T, chatID int64) {
				t.Helper()
				t.Cleanup(func() { _ = birthdays.DeleteChat(context.Background(), chatID) })
				if err := birthdays.Set(context.Background(), chatID, 5001, 3, 14); err != nil {
					t.Fatalf("birthdays.Set: %v", err)
				}
			},
			count: func(t *testing.T, chatID int64) int64 {
				t.Helper()
				return communityCountRows(t, &models.ChatMemberBirthday{}, chatID)
			},
			wipe: &chatBirthdaysDeleteChat,
		},
		{
			name: "milestones", apply: applyPresenceMilestonesEnabled,
			read: func(s presence.Settings) bool { return s.MilestonesEnabled },
			seed: func(t *testing.T, chatID int64) {
				t.Helper()
				t.Cleanup(func() { _ = milestones.DeleteChat(context.Background(), chatID) })
				if _, err := milestones.Observe(context.Background(), chatID, 100, time.Now()); err != nil {
					t.Fatalf("milestones.Observe: %v", err)
				}
			},
			count: func(t *testing.T, chatID int64) int64 {
				t.Helper()
				return communityCountRows(t, &models.ChatMilestone{}, chatID)
			},
			wipe: &chatMilestonesDeleteChat,
		},
		{
			name: "welcome-backs", apply: applyPresenceWelcomeBackEnabled,
			read: func(s presence.Settings) bool { return s.WelcomeBackEnabled },
			seed: func(t *testing.T, chatID int64) {
				t.Helper()
				t.Cleanup(func() { _ = memberactivity.DeleteChat(context.Background(), chatID) })
				if _, err := memberactivity.Observe(context.Background(), chatID, 5002, time.Now(), memberactivity.WelcomeRule{}); err != nil {
					t.Fatalf("memberactivity.Observe: %v", err)
				}
			},
			count: func(t *testing.T, chatID int64) int64 {
				t.Helper()
				return communityCountRows(t, &models.ChatMemberActivity{}, chatID)
			},
			wipe: &chatActivityDeleteChat,
		},
	}
}

// TestApplyPresenceCommunity: each Phase 47 data switch writes and reads back, owns its group's rows (On clears
// leftovers first and writes nothing when that fails, Off writes first and then clears), and touches no other
// group; the birthday hour accepts 6..12 only.
func TestApplyPresenceCommunity(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("delete failed")
	for _, sw := range communitySwitchTable() {
		t.Run(sw.name+" on writes and reads back", func(t *testing.T) {
			chatID := uniqueModuleChatID()
			settingsPresenceCleanup(t, chatID)
			res := sw.apply(ctx, chatID, true, 9)
			if res.Outcome != presenceApplied || res.Settings == nil || !sw.read(*res.Settings) {
				t.Fatalf("on: %+v", res)
			}
		})
		t.Run(sw.name+" on clears leftovers first", func(t *testing.T) {
			chatID := uniqueModuleChatID()
			settingsPresenceCleanup(t, chatID)
			sw.seed(t, chatID)
			res := sw.apply(ctx, chatID, true, 9)
			if res.Outcome != presenceApplied || res.Settings == nil || !sw.read(*res.Settings) {
				t.Fatalf("on: %+v", res)
			}
			if n := sw.count(t, chatID); n != 0 {
				t.Errorf("%d leftover rows after On", n)
			}
		})
		t.Run(sw.name+" off deletes only this group's rows", func(t *testing.T) {
			chatID, other := uniqueModuleChatID(), uniqueModuleChatID()
			settingsPresenceCleanup(t, chatID)
			sw.seed(t, chatID)
			sw.seed(t, other)
			if res := sw.apply(ctx, chatID, true, 9); res.Outcome != presenceApplied {
				t.Fatalf("on: %+v", res)
			}
			sw.seed(t, chatID) // a row that landed just before the Off
			res := sw.apply(ctx, chatID, false, 9)
			if res.Outcome != presenceApplied || res.Settings == nil || sw.read(*res.Settings) {
				t.Fatalf("off: %+v", res)
			}
			if n := sw.count(t, chatID); n != 0 {
				t.Errorf("%d rows left after Off", n)
			}
			if n := sw.count(t, other); n != 1 {
				t.Errorf("another group's rows = %d, want 1", n)
			}
		})
		t.Run(sw.name+" on with a failing delete writes nothing", func(t *testing.T) {
			chatID := uniqueModuleChatID()
			settingsPresenceCleanup(t, chatID)
			sw.seed(t, chatID)
			chatSwap(t, sw.wipe, func(context.Context, int64) error { return boom })
			res := sw.apply(ctx, chatID, true, 9)
			if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) || res.Settings != nil {
				t.Fatalf("on, failing delete: %+v", res)
			}
			if sw.read(settingsPresenceStored(t, chatID)) {
				t.Error("the switch was written although the delete failed")
			}
			if n := sw.count(t, chatID); n != 1 {
				t.Errorf("a failed delete changed the rows: %d left, want 1", n)
			}
		})
		t.Run(sw.name+" off with a failing delete stays off", func(t *testing.T) {
			chatID := uniqueModuleChatID()
			settingsPresenceCleanup(t, chatID)
			if res := sw.apply(ctx, chatID, true, 9); res.Outcome != presenceApplied {
				t.Fatalf("on: %+v", res)
			}
			chatSwap(t, sw.wipe, func(context.Context, int64) error { return boom })
			res := sw.apply(ctx, chatID, false, 9)
			if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) {
				t.Fatalf("off, failing delete: %+v", res)
			}
			if sw.read(settingsPresenceStored(t, chatID)) {
				t.Error("the switch is still on after an Off whose delete failed")
			}
		})
	}

	t.Run("birthday hour accepts 6 to 12 only", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		for _, hour := range []int{6, 12} {
			res := applyPresenceBirthdayHour(ctx, chatID, hour, 9)
			if res.Outcome != presenceApplied || res.Settings == nil || res.Settings.BirthdayHour != hour {
				t.Fatalf("hour %d: %+v", hour, res)
			}
		}
		for _, hour := range []int{5, 13} {
			res := applyPresenceBirthdayHour(ctx, chatID, hour, 9)
			if res.Outcome != presenceInvalidValue {
				t.Errorf("hour %d: outcome %v, want presenceInvalidValue", hour, res.Outcome)
			}
			if got := settingsPresenceStored(t, chatID).BirthdayHour; got != 12 {
				t.Errorf("an invalid hour %d changed the stored hour to %d", hour, got)
			}
		}
	})

	t.Run("birthday hour failed write", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		chatSwap(t, &presenceWrites.BirthdayHour, func(context.Context, int64, int, int64) error { return boom })
		res := applyPresenceBirthdayHour(ctx, chatID, 8, 9)
		if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) {
			t.Fatalf("failing write: %+v", res)
		}
	})
}
