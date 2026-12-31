//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/holidays"
)

func settingsHolidaysMenu(t *testing.T, conv bool) (*settingsListEnv, *settingsBlacklistMenu) {
	t.Helper()
	env, m := settingsRitualsMenu(t, conv, false)
	m.press("a", settingsActPresenceHolidays)
	return env, m
}

func settingsHolidaysToggle(v string) []string {
	return []string{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlHolidays, "v", v}
}

func settingsHolidaysCountry(v string) []string {
	return []string{"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlHolidayCountry, "v", v}
}

var settingsHolidaysWidths = []int{1, 2, 2, 2, 2, 2, 1, 2}

// TestSettingsHolidays: pi opens the page without writing; On needs a country; the choice is stored and marked;
// a press of the stored value writes nothing, a failed write says so, and Off always works.
func TestSettingsHolidays(t *testing.T) {
	env, m := settingsRitualsMenu(t, true, false)
	_, kb := m.last()
	btn, ok := settingsButtonByMarker(kb, "settings_btn_pi_holidays")
	if !ok || settingsButtonFields(t, btn)["a"] != settingsActPresenceHolidays {
		t.Fatalf("pi lacks the holidays button: %+v", kb)
	}
	m.tap(btn)
	text, kb := m.last()
	for _, want := range []string{
		"settings_hd_title", "settings_hd_intro", "settings_hd_state_line", "settings_hd_no_country",
		"settings_hd_notice", "settings_hd_hint",
	} {
		if !containsMarker(text, want) {
			t.Errorf("the page lacks %s:\n%s", want, text)
		}
	}
	if widths := settingsListRowWidths(kb); !slices.Equal(widths, settingsHolidaysWidths) {
		t.Errorf("row widths = %v, want %v", widths, settingsHolidaysWidths)
	}
	back, ok := settingsButtonByMarker(kb, "settings_btn_back")
	if !ok || settingsButtonFields(t, back)["a"] != settingsActPresenceRituals {
		t.Errorf("Back must target pi, got %+v", back)
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("opening created %d presence rows", got)
	}

	settingsSpeakingAlert(t, env, m, "settings_hd_need_country", settingsHolidaysToggle("1")...)
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("On without a country wrote %d rows", got)
	}

	m.press(settingsHolidaysCountry("ua")...)
	if got := settingsPresenceStored(t, env.chat.Id).HolidayCountry; got != "ua" {
		t.Fatalf("country stored %q", got)
	}
	_, kb = m.last()
	marked, ok := settingsChatFind(t, kb, func(f map[string]string) bool { return f["v"] == "ua" })
	if !ok || !strings.HasPrefix(marked.Text, "✅ ") {
		t.Errorf("the chosen country is not marked: %+v", marked)
	}

	m.press(settingsHolidaysToggle("1")...)
	if !settingsPresenceStored(t, env.chat.Id).HolidaysEnabled {
		t.Fatal("On was not stored")
	}

	var writes atomic.Int32
	orig := presenceWrites.HolidayCountry
	t.Cleanup(func() { presenceWrites.HolidayCountry = orig })
	presenceWrites.HolidayCountry = func(context.Context, int64, string, int64) error {
		writes.Add(1)
		return errors.New("db down")
	}
	m.press(settingsHolidaysCountry("ua")...)
	if writes.Load() != 0 {
		t.Errorf("a press of the stored country made %d writes", writes.Load())
	}
	m.press(settingsHolidaysCountry("pl")...)
	if errText, _ := m.last(); !containsMarker(errText, "common_settings_save_failed") {
		t.Errorf("a failed write drew:\n%s", errText)
	}

	m.press(settingsHolidaysToggle("0")...)
	if settingsPresenceStored(t, env.chat.Id).HolidaysEnabled {
		t.Error("Off was not stored")
	}
}

// TestSettingsHolidaysGates: On needs Conversations, and the page says so.
func TestSettingsHolidaysGates(t *testing.T) {
	env, m := settingsHolidaysMenu(t, false)
	if text, _ := m.last(); !containsMarker(text, "settings_hd_inactive_note") {
		t.Errorf("no inactive note:\n%s", text)
	}
	m.press(settingsHolidaysCountry("ua")...)
	settingsSpeakingAlert(t, env, m, "settings_ps_need_owner", settingsHolidaysToggle("1")...)
	if settingsPresenceStored(t, env.chat.Id).HolidaysEnabled {
		t.Error("On was stored without Conversations")
	}
}

// TestSettingsHolidaysForged: forged presses are refused in step 1, and a group menu writes nothing.
func TestSettingsHolidaysForged(t *testing.T) {
	env, m := settingsHolidaysMenu(t, true)
	invalid := func(press func()) {
		t.Helper()
		press()
		if ans, alert := env.lastAnswer(); !alert || !strings.Contains(ans, staffMarker("common_callback_invalid_request")) {
			t.Errorf("answered %q (alert=%v), want common_callback_invalid_request", ans, alert)
		}
	}
	for _, bad := range []string{"", "xx", "UA", "u", "uaa"} {
		invalid(func() { m.press(settingsHolidaysCountry(bad)...) })
	}
	invalid(func() { m.press(settingsHolidaysToggle("2")...) })
	invalid(func() { m.press("a", settingsActPresenceHolidays, "x", "1") })
	groupMsg := env.openMenu(m.user)
	for _, kv := range [][]string{{"a", settingsActPresenceHolidays}, settingsHolidaysCountry("ua"), settingsHolidaysToggle("0")} {
		invalid(func() { env.press(m.user, groupMsg, env.groupFields(m.user, kv...)) })
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("forged presses wrote %d presence rows", got)
	}
}

// TestSettingsAuthorityHolidays: without can_change_info the page opens but nothing is written.
func TestSettingsAuthorityHolidays(t *testing.T) {
	resetSettingsOwnerMemo(t)
	env, _ := newSettingsPersonalityEnv(t)
	settingsSpeakingOwner(t, env, true, false)
	listEditAdmin(env.settingsEnv, env.chat, env.admin, false)
	m := settingsListOpenMenuPage(env, env.chat, env.admin, settingsPagePresence)
	m.press("a", settingsActPresenceHolidays)
	for _, kv := range [][]string{settingsHolidaysCountry("ua"), settingsHolidaysToggle("1")} {
		settingsSpeakingAlert(t, env, m, "settings_no_change_info", kv...)
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("a read-only administrator wrote %d presence rows", got)
	}
}

// TestSettingsHolidaysStaffGroup: in a Staff Group every press is refused.
func TestSettingsHolidaysStaffGroup(t *testing.T) {
	env, m := settingsHolidaysMenu(t, true)
	mreqSwap(t, &settingsPresenceStaffLookup, func(int64) (*models.StaffGroup, error) {
		return &models.StaffGroup{ChatID: env.chat.Id}, nil
	})
	for _, kv := range [][]string{{"a", settingsActPresenceHolidays}, settingsHolidaysCountry("ua"), settingsHolidaysToggle("0")} {
		settingsSpeakingAlert(t, env, m, "common_callback_invalid_request", kv...)
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("Staff Group presses wrote %d presence rows", got)
	}
}

// TestSettingsHolidaysPageFitsEveryLocale: all languages, every country, within the text, button and 64-byte limits.
func TestSettingsHolidaysPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	for _, code := range memberReqScreenLanguages {
		tr := i18n.MustNewTranslator(code)
		v := settingsBlacklistWorstViews(tr)["private"]
		v.GroupTitle = strings.Repeat("Ж", 64)
		warn := settingsNoticeWarn(settingsText(tr, "common_settings_save_failed"))
		for _, country := range append([]string{""}, holidays.Countries...) {
			stored := presence.Settings{HolidaysEnabled: country != "", HolidayCountry: country}
			screen := renderSettingsPresenceHolidays(v, stored, false, warn)
			if units := panelUTF16Len(screen.Text); units == 0 || units > 3800 || screen.Omitted != 0 {
				t.Errorf("%s %q: %d UTF-16 units, %d omitted", code, country, units, screen.Omitted)
			}
			for _, row := range screen.Keyboard.InlineKeyboard {
				limit := 40
				if len(row) > 1 {
					limit = 20
				}
				for _, btn := range row {
					if n := utf8.RuneCountInString(btn.Text); n > limit || len(btn.CallbackData) > 64 {
						t.Errorf("%s %q: button %q has %d code points, %d bytes", code, country, btn.Text, n, len(btn.CallbackData))
					}
				}
			}
		}
	}
}
