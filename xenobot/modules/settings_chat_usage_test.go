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
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// settingsUsageSeed stores counts of the day that is ago days before today, in UTC.
func settingsUsageSeed(t *testing.T, ago int, rows ...aiusage.Row) {
	t.Helper()
	if err := aiusage.Add(context.Background(), time.Now().UTC().AddDate(0, 0, -ago), rows); err != nil {
		t.Fatalf("seed usage: %v", err)
	}
}

// settingsUsagePress presses the Usage screen's button that match finds on the message drawn at msgID.
func settingsUsagePress(t *testing.T, env *settingsEnv, owner gotgbot.User, msgID int64, match func(map[string]string) bool) string {
	t.Helper()
	_, keyboard := env.lastEdit(owner.Id, msgID)
	button, ok := settingsChatFind(t, keyboard, match)
	if !ok {
		t.Fatalf("the button is not there: %+v", keyboard)
	}
	env.pressRaw(settingsPrivateChat(owner), owner, msgID, button.CallbackData)
	text, _ := env.lastEdit(owner.Id, msgID)
	return text
}

func settingsUsagePeriod(days string) func(map[string]string) bool {
	return func(f map[string]string) bool { return f["a"] == settingsActChatUsage && f["v"] == days }
}

func TestSettingsChatUsage(t *testing.T) {
	withChatProviders(t, true, true, true)
	env := settingsChatEnv(t)
	owner := env.newOwner(env.chat)
	chat := env.chat.Id
	aiUsageReset(t, chat)

	msgID := settingsChatAuthorityOpen(t, env, owner)
	text := settingsUsagePress(t, env, owner, msgID, settingsUsagePeriod("7"))
	for _, want := range []string{"settings_page_chat_usage", "settings_chat_usage_empty", "settings_chat_usage_delay", "settings_chat_usage_price"} {
		if !strings.Contains(text, staffMarker(want)) {
			t.Errorf("the empty screen %q lacks %s", text, want)
		}
	}
	if strings.Contains(text, staffMarker("settings_chat_usage_total")) || settingsChatRows(t, chat) != 0 {
		t.Errorf("the empty screen has a total, or opening it created a row: %q", text)
	}

	// Two providers of one lane and two lanes of one feature are each one line; a call without
	// token numbers has no token line.
	settingsUsageSeed(t, 0,
		aiusage.Row{ChatID: chat, Lane: aiusage.LaneConversation, Provider: "anthropic", Calls: 1000, Input: 3000000, Output: 200000, CacheRead: 1500000, CacheWrite: 10},
		aiusage.Row{ChatID: chat, Lane: aiusage.LaneInspect, Provider: "google", Calls: 2, Input: 10, Output: 1},
		aiusage.Row{ChatID: chat, Lane: aiusage.LaneReferendum, Provider: "google", Calls: 3, Input: 20, Output: 2},
		aiusage.Row{ChatID: chat, Lane: aiusage.LaneAISpam, Provider: "typesafe", Calls: 4},
		aiusage.Row{ChatID: chat, Lane: aiusage.LaneDays, Provider: "anthropic", Calls: 7},
		aiusage.Row{ChatID: chat, Lane: aiusage.LaneFollowup, Provider: "google", Calls: 1},
		aiusage.Row{ChatID: chat, Lane: aiusage.LanePlan, Provider: "google", Calls: 2})
	settingsUsageSeed(t, 6, aiusage.Row{ChatID: chat, Lane: aiusage.LaneConversation, Provider: "google", Calls: 234, Input: 1000000, Output: 1})
	settingsUsageSeed(t, 7, aiusage.Row{ChatID: chat, Lane: aiusage.LaneLore, Provider: "google", Calls: 5, Input: 7, Output: 7})
	settingsUsageSeed(t, 29, aiusage.Row{ChatID: chat, Lane: aiusage.LaneMemory, Provider: "google", Calls: 6, Input: 7, Output: 7})
	settingsUsageSeed(t, 30, aiusage.Row{ChatID: chat, Lane: aiusage.LaneDigest, Provider: "google", Calls: 9, Input: 7, Output: 7})

	text = settingsUsagePress(t, env, owner, msgID, settingsUsagePeriod("7"))
	for _, want := range []string{
		staffMarker("settings_chat_usage_line") + " " + staffMarker("settings_chat_usage_f_conversations") + " 1,234",
		staffMarker("settings_chat_usage_tokens") + " 4,000,000 37 200,001",
		staffMarker("settings_chat_usage_f_toys") + " 5",
		staffMarker("settings_chat_usage_tokens") + " 30 0 3",
		staffMarker("settings_chat_usage_f_spam") + " 4",
		staffMarker("settings_chat_usage_f_days") + " 7",
		staffMarker("settings_chat_usage_f_followups") + " 3",
		staffMarker("settings_chat_usage_total") + " 1,253",
		staffMarker("settings_chat_usage_tokens") + " 4,000,030 37 200,004",
		staffMarker("settings_chat_usage_calls_only"),
		staffMarker("settings_chat_usage_delay"),
	} {
		if !strings.Contains(text, want) {
			t.Errorf("7 days lacks %q:\n%s", want, text)
		}
	}
	for _, absent := range []string{"settings_chat_usage_f_lore", "settings_chat_usage_f_memory", "settings_chat_usage_empty"} {
		if strings.Contains(text, staffMarker(absent)) {
			t.Errorf("7 days shows %s:\n%s", absent, text)
		}
	}
	if n := strings.Count(text, staffMarker("settings_chat_usage_tokens")); n != 3 {
		t.Errorf("%d token lines, want conversations, toys and the total:\n%s", n, text)
	}

	text = settingsUsagePress(t, env, owner, msgID, settingsUsagePeriod("30"))
	for _, want := range []string{
		staffMarker("settings_chat_usage_f_lore"), staffMarker("settings_chat_usage_f_memory"),
		staffMarker("settings_chat_usage_total") + " 1,264",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("30 days lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, staffMarker("settings_chat_usage_f_daily")) {
		t.Errorf("30 days reaches the 31st day:\n%s", text)
	}
	_, keyboard := env.lastEdit(owner.Id, msgID)
	if button, ok := settingsChatFind(t, keyboard, settingsUsagePeriod("30")); !ok || !strings.HasPrefix(button.Text, settingsSelectedPrefix) {
		t.Errorf("the shown period is not marked: %+v", keyboard)
	}

	back := settingsUsagePress(t, env, owner, msgID, func(f map[string]string) bool { return f["a"] == settingsActChatAuthority })
	if !strings.Contains(back, staffMarker("settings_chat_auth_intro")) {
		t.Errorf("Back drew %q, want Access & trust", back)
	}

	mreqSwap(t, &settingsUsageRead, func(context.Context, int64, time.Time) ([]aiusage.Row, error) { return nil, errors.New("db down") })
	text = settingsUsagePress(t, env, owner, msgID, settingsUsagePeriod("7"))
	if !strings.Contains(text, staffMarker("settings_cannot_open")) {
		t.Errorf("an unreadable count drew %q", text)
	}
}

// TestSettingsChatUsageForged: only the owner, only in private, only the two periods; a Staff Group
// gets the screen like any group.
func TestSettingsChatUsageForged(t *testing.T) {
	withChatProviders(t, true, true, true)
	var reads int
	mreqSwap(t, &settingsUsageRead, func(context.Context, int64, time.Time) ([]aiusage.Row, error) { reads++; return nil, nil })
	env := settingsChatEnv(t)
	owner := env.newOwner(env.chat)
	env.setAdminsAllowed(env.chat.Id, true)
	refused := func(what, key string) {
		t.Helper()
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker(key)) {
			t.Errorf("%s answered %q (alert %v)", what, answer, alert)
		}
	}

	env.pressPrivate(env.admin, 81, env.privateFields(env.chat.Id, "a", settingsActChatUsage, "v", "7"))
	refused("an administrator", "settings_access_owner_only")
	for _, kv := range [][]string{{"a", settingsActChatUsage}, {"a", settingsActChatUsage, "v", "8"}} {
		env.pressPrivate(owner, 82, env.privateFields(env.chat.Id, kv...))
		refused(fmt.Sprint(kv), "common_callback_invalid_request")
	}
	menu := env.openMenu(owner)
	env.press(owner, menu, env.groupFields(owner, "a", settingsActChatUsage, "v", "7"))
	refused("a group menu", "common_callback_invalid_request")
	if reads != 0 {
		t.Fatalf("a refused press read the counts %d times", reads)
	}

	staffCleanup(t, env.chat.Id)
	if _, err := staff.CreateStaffGroup(env.chat.Id, owner.Id, "Staff HQ"); err != nil {
		t.Fatal(err)
	}
	env.pressPrivate(owner, 83, env.privateFields(env.chat.Id, "a", settingsActChatUsage, "v", "7"))
	if reads != 1 {
		t.Fatalf("a Staff Group's owner read the counts %d times, want 1", reads)
	}
}

// TestSettingsChatUsageFitsEveryLocale draws the fullest and the empty screen in every language:
// every feature used by billions of calls and tokens, a 64-character title, both periods.
func TestSettingsChatUsageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	title := strings.Repeat("&<ж😀", 16)
	var mapped []string
	for _, feature := range settingsUsageFeatures {
		mapped = append(mapped, feature.lanes...)
	}
	slices.Sort(mapped)
	lanes := slices.Sorted(slices.Values(aiusage.Lanes))
	if !slices.Equal(mapped, lanes) {
		t.Fatalf("features cover %v, want every lane once: %v", mapped, lanes)
	}
	var full []aiusage.Row
	for _, lane := range aiusage.Lanes {
		full = append(full, aiusage.Row{Lane: lane, Provider: "google", Calls: 9_999_999_999,
			Input: 999_999_999_999, Output: 999_999_999_999, CacheRead: 999_999_999_999})
	}
	full = append(full, aiusage.Row{Lane: aiusage.LaneNames, Provider: "typesafe", Calls: 1})
	calls := []aiusage.Row{{Lane: aiusage.LaneAISpam, Provider: "typesafe", Calls: 1}}
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		view := settingsView{Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1001234567890", GroupID: -1001234567890, GroupTitle: title, OpenerName: "N", Owner: true}
		for _, feature := range settingsUsageFeatures {
			if settingsText(tr, feature.key) == "" {
				t.Errorf("%s: no text for %s", code, feature.key)
			}
		}
		for name, rows := range map[string][]aiusage.Row{"full": full, "calls only": calls, "empty": nil} {
			for _, days := range []int{7, 30} {
				screen := renderSettingsChatUsage(view, days, rows)
				label := fmt.Sprintf("%s %s %d", code, name, days)
				if screen.Omitted != 0 || len(screen.Keyboard.InlineKeyboard) != 2 {
					t.Fatalf("%s: omitted %d, rows %+v", label, screen.Omitted, screen.Keyboard.InlineKeyboard)
				}
				if n := panelUTF16Len(screen.Text); n > 3800 || strings.Contains(screen.Text, "{") {
					t.Errorf("%s: %d UTF-16 units, or an unfilled placeholder: %q", label, n, screen.Text)
				}
				for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
					if n := utf8.RuneCountInString(button.Text); n == 0 || n > 20 {
						t.Errorf("%s: button %q is %d code points", label, button.Text, n)
					}
					if n := len(button.CallbackData); n < 1 || n > 64 {
						t.Errorf("%s: button %q has %d bytes", label, button.Text, n)
					}
				}
				if testing.Verbose() && days == 7 && (code == "uk" || code == "en") {
					t.Logf("%s:\n%s\n%v", label, screen.Text, settingsAllButtons(screen.Keyboard.InlineKeyboard))
				}
			}
		}
	}
}

// TestSettingsChatUsageNames: in every language a line is named as its own switch or page is, so the
// owner can tell which one to turn off; the cached share is rounded down exactly.
func TestSettingsChatUsageNames(t *testing.T) {
	withRealLocales(t)
	// The usage line, then the labels it is made of; a label "Name: {state}" gives its name.
	sources := map[string][]string{
		"conversations": {"settings_page_chat"},
		"reactions":     {"settings_pr_ai_line"},
		"chimes":        {"settings_ps_chime_line"},
		"followups":     {"settings_pm_followups_line"},
		"translations":  {"settings_pa_translate_line"},
		"daily":         {"settings_pa_rituals_line"},
		"memory":        {"settings_chat_memory_status"},
		"summaries":     {"settings_pm_line_summaries"},
		"lore":          {"settings_pm_lore_line"},
		"captions":      {"settings_chat_captions_notice"},
		"spam":          {"settings_page_aispam"},
		"raid":          {"settings_page_lockdown", "settings_trigger_ai"},
		"names":         {"settings_page_mreq"},
		"days":          {"settings_days_status_memory"},
	}
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		for line, keys := range sources {
			got := strings.ToLower(settingsText(tr, "settings_chat_usage_f_"+line))
			for _, key := range keys {
				name, _, _ := strings.Cut(settingsText(tr, key), ":")
				if !strings.Contains(got, strings.ToLower(strings.TrimSpace(name))) {
					t.Errorf("%s: line %s is %q, its switch or page %s is named %q", code, line, got, key, name)
				}
			}
		}
		// Recall is its status line without the parenthesis, except where the button says more.
		recall, _, _ := strings.Cut(settingsText(tr, "settings_chat_recall_status"), "(")
		if code == "uk" {
			recall = "Довга пам'ять"
		}
		if got := settingsText(tr, "settings_chat_usage_f_recall"); !strings.HasPrefix(got, strings.TrimSpace(recall)) {
			t.Errorf("%s: the recall line is %q, want %q", code, got, recall)
		}
		if got := settingsText(tr, "settings_chat_usage_f_toys"); got != "/referendum, /inspect" {
			t.Errorf("%s: the toys line is %q, want the two commands", code, got)
		}
	}
	view := settingsView{Tr: i18n.MustNewTranslator("en"), Private: true, OwnerKey: "c", OwnerValue: "-1001234567890", GroupID: -1001234567890, Owner: true}
	screen := renderSettingsChatUsage(view, 7, []aiusage.Row{{Lane: aiusage.LaneConversation, Calls: 1, Input: 100, Output: 1, CacheRead: 29}})
	if !strings.Contains(screen.Text, "(29% cached)") {
		t.Errorf("29 of 100 cached drew %q", screen.Text)
	}
}
