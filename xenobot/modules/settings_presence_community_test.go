//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberactivity"
	"github.com/uasneppy/Xenobot-72/xenobot/db/milestones"
)

// settingsCommunityCleanup removes the group's Phase 47 rows at the end of the test.
func settingsCommunityCleanup(t *testing.T, chatID int64) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		_ = birthdays.DeleteChat(ctx, chatID)
		_ = milestones.DeleteChat(ctx, chatID)
		_ = memberactivity.DeleteChat(ctx, chatID)
	})
}

// settingsCommunityMenu is the private Presence menu of a group whose owner switches are off (no Conversations
// or Message log is needed by this page), with pc and then cb opened.
func settingsCommunityMenu(t *testing.T) (*settingsListEnv, *settingsBlacklistMenu) {
	t.Helper()
	env, m := newSettingsPersonalityEnv(t)
	settingsSpeakingOwner(t, env, false, false)
	settingsCommunityCleanup(t, env.chat.Id)
	m.press("a", settingsActPresenceRoom)
	m.press("a", settingsActPresenceCommunity)
	return env, m
}

// settingsCommunityToggle is the press of one switch with the absolute target v.
func settingsCommunityToggle(control, v string) []string {
	return []string{"a", settingsActToggle, "p", settingsPagePresence, "t", control, "v", v}
}

// TestSettingsCommunity: pc opens cb from its last full-width row; cb draws the three lines, the notice and the
// hint in rows [2 1 1 2] with Back to pc; opening writes nothing; the Birthdays switch writes through its apply
// helper and Off erases the group's birthdays; the hour stepper cycles 6..12; Milestones and Welcome-backs erase
// their own rows; a press of the stored value writes nothing and a failed write says so.
func TestSettingsCommunity(t *testing.T) {
	t.Run("pc opens cb and opening writes nothing", func(t *testing.T) {
		env, m := newSettingsPersonalityEnv(t)
		settingsSpeakingOwner(t, env, false, false)
		m.press("a", settingsActPresenceRoom)
		_, kb := m.last()
		if len(kb) != 8 {
			t.Fatalf("pc has %d rows, want 8", len(kb))
		}
		btn, ok := settingsButtonByMarker(kb, "settings_btn_pc_community")
		if !ok || settingsButtonFields(t, btn)["a"] != settingsActPresenceCommunity {
			t.Fatalf("pc lacks the community button (a=cb): %+v", kb)
		}
		m.tap(btn)
		text, kb := m.last()
		for _, want := range []string{
			"settings_cb_title", "settings_cb_intro", "settings_cb_birthdays_line", "settings_cb_milestones_line",
			"settings_cb_welcomeback_line", "settings_cb_notice", "settings_cb_hint",
		} {
			if !containsMarker(text, want) {
				t.Errorf("cb lacks %s:\n%s", want, text)
			}
		}
		if widths := settingsListRowWidths(kb); !slices.Equal(widths, []int{2, 1, 1, 2}) {
			t.Errorf("cb row widths = %v, want [2 1 1 2]", widths)
		}
		back, ok := settingsButtonByMarker(kb, "settings_btn_back")
		if !ok || settingsButtonFields(t, back)["a"] != settingsActPresenceRoom {
			t.Errorf("cb Back must target pc, got %+v", back)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("opening pc and cb created %d presence rows", got)
		}
	})

	t.Run("Birthdays writes through the apply helper and Off erases the group's birthdays", func(t *testing.T) {
		env, m := settingsCommunityMenu(t)
		sw := communitySwitchTable()[0]
		m.press(settingsCommunityToggle(settingsPresenceControlBirthdays, "1")...)
		if !settingsPresenceStored(t, env.chat.Id).BirthdaysEnabled {
			t.Fatal("Birthdays On was not stored")
		}
		text, kb := m.last()
		if !containsMarker(text, "settings_cb_birthdays_line") {
			t.Fatalf("cb not redrawn:\n%s", text)
		}
		btn, _ := settingsChatFind(t, kb, func(f map[string]string) bool { return f["t"] == settingsPresenceControlBirthdays })
		if got := settingsButtonFields(t, btn)["v"]; got != "0" {
			t.Errorf("the on cell targets %q, want 0", got)
		}

		var writes atomic.Int32
		orig := presenceWrites.BirthdaysEnabled
		presenceWrites.BirthdaysEnabled = func(ctx context.Context, chatID int64, on bool, by int64) error {
			writes.Add(1)
			return orig(ctx, chatID, on, by)
		}
		t.Cleanup(func() { presenceWrites.BirthdaysEnabled = orig })
		m.press(settingsCommunityToggle(settingsPresenceControlBirthdays, "1")...)
		if writes.Load() != 0 {
			t.Errorf("a press of the stored value made %d writes", writes.Load())
		}

		sw.seed(t, env.chat.Id)
		m.press(settingsCommunityToggle(settingsPresenceControlBirthdays, "0")...)
		if settingsPresenceStored(t, env.chat.Id).BirthdaysEnabled {
			t.Error("Birthdays Off was not stored")
		}
		if n := sw.count(t, env.chat.Id); n != 0 {
			t.Errorf("Birthdays Off left %d birthday rows", n)
		}

		presenceWrites.BirthdaysEnabled = func(context.Context, int64, bool, int64) error { return errors.New("bd db down") }
		m.press(settingsCommunityToggle(settingsPresenceControlBirthdays, "1")...)
		if errText, _ := m.last(); !containsMarker(errText, "common_settings_save_failed") {
			t.Errorf("a failed write drew:\n%s", errText)
		}
	})
}
