//go:build testtools

package modules

import (
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
)

// TestSettingsInputHiddenPageStoresNothing holds SET-05: a wait made on a page that is hidden in a Staff Group
// (Manual defaults' appeal link through a single-value typed page, Reason shortcuts through the list engine, and a
// Messages event text through the editor) stores nothing once the group became a Staff Group during the wait; the
// typed reply ends the wait with the invalid-request answer, as a press of the hidden page is refused.
func TestSettingsInputHiddenPageStoresNothing(t *testing.T) {
	wantEnded := func(t *testing.T, env *settingsListEnv, user gotgbot.User, before int) {
		t.Helper()
		settingsListDoorReply(t, env, user, before, "common_callback_invalid_request", "settings_edit_wait_stopped")
		settingsEditWaitGone(t, env.settingsEnv, user)
	}

	t.Run("manual defaults appeal link", func(t *testing.T) {
		env := newSettingsModDefaultsEnv(t)
		owner := settingsFiltersOwner(env, env.chat)
		m := settingsListOpenMenuPage(env, env.chat, owner, settingsPageModDefaults)
		m.press("a", settingsActModDefAppealPrompt)
		if !env.redis.Exists(settingsInputKey(owner.Id)) {
			t.Fatal("Set appeal link wrote no wait")
		}
		copySeedStaffGroup(t, env.chat.Id, owner.Id)

		before := len(env.fake.sentTo(owner.Id))
		settingsListDoorSay(env, owner, "https://example.com/appeal")
		wantEnded(t, env, owner, before)
		if got := settingsModDefaultsStored(t, env.chat.Id).AppealURL; got != "" {
			t.Errorf("the appeal link %q was stored for a Staff Group", got)
		}
	})

	t.Run("reason shortcuts", func(t *testing.T) {
		env := newSettingsReasonsEnv(t)
		owner := settingsFiltersOwner(env, env.chat)
		m := settingsListOpenMenuPage(env, env.chat, owner, settingsPageReasons)
		m.press("a", "sm")
		if !env.redis.Exists(settingsInputKey(owner.Id)) {
			t.Fatal("Add wrote no wait")
		}
		copySeedStaffGroup(t, env.chat.Id, owner.Id)

		before := len(env.fake.sentTo(owner.Id))
		settingsListDoorSay(env, owner, "spam")
		wantEnded(t, env, owner, before)
		if got := settingsReasonsStored(t, env.chat.Id); len(got) != 0 {
			t.Errorf("shortcuts were stored for a Staff Group: %v", got)
		}
	})

	t.Run("messages event text", func(t *testing.T) {
		env := newSettingsMsgEnv(t)
		listEditAdmin(env.settingsEnv, env.chat, env.admin, true)
		user := env.admin
		settingsMsgSetWait(t, env, user, "bn", settingsEditPartText)
		copySeedStaffGroup(t, env.chat.Id, user.Id)

		before := settingsEditSentCount(env.settingsEnv, user)
		sendPrivateMessage(env.settingsEnv, user, gotgbot.Message{Text: "Bye {first}"})
		settingsEditWantReply(t, env.settingsEnv, user, before, "common_callback_invalid_request", "settings_edit_wait_stopped")
		settingsEditWaitGone(t, env.settingsEnv, user)
		if row, has := settingsMsgStored(t, env.chat.Id, eventmsg.EventBan); has {
			t.Errorf("a ban text was stored for a Staff Group: %+v", row)
		}
	})
}
