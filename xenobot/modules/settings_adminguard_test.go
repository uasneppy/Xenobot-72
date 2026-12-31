//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/adminguard"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

const settingsAGMsgID = 8383

func (e *guardEnv) pageBy(from gotgbot.User, kv ...string) {
	e.t.Helper()
	data := encodeCallbackData(settingsCallbackNamespace, e.privateFields(e.chat.Id, kv...))
	e.pressData(from, data)
}

// pressData presses a button of from's private menu that carries data.
func (e *guardEnv) pressData(from gotgbot.User, data string) {
	e.t.Helper()
	markup := &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{{Text: "x", CallbackData: data}}}}
	e.pressMarkup(from, settingsPrivateChat(from), settingsAGMsgID, markup, data)
}

func (e *guardEnv) openAG(from gotgbot.User) (string, [][]gotgbot.InlineKeyboardButton) {
	e.t.Helper()
	e.pageBy(from, "a", settingsActOpen, "p", settingsPageAdminGuard)
	return e.lastEdit(from.Id, settingsAGMsgID)
}

func (e *guardEnv) guardStored() bool {
	e.t.Helper()
	s, err := adminguard.GetFresh(context.Background(), e.chat.Id)
	if err != nil {
		e.t.Fatal(err)
	}
	return s.Enabled
}

func (e *guardEnv) wantAlert(key string) {
	e.t.Helper()
	if answer, alert := e.lastAnswer(); !alert || !strings.Contains(answer, staffMarker(key)) {
		e.t.Errorf("answer = %q (alert %v), want %s", answer, alert, key)
	}
}

func newSettingsAGEnv(t *testing.T) *guardEnv {
	t.Helper()
	env := newGuardEnv(t)
	env.setGuard(env.chat.Id, false)
	return env
}

func TestSettingsAdminGuardOpens(t *testing.T) {
	env := newSettingsAGEnv(t)
	env.pageBy(env.owner, "a", settingsActOpen, "p", settingsPageProtection)
	text, keyboard := env.lastEdit(env.owner.Id, settingsAGMsgID)
	if !strings.Contains(text, staffMarker("settings_page_adminguard")) {
		t.Errorf("the Protection page has no admin guard line: %q", text)
	}
	button, ok := settingsPageButton(t, keyboard, settingsPageAdminGuard)
	if !ok {
		t.Fatalf("no button to the page: %+v", keyboard)
	}
	env.pressData(env.owner, button.CallbackData)
	text, keyboard = env.lastEdit(env.owner.Id, settingsAGMsgID)
	for _, key := range []string{"settings_ag_intro", "settings_ag_limits", "common_status_off"} {
		if !strings.Contains(text, staffMarker(key)) {
			t.Errorf("text %q lacks %s", text, key)
		}
	}
	if got := settingsNCWidths(keyboard); !slices.Equal(got, []int{1, 2}) {
		t.Errorf("rows = %v", got)
	}
	back := settingsButtonFields(t, keyboard[1][0])
	if back["a"] != settingsActOpen || back["p"] != settingsPageProtection {
		t.Errorf("Back = %v", back)
	}
	for _, entry := range settingsMainEntries(env.bot, i18n.MustNewTranslator("en"), &env.chat, true, true) {
		if entry.Key == settingsPageAdminGuard {
			t.Error("the page is on Main")
		}
	}
}

func TestSettingsAdminGuardSwitch(t *testing.T) {
	env := newSettingsAGEnv(t)
	env.pageBy(env.admin, "a", settingsActToggle, "p", settingsPageAdminGuard, "t", settingsAGSwitchKey, "v", "1")
	env.wantAlert("settings_access_owner_only")
	if env.guardStored() {
		t.Fatal("an administrator turned it on")
	}
	env.pageBy(env.owner, "a", settingsActToggle, "p", settingsPageAdminGuard, "t", settingsAGSwitchKey, "v", "1")
	if !env.guardStored() {
		t.Fatal("not turned on")
	}
	if text, _ := env.lastEdit(env.owner.Id, settingsAGMsgID); !strings.Contains(text, staffMarker("common_status_on")) {
		t.Errorf("text = %q", text)
	}
	if on := protectionGuardOn(t, env.chat.Id); !on {
		t.Error("the Protection page does not count it as on")
	}
	env.pause(env.admin.Id)
	env.pageBy(env.admin, "a", settingsActToggle, "p", settingsPageAdminGuard, "t", settingsAGSwitchKey, "v", "0")
	if !env.guardStored() {
		t.Fatal("an administrator turned it off")
	}
	env.pageBy(env.owner, "a", settingsActToggle, "p", settingsPageAdminGuard, "t", settingsAGSwitchKey, "v", "0")
	if env.guardStored() || env.paused(env.admin.Id) {
		t.Error("off keeps the switch or a pause")
	}
}

func protectionGuardOn(t *testing.T, chatID int64) bool {
	t.Helper()
	s, err := readProtection(context.Background(), chatID)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range protectionParts {
		if part.Page == settingsPageAdminGuard {
			return part.On(s)
		}
	}
	t.Fatal("no admin guard part")
	return false
}

func TestSettingsAdminGuardPauses(t *testing.T) {
	env := newSettingsAGEnv(t)
	env.setGuard(env.chat.Id, true)
	ids := guardPeople(7)
	for _, id := range ids {
		env.pause(id)
	}
	text, keyboard := env.openAG(env.owner)
	if !strings.Contains(text, staffMarker("settings_ag_paused")) || !strings.Contains(text, staffMarker("settings_ag_more")+" 2") {
		t.Errorf("text = %q", text)
	}
	if got := settingsNCWidths(keyboard); !slices.Equal(got, []int{1, 1, 1, 1, 1, 1, 2}) {
		t.Fatalf("rows = %v", got)
	}
	first := keyboard[1][0]
	fields := settingsButtonFields(t, first)
	if fields["a"] != settingsActAGUnpause {
		t.Fatalf("button = %v", fields)
	}
	id, err := strconv.ParseInt(fields["r"], 10, 64)
	if err != nil || !slices.Contains(ids, id) {
		t.Fatalf("r = %q", fields["r"])
	}
	env.pageBy(env.admin, "a", settingsActAGUnpause, "r", fields["r"])
	env.wantAlert("settings_access_owner_only")
	if !env.paused(id) {
		t.Fatal("an administrator ended a pause")
	}
	env.pressData(env.owner, first.CallbackData)
	if env.paused(id) {
		t.Error("the pause stayed")
	}
	if text, _ = env.lastEdit(env.owner.Id, settingsAGMsgID); !strings.Contains(text, staffMarker("settings_ag_unpaused")) {
		t.Errorf("text = %q", text)
	}
	env.pressData(env.owner, first.CallbackData)
	if text, _ = env.lastEdit(env.owner.Id, settingsAGMsgID); !strings.Contains(text, staffMarker("settings_ag_already")) {
		t.Errorf("a second press: %q", text)
	}
}

func TestSettingsAdminGuardForged(t *testing.T) {
	env := newSettingsAGEnv(t)
	env.setGuard(env.chat.Id, true)
	env.pause(env.admin.Id)
	id := strconv.FormatInt(env.admin.Id, 10)
	for name, kv := range map[string][]string{
		"no user":       {"a", settingsActAGUnpause},
		"a sign":        {"a", settingsActAGUnpause, "r", "-" + id},
		"too long":      {"a", settingsActAGUnpause, "r", strings.Repeat("1", 18)},
		"zero":          {"a", settingsActAGUnpause, "r", "0"},
		"an extra":      {"a", settingsActAGUnpause, "r", id, "z", "1"},
		"st on the one": {"a", settingsActSet, "p", settingsPageAdminGuard, "t", settingsAGSwitchKey, "v", "0"},
		"v=2":           {"a", settingsActToggle, "p", settingsPageAdminGuard, "t", settingsAGSwitchKey, "v", "2"},
	} {
		env.pageBy(env.owner, kv...)
		if answer, _ := env.lastAnswer(); !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
			t.Errorf("%s: answer = %q", name, answer)
		}
	}
	if !env.guardStored() || !env.paused(env.admin.Id) {
		t.Error("a refused press wrote")
	}
}

func TestSettingsAdminGuardStaffGroup(t *testing.T) {
	env := newSettingsAGEnv(t)
	mreqSwap(t, &settingsProtStaffLookup, func(int64) (*models.StaffGroup, error) { return nil, errors.New("boom") })
	for _, kv := range [][]string{
		{"a", settingsActOpen, "p", settingsPageAdminGuard},
		{"a", settingsActToggle, "p", settingsPageAdminGuard, "t", settingsAGSwitchKey, "v", "1"},
	} {
		env.pageBy(env.owner, kv...)
		env.wantAlert("common_callback_invalid_request")
	}
	if env.guardStored() {
		t.Error("a refused press wrote")
	}
}

func TestSettingsAdminGuardPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		var pauses []settingsAGPause
		for i := range settingsAGListed {
			pauses = append(pauses, settingsAGPause{UserID: 99_999_999_999_999_990 + int64(i), Name: strings.Repeat("Ш", 64)})
		}
		notice := settingsNoticeWarn(settingsText(tr, "common_settings_save_failed"))
		for _, variant := range settingsWarnsViews(tr, strings.Repeat("&", 64)) {
			for _, on := range []bool{false, true} {
				variant.view.Owner = on // the owner's view has the buttons, anybody else's the count
				screen := renderSettingsAdminGuard(variant.view, on, pauses, 99999, notice)
				label := fmt.Sprintf("%s %s %v", code, variant.name, on)
				if units := panelUTF16Len(screen.Text); units > 3800 || units == 0 {
					t.Errorf("%s is %d UTF-16 units", label, units)
				}
				if screen.Omitted != 0 || strings.Contains(screen.Text, "{") || strings.Contains(screen.Text, "%!") {
					t.Errorf("%s: omitted %d, text %q", label, screen.Omitted, screen.Text)
				}
				for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
					if n := utf8.RuneCountInString(button.Text); n == 0 || n > 40 || len(button.CallbackData) > 64 || strings.Contains(button.Text, "{") {
						t.Errorf("%s button %q (%d runes, %d bytes)", label, button.Text, n, len(button.CallbackData))
					}
				}
			}
		}
	}
}

// TestSettingsAdminGuardNamesNobodyToAdmins: who is paused is the owner's to know. Another
// administrator sees how many, never a name or an ID, an anonymous admin's least of all.
func TestSettingsAdminGuardNamesNobodyToAdmins(t *testing.T) {
	t.Run("through the menu", func(t *testing.T) {
		env := newSettingsAGEnv(t)
		env.setGuard(env.chat.Id, true)
		id := uniqueLinkOwnerID()
		env.fake.setMember(env.chat.Id, id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator})
		name := "Hidden" + strconv.FormatInt(id, 10)
		if err := db.DB.Create(&models.User{UserId: id, Name: name}).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Where("user_id = ?", id).Delete(&models.User{}) })
		env.pause(id)
		text, keyboard := env.openAG(env.admin)
		if !strings.Contains(text, staffMarker("settings_ag_paused_count")+" 1") {
			t.Errorf("text = %q, want the count", text)
		}
		for _, secret := range []string{name, strconv.FormatInt(id, 10)} {
			if strings.Contains(text+fmt.Sprint(keyboard), secret) {
				t.Errorf("an administrator reads %q: %s %v", secret, text, keyboard)
			}
		}
		if got := settingsNCWidths(keyboard); !slices.Equal(got, []int{1, 2}) {
			t.Errorf("rows = %v", got)
		}
		if text, _ := env.openAG(env.owner); !strings.Contains(fmt.Sprint(env.lastEdit(env.owner.Id, settingsAGMsgID)), name) {
			t.Errorf("the owner does not see the name: %s", text)
		}
	})
	t.Run("the page in every language", func(t *testing.T) {
		withRealLocales(t)
		pauses := []settingsAGPause{{UserID: 7_654_321_987, Name: "Secretname"}}
		for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
			for _, variant := range settingsWarnsViews(i18n.MustNewTranslator(code), "G") {
				screen := renderSettingsAdminGuard(variant.view, true, pauses, 2, "")
				drawn := screen.Text + fmt.Sprint(screen.Keyboard.InlineKeyboard)
				if strings.Contains(drawn, "Secretname") || strings.Contains(drawn, "7654321987") {
					t.Errorf("%s %s names a paused admin: %s", code, variant.name, drawn)
				}
				if count := settingsText(variant.view.Tr, "settings_ag_paused_count", i18n.TranslationParams{"n": "3"}); count == "" || !strings.Contains(screen.Text, count) {
					t.Errorf("%s %s lacks the count: %s", code, variant.name, screen.Text)
				}
			}
		}
	})
}

// TestAdminGuardEndToEnd: the owner turns the guard on from the page, an admin bans ten, the owner
// presses It's fine and the admin's next /ban works.
func TestAdminGuardEndToEnd(t *testing.T) {
	env := newSettingsAGEnv(t)
	env.pageBy(env.owner, "a", settingsActToggle, "p", settingsPageAdminGuard, "t", settingsAGSwitchKey, "v", "1")
	env.banAll(env.admin, guardPeople(10))
	if !env.paused(env.admin.Id) {
		t.Fatal("not paused")
	}
	env.banAll(env.admin, guardPeople(1))
	if env.bans() != 10 {
		t.Fatalf("bans = %d, want 10", env.bans())
	}
	alerts := env.alerts(env.owner.Id)
	if len(alerts) != 1 {
		t.Fatalf("alerts = %d", len(alerts))
	}
	env.press(env.owner, ownerChat(env.owner), alerts[0], guardButtons(alerts[0])[staffMarker("guard_btn_fine")])
	env.banAll(env.admin, guardPeople(1))
	if env.paused(env.admin.Id) || env.bans() != 11 {
		t.Errorf("paused %v, bans %d, want the next /ban to work", env.paused(env.admin.Id), env.bans())
	}
}
