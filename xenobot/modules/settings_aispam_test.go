//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

const settingsASMsgID = 8181

// newSettingsASEnv is the switches env with an image provider configured and no notice row.
func newSettingsASEnv(t *testing.T) *settingsEnv {
	t.Helper()
	withAIConfigured(t)
	withAISpamConfigured(t)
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
		for _, key := range []string{"settings_as_line_mode", "settings_as_line_pictures", "settings_msg_line_notice"} {
			if !strings.Contains(text, staffMarker(key)) {
				t.Errorf("page %q lacks %s", text, key)
			}
		}
		for _, key := range []string{"settings_as_line_mode", "settings_as_line_week", "settings_as_improve_text"} {
			if !strings.Contains(text, staffMarker(key)) {
				t.Errorf("page %q lacks %s", text, key)
			}
		}
		if len(page) != 7 || len(page[0]) != 3 || len(page[1]) != 1 || len(page[5]) != 1 {
			t.Errorf("keyboard = %+v, want the mode row, What is checked, three toggle rows, the review list and the navigation row", page)
		}
		if settingsAS := settingsMainEntries(env.bot, i18n.MustNewTranslator("en"), &env.chat, true, true); slicesHasKey(settingsAS, settingsPageAISpam) {
			t.Error("the AI spam page is on Main")
		}

		// The switches about what is checked are on their own screen, each with its disclosure.
		button, ok := settingsButtonByMarker(page, "settings_btn_as_checked")
		if !ok {
			t.Fatalf("no What is checked button: %+v", page)
		}
		env.pressRaw(settingsPrivateChat(owner), owner, msgID, button.CallbackData)
		text, checked := env.lastEdit(owner.Id, msgID)
		for _, key := range []string{
			"settings_as_checked_title", "settings_as_hint", "settings_as_voice_text", "settings_as_abuse_text", "settings_as_replied",
		} {
			if !strings.Contains(text, staffMarker(key)) {
				t.Errorf("What is checked %q lacks %s", text, key)
			}
		}
		if len(checked) != 4 {
			t.Errorf("What is checked keyboard = %+v, want three switches and the navigation row", checked)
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

	t.Run("learn from corrections: off until pressed, stored, drawn", func(t *testing.T) {
		env := newSettingsASEnv(t)
		owner := env.newOwner(env.chat)
		if s, _ := settingsASStored(t, env.chat.Id); s.LearnCorrections {
			t.Fatal("on by default")
		}
		settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASLearnKey, "v", "1")
		if s, _ := settingsASStored(t, env.chat.Id); !s.LearnCorrections || s.Enabled || s.DeleteImages {
			t.Errorf("stored = %+v, want only the learning switch", s)
		}
		text, _ := env.lastEdit(owner.Id, settingsASMsgID)
		for _, key := range []string{"settings_as_line_learn", "settings_as_learn_text"} {
			if !strings.Contains(text, staffMarker(key)) {
				t.Errorf("the page lacks %s: %q", key, text)
			}
		}
		settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASLearnKey, "v", "0")
		if s, _ := settingsASStored(t, env.chat.Id); s.LearnCorrections {
			t.Error("Off did not write")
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
		env.fake.setMember(env.chat.Id, env.admin.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator, CanRestrictMembers: true})
		press(env, env.admin, settingsASPicturesKey)
		press(env, env.admin, settingsASNoticeKey)
		wantAlert(t, env, "settings_no_change_info")
		if s, notice := settingsASStored(t, env.chat.Id); !s.DeleteImages || notice {
			t.Errorf("stored = %+v notice %v, want pictures on and the notice off", s, notice)
		}
	})

	t.Run("learning needs what the pictures switch needs", func(t *testing.T) {
		env := newSettingsASEnv(t)
		member := gotgbot.User{Id: uniqueLinkOwnerID() + 46, FirstName: "Plain"}
		env.fake.setMember(env.chat.Id, member.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		press(env, member, settingsASLearnKey)
		wantAlert(t, env, "settings_not_admin")
		if s, _ := settingsASStored(t, env.chat.Id); s.LearnCorrections {
			t.Error("a plain member wrote")
		}
	})

	t.Run("What is checked and its switches need the same right", func(t *testing.T) {
		env := newSettingsASEnv(t)
		member := gotgbot.User{Id: uniqueLinkOwnerID() + 47, FirstName: "Plain"}
		env.fake.setMember(env.chat.Id, member.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		settingsASPress(env, member, "a", settingsActASChecked)
		wantAlert(t, env, "settings_not_admin")
		for _, control := range []string{settingsASVoiceKey, settingsASAbuseKey} {
			press(env, member, control)
			wantAlert(t, env, "settings_not_admin")
		}
		env.fake.setMember(env.chat.Id, env.admin.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator})
		settingsASPress(env, env.admin, "a", settingsActASChecked)
		wantAlert(t, env, "settings_no_restrict")
		if s, _ := settingsASStored(t, env.chat.Id); s.VoiceChecks || s.AbuseAlerts {
			t.Errorf("a refused press wrote %+v", s)
		}
	})

	t.Run("the mode needs what /aispam needs", func(t *testing.T) {
		env := newSettingsASEnv(t)
		env.fake.setMember(env.chat.Id, env.admin.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator, CanRestrictMembers: true})
		settingsASMode(env, env.admin, aispam.ModeOn)
		if s, _ := settingsASStored(t, env.chat.Id); s.Mode() != aispam.ModeOn {
			t.Errorf("mode = %v, want on", s.Mode())
		}
		member := gotgbot.User{Id: uniqueLinkOwnerID() + 45, FirstName: "Plain"}
		env.fake.setMember(env.chat.Id, member.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		settingsASMode(env, member, aispam.ModeOff)
		wantAlert(t, env, "settings_not_admin")
		if s, _ := settingsASStored(t, env.chat.Id); s.Mode() != aispam.ModeOn {
			t.Error("a plain member changed the mode")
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
			if strings.Contains(text, staffMarker("settings_msg_line_notice")) || len(keyboard) != 6 {
				t.Errorf("page = %q %+v, want no notice line or toggle", text, keyboard)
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
		{"the mode from a group menu", []string{"a", "st", "p", settingsPageAISpam, "t", settingsASModeKey, "v", "2"}, true},
		{"Help improve from a group menu", []string{"a", "tg", "p", settingsPageAISpam, "t", settingsASImproveKey, "v", "1"}, true},
		{"What is checked from a group menu", []string{"a", settingsActASChecked}, true},
		{"What is checked with a value", []string{"a", settingsActASChecked, "v", "1"}, false},
		{"voice from a group menu", []string{"a", "tg", "p", settingsPageAISpam, "t", settingsASVoiceKey, "v", "1"}, true},
		{"abuse alerts from a group menu", []string{"a", "tg", "p", settingsPageAISpam, "t", settingsASAbuseKey, "v", "1"}, true},
		{"learning from a group menu", []string{"a", "tg", "p", settingsPageAISpam, "t", settingsASLearnKey, "v", "1"}, true},
		{"voice with st", []string{"a", "st", "p", settingsPageAISpam, "t", settingsASVoiceKey, "v", "1"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newSettingsASEnv(t)
			// The group's owner passes every right, so only the menu's place can refuse.
			owner := env.newOwner(env.chat)
			before := settingsMenuMarkOf(env)
			if c.group {
				env.press(owner, settingsASMsgID, env.groupFields(owner, c.kv...))
			} else {
				settingsASPress(env, env.admin, c.kv...)
			}
			if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
				t.Errorf("answer = %q (alert %v), want invalid request", answer, alert)
			}
			if env.answerCount() != before.answers+1 {
				t.Error("want exactly one answer")
			}
			if s, notice := settingsASStored(t, env.chat.Id); s.DeleteImages || s.VoiceChecks || s.AbuseAlerts || s.LearnCorrections || s.Improve || s.Mode() != aispam.ModeOff || notice {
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
			for i := range 128 {
				// The three modes, and the worst case of everything else: the figures and every warning.
				state := settingsASState{
					Mode: aispam.Mode(i % 3), Pictures: i&1 != 0, Notice: i&2 != 0, Improve: i&2 != 0, Learn: i&64 != 0, OperatorLog: true,
					ImageAvailable: i&8 != 0, Available: i&8 != 0, NoLog: i&4 != 0, NoNotice: i&16 != 0,
					Abuse: i&32 != 0, Voice: i&1 != 0, VoiceAvailable: i&8 != 0,
					Right: "🚫 " + settingsText(tr, "settings_del_no_right"),
					Week:  modrecords.AISpamCounts{Found: 99999, Right: 99999, Wrong: 99999, Open: 99999},
				}
				for _, notice := range notices {
					label := fmt.Sprintf("%s %s %+v", code, variant.name, state)
					for name, screen := range map[string]settingsScreen{
						"page":    renderSettingsAISpam(variant.view, state, notice),
						"checked": renderSettingsAIChecked(variant.view, state, notice),
					} {
						label := label + " " + name
						if rows := len(screen.Keyboard.InlineKeyboard); rows > 8 {
							t.Errorf("%s has %d rows", label, rows)
						}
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
}

// TestSettingsAISpamLogLines: the page promises questions only in a group whose log channel can take them and
// says what to link otherwise, and it names the operator's own log where there is one.
func TestSettingsAISpamLogLines(t *testing.T) {
	env := newSettingsASEnv(t)
	owner := env.newOwner(env.chat)
	page := func() string {
		settingsASPress(env, owner, "a", "op", "p", settingsPageAISpam)
		text, _ := env.lastEdit(owner.Id, settingsASMsgID)
		return text
	}
	step := func(name string, asks, link, practice, operator bool) {
		t.Helper()
		text := page()
		for key, want := range map[string]bool{
			"aispam_doubt_notice": asks, "settings_as_doubt_no_log": link, "settings_as_practice_no_log": practice,
			"settings_as_operator_log": operator,
		} {
			if strings.Contains(text, staffMarker(key)) != want {
				t.Errorf("%s: %s drawn %v, want %v", name, key, !want, want)
			}
		}
	}
	if err := aispam.SetAISpamEnabled(env.chat.Id, true); err != nil {
		t.Fatal(err)
	}
	step("on, no log channel", false, true, false, false)
	settingsASLogChannel(t, env.chat)
	step("on, a log channel", true, false, false, false)
	settingsASMode(env, owner, aispam.ModePractice)
	if err := logchannels.SetCategory(env.chat.Id, logchannels.CategoryAutomated, false); err != nil {
		t.Fatal(err)
	}
	step("practice, the category off", false, false, true, false)
	config.AppConfig.MessageDump = uniqueModuleChatID() // put back by the environment's config helper
	step("with the operator's log", false, false, true, true)
}

func settingsASMode(env *settingsEnv, from gotgbot.User, mode aispam.Mode) {
	settingsASPress(env, from, "a", "st", "p", settingsPageAISpam, "t", settingsASModeKey, "v", fmt.Sprint(int(mode)))
}

func settingsASLogChannel(t *testing.T, chat gotgbot.Chat) {
	t.Helper()
	if err := logchannels.Set(chat.Id, chat.Title, uniqueModuleChatID()); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chat.Id).Delete(&models.LogChannel{}) })
}

func TestSettingsAISpamMode(t *testing.T) {
	env := newSettingsASEnv(t)
	withAISpamConfigured(t)
	owner := env.newOwner(env.chat)

	settingsASMode(env, owner, aispam.ModePractice)
	if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_as_practice_needs_log")) {
		t.Fatalf("answer = %q (alert %v)", answer, alert)
	}
	if s, _ := settingsASStored(t, env.chat.Id); s.Mode() != aispam.ModeOff {
		t.Fatalf("mode = %v after a refused practice", s.Mode())
	}

	settingsASLogChannel(t, env.chat)
	for _, mode := range []aispam.Mode{aispam.ModePractice, aispam.ModeOn, aispam.ModeOff, aispam.ModePractice} {
		settingsASMode(env, owner, mode)
		if s, _ := settingsASStored(t, env.chat.Id); s.Mode() != mode {
			t.Fatalf("mode = %v, want %v", s.Mode(), mode)
		}
	}
	// The log channel going away is named on the page.
	if err := logchannels.SetCategory(env.chat.Id, logchannels.CategoryAutomated, false); err != nil {
		t.Fatal(err)
	}
	settingsASPress(env, owner, "a", "op", "p", settingsPageAISpam)
	if text, _ := env.lastEdit(owner.Id, settingsASMsgID); !strings.Contains(text, staffMarker("settings_as_practice_no_log")) {
		t.Errorf("page = %q, want the practice to say it checks nothing", text)
	}

	// Forged values write nothing.
	for _, v := range []string{"3", "-1", "01", ""} {
		settingsASPress(env, owner, "a", "st", "p", settingsPageAISpam, "t", settingsASModeKey, "v", v)
	}
	settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASModeKey, "v", "1")
	if s, _ := settingsASStored(t, env.chat.Id); s.Mode() != aispam.ModePractice {
		t.Errorf("mode = %v after forged presses", s.Mode())
	}
}

func TestSettingsAISpamImprove(t *testing.T) {
	env := newSettingsASEnv(t)
	resetSettingsOwnerMemo(t)
	owner := env.newOwner(env.chat)
	env.setAdminsAllowed(env.chat.Id, true)
	improve := func(from gotgbot.User, v string) {
		settingsASPress(env, from, "a", "tg", "p", settingsPageAISpam, "t", settingsASImproveKey, "v", v)
	}
	stored := func() bool { s, _ := settingsASStored(t, env.chat.Id); return s.Improve }

	improve(env.admin, "1")
	if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_access_owner_only")) || stored() {
		t.Fatalf("an admin's press: %q (alert %v), stored %v", answer, alert, stored())
	}
	improve(owner, "1")
	if !stored() {
		t.Fatal("the owner could not turn it on")
	}
	id := uniqueLinkOwnerID()
	t.Cleanup(func() { db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatModEvidence{}) })
	if err := modevidence.Put(context.Background(), modevidence.Evidence{
		RecordID: id, ChatID: env.chat.Id, Text: "kept", Labelled: true, Label: modevidence.LabelBad, ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	// A drop that fails is a failed save, so the switch stays for a second try.
	mreqSwap(t, &aispamDropLabelled, func(context.Context, int64) error { return errors.New("database is down") })
	improve(owner, "0")
	if text, _ := env.lastEdit(owner.Id, settingsASMsgID); !strings.Contains(text, staffMarker("common_settings_save_failed")) || !stored() {
		t.Fatalf("page = %q, stored %v", text, stored())
	}
	mreqSwap(t, &aispamDropLabelled, modevidence.DropLabelled)
	improve(owner, "0")
	if ev, err := modevidence.Get(context.Background(), id); err != nil || ev != nil || stored() {
		t.Errorf("evidence = %+v, %v, stored %v, want the text gone", ev, err, stored())
	}
}

func TestSettingsAISpamWeek(t *testing.T) {
	env := newSettingsASEnv(t)
	owner := env.newOwner(env.chat)
	mreqSwap(t, &aispamCounts, func(_ context.Context, chatID int64, since time.Time) (modrecords.AISpamCounts, error) {
		if chatID != env.chat.Id || time.Since(since) < 7*24*time.Hour-time.Minute || time.Since(since) > 7*24*time.Hour+time.Minute {
			t.Errorf("counted chat %d since %v", chatID, since)
		}
		return modrecords.AISpamCounts{Found: 41, Right: 3, Wrong: 12, Open: 26}, nil
	})
	settingsASPress(env, owner, "a", "op", "p", settingsPageAISpam)
	text, _ := env.lastEdit(owner.Id, settingsASMsgID)
	for _, want := range []string{"41", "3", "12", "26"} {
		if !strings.Contains(text, want) {
			t.Errorf("page = %q, lacks %s", text, want)
		}
	}
}

func TestSettingsSwitchesAIRow(t *testing.T) {
	env := newSettingsASEnv(t)
	withAISpamConfigured(t)
	settingsASLogChannel(t, env.chat)
	if err := aispam.SetMode(context.Background(), env.chat.Id, aispam.ModePractice); err != nil {
		t.Fatal(err)
	}
	owner, msgID, text, keyboard := settingsSwOpenPrivate(t, env)
	if !strings.Contains(text, staffMarker("settings_sw_ai_practice")) {
		t.Errorf("page = %q", text)
	}
	row, ok := settingsButtonByMarker(keyboard, "settings_btn_sw_aipage")
	if !ok || settingsButtonFields(t, row)["p"] != settingsPageAISpam {
		t.Fatalf("no row to the AI spam page: %+v", keyboard)
	}
	// A toggle drawn before this page existed redraws and writes nothing.
	for _, v := range []string{"0", "1"} {
		env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageSwitches, "t", settingsSwAIKey, "v", v))
		if s, _ := settingsASStored(t, env.chat.Id); s.Mode() != aispam.ModePractice {
			t.Errorf("mode = %v after a stale press", s.Mode())
		}
	}
}

// The page and /aispam store the same row, and each draws what the other wrote.
func TestSettingsParityAISpamMode(t *testing.T) {
	env := newSettingsASEnv(t)
	withAISpamConfigured(t)
	owner := env.newOwner(env.chat)
	settingsASLogChannel(t, env.chat)
	for _, word := range []string{"on", "practice", "off"} {
		env.sendIn(env.chat, env.admin, "/aispam "+word)
		command, _ := settingsASStored(t, env.chat.Id)
		settingsASMode(env, owner, aispam.ModeOff)
		settingsASMode(env, owner, map[string]aispam.Mode{"on": aispam.ModeOn, "practice": aispam.ModePractice, "off": aispam.ModeOff}[word])
		if page, _ := settingsASStored(t, env.chat.Id); page != command {
			t.Errorf("/aispam %s stored %+v, the page %+v", word, command, page)
		}
		env.sendIn(env.chat, env.admin, "/aispam "+word)
		settingsASPress(env, owner, "a", "op", "p", settingsPageAISpam)
		_, keyboard := env.lastEdit(owner.Id, settingsASMsgID)
		marker := map[string]string{"on": "settings_btn_as_mode_on", "practice": "settings_btn_as_mode_practice", "off": "settings_btn_as_mode_off"}[word]
		if button, ok := settingsButtonByMarker(keyboard, marker); !ok || !strings.HasPrefix(button.Text, settingsSelectedPrefix) {
			t.Errorf("after /aispam %s the page does not mark it: %+v", word, keyboard)
		}
	}
}

// With the filter unavailable to the bot, On and Practice are refused and Off still works.
func TestSettingsAISpamUnavailable(t *testing.T) {
	env := newSettingsASEnv(t)
	owner := env.newOwner(env.chat)
	settingsASLogChannel(t, env.chat)
	if err := aispam.SetAISpamEnabled(env.chat.Id, true); err != nil {
		t.Fatal(err)
	}
	withAISpamNotConfigured(t, aispamSwitchOff)
	settingsASMode(env, owner, aispam.ModePractice)
	if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_sw_ai_unavailable")) {
		t.Errorf("answer = %q (alert %v)", answer, alert)
	}
	settingsASMode(env, owner, aispam.ModeOff)
	if s, _ := settingsASStored(t, env.chat.Id); s.Mode() != aispam.ModeOff {
		t.Fatalf("mode = %v, want off", s.Mode())
	}
	_, keyboard := env.lastEdit(owner.Id, settingsASMsgID)
	if _, drawn := settingsButtonByMarker(keyboard, "settings_btn_as_mode_on"); drawn {
		t.Error("the mode row is drawn for a filter that is off and unavailable")
	}
}

func TestSettingsAISpamRefusals(t *testing.T) {
	env := newSettingsASEnv(t)
	owner := env.newOwner(env.chat)
	withAISpamNotConfigured(t, aispamSwitchOff)
	settingsASMode(env, owner, aispam.ModeOn)
	if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_sw_ai_unavailable")) {
		t.Errorf("On while unavailable: answer = %q (alert %v)", answer, alert)
	}
	if s, _ := settingsASStored(t, env.chat.Id); s.Mode() != aispam.ModeOff {
		t.Fatalf("mode = %v after a refused On", s.Mode())
	}

	withAISpamConfigured(t)
	writes := aispamWrites
	writes.SetEnabled = func(int64, bool) error { return errors.New("database is down") }
	mreqSwap(t, &aispamWrites, writes)
	settingsASMode(env, owner, aispam.ModeOn)
	if text, _ := env.lastEdit(owner.Id, settingsASMsgID); !strings.Contains(text, staffMarker("common_settings_save_failed")) {
		t.Errorf("page = %q, want the failed save", text)
	}
}

// A count that fails leaves its line unknown; the page opens and Off can be pressed.
func TestSettingsAISpamWeekUnknown(t *testing.T) {
	env := newSettingsASEnv(t)
	withAISpamConfigured(t)
	owner := env.newOwner(env.chat)
	if err := aispam.SetAISpamEnabled(env.chat.Id, true); err != nil {
		t.Fatal(err)
	}
	mreqSwap(t, &aispamCounts, func(context.Context, int64, time.Time) (modrecords.AISpamCounts, error) {
		return modrecords.AISpamCounts{}, errors.New("database is down")
	})
	settingsASPress(env, owner, "a", "op", "p", settingsPageAISpam)
	text, keyboard := env.lastEdit(owner.Id, settingsASMsgID)
	if !strings.Contains(text, staffMarker("settings_as_line_week")) || !strings.Contains(text, settingsUnknownState) {
		t.Fatalf("page = %q, want the week line unknown", text)
	}
	if _, ok := settingsButtonByMarker(keyboard, "settings_btn_as_mode_off"); !ok {
		t.Fatalf("no Off button: %+v", keyboard)
	}
	settingsASMode(env, owner, aispam.ModeOff)
	if s, _ := settingsASStored(t, env.chat.Id); s.Mode() != aispam.ModeOff {
		t.Errorf("mode = %v, want off", s.Mode())
	}
}
