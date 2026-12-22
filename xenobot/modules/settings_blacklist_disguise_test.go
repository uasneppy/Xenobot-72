//go:build testtools

package modules

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/filteropts"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// settingsCatchStored reads the switch without the cache and cleans the chat's row afterwards.
func settingsCatchStored(t *testing.T, chatID int64) bool {
	t.Helper()
	got, err := filteropts.GetFresh(context.Background(), chatID)
	if err != nil {
		t.Fatalf("read the filter options: %v", err)
	}
	return got.CatchDisguised
}

func settingsCatchCleanup(t *testing.T, chatIDs ...int64) {
	t.Helper()
	t.Cleanup(func() { db.DB.Where("chat_id IN ?", chatIDs).Delete(&models.ChatFilterOptions{}) })
}

func TestApplyCatchDisguised(t *testing.T) {
	ctx := context.Background()
	chatID := blacklistApplyChat(t)
	settingsCatchCleanup(t, chatID)

	if _, err := filteropts.Get(ctx, chatID); err != nil { // fills the cache
		t.Fatalf("get: %v", err)
	}
	if err := applyCatchDisguised(ctx, chatID, true, 5); err != nil {
		t.Fatalf("apply on: %v", err)
	}
	if got, err := filteropts.Get(ctx, chatID); err != nil || !got.CatchDisguised {
		t.Errorf("the cached read after on = %+v, %v", got, err)
	}
	failing := errors.New("write failed")
	mreqSwap(t, &blacklistWrites.CatchDisguised, func(context.Context, int64, bool, int64) error { return failing })
	if err := applyCatchDisguised(ctx, chatID, false, 5); !errors.Is(err, failing) {
		t.Errorf("a failed write = %v, want it returned", err)
	}
	if !settingsCatchStored(t, chatID) {
		t.Errorf("a failed write changed the row")
	}
}

// TestSettingsDriftCatchDisguised: the switch has no command, so the page is held against the
// repository: it draws what is stored, on an empty list too, and a press is what the watcher reads.
func TestSettingsDriftCatchDisguised(t *testing.T) {
	ctx := context.Background()
	env := newSettingsListEnv(t)
	settingsCatchCleanup(t, env.chat.Id)
	m := settingsBlacklistOpenMenu(env, env.chat)
	toggle := func(icon string) gotgbot.InlineKeyboardButton {
		t.Helper()
		m.press("a", settingsActOpen, "p", settingsPageBlacklist)
		text, _ := m.last()
		button, ok := m.markedButton("settings_btn_bl_catch")
		if !ok || !strings.HasPrefix(button.Text, "@@") && !strings.Contains(button.Text, icon) {
			t.Fatalf("the page has no switch showing %s: %q", icon, button.Text)
		}
		if !strings.Contains(text, staffMarker("settings_bl_catch_line")) || !strings.Contains(button.Text, icon) {
			t.Errorf("the page does not show the stored state %s:\n%s\n%q", icon, text, button.Text)
		}
		return button
	}

	m.tap(toggle("\u274c")) // an empty list
	if !settingsCatchStored(t, env.chat.Id) {
		t.Fatalf("the press did not store on")
	}
	if got, err := filteropts.Get(ctx, env.chat.Id); err != nil || !got.CatchDisguised {
		t.Errorf("the watcher's read = %+v, %v, want on", got, err)
	}
	if _, button := m.markedButton("settings_btn_bl_catch"); !button {
		t.Errorf("the redraw after the press lost the switch")
	}
	settingsListSeedBlacklist(t, env.chat.Id, "casino")
	m.tap(toggle("\u2705"))
	if settingsCatchStored(t, env.chat.Id) {
		t.Errorf("the second press did not store off")
	}
	if err := filteropts.SetCatchDisguised(ctx, env.chat.Id, true, 1); err != nil {
		t.Fatalf("set: %v", err)
	}
	toggle("\u2705")

	// A forged value and a press from a group menu are refused in step 1.
	for _, fields := range []map[string]string{
		{"a": settingsActBlacklistCatch, "c": "-1001234567890", "v": "2"},
		{"a": settingsActBlacklistCatch, "u": "42", "v": "1"},
		{"a": settingsActBlacklistCatch, "c": "-1001234567890"},
	} {
		if settingsCheckFields(settingsActBlacklistCatch, fields) {
			t.Errorf("step 1 accepts %v", fields)
		}
	}
}

// TestSettingsAuthorityCatchDisguised holds the right of the switch to the right of the page's other
// writes: the bot and the presser must be able to restrict, and the owner gate applies.
func TestSettingsAuthorityCatchDisguised(t *testing.T) {
	env := newSettingsListEnv(t)
	for _, sc := range []struct {
		name, botRole, wantKey string
		member                 *staffFakeMember
		ownerGate              bool
	}{
		{name: "the bot cannot restrict", botRole: staffRoleAdminNoRestrict, wantKey: "chat_status_bot_restrict_error"},
		{name: "the presser cannot restrict", botRole: staffRoleAdmin, wantKey: "settings_no_restrict",
			member: &staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator}},
		{name: "the owner gate", botRole: staffRoleAdmin, wantKey: "settings_gate_owner_only", ownerGate: true},
		{name: "every check held", botRole: staffRoleAdmin},
	} {
		t.Run(sc.name, func(t *testing.T) {
			chat := settingsBlacklistWithBot(env, sc.botRole)
			settingsCatchCleanup(t, chat.Id)
			user := env.admin
			if sc.member != nil {
				user = gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Presser"}
				env.fake.setMember(chat.Id, user.Id, *sc.member)
			}
			if sc.ownerGate {
				env.newOwner(chat)
				env.setAdminsAllowed(chat.Id, false)
			}
			m := settingsBlacklistOpenMenuAs(env, chat, user)
			m.press("a", settingsActBlacklistCatch, "v", "1")
			if got, want := settingsCatchStored(t, chat.Id), sc.wantKey == ""; got != want {
				t.Errorf("stored = %v, want %v", got, want)
			}
			if sc.wantKey == "" {
				return
			}
			shown, _ := env.lastAnswer()
			if shown == "" {
				shown, _ = m.last()
			}
			if !strings.Contains(shown, staffMarker(sc.wantKey)) {
				t.Errorf("the refusal shows %q, want %s", shown, sc.wantKey)
			}
		})
	}
}
