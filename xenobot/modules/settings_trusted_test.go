//go:build testtools

package modules

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

func settingsTrustedStored(t *testing.T, chatID int64) string {
	t.Helper()
	var entries []string
	if err := db.DB.Model(&models.ChatTrustedLink{}).Where("chat_id = ?", chatID).Pluck("entry", &entries).Error; err != nil {
		t.Fatal(err)
	}
	slices.Sort(entries)
	return strings.Join(entries, ";")
}

func newSettingsTrustedEnv(t *testing.T) *settingsListEnv {
	t.Helper()
	env := newSettingsListEnv(t)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatTrustedLink{})
		dbcache.ResetLocalForTest()
	})
	return env
}

func TestSettingsTrustedOpensFromNewcomers(t *testing.T) {
	env := newSettingsTrustedEnv(t)
	msgID, _, keyboard := settingsListOpenPrivate(env, env.admin, settingsPageNewcomers)
	row, ok := settingsPageButton(t, keyboard, settingsPageTrusted)
	if !ok {
		t.Fatal("the Newcomers page has no Trusted links row")
	}
	env.pressPrivate(env.admin, msgID, settingsButtonFields(t, row))
	text, page := env.lastEdit(env.admin.Id, msgID)
	if !strings.Contains(text, staffMarker("settings_tlk_intro")) {
		t.Errorf("page = %s", text)
	}
	back, ok := settingsPageButton(t, page, settingsPageNewcomers)
	if !ok {
		t.Fatalf("no Back to Newcomers: %v", page)
	}
	if f := settingsButtonFields(t, back); f["a"] != settingsActOpen {
		t.Errorf("Back carries %v", f)
	}
}

func TestSettingsTrustedAddAndDelete(t *testing.T) {
	env := newSettingsTrustedEnv(t)
	owner := settingsFiltersOwner(env, env.chat)
	m := settingsListOpenMenuPage(env, env.chat, owner, settingsPageTrusted)
	add, ok := m.markedButton("settings_btn_tlk_add")
	if !ok {
		t.Fatal("no Add button")
	}
	m.tap(add)
	for _, tc := range []struct{ text, wantKey string }{
		{"two.com other.com", "settings_tlk_refuse_one"},
		{"com", "settings_tlk_refuse_bad"},
		{"t.me/+AbCdEf", "settings_tlk_refuse_bad"},
	} {
		sent := len(env.fake.sentTo(owner.Id))
		settingsListDoorSay(env, owner, tc.text)
		replies := env.fake.sentTo(owner.Id)[sent:]
		if len(replies) != 1 || !strings.Contains(sentText(replies[0]), staffMarker(tc.wantKey)) {
			t.Errorf("%q: replies %+v, want one %s", tc.text, replies, tc.wantKey)
		}
	}
	settingsListDoorSay(env, owner, "https://WWW.Example.com/page")
	if got := settingsTrustedStored(t, env.chat.Id); got != "example.com" {
		t.Fatalf("stored = %q", got)
	}
	if env.redis.Exists(settingsInputKey(owner.Id)) {
		t.Error("the wait is still there")
	}

	m = settingsListOpenMenuPage(env, env.chat, owner, settingsPageTrusted)
	m.tap(m.button("🗑 1"))
	if text, _ := m.last(); !strings.Contains(text, staffMarker("settings_tlk_delete_ask")+" example.com") {
		t.Fatalf("card = %s", text)
	}
	if got := settingsTrustedStored(t, env.chat.Id); got != "example.com" {
		t.Fatalf("the first tap deleted: %q", got)
	}
	yes, _ := m.markedButton("settings_btn_yes")
	m.tap(yes)
	if got := settingsTrustedStored(t, env.chat.Id); got != "" {
		t.Errorf("after Yes stored = %q", got)
	}
}

// TestSettingsTrustedNeedsRestrict proves an administrator who cannot restrict members changes
// nothing, though the page opens for them.
func TestSettingsTrustedNeedsRestrict(t *testing.T) {
	env := newSettingsTrustedEnv(t)
	env.fake.setMember(env.chat.Id, env.admin.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator})
	m := settingsListOpenMenuPage(env, env.chat, env.admin, settingsPageTrusted)
	add, ok := m.markedButton("settings_btn_tlk_add")
	if !ok {
		t.Fatal("no Add button")
	}
	m.tap(add)
	if env.redis.Exists(settingsInputKey(env.admin.Id)) {
		t.Error("an administrator without the restrict right got a wait")
	}
}

func TestSettingsTrustedPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	def, ok := settingsListByPage(settingsPageTrusted)
	if !ok {
		t.Fatal("no list table")
	}
	var worst []settingsListEntry
	for i := range 100 {
		worst = append(worst, settingsListEntry{ID: int64(10000000000000000 + i), Text: strings.Repeat("a", 200) + ".example.com"})
	}
	long := worst[0].Text
	for _, code := range []string{"en", "es", "fr", "hi", "id", "pt", "ru", "uk"} {
		tr := i18n.MustNewTranslator(code)
		private := settingsBlacklistWorstViews(tr)["private"]
		private.GroupTitle = strings.Repeat("Ж", 64)
		for name, screen := range map[string]settingsScreen{
			"list":   renderSettingsList(private, def, worst, 2, settingsNoticeOK(settingsListEntryText(tr, "settings_tlk_saved", "entry", long))),
			"card":   renderSettingsListCard(private, def, worst[0], 9999),
			"prompt": renderSettingsListPrompt(private, def, "u", time.Now(), true, ""),
		} {
			if units := panelUTF16Len(screen.Text); units == 0 || units > 3800 {
				t.Errorf("%s %s is %d UTF-16 units", code, name, units)
			}
			if screen.Omitted != 0 {
				t.Errorf("%s %s omitted %d buttons", code, name, screen.Omitted)
			}
			for _, row := range screen.Keyboard.InlineKeyboard {
				for _, button := range row {
					if len(button.CallbackData) > 64 {
						t.Errorf("%s %s: %q carries %d bytes", code, name, button.Text, len(button.CallbackData))
					}
					limit := 40
					if len(row) > 1 {
						limit = 20
					}
					if n := len([]rune(button.Text)); n > limit {
						t.Errorf("%s %s: %s", code, name, fmt.Sprintf("%q has %d code points", button.Text, n))
					}
				}
			}
		}
	}
}
