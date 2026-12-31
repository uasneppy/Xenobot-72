//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

const settingsNCMsgID = 8282

// newSettingsNCEnv is the settings env with the AI filter able to run and a bot that can delete.
func newSettingsNCEnv(t *testing.T) *settingsEnv {
	t.Helper()
	withAISpamConfigured(t)
	withFastDeletionPacer(t)
	env := newSettingsEnv(t)
	env.fake.setBotMember(env.chat.Id, lockdownBotAdminJSON(true, true, true))
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatNewcomer{})
		db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatNewcomerSettings{})
	})
	return env
}

func settingsNCPress(env *settingsEnv, from gotgbot.User, kv ...string) {
	env.pressPrivate(from, settingsNCMsgID, env.privateFields(env.chat.Id, kv...))
}

func settingsNCSet(env *settingsEnv, from gotgbot.User, control, value string) {
	action := settingsActToggle
	if control == settingsNCRepeatKey {
		action = settingsActSet
	}
	settingsNCPress(env, from, "a", action, "p", settingsPageNewcomers, "t", control, "v", value)
}

func settingsNCStored(t *testing.T, chatID int64) newcomers.Settings {
	t.Helper()
	s, err := newcomers.GetFresh(context.Background(), chatID)
	if err != nil {
		t.Fatalf("GetFresh: %v", err)
	}
	return s
}

func settingsNCWantAlert(t *testing.T, env *settingsEnv, key string) {
	t.Helper()
	if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker(key)) {
		t.Errorf("answer = %q (alert %v), want %s", answer, alert, key)
	}
}

func settingsNCWidths(keyboard [][]gotgbot.InlineKeyboardButton) []int {
	widths := make([]int, 0, len(keyboard))
	for _, row := range keyboard {
		widths = append(widths, len(row))
	}
	return widths
}

func TestSettingsNewcomersOpens(t *testing.T) {
	t.Run("from the Requirements page, not from Main", func(t *testing.T) {
		env := newSettingsNCEnv(t)
		owner := env.newOwner(env.chat)
		settingsNCPress(env, owner, "a", "op", "p", settingsPageMreq)
		_, page := env.lastEdit(owner.Id, settingsNCMsgID)
		row, ok := settingsPageButton(t, page, settingsPageNewcomers)
		if !ok || len(page) != 8 {
			t.Fatalf("Requirements has no Newcomers row: %+v", page)
		}
		env.pressRaw(settingsPrivateChat(owner), owner, settingsNCMsgID, row.CallbackData)
		text, keyboard := env.lastEdit(owner.Id, settingsNCMsgID)
		for _, key := range []string{
			"settings_nc_intro", "settings_nc_who", "settings_nc_existing", "settings_nc_ai",
			"settings_nc_repeat_advice", "settings_nc_reaction", "settings_nc_stored",
		} {
			if !strings.Contains(text, staffMarker(key)) {
				t.Errorf("page %q lacks %s", text, key)
			}
		}
		if strings.Contains(text, "settings_del_") {
			t.Errorf("page %q has a right line while the bot can delete", text)
		}
		if got := settingsNCWidths(keyboard); !slices.Equal(got, []int{2, 2, 1, 1, 1, 1, 2}) {
			t.Errorf("rows = %v", got)
		}
		if fields := settingsButtonFields(t, keyboard[6][0]); fields["p"] != settingsPageMreq {
			t.Errorf("Back goes to %q, want the Requirements page", fields["p"])
		}
		if slicesHasKey(settingsMainEntries(env.bot, i18n.MustNewTranslator("en"), &env.chat, true, true), settingsPageNewcomers) {
			t.Error("the page is on Main")
		}
	})

	t.Run("a group menu draws the private-only note", func(t *testing.T) {
		env := newSettingsNCEnv(t)
		msgID := settingsMreqOpenPage(t, env, env.admin)
		_, page := env.lastEdit(env.chat.Id, msgID)
		row, ok := settingsPageButton(t, page, settingsPageNewcomers)
		if !ok {
			t.Fatal("Requirements has no Newcomers row")
		}
		env.pressRaw(env.chat, env.admin, msgID, row.CallbackData)
		text, _ := env.lastEdit(env.chat.Id, msgID)
		if !strings.Contains(text, staffMarker("settings_nc_group_note")) || strings.Contains(text, staffMarker("settings_nc_who")) {
			t.Errorf("page = %q, want the group note alone", text)
		}
	})

	t.Run("a bot that cannot delete", func(t *testing.T) {
		env := newSettingsNCEnv(t)
		env.fake.setBotMember(env.chat.Id, lockdownBotAdminJSON(true, false, true))
		settingsNCPress(env, env.admin, "a", "op", "p", settingsPageNewcomers)
		if text, _ := env.lastEdit(env.admin.Id, settingsNCMsgID); !strings.Contains(text, staffMarker("settings_del_no_right")) {
			t.Errorf("page = %q, want the missing right line", text)
		}
	})

	t.Run("a bot that cannot mute", func(t *testing.T) {
		env := newSettingsNCEnv(t)
		env.fake.setBotMember(env.chat.Id, lockdownBotAdminJSON(false, true, true))
		owner := env.newOwner(env.chat)
		for _, c := range []struct {
			value string
			want  bool
		}{{"1", false}, {"2", true}, {"0", false}} {
			settingsNCSet(env, owner, settingsNCRepeatKey, c.value)
			text, _ := env.lastEdit(owner.Id, settingsNCMsgID)
			if got := strings.Contains(text, staffMarker("settings_nc_no_restrict")); got != c.want {
				t.Errorf("repeat %s: missing mute right line = %v, want %v", c.value, got, c.want)
			}
		}
	})

	t.Run("opening creates nothing", func(t *testing.T) {
		env := newSettingsNCEnv(t)
		settingsNCPress(env, env.admin, "a", "op", "p", settingsPageMreq)
		settingsNCPress(env, env.admin, "a", "op", "p", settingsPageNewcomers)
		var rows int64
		if err := db.DB.Model(&models.ChatNewcomerSettings{}).Where("chat_id = ?", env.chat.Id).Count(&rows).Error; err != nil || rows != 0 {
			t.Errorf("settings rows = %d, %v", rows, err)
		}
	})
}

func TestSettingsNewcomersRules(t *testing.T) {
	env := newSettingsNCEnv(t)
	owner := env.newOwner(env.chat)
	switches := []struct {
		control, label string
		field          func(*newcomers.Settings) *bool
	}{
		{settingsNCLinksKey, "settings_nc_rule_links", func(s *newcomers.Settings) *bool { return &s.NoLinks }},
		{settingsNCForwardsKey, "settings_nc_rule_forwards", func(s *newcomers.Settings) *bool { return &s.NoForwards }},
		{settingsNCMediaKey, "settings_nc_rule_media", func(s *newcomers.Settings) *bool { return &s.NoMedia }},
		{settingsNCMentionsKey, "settings_nc_rule_mentions", func(s *newcomers.Settings) *bool { return &s.NoMentions }},
		{settingsNCAIKey, "settings_btn_nc_ai", func(s *newcomers.Settings) *bool { return &s.AIOnlyRisky }},
		{settingsNCReactionKey, "settings_btn_nc_reaction", func(s *newcomers.Settings) *bool { return &s.ReactionGuard }},
	}
	var want newcomers.Settings
	for _, c := range switches {
		// One at a time, so a switch wired to another's field fails.
		settingsNCSet(env, owner, c.control, "1")
		*c.field(&want) = true
		if got := settingsNCStored(t, env.chat.Id); got != want {
			t.Fatalf("after %s: stored = %+v, want %+v", c.label, got, want)
		}
		_, keyboard := env.lastEdit(owner.Id, settingsNCMsgID)
		for _, other := range switches {
			button, ok := settingsButtonByMarker(keyboard, other.label)
			mark := settingsStateIcon(*other.field(&want))
			if !ok || !strings.Contains(button.Text, mark) {
				t.Errorf("after %s: button %s = %q, want %s", c.label, other.label, button.Text, mark)
			}
		}
	}
	// The rules' cached read sees the write at once.
	if got, err := newcomers.Get(context.Background(), env.chat.Id); err != nil || got != want {
		t.Errorf("cached = %+v, %v", got, err)
	}

	// The repeat button cycles Off, Delete, Delete and mute.
	for _, want := range []int{newcomers.RepeatDelete, newcomers.RepeatDeleteMute, newcomers.RepeatOff} {
		_, keyboard := env.lastEdit(owner.Id, settingsNCMsgID)
		button, ok := settingsButtonByMarker(keyboard, "settings_btn_nc_repeat")
		if !ok {
			settingsNCPress(env, owner, "a", "op", "p", settingsPageNewcomers)
			_, keyboard = env.lastEdit(owner.Id, settingsNCMsgID)
			button, ok = settingsButtonByMarker(keyboard, "settings_btn_nc_repeat")
		}
		if !ok {
			t.Fatalf("no repeat button: %+v", keyboard)
		}
		env.pressRaw(settingsPrivateChat(owner), owner, settingsNCMsgID, button.CallbackData)
		if got := settingsNCStored(t, env.chat.Id).RepeatAction; got != want {
			t.Fatalf("repeat = %d, want %d", got, want)
		}
		_, keyboard = env.lastEdit(owner.Id, settingsNCMsgID)
		if drawn, ok := settingsButtonByMarker(keyboard, "settings_btn_nc_repeat"); !ok || !containsMarker(drawn.Text, settingsNCRepeatWords[want]) {
			t.Errorf("repeat = %d drawn as %q", want, drawn.Text)
		}
	}

	// Drift: what was written elsewhere is drawn, so the next tap sends the opposite.
	if _, err := newcomers.Set(context.Background(), env.chat.Id, 1, func(s *newcomers.Settings) { s.NoLinks = false }); err != nil {
		t.Fatal(err)
	}
	settingsNCPress(env, owner, "a", "op", "p", settingsPageNewcomers)
	_, keyboard := env.lastEdit(owner.Id, settingsNCMsgID)
	if v := settingsButtonFields(t, keyboard[0][0])["v"]; v != "1" {
		t.Errorf("links toggle sends %q, want 1", v)
	}

	// A failed save keeps the stored state.
	mreqSwap(t, &newcomerSettingsWrite, func(context.Context, int64, int64, func(*newcomers.Settings)) (newcomers.Settings, error) {
		return newcomers.Settings{}, errors.New("down")
	})
	settingsNCSet(env, owner, settingsNCLinksKey, "1")
	if text, _ := env.lastEdit(owner.Id, settingsNCMsgID); !strings.Contains(text, staffMarker("common_settings_save_failed")) ||
		settingsNCStored(t, env.chat.Id).NoLinks {
		t.Errorf("page = %q, stored %+v", text, settingsNCStored(t, env.chat.Id))
	}
}

func TestSettingsNewcomersAIUnavailable(t *testing.T) {
	env := newSettingsNCEnv(t)
	owner := env.newOwner(env.chat)
	withAISpamNotConfigured(t, aispamSwitchOff)
	settingsNCSet(env, owner, settingsNCAIKey, "1")
	settingsNCWantAlert(t, env, "settings_nc_ai_unavailable")
	if settingsNCStored(t, env.chat.Id).AIOnlyRisky {
		t.Error("a refused On wrote")
	}
	if _, err := newcomers.Set(context.Background(), env.chat.Id, 1, func(s *newcomers.Settings) { s.AIOnlyRisky = true }); err != nil {
		t.Fatal(err)
	}
	settingsNCSet(env, owner, settingsNCAIKey, "0")
	if settingsNCStored(t, env.chat.Id).AIOnlyRisky {
		t.Error("Off did not write")
	}
}

func TestSettingsAuthorityNewcomers(t *testing.T) {
	t.Run("a plain member", func(t *testing.T) {
		env := newSettingsNCEnv(t)
		member := gotgbot.User{Id: uniqueLinkOwnerID() + 46, FirstName: "Plain"}
		env.fake.setMember(env.chat.Id, member.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		settingsNCSet(env, member, settingsNCLinksKey, "1")
		settingsNCWantAlert(t, env, "settings_not_admin")
		if settingsNCStored(t, env.chat.Id).NoLinks {
			t.Error("a plain member wrote")
		}
	})

	t.Run("an administrator without can_restrict_members opens but changes nothing", func(t *testing.T) {
		env := newSettingsNCEnv(t)
		env.fake.setMember(env.chat.Id, env.admin.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator})
		settingsNCPress(env, env.admin, "a", "op", "p", settingsPageNewcomers)
		if text, _ := env.lastEdit(env.admin.Id, settingsNCMsgID); !strings.Contains(text, staffMarker("settings_nc_who")) {
			t.Errorf("page = %q", text)
		}
		for control, v := range map[string]string{settingsNCLinksKey: "1", settingsNCRepeatKey: "1", settingsNCReactionKey: "1"} {
			settingsNCSet(env, env.admin, control, v)
			settingsNCWantAlert(t, env, "settings_no_restrict")
		}
		if got := settingsNCStored(t, env.chat.Id); got != (newcomers.Settings{}) {
			t.Errorf("stored = %+v", got)
		}
	})

	t.Run("an administrator the owner gate refuses", func(t *testing.T) {
		resetSettingsOwnerMemo(t)
		env := newSettingsNCEnv(t)
		env.newOwner(env.chat)
		env.setAdminsAllowed(env.chat.Id, false)
		settingsNCSet(env, env.admin, settingsNCLinksKey, "1")
		settingsNCWantAlert(t, env, "settings_gate_owner_only")
		if settingsNCStored(t, env.chat.Id).NoLinks {
			t.Error("the gated press wrote")
		}
	})
}

func TestSettingsNewcomersStaffGroup(t *testing.T) {
	for name, lookup := range map[string]func(int64) (*models.StaffGroup, error){
		"a Staff Group": func(int64) (*models.StaffGroup, error) { return &models.StaffGroup{}, nil },
		"a failed read": func(int64) (*models.StaffGroup, error) { return nil, errors.New("boom") },
	} {
		t.Run(name, func(t *testing.T) {
			env := newSettingsNCEnv(t)
			owner := env.newOwner(env.chat)
			mreqSwap(t, &settingsNCStaffLookup, lookup)
			settingsNCPress(env, owner, "a", "op", "p", settingsPageMreq)
			if _, page := env.lastEdit(owner.Id, settingsNCMsgID); len(page) != 7 {
				t.Errorf("Requirements = %+v, want no Newcomers row", page)
			}
			for _, press := range [][]string{
				{"a", "op", "p", settingsPageNewcomers},
				{"a", "tg", "p", settingsPageNewcomers, "t", settingsNCLinksKey, "v", "1"},
			} {
				settingsNCPress(env, owner, press...)
				settingsNCWantAlert(t, env, "common_callback_invalid_request")
			}
			if settingsNCStored(t, env.chat.Id).NoLinks {
				t.Error("a refused press wrote")
			}
		})
	}
}

func TestSettingsNewcomersForged(t *testing.T) {
	cases := []struct {
		name  string
		kv    []string
		group bool
	}{
		{"a group menu", []string{"a", "tg", "p", settingsPageNewcomers, "t", settingsNCLinksKey, "v", "1"}, true},
		{"repeat from a group menu", []string{"a", "st", "p", settingsPageNewcomers, "t", settingsNCRepeatKey, "v", "1"}, true},
		{"AI from a group menu", []string{"a", "tg", "p", settingsPageNewcomers, "t", settingsNCAIKey, "v", "1"}, true},
		{"st on a switch", []string{"a", "st", "p", settingsPageNewcomers, "t", settingsNCLinksKey, "v", "1"}, false},
		{"v=2 on a switch", []string{"a", "tg", "p", settingsPageNewcomers, "t", settingsNCMediaKey, "v", "2"}, false},
		{"tg on the repeat", []string{"a", "tg", "p", settingsPageNewcomers, "t", settingsNCRepeatKey, "v", "1"}, false},
		{"repeat 3", []string{"a", "st", "p", settingsPageNewcomers, "t", settingsNCRepeatKey, "v", "3"}, false},
		{"an unknown control", []string{"a", "tg", "p", settingsPageNewcomers, "t", "x", "v", "1"}, false},
		{"an extra field", []string{"a", "tg", "p", settingsPageNewcomers, "t", settingsNCLinksKey, "v", "1", "z", "1"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newSettingsNCEnv(t)
			// The group's owner passes every right, so only the menu's place can refuse.
			owner := env.newOwner(env.chat)
			before := settingsMenuMarkOf(env)
			if c.group {
				env.press(owner, settingsNCMsgID, env.groupFields(owner, c.kv...))
			} else {
				settingsNCPress(env, owner, c.kv...)
			}
			settingsNCWantAlert(t, env, "common_callback_invalid_request")
			if env.answerCount() != before.answers+1 {
				t.Error("want exactly one answer")
			}
			if got := settingsNCStored(t, env.chat.Id); got != (newcomers.Settings{}) {
				t.Errorf("a forged press wrote %+v", got)
			}
		})
	}
}

// Every drawn state fits Telegram's limits in every language, with the longest right line and
// notice, a 64-rune title and the longest chat and user IDs.
func TestSettingsNewcomersPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		right := "🚫 " + settingsText(tr, "settings_del_no_right") + "\n🚫 " + settingsText(tr, "settings_nc_no_restrict")
		notice := settingsNoticeWarn(settingsText(tr, "common_settings_save_failed"))
		if alert := settingsText(tr, "settings_nc_ai_unavailable"); utf8.RuneCountInString(alert) > 200 || alert == "" {
			t.Errorf("%s alert is %d runes", code, utf8.RuneCountInString(alert))
		}
		for _, variant := range settingsWarnsViews(tr, strings.Repeat("&", 64)) {
			for i := range 6 {
				on := i%2 == 1
				state := newcomers.Settings{NoLinks: on, NoForwards: !on, NoMedia: on, NoMentions: !on, AIOnlyRisky: on, ReactionGuard: !on, RepeatAction: i % 3}
				screen := renderSettingsNewcomers(variant.view, state, right, notice)
				label := code + " " + variant.name
				if units := panelUTF16Len(screen.Text); units > 3800 || units == 0 {
					t.Errorf("%s is %d UTF-16 units", label, units)
				}
				if screen.Omitted != 0 || strings.Contains(screen.Text, "{") || strings.Contains(screen.Text, "%!") {
					t.Errorf("%s: omitted %d, text %q", label, screen.Omitted, screen.Text)
				}
				if rows := len(screen.Keyboard.InlineKeyboard); rows != 7 {
					t.Errorf("%s: %d rows", label, rows)
				}
				for r, row := range screen.Keyboard.InlineKeyboard {
					limit := 40
					if len(row) == 2 && r < 2 {
						limit = 20
					}
					for _, button := range row {
						if n := utf8.RuneCountInString(button.Text); n == 0 || n > limit || len(button.CallbackData) > 64 || strings.Contains(button.Text, "{") {
							t.Errorf("%s button %q (%d runes, %d bytes)", label, button.Text, n, len(button.CallbackData))
						}
					}
				}
			}
			mreq := renderSettingsMreqPage(variant.view, nil, "")
			row, ok := settingsPageButton(t, mreq.Keyboard.InlineKeyboard, settingsPageNewcomers)
			if !ok || utf8.RuneCountInString(row.Text) > 40 || len(row.CallbackData) > 64 {
				t.Errorf("%s %s Requirements row = %+v", code, variant.name, row)
			}
		}
	}
}
