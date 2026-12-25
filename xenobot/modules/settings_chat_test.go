//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// withChatProviders sets ENABLE_CHAT and the Anthropic and Google keys for one test and clears
// Featherless so ambient env never leaks into a test; all fields are restored in t.Cleanup.
// The stand-in key values are named so gosec does not read them as credentials.
func withChatProviders(t *testing.T, enabled, anthropic, google bool) {
	t.Helper()
	cfg := config.AppConfig
	prevEnabled, prevAnthropic, prevGoogle := cfg.EnableChat, cfg.AnthropicAPIKey, cfg.GeminiAPIKey
	prevFLKey, prevFLModel := cfg.FeatherlessAPIKey, cfg.ChatFeatherlessModel
	t.Cleanup(func() {
		cfg.EnableChat, cfg.AnthropicAPIKey, cfg.GeminiAPIKey = prevEnabled, prevAnthropic, prevGoogle
		cfg.FeatherlessAPIKey, cfg.ChatFeatherlessModel = prevFLKey, prevFLModel
	})
	const anthropicProviderValue, googleProviderValue = "chat-test-anthropic-value", "chat-test-google-value"
	cfg.EnableChat, cfg.AnthropicAPIKey, cfg.GeminiAPIKey = enabled, "", ""
	cfg.FeatherlessAPIKey, cfg.ChatFeatherlessModel = "", ""
	if anthropic {
		cfg.AnthropicAPIKey = anthropicProviderValue
	}
	if google {
		cfg.GeminiAPIKey = googleProviderValue
	}
}

// withChatFeatherless configures Featherless AI for conversations for one test and restores it.
func withChatFeatherless(t *testing.T, key, model string) {
	t.Helper()
	cfg := config.AppConfig
	prevKey, prevModel := cfg.FeatherlessAPIKey, cfg.ChatFeatherlessModel
	t.Cleanup(func() { cfg.FeatherlessAPIKey, cfg.ChatFeatherlessModel = prevKey, prevModel })
	cfg.FeatherlessAPIKey, cfg.ChatFeatherlessModel = key, model
}

// settingsChatStored reads the conversation setting straight from the database.
func settingsChatStored(t *testing.T, chatID int64) chatconv.Settings {
	t.Helper()
	got, err := chatconv.GetFresh(context.Background(), chatID)
	if err != nil {
		t.Fatalf("GetFresh(%d) = %v", chatID, err)
	}
	return got
}

func settingsChatRows(t *testing.T, chatID int64) int64 {
	t.Helper()
	var n int64
	if err := db.DB.Model(&models.ChatConversation{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// settingsChatOpenPrivate opens the private menu of env's group for user and presses the
// Conversations row; it returns the message ID.
func settingsChatOpenPrivate(t *testing.T, env *settingsEnv, user gotgbot.User) int64 {
	t.Helper()
	env.sendPrivate(user, fmt.Sprintf("/start settings_%d", env.chat.Id))
	msgID := settingsPrivateOnlySent(t, env, user).MessageID
	env.pressPrivate(user, msgID, env.privateFields(env.chat.Id, "a", "op", "p", settingsPageChat))
	return msgID
}

func settingsChatFind(t *testing.T, keyboard [][]gotgbot.InlineKeyboardButton, match func(map[string]string) bool) (gotgbot.InlineKeyboardButton, bool) {
	t.Helper()
	for _, button := range settingsAllButtons(keyboard) {
		if match(settingsButtonFields(t, button)) {
			return button, true
		}
	}
	return gotgbot.InlineKeyboardButton{}, false
}

func settingsChatEnv(t *testing.T) *settingsEnv {
	t.Helper()
	resetSettingsOwnerMemo(t)
	env := newSettingsEnv(t)
	chatConvCleanup(t, env.chat.Id)
	return env
}

func TestSettingsChatOwnerFlow(t *testing.T) {
	withChatProviders(t, true, true, true)
	withChatFeatherless(t, "chat-test-featherless-value", "Qwen/Qwen3-32B")
	env := settingsChatEnv(t)
	owner := env.newOwner(env.chat)
	private := settingsPrivateChat(owner)

	msgID := settingsChatOpenPrivate(t, env, owner)
	text, keyboard := env.lastEdit(owner.Id, msgID)
	for _, want := range []string{"settings_chat_intro", "settings_chat_status", "settings_chat_hint", "settings_chat_data_notice"} {
		if !strings.Contains(text, staffMarker(want)) {
			t.Fatalf("the page %q lacks %s", text, want)
		}
	}
	if !strings.Contains(text, "Anthropic (Claude)") {
		t.Errorf("the page does not name the stored provider: %q", text)
	}

	toggle, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == "tg" && f["t"] == settingsChatControlSwitch })
	if !ok || settingsButtonFields(t, toggle)["v"] != "1" {
		t.Fatalf("no off toggle with v=1: %+v", keyboard)
	}
	env.pressRaw(private, owner, msgID, toggle.CallbackData)
	text, keyboard = env.lastEdit(owner.Id, msgID)
	if !strings.Contains(text, staffMarker("settings_chat_confirm")) || !strings.Contains(text, staffMarker("settings_chat_data_notice")) {
		t.Fatalf("the first tap drew %q, want the card with the data notice", text)
	}
	if settingsChatRows(t, env.chat.Id) != 0 {
		t.Fatal("the first tap wrote a row")
	}
	yes, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == settingsActChatYes && f["e"] != "" })
	if !ok {
		t.Fatalf("the card has no Yes: %+v", keyboard)
	}
	env.pressRaw(private, owner, msgID, yes.CallbackData)
	if got := settingsChatStored(t, env.chat.Id); !got.Enabled || got.Provider != chatconv.ProviderAnthropic {
		t.Fatalf("after Yes: %+v", got)
	}

	_, keyboard = env.lastEdit(owner.Id, msgID)
	google, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["t"] == settingsChatControlProvider && f["v"] == "g" })
	if !ok {
		t.Fatalf("no Google button: %+v", keyboard)
	}
	env.pressRaw(private, owner, msgID, google.CallbackData)
	if got := settingsChatStored(t, env.chat.Id); got.Provider != chatconv.ProviderGoogle || !got.Enabled {
		t.Fatalf("after Google: %+v", got)
	}
	text, keyboard = env.lastEdit(owner.Id, msgID)
	if !strings.Contains(text, "Google (Gemini)") {
		t.Errorf("the data notice does not name Google: %q", text)
	}
	featherlessBtn, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["t"] == settingsChatControlProvider && f["v"] == "f" })
	if !ok {
		t.Fatalf("no Featherless button: %+v", keyboard)
	}
	env.pressRaw(private, owner, msgID, featherlessBtn.CallbackData)
	if got := settingsChatStored(t, env.chat.Id); got.Provider != chatconv.ProviderFeatherless || !got.Enabled {
		t.Fatalf("after Featherless: %+v", got)
	}
	text, keyboard = env.lastEdit(owner.Id, msgID)
	if !strings.Contains(text, "Featherless AI") {
		t.Errorf("the data notice does not name Featherless AI: %q", text)
	}
	authority, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == settingsActChatAuthority })
	if !ok {
		t.Fatal("no Access & trust row")
	}
	env.pressRaw(private, owner, msgID, authority.CallbackData)
	_, keyboard = env.lastEdit(owner.Id, msgID)
	env.pressRaw(private, owner, msgID, settingsChatAuthorityButton(t, keyboard, settingsChatControlAudience, "a").CallbackData)
	if got := settingsChatStored(t, env.chat.Id); got.Audience != chatconv.AudienceAdminsApproved {
		t.Fatalf("after audience: %+v", got)
	}
	_, keyboard = env.lastEdit(owner.Id, msgID)
	back, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == settingsActOpen && f["p"] == settingsPageChat })
	if !ok {
		t.Fatal("no Back to the Conversations page")
	}
	env.pressRaw(private, owner, msgID, back.CallbackData)

	_, keyboard = env.lastEdit(owner.Id, msgID)
	off, _ := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == "tg" && f["t"] == settingsChatControlSwitch })
	if settingsButtonFields(t, off)["v"] != "0" {
		t.Fatal("the on toggle does not send v=0")
	}
	env.pressRaw(private, owner, msgID, off.CallbackData)
	if got := settingsChatStored(t, env.chat.Id); got.Enabled {
		t.Fatal("one tap did not turn conversations off")
	}
}

func TestSettingsChatMainAndGroupMenu(t *testing.T) {
	withChatProviders(t, true, true, false)
	env := settingsChatEnv(t)
	owner := env.newOwner(env.chat)

	// In a group menu the owner's Main shows the row with In private, and opening it is the note.
	msgID := env.openMenu(owner)
	text, keyboard := env.lastEdit(env.chat.Id, msgID)
	if _, ok := settingsPageButton(t, keyboard, settingsPageChat); !ok {
		t.Fatal("the owner's group Main has no Conversations row")
	}
	if line, ok := settingsMainStateLine(text, "settings_page_chat"); !ok || !strings.Contains(line, staffMarker("settings_state_private_only")) {
		t.Errorf("the group Main line = %q, want In private", line)
	}
	env.press(owner, msgID, env.groupFields(owner, "a", "op", "p", settingsPageChat))
	text, _ = env.lastEdit(env.chat.Id, msgID)
	if !strings.Contains(text, staffMarker("settings_entries_group_note")) || strings.Contains(text, staffMarker("settings_chat_intro")) {
		t.Errorf("the group menu opened %q, want the private-only note", text)
	}

	// Forged presses from the group menu write nothing, whoever sends them.
	for _, fields := range []map[string]string{
		env.groupFields(owner, "a", "tg", "p", settingsPageChat, "t", settingsChatControlSwitch, "v", "0"),
		env.groupFields(owner, "a", "st", "p", settingsPageChat, "t", settingsChatControlAudience, "v", "a"),
		env.groupFields(owner, "a", settingsActChatYes, "e", "99999999"),
	} {
		env.press(owner, msgID, fields)
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
			t.Errorf("a group press %v answered %q (alert %v), want the invalid-request alert", fields, answer, alert)
		}
	}
	if settingsChatRows(t, env.chat.Id) != 0 {
		t.Fatal("a group-menu press wrote a row")
	}

	// The private Main reads the stored state.
	if err := chatconv.SetEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
		t.Fatal(err)
	}
	env.sendPrivate(owner, fmt.Sprintf("/start settings_%d", env.chat.Id))
	sent := env.fake.sentTo(owner.Id)
	privateMain := fmt.Sprint(sent[len(sent)-1].Params["text"])
	if line, ok := settingsMainStateLine(privateMain, "settings_page_chat"); !ok || !strings.Contains(line, "Anthropic") {
		t.Errorf("the private Main line = %q, want On and Anthropic", line)
	}
}

func TestSettingsChatAuthority(t *testing.T) {
	withChatProviders(t, true, true, true)

	t.Run("an administrator never sees the row and a forged press is refused", func(t *testing.T) {
		env := settingsChatEnv(t)
		env.newOwner(env.chat)
		env.setAdminsAllowed(env.chat.Id, true)
		env.sendPrivate(env.admin, fmt.Sprintf("/start settings_%d", env.chat.Id))
		sent := settingsPrivateOnlySent(t, env, env.admin)
		msgID := sent.MessageID
		all := env.fake.sentTo(env.admin.Id)
		if _, ok := settingsPageButton(t, staffKeyboardOf(all[len(all)-1].Params["reply_markup"]), settingsPageChat); ok {
			t.Error("an administrator's Main has the Conversations row")
		}
		for _, fields := range []map[string]string{
			env.privateFields(env.chat.Id, "a", "op", "p", settingsPageChat),
			env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlSwitch, "v", "1"),
			env.privateFields(env.chat.Id, "a", settingsActChatYes, "e", "99999999"),
			env.privateFields(env.chat.Id, "a", "st", "p", settingsPageChat, "t", settingsChatControlProvider, "v", "g"),
		} {
			env.pressPrivate(env.admin, msgID, fields)
			if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_access_owner_only")) {
				t.Errorf("the admin's press %v answered %q (alert %v), want the owner-only alert", fields, answer, alert)
			}
		}
		if settingsChatRows(t, env.chat.Id) != 0 {
			t.Fatal("an administrator's press wrote a row")
		}
	})

	t.Run("an administrator the owner gate refuses is refused by the gate", func(t *testing.T) {
		env := settingsChatEnv(t)
		env.newOwner(env.chat)
		env.setAdminsAllowed(env.chat.Id, false)
		env.pressPrivate(env.admin, 78, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlSwitch, "v", "1"))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_gate_owner_only")) {
			t.Errorf("a gated administrator's press answered %q (alert %v)", answer, alert)
		}
		if settingsChatRows(t, env.chat.Id) != 0 {
			t.Fatal("a gated administrator's press wrote a row")
		}
	})

	t.Run("a plain member is refused", func(t *testing.T) {
		env := settingsChatEnv(t)
		env.newOwner(env.chat)
		member := gotgbot.User{Id: uniqueLinkOwnerID() + 8_000_000, FirstName: "Member"}
		env.fake.setMember(env.chat.Id, member.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		env.pressPrivate(member, 77, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlSwitch, "v", "1"))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_not_admin")) {
			t.Errorf("a member's press answered %q (alert %v)", answer, alert)
		}
		if settingsChatRows(t, env.chat.Id) != 0 {
			t.Fatal("a member's press wrote a row")
		}
	})

	t.Run("a demotion between the card's two taps is refused", func(t *testing.T) {
		env := settingsChatEnv(t)
		owner := env.newOwner(env.chat)
		private := settingsPrivateChat(owner)
		msgID := settingsChatOpenPrivate(t, env, owner)
		_, keyboard := env.lastEdit(owner.Id, msgID)
		toggle, _ := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == "tg" })
		env.pressRaw(private, owner, msgID, toggle.CallbackData)
		_, keyboard = env.lastEdit(owner.Id, msgID)
		yes, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == settingsActChatYes })
		if !ok {
			t.Fatal("no Yes on the card")
		}
		env.fake.setMember(env.chat.Id, owner.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator})
		env.pressRaw(private, owner, msgID, yes.CallbackData)
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_access_owner_only")) {
			t.Errorf("the demoted Yes answered %q (alert %v)", answer, alert)
		}
		if settingsChatStored(t, env.chat.Id).Enabled {
			t.Fatal("a demoted owner's Yes turned conversations on")
		}
	})
}

func TestSettingsChatNotConfigured(t *testing.T) {
	cases := []struct {
		name                        string
		enabled, anthropic, google  bool
		wantLine                    string
		providerButtons, wantToggle int
	}{
		{"ENABLE_CHAT off", false, true, true, "settings_chat_not_set_up", 0, 0},
		{"no key", true, false, false, "settings_chat_not_set_up", 0, 0},
		{"only Google, Anthropic stored", true, false, true, "settings_chat_provider_missing", 1, 1},
		{"group not listed", true, true, true, "settings_chat_not_set_up", 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withChatProviders(t, tc.enabled, tc.anthropic, tc.google)
			env := settingsChatEnv(t)
			if tc.name == "group not listed" {
				chatSwap(t, &config.AppConfig.ChatAllowedGroups, []int64{env.chat.Id - 1})
			}
			owner := env.newOwner(env.chat)
			msgID := settingsChatOpenPrivate(t, env, owner)
			text, keyboard := env.lastEdit(owner.Id, msgID)
			if !strings.Contains(text, "🚫 "+staffMarker(tc.wantLine)) {
				t.Errorf("the page %q lacks the %s line", text, tc.wantLine)
			}
			providers, toggles := 0, 0
			for _, button := range settingsAllButtons(keyboard) {
				f := settingsButtonFields(t, button)
				if f["t"] == settingsChatControlProvider {
					providers++
				}
				if f["t"] == settingsChatControlSwitch {
					toggles++
				}
			}
			if providers != tc.providerButtons || toggles != tc.wantToggle {
				t.Errorf("provider buttons %d, toggles %d, want %d and %d", providers, toggles, tc.providerButtons, tc.wantToggle)
			}

			// A forged On is refused with the reason and writes nothing.
			env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlSwitch, "v", "1"))
			if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker(tc.wantLine)) {
				t.Errorf("a forged On answered %q (alert %v), want %s", answer, alert, tc.wantLine)
			}
			if !tc.anthropic {
				env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "st", "p", settingsPageChat, "t", settingsChatControlProvider, "v", "a"))
				if _, alert := env.lastAnswer(); !alert {
					t.Error("a forged Anthropic press was not refused")
				}
			}
			if settingsChatRows(t, env.chat.Id) != 0 {
				t.Fatal("a refused press wrote a row")
			}
		})
	}

	t.Run("Featherless without explicit model is not offered and refused", func(t *testing.T) {
		withChatProviders(t, true, false, false)
		withChatFeatherless(t, "chat-test-featherless-value", "")
		env := settingsChatEnv(t)
		owner := env.newOwner(env.chat)
		msgID := settingsChatOpenPrivate(t, env, owner)
		text, keyboard := env.lastEdit(owner.Id, msgID)
		if !strings.Contains(text, "🚫 "+staffMarker("settings_chat_not_set_up")) {
			t.Errorf("the page %q lacks settings_chat_not_set_up", text)
		}
		if _, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["t"] == settingsChatControlProvider && f["v"] == "f" }); ok {
			t.Error("Featherless button offered without CHAT_FEATHERLESS_MODEL")
		}
		env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "st", "p", settingsPageChat, "t", settingsChatControlProvider, "v", "f"))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_chat_not_set_up")) {
			t.Errorf("forged Featherless press answered %q (alert %v)", answer, alert)
		}
		if settingsChatRows(t, env.chat.Id) != 0 {
			t.Fatal("a refused press wrote a row")
		}
	})

	t.Run("stored on with nothing configured can still be turned off", func(t *testing.T) {
		withChatProviders(t, false, false, false)
		env := settingsChatEnv(t)
		owner := env.newOwner(env.chat)
		if err := chatconv.SetEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		msgID := settingsChatOpenPrivate(t, env, owner)
		_, keyboard := env.lastEdit(owner.Id, msgID)
		off, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["t"] == settingsChatControlSwitch && f["v"] == "0" })
		if !ok {
			t.Fatal("no Off toggle while stored on")
		}
		env.pressRaw(settingsPrivateChat(owner), owner, msgID, off.CallbackData)
		if settingsChatStored(t, env.chat.Id).Enabled {
			t.Fatal("Off did not write")
		}
	})
}

// TestSettingsDriftChat proves the page draws what the repository stores, written by anything,
// and that opening Main and the page creates no row.
func TestSettingsDriftChat(t *testing.T) {
	withChatProviders(t, true, true, true)
	env := settingsChatEnv(t)
	owner := env.newOwner(env.chat)
	msgID := settingsChatOpenPrivate(t, env, owner)
	if settingsChatRows(t, env.chat.Id) != 0 {
		t.Fatal("opening Main and the page created a row")
	}
	ctx := context.Background()
	if err := chatconv.SetProvider(ctx, env.chat.Id, chatconv.ProviderGoogle, 1); err != nil {
		t.Fatal(err)
	}
	if err := chatconv.SetAudience(ctx, env.chat.Id, chatconv.AudienceAdminsApproved, 1); err != nil {
		t.Fatal(err)
	}
	if err := chatconv.SetLogEnabled(ctx, env.chat.Id, true, 1); err != nil {
		t.Fatal(err)
	}
	env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "op", "p", settingsPageChat))
	text, keyboard := env.lastEdit(owner.Id, msgID)
	if logOff, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["t"] == settingsChatControlLog }); !ok || settingsButtonFields(t, logOff)["v"] != "0" {
		t.Errorf("a log stored on is not drawn with an Off toggle: %+v", logOff)
	}
	if !strings.Contains(text, "Google (Gemini)") || !strings.Contains(text, staffMarker("settings_chat_audience_admins")) {
		t.Errorf("the page %q does not draw the stored provider and audience", text)
	}
	selected, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["t"] == settingsChatControlProvider && f["v"] == "g" })
	if !ok || !strings.HasPrefix(selected.Text, settingsSelectedPrefix) {
		t.Errorf("the stored provider is not marked: %+v", selected)
	}
	if err := chatconv.SetJudgeTo(ctx, env.chat.Id, chatconv.JudgeToStaff, 1); err != nil {
		t.Fatal(err)
	}
	env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "op", "p", settingsPageChat))
	text, keyboard = env.lastEdit(owner.Id, msgID)
	if !strings.Contains(text, staffMarker("settings_chat_judge_line")) || !strings.Contains(text, staffMarker("settings_btn_chat_judge_staff")) {
		t.Errorf("the page %q does not draw the stored judge destination", text)
	}
	if staffButton, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["t"] == settingsChatControlJudge && f["v"] == "s" }); !ok || !strings.HasPrefix(staffButton.Text, settingsSelectedPrefix) {
		t.Errorf("the stored judge destination is not marked: %+v", staffButton)
	}
}

// TestSettingsChatJudge drives the /judge destination choice: the owner's three presses store each
// value, a press of the stored value writes nothing, and a group menu, a forged value, an
// administrator and a member are refused with nothing written.
func TestSettingsChatJudge(t *testing.T) {
	withChatProviders(t, true, true, true)
	env := settingsChatEnv(t)
	owner := env.newOwner(env.chat)
	private := settingsPrivateChat(owner)
	msgID := settingsChatOpenPrivate(t, env, owner)
	text, keyboard := env.lastEdit(owner.Id, msgID)
	if !strings.Contains(text, staffMarker("settings_chat_judge_line")) {
		t.Fatalf("the page %q has no judge line", text)
	}
	group, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["t"] == settingsChatControlJudge && f["v"] == "g" })
	if !ok || !strings.HasPrefix(group.Text, settingsSelectedPrefix) {
		t.Fatalf("the group destination is not drawn as stored: %+v", keyboard)
	}
	for _, want := range []struct {
		code string
		to   int
	}{{"p", chatconv.JudgeToPrivate}, {"s", chatconv.JudgeToStaff}, {"g", chatconv.JudgeToGroup}} {
		_, keyboard = env.lastEdit(owner.Id, msgID)
		button, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["t"] == settingsChatControlJudge && f["v"] == want.code })
		if !ok || settingsButtonFields(t, button)["a"] != "st" {
			t.Fatalf("no st button for %s: %+v", want.code, keyboard)
		}
		env.pressRaw(private, owner, msgID, button.CallbackData)
		if got := settingsChatStored(t, env.chat.Id); got.JudgeTo != want.to || got.Enabled || got.LogEnabled {
			t.Fatalf("after %s: %+v", want.code, got)
		}
		_, keyboard = env.lastEdit(owner.Id, msgID)
		if marked, _ := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["t"] == settingsChatControlJudge && f["v"] == want.code }); !strings.HasPrefix(marked.Text, settingsSelectedPrefix) {
			t.Errorf("after %s the stored destination is not marked", want.code)
		}
	}

	lookups := func() int { return len(env.fake.callsFor("getChatMember")) }
	before := lookups()
	for _, fields := range []map[string]string{
		env.privateFields(env.chat.Id, "a", "st", "p", settingsPageChat, "t", settingsChatControlJudge, "v", "x"),
		env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlJudge, "v", "s"),
	} {
		env.pressPrivate(owner, msgID, fields)
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
			t.Errorf("a forged press %v answered %q (alert %v)", fields, answer, alert)
		}
	}
	if n := lookups() - before; n != 0 {
		t.Errorf("forged presses made %d member lookups, want none (refused in step 1)", n)
	}
	// A group menu's press is refused like every control of the page: the invalid-request alert,
	// nothing written.
	groupMsg := env.openMenu(owner)
	env.press(owner, groupMsg, env.groupFields(owner, "a", "st", "p", settingsPageChat, "t", settingsChatControlJudge, "v", "s"))
	if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
		t.Errorf("a group press answered %q (alert %v)", answer, alert)
	}

	env.setAdminsAllowed(env.chat.Id, true)
	env.pressPrivate(env.admin, 77, env.privateFields(env.chat.Id, "a", "st", "p", settingsPageChat, "t", settingsChatControlJudge, "v", "s"))
	if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_access_owner_only")) {
		t.Errorf("an administrator's press answered %q (alert %v)", answer, alert)
	}
	member := gotgbot.User{Id: uniqueLinkOwnerID() + 8_000_000, FirstName: "Member"}
	env.fake.setMember(env.chat.Id, member.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
	env.pressPrivate(member, 79, env.privateFields(env.chat.Id, "a", "st", "p", settingsPageChat, "t", settingsChatControlJudge, "v", "s"))
	if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_not_admin")) {
		t.Errorf("a member's press answered %q (alert %v)", answer, alert)
	}
	if got := settingsChatStored(t, env.chat.Id); got.JudgeTo != chatconv.JudgeToGroup {
		t.Fatalf("a refused press changed the destination: %+v", got)
	}
}

func TestSettingsChatCallbackBytes(t *testing.T) {
	withChatProviders(t, true, true, true)
	withChatFeatherless(t, "chat-test-featherless-value", "Qwen/Qwen3-32B")
	tr := i18n.MustNewTranslator("en")
	view := settingsView{Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1001234567890", GroupID: -1001234567890, GroupTitle: "G", OpenerName: "N", Owner: true}
	screens := map[string]settingsScreen{"card": renderSettingsChatCard(view, chatconv.ProviderGoogle)}
	for _, on := range []bool{false, true} {
		for _, provider := range chatProviders {
			for _, to := range []int{chatconv.JudgeToGroup, chatconv.JudgeToPrivate, chatconv.JudgeToStaff} {
				stored := chatconv.Settings{Enabled: on, Provider: provider, Audience: 1, LogEnabled: on, JudgeTo: to}
				screens[fmt.Sprintf("page %t %s %d", on, provider, to)] = renderSettingsChat(view, stored, "")
			}
		}
	}
	for label, screen := range screens {
		if screen.Omitted != 0 {
			t.Errorf("%s omitted %d buttons", label, screen.Omitted)
		}
		for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
			if n := len(button.CallbackData); n < 1 || n > 64 {
				t.Errorf("%s button %q has %d bytes", label, button.Text, n)
			}
		}
	}
}

func TestSettingsChatPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	title := strings.Repeat("&<ж😀", 16)
	// Every stored state (three providers, every Conversations, Message log and Memories mask, both audiences
	// and every /judge destination) under every server setup the page draws differently: all providers set
	// up, the stored provider missing (its 🚫 line) and none set up (the other 🚫 line). Review WR-04.
	setups := []struct {
		name                  string
		anthropic, google, fl bool
		stored                []string
	}{
		{"all providers", true, true, true, chatProviders},
		// Anthropic's name is the longest, so a missing stored provider and no provider at all are measured with it.
		{"stored provider missing", false, true, true, []string{chatconv.ProviderAnthropic}},
		{"none set up", false, false, false, []string{chatconv.ProviderAnthropic}},
	}
	for _, setup := range setups {
		t.Run(setup.name, func(t *testing.T) {
			withChatProviders(t, true, setup.anthropic, setup.google)
			if setup.fl {
				withChatFeatherless(t, "chat-test-featherless-value", "test-owner/test-model")
			}
			for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
				tr := i18n.MustNewTranslator(code)
				notice := settingsNoticeWarn(settingsText(tr, "common_settings_save_failed"))
				view := settingsView{Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1001234567890", GroupID: -1001234567890, GroupTitle: title, OpenerName: "N", Owner: true}
				worst, worstState := 0, ""
				for _, provider := range setup.stored {
					screens := map[string]settingsScreen{provider + " card": renderSettingsChatCard(view, provider)}
					for mask := 0; mask < 8; mask++ {
						for _, audience := range []int{chatconv.AudienceEveryone, chatconv.AudienceAdminsApproved, chatconv.AudienceAdminsOnly, chatconv.AudienceOwnerOnly} {
							for _, to := range []int{chatconv.JudgeToGroup, chatconv.JudgeToPrivate, chatconv.JudgeToStaff} {
								stored := chatconv.Settings{
									Enabled: mask&1 != 0, LogEnabled: mask&2 != 0, MemoriesEnabled: mask&4 != 0,
									Provider: provider, Audience: audience, JudgeTo: to,
								}
								label := fmt.Sprintf("%s on=%t log=%t memories=%t audience=%d judge=%d", provider, stored.Enabled, stored.LogEnabled, stored.MemoriesEnabled, audience, to)
								stored.TrustLevel = audience % 2
								screens[label] = renderSettingsChat(view, stored, notice)
							}
						}
					}
					for label, screen := range screens {
						if rows := len(screen.Keyboard.InlineKeyboard); rows > 8 {
							t.Errorf("%s %s: the page has %d rows, want at most 8", code, label, rows)
						}
						if got := panelUTF16Len(screen.Text); got > worst {
							worst, worstState = got, label
						}
						for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
							if n := utf8.RuneCountInString(button.Text); n == 0 || n > 40 {
								t.Errorf("%s %s: button %q is %d code points", code, label, button.Text, n)
							}
						}
					}
				}
				if worst > 3800 {
					t.Errorf("%s: the longest screen is %d UTF-16 units (%s), want at most 3800", code, worst, worstState)
				}
			}
		})
	}
}

// TestSettingsChatLog drives the Message log switch: one tap On, one tap Off that deletes the stored
// log, forged and refused presses, and the provider check.
func TestSettingsChatLog(t *testing.T) {
	withChatProviders(t, true, true, true)

	t.Run("owner flow: one tap on, one tap off that deletes the log", func(t *testing.T) {
		env := settingsChatEnv(t)
		mr, _ := withChatRedis(t)
		owner := env.newOwner(env.chat)
		private := settingsPrivateChat(owner)
		msgID := settingsChatOpenPrivate(t, env, owner)
		text, keyboard := env.lastEdit(owner.Id, msgID)
		for _, want := range []string{"settings_chat_log_status", "settings_chat_log_notice"} {
			if !strings.Contains(text, staffMarker(want)) {
				t.Fatalf("the page %q lacks %s", text, want)
			}
		}
		if !strings.Contains(text, "Anthropic (Claude)") {
			t.Errorf("the page does not name the provider: %q", text)
		}
		if settingsChatRows(t, env.chat.Id) != 0 {
			t.Fatal("opening the page created a row")
		}
		on, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == "tg" && f["t"] == settingsChatControlLog })
		if !ok || settingsButtonFields(t, on)["v"] != "1" {
			t.Fatalf("no log toggle with v=1: %+v", keyboard)
		}
		env.pressRaw(private, owner, msgID, on.CallbackData)
		if got := settingsChatStored(t, env.chat.Id); !got.LogEnabled || got.Enabled {
			t.Fatalf("one tap stored %+v, want the log on and conversations untouched", got)
		}
		_ = mr.Set(chatLogKey(env.chat.Id), "ring")
		_, keyboard = env.lastEdit(owner.Id, msgID)
		off, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == "tg" && f["t"] == settingsChatControlLog })
		if !ok || settingsButtonFields(t, off)["v"] != "0" {
			t.Fatal("the on toggle does not send v=0")
		}
		// A press of the stored value writes nothing and keeps the log.
		env.pressRaw(private, owner, msgID, on.CallbackData)
		if !mr.Exists(chatLogKey(env.chat.Id)) {
			t.Error("a press of the stored value deleted the log")
		}
		env.pressRaw(private, owner, msgID, off.CallbackData)
		if settingsChatStored(t, env.chat.Id).LogEnabled {
			t.Fatal("one tap did not turn the log off")
		}
		if mr.Exists(chatLogKey(env.chat.Id)) {
			t.Error("Off left the stored log behind")
		}
	})

	t.Run("a group menu, an administrator and a plain press are refused and write nothing", func(t *testing.T) {
		env := settingsChatEnv(t)
		owner := env.newOwner(env.chat)
		env.setAdminsAllowed(env.chat.Id, true)
		msgID := env.openMenu(owner)
		env.press(owner, msgID, env.groupFields(owner, "a", "tg", "p", settingsPageChat, "t", settingsChatControlLog, "v", "1"))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
			t.Errorf("a group press answered %q (alert %v)", answer, alert)
		}
		env.pressPrivate(env.admin, 77, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlLog, "v", "1"))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_access_owner_only")) {
			t.Errorf("an administrator's press answered %q (alert %v)", answer, alert)
		}
		env.pressPrivate(owner, 78, env.privateFields(env.chat.Id, "a", "st", "p", settingsPageChat, "t", settingsChatControlLog, "v", "1"))
		if _, alert := env.lastAnswer(); !alert {
			t.Error("an st press of the toggle was not refused")
		}
		if settingsChatRows(t, env.chat.Id) != 0 {
			t.Fatal("a refused press wrote a row")
		}
	})

	t.Run("a stored provider the server cannot run refuses On but not Off", func(t *testing.T) {
		withChatProviders(t, true, false, true)
		env := settingsChatEnv(t)
		mr, _ := withChatRedis(t)
		owner := env.newOwner(env.chat)
		msgID := settingsChatOpenPrivate(t, env, owner)
		env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlLog, "v", "1"))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_chat_provider_missing")) {
			t.Errorf("a forged On answered %q (alert %v)", answer, alert)
		}
		if settingsChatRows(t, env.chat.Id) != 0 {
			t.Fatal("a refused On wrote a row")
		}
		if err := chatconv.SetLogEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		_ = mr.Set(chatLogKey(env.chat.Id), "ring")
		env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlLog, "v", "0"))
		if settingsChatStored(t, env.chat.Id).LogEnabled || mr.Exists(chatLogKey(env.chat.Id)) {
			t.Fatal("Off did not turn the log off and delete it")
		}
	})

	t.Run("presence shortcut row opens page pr in private", func(t *testing.T) {
		withChatProviders(t, true, true, true)
		env := settingsChatEnv(t)
		owner := env.newOwner(env.chat)
		private := settingsPrivateChat(owner)
		msgID := settingsChatOpenPrivate(t, env, owner)
		_, keyboard := env.lastEdit(owner.Id, msgID)
		shortcut, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool {
			return f["a"] == settingsActOpen && f["p"] == settingsPagePresence
		})
		if !ok {
			t.Fatalf("Conversations page p lacks a=op&p=pr shortcut button: %+v", keyboard)
		}
		if !strings.Contains(shortcut.Text, staffMarker("settings_btn_chat_presence")) {
			t.Errorf("shortcut label = %q, want settings_btn_chat_presence", shortcut.Text)
		}
		env.pressRaw(private, owner, msgID, shortcut.CallbackData)
		text, _ := env.lastEdit(owner.Id, msgID)
		if !strings.Contains(text, staffMarker("settings_page_presence")) || !strings.Contains(text, staffMarker("settings_pr_intro")) {
			t.Errorf("clicking Presence shortcut drew:\n%s\nwant Presence page pr", text)
		}
	})
}

func TestSettingsChatRecallSwitch(t *testing.T) {
	withChatProviders(t, true, true, true)

	t.Run("prerequisites refuse On and off deletes the chunks", func(t *testing.T) {
		env := settingsChatEnv(t)
		t.Cleanup(func() { _ = recall.DeleteChat(context.Background(), env.chat.Id) })
		owner := env.newOwner(env.chat)
		msgID := settingsChatOpenPrivate(t, env, owner)
		text, _ := env.lastEdit(owner.Id, msgID)
		for _, want := range []string{"settings_chat_recall_status", "settings_chat_recall_notice"} {
			if !strings.Contains(text, staffMarker(want)) {
				t.Fatalf("the page %q lacks %s", text, want)
			}
		}
		press := func(v string) {
			env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlRecall, "v", v))
		}
		// Conversations off: On is refused and writes nothing.
		press("1")
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_chat_need_conversations")) {
			t.Fatalf("On without conversations answered %q (alert %v)", answer, alert)
		}
		if settingsChatStored(t, env.chat.Id).RecallEnabled {
			t.Fatal("a refused On stored recall on")
		}
		if err := chatconv.SetEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		press("1")
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_chat_need_log")) {
			t.Fatalf("On without the log answered %q (alert %v)", answer, alert)
		}
		if settingsChatStored(t, env.chat.Id).RecallEnabled {
			t.Fatal("a refused On stored recall on")
		}
		if err := chatconv.SetLogEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		press("1")
		if got := settingsChatStored(t, env.chat.Id); !got.RecallEnabled {
			t.Fatalf("On stored %+v, want recall on", got)
		}
		if _, _, err := recall.Insert(context.Background(), env.chat.Id, recall.Chunk{
			FirstMsgID: 10, LastMsgID: 10, MsgIDs: []int64{10}, UserIDs: []int64{7}, Text: "Alice: hi",
		}); err != nil {
			t.Fatal(err)
		}
		press("0")
		if settingsChatStored(t, env.chat.Id).RecallEnabled {
			t.Fatal("Off did not turn recall off")
		}
		if got, _ := recall.Candidates(context.Background(), env.chat.Id, 10); len(got) != 0 {
			t.Fatalf("Off left chunks behind: %+v", got)
		}
	})

	t.Run("a failed chunk delete redraws with the save-failed notice", func(t *testing.T) {
		env := settingsChatEnv(t)
		owner := env.newOwner(env.chat)
		msgID := settingsChatOpenPrivate(t, env, owner)
		if err := chatconv.SetEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		if err := chatconv.SetLogEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		if err := chatconv.SetRecallEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		chatSwap(t, &chatRecallDeleteChat, func(context.Context, int64) error {
			return fmt.Errorf("db down")
		})
		env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlRecall, "v", "0"))
		text, _ := env.lastEdit(owner.Id, msgID)
		if !strings.Contains(text, staffMarker("common_settings_save_failed")) {
			t.Errorf("failed Off drew:\n%s\nwant the save-failed notice", text)
		}
	})

	t.Run("no Gemini key refuses On, shows why, and off still works", func(t *testing.T) {
		withChatProviders(t, true, true, false)
		env := settingsChatEnv(t)
		owner := env.newOwner(env.chat)
		if err := chatconv.SetEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		if err := chatconv.SetLogEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		if err := chatconv.SetRecallEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		msgID := settingsChatOpenPrivate(t, env, owner)
		text, _ := env.lastEdit(owner.Id, msgID)
		if !strings.Contains(text, staffMarker("settings_chat_recall_no_key")) {
			t.Fatalf("the page does not show the no-key line:\n%s", text)
		}
		env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlRecall, "v", "1"))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_chat_recall_no_key")) {
			t.Fatalf("On without a key answered %q (alert %v)", answer, alert)
		}
		env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlRecall, "v", "0"))
		if settingsChatStored(t, env.chat.Id).RecallEnabled {
			t.Fatal("Off without a key did not turn recall off")
		}
	})

	t.Run("a group menu, an administrator, an st press and v=2 are refused", func(t *testing.T) {
		env := settingsChatEnv(t)
		owner := env.newOwner(env.chat)
		env.setAdminsAllowed(env.chat.Id, true)
		if err := chatconv.SetEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		if err := chatconv.SetLogEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		msgID := env.openMenu(owner)
		env.press(owner, msgID, env.groupFields(owner, "a", "tg", "p", settingsPageChat, "t", settingsChatControlRecall, "v", "1"))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
			t.Errorf("a group press answered %q (alert %v)", answer, alert)
		}
		env.pressPrivate(env.admin, 77, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlRecall, "v", "1"))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_access_owner_only")) {
			t.Errorf("an administrator's press answered %q (alert %v)", answer, alert)
		}
		env.pressPrivate(owner, 78, env.privateFields(env.chat.Id, "a", "st", "p", settingsPageChat, "t", settingsChatControlRecall, "v", "1"))
		if _, alert := env.lastAnswer(); !alert {
			t.Error("an st press of the toggle was not refused")
		}
		env.pressPrivate(owner, 79, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlRecall, "v", "2"))
		if _, alert := env.lastAnswer(); !alert {
			t.Error("a v=2 press of the toggle was not refused")
		}
		if settingsChatStored(t, env.chat.Id).RecallEnabled {
			t.Fatal("a refused press turned recall on")
		}
	})
}

func TestSettingsChatCaptionsSwitch(t *testing.T) {
	withChatProviders(t, true, true, true)
	press := func(t *testing.T, env *settingsEnv, owner gotgbot.User, msgID int64, v string) {
		t.Helper()
		env.pressPrivate(owner, msgID, env.privateFields(env.chat.Id, "a", "tg", "p", settingsPageChat, "t", settingsChatControlCaptions, "v", v))
	}

	t.Run("prerequisites refuse On, then one tap on and off", func(t *testing.T) {
		env := settingsChatEnv(t)
		owner := env.newOwner(env.chat)
		msgID := settingsChatOpenPrivate(t, env, owner)
		text, _ := env.lastEdit(owner.Id, msgID)
		for _, want := range []string{"settings_chat_captions_notice"} {
			if !strings.Contains(text, staffMarker(want)) {
				t.Fatalf("the page %q lacks %s", text, want)
			}
		}
		press(t, env, owner, msgID, "1")
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_chat_need_conversations")) {
			t.Fatalf("On without conversations answered %q (alert %v)", answer, alert)
		}
		if err := chatconv.SetEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		press(t, env, owner, msgID, "1")
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_chat_need_log")) {
			t.Fatalf("On without the log answered %q (alert %v)", answer, alert)
		}
		if err := chatconv.SetLogEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		press(t, env, owner, msgID, "1")
		if got := settingsChatStored(t, env.chat.Id); !got.CaptionsEnabled {
			t.Fatalf("On stored %+v, want captions on", got)
		}
		press(t, env, owner, msgID, "0")
		if settingsChatStored(t, env.chat.Id).CaptionsEnabled {
			t.Fatal("Off did not turn captions off")
		}
	})

	t.Run("a stored provider the server cannot run refuses On but not Off", func(t *testing.T) {
		withChatProviders(t, true, false, true)
		env := settingsChatEnv(t)
		owner := env.newOwner(env.chat)
		if err := chatconv.SetEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		if err := chatconv.SetLogEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		msgID := settingsChatOpenPrivate(t, env, owner)
		press(t, env, owner, msgID, "1")
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_chat_provider_missing")) {
			t.Fatalf("On without a runnable provider answered %q (alert %v)", answer, alert)
		}
		if settingsChatStored(t, env.chat.Id).CaptionsEnabled {
			t.Fatal("a refused On stored captions on")
		}
		if err := chatconv.SetCaptionsEnabled(context.Background(), env.chat.Id, true, owner.Id); err != nil {
			t.Fatal(err)
		}
		press(t, env, owner, msgID, "0")
		if settingsChatStored(t, env.chat.Id).CaptionsEnabled {
			t.Fatal("Off without a runnable provider did not turn captions off")
		}
	})
}

func TestSettingsChatRows(t *testing.T) {
	withChatProviders(t, true, true, true)
	withChatFeatherless(t, "chat-test-featherless-value", "Qwen/Qwen3-32B")
	env := settingsChatEnv(t)
	owner := env.newOwner(env.chat)
	msgID := settingsChatOpenPrivate(t, env, owner)
	_, keyboard := env.lastEdit(owner.Id, msgID)
	if len(keyboard) > 8 {
		t.Fatalf("the page has %d rows with all providers configured, want at most 8", len(keyboard))
	}
	rowWith := func(match func(map[string]string) bool) []gotgbot.InlineKeyboardButton {
		t.Helper()
		for _, row := range keyboard {
			for _, b := range row {
				if match(settingsButtonFields(t, b)) {
					return row
				}
			}
		}
		return nil
	}
	hasControl := func(row []gotgbot.InlineKeyboardButton, control string) bool {
		for _, b := range row {
			if settingsButtonFields(t, b)["t"] == control {
				return true
			}
		}
		return false
	}
	logRow := rowWith(func(f map[string]string) bool { return f["t"] == settingsChatControlLog })
	if len(logRow) != 2 || !hasControl(logRow, settingsChatControlRecall) {
		t.Errorf("log row = %+v, want the [Log | Recall] pair", logRow)
	}
	memoryRow := rowWith(func(f map[string]string) bool { return f["t"] == settingsChatControlMemory })
	if len(memoryRow) != 2 || !hasControl(memoryRow, settingsChatControlCaptions) {
		t.Errorf("memory row = %+v, want the [Memory | Pictures] pair", memoryRow)
	}
	authorityRow := rowWith(func(f map[string]string) bool { return f["a"] == settingsActChatAuthority })
	foundPresence := false
	for _, b := range authorityRow {
		f := settingsButtonFields(t, b)
		if f["a"] == settingsActOpen && f["p"] == settingsPagePresence {
			foundPresence = true
		}
	}
	if len(authorityRow) != 2 || !foundPresence {
		t.Errorf("authority row = %+v, want [Access & trust | Presence]", authorityRow)
	}
	for _, b := range settingsAllButtons(keyboard) {
		if len(b.CallbackData) > 64 {
			t.Errorf("callback %q is %d bytes, want at most 64", b.CallbackData, len(b.CallbackData))
		}
	}
}
