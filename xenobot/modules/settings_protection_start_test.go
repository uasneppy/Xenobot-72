//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// addedToGroup runs the update of the bot being added to the env's group by from, as the given member, and
// returns the one message it sent there.
func (e *protectionEnv) addedToGroup(from gotgbot.User, as gotgbot.ChatMember) staffSentMessage {
	e.t.Helper()
	before := len(e.fake.sentTo(e.chat.Id))
	update := &gotgbot.Update{UpdateId: e.updateID(), MyChatMember: &gotgbot.ChatMemberUpdated{
		Chat: e.chat, From: from, Date: time.Now().Unix(), OldChatMember: gotgbot.ChatMemberLeft{User: e.bot.User}, NewChatMember: as,
	}}
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatal(err)
	}
	sent := e.fake.sentTo(e.chat.Id)[before:]
	if len(sent) != 1 {
		e.t.Fatalf("the bot sent %d messages when it was added, want 1", len(sent))
	}
	return sent[0]
}

// The text after the bot was added says what is true: an admin role it lacks comes first, and nothing claims
// that the group is protected while nothing is on.
func TestAddedToGroupLeadsToProtection(t *testing.T) {
	const (
		online  = "bot_updates_thanks_for_adding"
		noAdmin = "bot_updates_make_me_admin"
		off     = "bot_updates_protection_off"
		some    = "bot_updates_protection_some"
	)
	admin := gotgbot.ChatMemberAdministrator{CanDeleteMessages: true, CanRestrictMembers: true}
	for _, c := range []struct {
		name  string
		admin bool
		set   func(*testing.T, *protectionEnv)
		want  []string
	}{
		{"as an admin of a new group", true, func(*testing.T, *protectionEnv) {}, []string{online, off}},
		{"without the admin role", false, func(*testing.T, *protectionEnv) {}, []string{noAdmin, online, off}},
		{"back in a group with settings", true, func(_ *testing.T, e *protectionEnv) { e.must(antiflood.SetFlood(e.chat.Id, 5)) }, []string{online, some}},
		{"when the settings cannot be read", true, func(t *testing.T, _ *protectionEnv) {
			mreqSwap(t, &protectionRead, func(context.Context, int64) (protectionState, error) {
				return protectionState{}, errors.New("the database is gone")
			})
		}, []string{online}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newProtectionEnv(t)
			c.set(t, e)
			as := gotgbot.ChatMember(admin)
			if !c.admin {
				e.fake.setBotRole(e.chat.Id, staffRoleMember)
				e.fake.setBotMember(e.chat.Id, fmt.Sprintf(`{"status":"member","user":{"id":%d,"is_bot":true,"first_name":"X"}}`, staffTestBotID))
				as = gotgbot.ChatMemberMember{User: e.bot.User}
			}
			sent := e.addedToGroup(e.owner, as)
			text := fmt.Sprint(sent.Params["text"])
			var got []string
			for _, part := range strings.Split(text, "\n\n") {
				for _, key := range []string{online, noAdmin, off, some} {
					if strings.HasPrefix(part, staffMarker(key)) {
						got = append(got, key)
					}
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("the text says %v, want %v: %q", got, c.want, text)
			}
			if c.want[len(c.want)-1] == some && !strings.HasSuffix(text, " 1 7") {
				t.Errorf("text = %q, want 1 of 7", text)
			}
			keyboard := staffKeyboardOf(sent.Params["reply_markup"])
			want := fmt.Sprintf("https://t.me/%s?start=protect_%d", e.bot.Username, e.chat.Id)
			if len(keyboard) != 1 || len(keyboard[0]) != 1 || keyboard[0][0].Url != want ||
				!strings.Contains(keyboard[0][0].Text, staffMarker("settings_btn_open_private")) {
				t.Errorf("keyboard = %+v, want one button to %s", keyboard, want)
			}
		})
	}
}

// The button's payload opens the page itself, after the checks every private entry makes.
func TestProtectionStartDeepLink(t *testing.T) {
	last := func(e *protectionEnv, from gotgbot.User) staffSentMessage {
		e.t.Helper()
		sent := e.fake.sentTo(from.Id)
		if len(sent) != 1 {
			e.t.Fatalf("the bot sent %d private messages, want 1", len(sent))
		}
		return sent[0]
	}

	t.Run("an anonymous admin added the bot, the owner turns the set on", func(t *testing.T) {
		e := newProtectionEnv(t)
		sent := e.addedToGroup(gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"},
			gotgbot.ChatMemberAdministrator{CanDeleteMessages: true, CanRestrictMembers: true})
		_, payload, _ := strings.Cut(staffKeyboardOf(sent.Params["reply_markup"])[0][0].Url, "?start=")
		if err := db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.Chat{}).Error; err != nil {
			t.Fatal(err)
		}
		e.sendPrivate(e.owner, "/start "+payload)
		page := last(e, e.owner)
		text, keyboard := fmt.Sprint(page.Params["text"]), staffKeyboardOf(page.Params["reply_markup"])
		if on := protectionOn(t, text); len(on) != 0 {
			t.Errorf("on = %v", on)
		}
		button, ok := settingsButtonByMarker(keyboard, "settings_btn_prot_set")
		if !ok {
			t.Fatalf("no button for the set on %+v", keyboard)
		}
		e.pressRaw(settingsPrivateChat(e.owner), e.owner, settingsProtMsgID, button.CallbackData)
		e.tap("settings_btn_yes")
		if s := e.stored(); !s.Captcha.Enabled || s.Flood.Limit != protectionFloodLimit {
			t.Errorf("stored = %+v", s)
		}
		var rows int64
		if err := db.DB.Model(&models.Chat{}).Where("chat_id = ?", e.chat.Id).Count(&rows).Error; err != nil || rows != 1 {
			t.Errorf("chats rows = %d (%v), want the one the captcha and antiflood rows refer to", rows, err)
		}
	})

	t.Run("a group whose page is hidden or cannot be read opens on Main", func(t *testing.T) {
		for name, swap := range map[string]func(*testing.T){
			"a Staff Group": func(t *testing.T) {
				mreqSwap(t, &settingsProtStaffLookup, func(int64) (*models.StaffGroup, error) { return &models.StaffGroup{}, nil })
			},
			"unreadable": func(t *testing.T) {
				mreqSwap(t, &protectionRead, func(context.Context, int64) (protectionState, error) {
					return protectionState{}, errors.New("the database is gone")
				})
			},
		} {
			t.Run(name, func(t *testing.T) {
				e := newProtectionEnv(t)
				swap(t)
				e.sendPrivate(e.owner, fmt.Sprintf("/start protect_%d", e.chat.Id))
				if text := fmt.Sprint(last(e, e.owner).Params["text"]); !strings.Contains(text, staffMarker("settings_main_hint")) {
					t.Errorf("text = %q, want Main", text)
				}
			})
		}
	})

	t.Run("who may not", func(t *testing.T) {
		for _, c := range []struct {
			name, want string
			from       func(*protectionEnv) gotgbot.User
			payload    func(*protectionEnv) string
		}{
			{"a plain member", "settings_start_not_admin", func(e *protectionEnv) gotgbot.User {
				user := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Member"}
				e.fake.setMember(e.chat.Id, user.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
				return user
			}, nil},
			{"an admin the owner did not let in", "settings_start_owner_only", func(e *protectionEnv) gotgbot.User {
				e.setAdminsAllowed(e.chat.Id, false)
				return e.admin
			}, nil},
			{"words", "settings_start_invalid", func(e *protectionEnv) gotgbot.User { return e.owner }, func(*protectionEnv) string { return "protect_me" }},
			{"no group", "settings_start_invalid", func(e *protectionEnv) gotgbot.User { return e.owner }, func(*protectionEnv) string { return "protect_" }},
			{"a private chat's ID", "settings_start_invalid", func(e *protectionEnv) gotgbot.User { return e.owner }, func(e *protectionEnv) string { return fmt.Sprintf("protect_%d", e.owner.Id) }},
		} {
			t.Run(c.name, func(t *testing.T) {
				e := newProtectionEnv(t)
				from, payload := c.from(e), fmt.Sprintf("protect_%d", e.chat.Id)
				if c.payload != nil {
					payload = c.payload(e)
				}
				e.sendPrivate(from, "/start "+payload)
				sent := last(e, from)
				if text := fmt.Sprint(sent.Params["text"]); text != staffMarker(c.want) || len(staffKeyboardOf(sent.Params["reply_markup"])) != 0 {
					t.Errorf("answer = %q, want %s and no keyboard", text, c.want)
				}
			})
		}
	})
}

// The last step of the set-up walk no longer calls the set-up complete: it leads to the group list, whose
// groups open on Main with Protection first.
func TestSetupWalkEndsAtProtection(t *testing.T) {
	e := newProtectionEnv(t)
	e.pressRaw(settingsPrivateChat(e.owner), e.owner, settingsProtMsgID, encodeCallbackData("configuration", map[string]string{"s": "step3"}))
	text, keyboard := e.page()
	if !strings.Contains(text, staffMarker("help_configuration_step-3")) || len(keyboard) != 2 {
		t.Fatalf("step 3 = %q, %+v", text, keyboard)
	}
	text, _ = e.tap("help_configuration_pick_group")
	if !strings.Contains(text, staffMarker("settings_list_hint")) {
		t.Errorf("the button drew %q, want the group list", text)
	}

	withRealLocales(t)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		if step := settingsText(tr, "help_configuration_step-3"); !strings.Contains(step, "🛡 "+settingsText(tr, "settings_page_protection")) {
			t.Errorf("%s: the last step does not name the page: %q", code, step)
		}
	}
}
