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

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// settingsChatAuthorityButton finds the sub-page's choice of a control by its v.
func settingsChatAuthorityButton(t *testing.T, keyboard [][]gotgbot.InlineKeyboardButton, control, value string) gotgbot.InlineKeyboardButton {
	t.Helper()
	button, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["t"] == control && f["v"] == value })
	if !ok {
		t.Fatalf("no button t=%s v=%s: %+v", control, value, keyboard)
	}
	return button
}

// settingsChatAuthorityOpen opens the owner's private Conversations page and presses its Access &
// trust row; it returns the message ID.
func settingsChatAuthorityOpen(t *testing.T, env *settingsEnv, owner gotgbot.User) int64 {
	t.Helper()
	msgID := settingsChatOpenPrivate(t, env, owner)
	settingsChatAuthorityEnter(t, env, owner, msgID)
	return msgID
}

// settingsChatAuthorityEnter presses the Access & trust row of the Conversations page drawn at msgID.
func settingsChatAuthorityEnter(t *testing.T, env *settingsEnv, owner gotgbot.User, msgID int64) {
	t.Helper()
	_, keyboard := env.lastEdit(owner.Id, msgID)
	row, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == settingsActChatAuthority })
	if !ok {
		t.Fatalf("the Conversations page has no Access & trust row: %+v", keyboard)
	}
	env.pressRaw(settingsPrivateChat(owner), owner, msgID, row.CallbackData)
}

func TestSettingsChatAuthorityPage(t *testing.T) {
	withChatProviders(t, true, true, true)
	env := settingsChatEnv(t)
	owner := env.newOwner(env.chat)
	private := settingsPrivateChat(owner)

	pageID := settingsChatOpenPrivate(t, env, owner)
	text, keyboard := env.lastEdit(owner.Id, pageID)
	for _, want := range []string{"settings_chat_audience_line", "settings_chat_trust_line"} {
		if !strings.Contains(text, staffMarker(want)) {
			t.Errorf("the Conversations page %q lacks %s", text, want)
		}
	}
	if _, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool {
		return f["t"] == settingsChatControlAudience || f["t"] == settingsChatControlTrust
	}); ok {
		t.Error("the Conversations page still draws the access choices itself")
	}

	msgID := pageID
	settingsChatAuthorityEnter(t, env, owner, msgID)
	text, keyboard = env.lastEdit(owner.Id, msgID)
	for _, want := range []string{"settings_page_chat_authority", "settings_chat_auth_intro", "settings_chat_auth_hint"} {
		if !strings.Contains(text, staffMarker(want)) {
			t.Errorf("the sub-page %q lacks %s", text, want)
		}
	}
	if len(keyboard) != 6 {
		t.Fatalf("the sub-page has %d rows, want 6: %+v", len(keyboard), keyboard)
	}
	if settingsChatRows(t, env.chat.Id) != 0 {
		t.Fatal("opening the sub-page created a row")
	}

	for _, step := range []struct {
		control, value  string
		audience, trust int
	}{
		{settingsChatControlAudience, "d", chatconv.AudienceAdminsOnly, chatconv.TrustAdminsOwner},
		{settingsChatControlAudience, "o", chatconv.AudienceOwnerOnly, chatconv.TrustAdminsOwner},
		{settingsChatControlTrust, "o", chatconv.AudienceOwnerOnly, chatconv.TrustOwnerOnly},
		{settingsChatControlAudience, "a", chatconv.AudienceAdminsApproved, chatconv.TrustOwnerOnly},
		{settingsChatControlAudience, "e", chatconv.AudienceEveryone, chatconv.TrustOwnerOnly},
		{settingsChatControlTrust, "a", chatconv.AudienceEveryone, chatconv.TrustAdminsOwner},
	} {
		_, keyboard = env.lastEdit(owner.Id, msgID)
		env.pressRaw(private, owner, msgID, settingsChatAuthorityButton(t, keyboard, step.control, step.value).CallbackData)
		got := settingsChatStored(t, env.chat.Id)
		if got.Audience != step.audience || got.TrustLevel != step.trust {
			t.Fatalf("after t=%s v=%s: audience %d trust %d, want %d and %d", step.control, step.value, got.Audience, got.TrustLevel, step.audience, step.trust)
		}
		// The gate reads the cached setting, which every write drops.
		cached, err := chatconv.Get(context.Background(), env.chat.Id)
		if err != nil || cached.Audience != step.audience || cached.TrustLevel != step.trust {
			t.Fatalf("the cached setting after t=%s v=%s = %+v, %v", step.control, step.value, cached, err)
		}
		_, keyboard = env.lastEdit(owner.Id, msgID)
		if label := settingsChatAuthorityButton(t, keyboard, step.control, step.value).Text; !strings.HasPrefix(label, settingsSelectedPrefix) {
			t.Errorf("the stored choice t=%s v=%s is not marked: %q", step.control, step.value, label)
		}
	}

	_, keyboard = env.lastEdit(owner.Id, msgID)
	back, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == settingsActOpen && f["p"] == settingsPageChat })
	if !ok {
		t.Fatalf("no Back to the Conversations page: %+v", keyboard)
	}
	env.pressRaw(private, owner, msgID, back.CallbackData)
	if text, _ = env.lastEdit(owner.Id, msgID); !strings.Contains(text, staffMarker("settings_chat_intro")) {
		t.Errorf("Back drew %q, want the Conversations page", text)
	}
}

func TestSettingsChatAuthorityWrites(t *testing.T) {
	withChatProviders(t, true, true, true)
	env := settingsChatEnv(t)
	owner := env.newOwner(env.chat)
	msgID := settingsChatAuthorityOpen(t, env, owner)
	press := func(control, value string) {
		env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "st", "p", settingsPageChat, "t", control, "v", value))
	}

	var writes int
	mreqSwap(t, &chatConvWrites.Audience, func(context.Context, int64, int, int64) error { writes++; return errors.New("db down") })
	mreqSwap(t, &chatConvWrites.TrustLevel, func(context.Context, int64, int, int64) error { writes++; return errors.New("db down") })
	press(settingsChatControlAudience, "e")
	press(settingsChatControlTrust, "a")
	if writes != 0 {
		t.Fatalf("a press of the stored value wrote %d times", writes)
	}
	for _, choice := range [][2]string{{settingsChatControlAudience, "o"}, {settingsChatControlTrust, "o"}} {
		press(choice[0], choice[1])
		if text, _ := env.lastEdit(owner.Id, msgID); !strings.Contains(text, staffMarker("common_settings_save_failed")) {
			t.Errorf("a failed save of t=%s drew %q", choice[0], text)
		}
	}
	if writes != 2 || settingsChatRows(t, env.chat.Id) != 0 {
		t.Fatalf("writes %d, rows %d; want 2 failed writes and no row", writes, settingsChatRows(t, env.chat.Id))
	}
}

// A Staff Group's conversations run like any group's, so its owner gets the same sub-page: both
// choices can be set, also on a Staff Group that was restricted before, and no screen names it.
func TestSettingsChatAuthorityStaffGroup(t *testing.T) {
	withChatProviders(t, true, true, true)
	env := settingsChatEnv(t)
	owner := env.newOwner(env.chat)
	staffCleanup(t, env.chat.Id)
	if _, err := staff.CreateStaffGroup(env.chat.Id, owner.Id, "Staff HQ"); err != nil {
		t.Fatal(err)
	}
	if err := chatconv.SetAudience(context.Background(), env.chat.Id, chatconv.AudienceAdminsApproved, owner.Id); err != nil {
		t.Fatal(err)
	}

	msgID := settingsChatAuthorityOpen(t, env, owner)
	text, keyboard := env.lastEdit(owner.Id, msgID)
	if !strings.Contains(text, staffMarker("settings_chat_auth_intro")) || strings.Contains(text, "Staff HQ") {
		t.Fatalf("the sub-page of a Staff Group = %q", text)
	}
	for _, choice := range [][2]string{
		{settingsChatControlAudience, "e"},
		{settingsChatControlAudience, "o"},
		{settingsChatControlTrust, "o"},
	} {
		env.pressRaw(settingsPrivateChat(owner), owner, msgID, settingsChatAuthorityButton(t, keyboard, choice[0], choice[1]).CallbackData)
		_, keyboard = env.lastEdit(owner.Id, msgID)
		if label := settingsChatAuthorityButton(t, keyboard, choice[0], choice[1]).Text; !strings.HasPrefix(label, settingsSelectedPrefix) {
			t.Errorf("the choice t=%s v=%s is not marked: %q", choice[0], choice[1], label)
		}
	}
	if got := settingsChatStored(t, env.chat.Id); got.Audience != chatconv.AudienceOwnerOnly || got.TrustLevel != chatconv.TrustOwnerOnly {
		t.Fatalf("a Staff Group stored audience %d trust %d, want owner only for both", got.Audience, got.TrustLevel)
	}
}

func TestSettingsChatAuthorityForged(t *testing.T) {
	withChatProviders(t, true, true, true)

	forged := func(env *settingsEnv, fields func(...string) map[string]string) []map[string]string {
		return []map[string]string{
			fields("a", settingsActChatAuthority),
			fields("a", "st", "p", settingsPageChat, "t", settingsChatControlAudience, "v", "o"),
			fields("a", "st", "p", settingsPageChat, "t", settingsChatControlTrust, "v", "o"),
		}
	}

	t.Run("a group menu", func(t *testing.T) {
		env := settingsChatEnv(t)
		owner := env.newOwner(env.chat)
		msgID := env.openMenu(owner)
		for _, fields := range forged(env, func(kv ...string) map[string]string { return env.groupFields(owner, kv...) }) {
			env.press(owner, msgID, fields)
			if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
				t.Errorf("a group press %v answered %q (alert %v)", fields, answer, alert)
			}
		}
		if settingsChatRows(t, env.chat.Id) != 0 {
			t.Fatal("a group-menu press wrote a row")
		}
	})

	t.Run("an administrator and unknown values", func(t *testing.T) {
		env := settingsChatEnv(t)
		owner := env.newOwner(env.chat)
		env.setAdminsAllowed(env.chat.Id, true)
		private := func(kv ...string) map[string]string { return env.privateFields(env.chat.Id, kv...) }
		for _, fields := range forged(env, private) {
			env.pressPrivate(env.admin, 81, fields)
			if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_access_owner_only")) {
				t.Errorf("an administrator's press %v answered %q (alert %v)", fields, answer, alert)
			}
		}
		for _, fields := range []map[string]string{
			private("a", "st", "p", settingsPageChat, "t", settingsChatControlAudience, "v", "x"),
			private("a", "st", "p", settingsPageChat, "t", settingsChatControlTrust, "v", "e"),
			private("a", "tg", "p", settingsPageChat, "t", settingsChatControlTrust, "v", "o"),
			private("a", settingsActChatAuthority, "v", "o"),
		} {
			env.pressPrivate(owner, 82, fields)
			if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
				t.Errorf("a forged press %v answered %q (alert %v)", fields, answer, alert)
			}
		}
		if settingsChatRows(t, env.chat.Id) != 0 {
			t.Fatal("a refused press wrote a row")
		}
	})
}

// TestSettingsChatAuthorityPageFitsEveryLocale draws the sub-page in every stored state and language:
// five rows, buttons of at most 64 bytes and 40 code points, text of at most 3800 UTF-16 units.
func TestSettingsChatAuthorityPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	title := strings.Repeat("&<ж😀", 16)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		view := settingsView{Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1001234567890", GroupID: -1001234567890, GroupTitle: title, OpenerName: "N", Owner: true}
		for _, audience := range []int{chatconv.AudienceEveryone, chatconv.AudienceAdminsApproved, chatconv.AudienceAdminsOnly, chatconv.AudienceOwnerOnly} {
			for _, trust := range []int{chatconv.TrustAdminsOwner, chatconv.TrustOwnerOnly} {
				screen := renderSettingsChatAuthority(view, chatconv.Settings{
					Audience: audience, TrustLevel: trust, WebSearchEnabled: true, Provider: chatconv.ProviderAnthropic},
					settingsNoticeWarn(settingsText(tr, "common_settings_save_failed")))
				label := fmt.Sprintf("%s audience=%d trust=%d", code, audience, trust)
				if screen.Omitted != 0 || len(screen.Keyboard.InlineKeyboard) != 6 {
					t.Fatalf("%s: omitted %d, rows %d", label, screen.Omitted, len(screen.Keyboard.InlineKeyboard))
				}
				if n := panelUTF16Len(screen.Text); n > 3800 || strings.Contains(screen.Text, "{") {
					t.Errorf("%s: %d UTF-16 units, or an unfilled placeholder: %q", label, n, screen.Text)
				}
				marked := 0
				for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
					if n := utf8.RuneCountInString(button.Text); n == 0 || n > 40 {
						t.Errorf("%s: button %q is %d code points", label, button.Text, n)
					}
					if n := len(button.CallbackData); n < 1 || n > 64 {
						t.Errorf("%s: button %q has %d bytes", label, button.Text, n)
					}
					if strings.HasPrefix(button.Text, settingsSelectedPrefix) {
						marked++
					}
				}
				if marked != 3 {
					t.Errorf("%s: %d marked choices, want the audience, the trust level and web search on", label, marked)
				}
			}
		}
	}
}
