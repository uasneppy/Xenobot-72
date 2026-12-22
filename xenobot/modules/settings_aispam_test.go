//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

const settingsASMsgID = 8181

// newSettingsASEnv is the switches env with an image provider configured and no notice row.
func newSettingsASEnv(t *testing.T) *settingsEnv {
	t.Helper()
	withAIConfigured(t)
	env := newSettingsSwitchesEnv(t)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatEventMessage{})
		dbcache.DeleteCache(dbcache.CacheKey("event_messages", env.chat.Id))
	})
	return env
}

// settingsASState reads the two AI spam switches and whether the notice is on.
func settingsASStored(t *testing.T, chatID int64) (aispam.Settings, bool) {
	t.Helper()
	s, err := aispam.LoadSettings(context.Background(), chatID)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	msgs, err := eventmsg.GetFresh(context.Background(), chatID)
	if err != nil {
		t.Fatalf("GetFresh: %v", err)
	}
	return s, !msgs.Resolve(eventmsg.EventAISpam, eventmsg.DestGroup).Silent
}

func settingsASPress(env *settingsEnv, from gotgbot.User, kv ...string) {
	env.pressPrivate(from, settingsASMsgID, env.privateFields(env.chat.Id, kv...))
}

func TestSettingsAISpamOpens(t *testing.T) {
	t.Run("from the Switches page, not from Main", func(t *testing.T) {
		env := newSettingsASEnv(t)
		owner, msgID, _, keyboard := settingsSwOpenPrivate(t, env)
		row, ok := settingsPageButton(t, keyboard, settingsPageAISpam)
		if !ok {
			t.Fatalf("Switches has no AI spam row: %+v", keyboard)
		}
		env.pressRaw(settingsPrivateChat(owner), owner, msgID, row.CallbackData)
		text, page := env.lastEdit(owner.Id, msgID)
		for _, key := range []string{"settings_as_line_filter", "settings_as_line_pictures", "settings_msg_line_notice", "settings_as_hint"} {
			if !strings.Contains(text, staffMarker(key)) {
				t.Errorf("page %q lacks %s", text, key)
			}
		}
		if len(page) != 3 || len(page[0]) != 1 || len(page[1]) != 1 {
			t.Errorf("keyboard = %+v, want two toggle rows and the navigation row", page)
		}
		if settingsAS := settingsMainEntries(env.bot, i18n.MustNewTranslator("en"), &env.chat, true, true); slicesHasKey(settingsAS, settingsPageAISpam) {
			t.Error("the AI spam page is on Main")
		}
	})

	t.Run("a group menu draws the private-only note", func(t *testing.T) {
		env := newSettingsASEnv(t)
		msgID, _, keyboard := settingsSwOpenPage(t, env)
		row, ok := settingsPageButton(t, keyboard, settingsPageAISpam)
		if !ok {
			t.Fatal("Switches has no AI spam row")
		}
		env.pressRaw(env.chat, env.admin, msgID, row.CallbackData)
		text, _ := env.lastEdit(env.chat.Id, msgID)
		if !strings.Contains(text, staffMarker("settings_as_group_note")) || strings.Contains(text, staffMarker("settings_as_hint")) {
			t.Errorf("page = %q, want the group note alone", text)
		}
	})
}

func slicesHasKey(entries []settingsMainEntry, key string) bool {
	for _, e := range entries {
		if e.Key == key {
			return true
		}
	}
	return false
}

func TestSettingsAISpamToggles(t *testing.T) {
	t.Run("pictures and notice are stored, and the page draws them", func(t *testing.T) {
		env := newSettingsASEnv(t)
		owner := env.newOwner(env.chat)
		if err := aispam.SetAISpamEnabled(env.chat.Id, true); err != nil {
			t.Fatal(err)
		}
		settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASPicturesKey, "v", "1")
		settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASNoticeKey, "v", "1")
		if s, notice := settingsASStored(t, env.chat.Id); !s.DeleteImages || !s.Enabled || !notice {
			t.Errorf("stored = %+v notice %v", s, notice)
		}
		if !aispamPicturesOn(context.Background(), env.chat.Id) {
			t.Error("the watcher does not see the switch")
		}
		settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASPicturesKey, "v", "0")
		settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASNoticeKey, "v", "0")
		if s, notice := settingsASStored(t, env.chat.Id); s.DeleteImages || notice {
			t.Errorf("stored after off = %+v notice %v", s, notice)
		}
		// Drift: a value written outside the page is drawn.
		if err := aispam.SetDeleteImages(context.Background(), env.chat.Id, true); err != nil {
			t.Fatal(err)
		}
		settingsASPress(env, owner, "a", "op", "p", settingsPageAISpam)
		_, keyboard := env.lastEdit(owner.Id, settingsASMsgID)
		decoded, ok := decodeCallbackData(keyboard[0][0].CallbackData, settingsCallbackNamespace)
		if !ok || decoded.Fields["v"] != "0" {
			t.Errorf("pictures toggle = %+v, want the target 0 of a stored on", keyboard[0][0])
		}
	})

	t.Run("no image provider: On is refused, Off works", func(t *testing.T) {
		env := newSettingsASEnv(t)
		owner := env.newOwner(env.chat)
		withAINotConfigured(t, mreqAINoKey)
		settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASPicturesKey, "v", "1")
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_as_no_provider")) {
			t.Errorf("answer = %q (alert %v)", answer, alert)
		}
		if s, _ := settingsASStored(t, env.chat.Id); s.DeleteImages {
			t.Error("a refused On wrote")
		}
		if err := aispam.SetDeleteImages(context.Background(), env.chat.Id, true); err != nil {
			t.Fatal(err)
		}
		settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASPicturesKey, "v", "0")
		if s, _ := settingsASStored(t, env.chat.Id); s.DeleteImages {
			t.Error("Off did not write")
		}
	})
}

func TestSettingsAuthorityAISpam(t *testing.T) {
	press := func(env *settingsEnv, from gotgbot.User, control string) {
		settingsASPress(env, from, "a", "tg", "p", settingsPageAISpam, "t", control, "v", "1")
	}
	wantAlert := func(t *testing.T, env *settingsEnv, key string) {
		t.Helper()
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker(key)) {
			t.Errorf("answer = %q (alert %v), want %s", answer, alert, key)
		}
	}

	t.Run("a plain member", func(t *testing.T) {
		env := newSettingsASEnv(t)
		member := gotgbot.User{Id: uniqueLinkOwnerID() + 44, FirstName: "Plain"}
		env.fake.setMember(env.chat.Id, member.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		press(env, member, settingsASPicturesKey)
		wantAlert(t, env, "settings_not_admin")
		if s, _ := settingsASStored(t, env.chat.Id); s.DeleteImages {
			t.Error("a plain member wrote")
		}
	})

	t.Run("an administrator without can_change_info: pictures as /aispam, the notice as the Messages page", func(t *testing.T) {
		env := newSettingsASEnv(t)
		listEditAdmin(env, env.chat, env.admin, false)
		press(env, env.admin, settingsASPicturesKey)
		press(env, env.admin, settingsASNoticeKey)
		wantAlert(t, env, "settings_no_change_info")
		if s, notice := settingsASStored(t, env.chat.Id); !s.DeleteImages || notice {
			t.Errorf("stored = %+v notice %v, want pictures on and the notice off", s, notice)
		}
	})

	t.Run("an administrator the owner gate refuses", func(t *testing.T) {
		resetSettingsOwnerMemo(t)
		env := newSettingsASEnv(t)
		env.newOwner(env.chat)
		env.setAdminsAllowed(env.chat.Id, false)
		press(env, env.admin, settingsASPicturesKey)
		wantAlert(t, env, "settings_gate_owner_only")
		if s, _ := settingsASStored(t, env.chat.Id); s.DeleteImages {
			t.Error("the gated press wrote")
		}
	})
}

func TestSettingsAISpamStaffGroup(t *testing.T) {
	for name, lookup := range map[string]func(int64) (*models.StaffGroup, error){
		"a Staff Group": func(int64) (*models.StaffGroup, error) { return &models.StaffGroup{}, nil },
		"a failed read": func(int64) (*models.StaffGroup, error) { return nil, errors.New("boom") },
	} {
		t.Run(name, func(t *testing.T) {
			env := newSettingsASEnv(t)
			owner := env.newOwner(env.chat)
			mreqSwap(t, &settingsASStaffLookup, lookup)
			settingsASPress(env, owner, "a", "op", "p", settingsPageAISpam)
			text, keyboard := env.lastEdit(owner.Id, settingsASMsgID)
			if strings.Contains(text, staffMarker("settings_msg_line_notice")) || len(keyboard) != 2 {
				t.Errorf("page = %q %+v, want the pictures toggle alone", text, keyboard)
			}
			settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASNoticeKey, "v", "1")
			if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
				t.Errorf("answer = %q (alert %v), want invalid request", answer, alert)
			}
			if _, notice := settingsASStored(t, env.chat.Id); notice {
				t.Error("the refused press wrote")
			}
		})
	}
}

func TestSettingsAISpamForged(t *testing.T) {
	cases := []struct {
		name  string
		kv    []string
		group bool
	}{
		{"a group menu", []string{"a", "tg", "p", settingsPageAISpam, "t", settingsASPicturesKey, "v", "1"}, true},
		{"st", []string{"a", "st", "p", settingsPageAISpam, "t", settingsASPicturesKey, "v", "1"}, false},
		{"v=2", []string{"a", "tg", "p", settingsPageAISpam, "t", settingsASNoticeKey, "v", "2"}, false},
		{"an unknown control", []string{"a", "tg", "p", settingsPageAISpam, "t", "x", "v", "1"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newSettingsASEnv(t)
			before := settingsMenuMarkOf(env)
			if c.group {
				env.press(env.admin, settingsASMsgID, env.groupFields(env.admin, c.kv...))
			} else {
				settingsASPress(env, env.admin, c.kv...)
			}
			if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
				t.Errorf("answer = %q (alert %v), want invalid request", answer, alert)
			}
			if env.answerCount() != before.answers+1 {
				t.Error("want exactly one answer")
			}
			if s, notice := settingsASStored(t, env.chat.Id); s.DeleteImages || notice {
				t.Errorf("a forged press wrote %+v %v", s, notice)
			}
		})
	}
}

func TestSettingsAISpamPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		notices := []string{"", settingsNoticeWarn(settingsText(tr, "common_settings_save_failed"))}
		for _, variant := range settingsWarnsViews(tr, strings.Repeat("&", 64)) {
			for i := range 32 {
				state := settingsASState{Filter: i&1 != 0, Pictures: i&2 != 0, Notice: i&4 != 0, ImageAvailable: i&8 != 0, NoNotice: i&16 != 0}
				for _, notice := range notices {
					label := fmt.Sprintf("%s %s %+v", code, variant.name, state)
					screen := renderSettingsAISpam(variant.view, state, notice)
					if units := panelUTF16Len(screen.Text); units > 3800 || units == 0 {
						t.Errorf("%s is %d UTF-16 units", label, units)
					}
					if screen.Omitted != 0 || strings.Contains(screen.Text, "{state}") || strings.Contains(screen.Text, "%!") {
						t.Errorf("%s: omitted %d, text %q", label, screen.Omitted, screen.Text)
					}
					for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
						if button.Text == "" || utf8.RuneCountInString(button.Text) > 40 || len(button.CallbackData) > 64 {
							t.Errorf("%s button %+v", label, button)
						}
					}
				}
			}
		}
	}
}
