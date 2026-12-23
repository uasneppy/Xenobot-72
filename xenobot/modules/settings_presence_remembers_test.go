//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// settingsRemembersMenu opens the Personality page of a fresh private menu, sets the owner's Conversations,
// Message log and Memory switches and presses the Remembers row's action (pm).
func settingsRemembersMenu(t *testing.T, conv, log, memories bool) (*settingsListEnv, *settingsBlacklistMenu) {
	t.Helper()
	env, m := newSettingsPersonalityEnv(t)
	settingsSpeakingOwner(t, env, conv, log)
	if err := chatconv.SetMemoriesEnabled(context.Background(), env.chat.Id, memories, 1); err != nil {
		t.Fatalf("SetMemoriesEnabled: %v", err)
	}
	chatID := env.chat.Id
	t.Cleanup(func() {
		ctx := context.Background()
		_ = grouplore.DeleteChat(ctx, chatID)
		_ = followup.DeleteChat(ctx, chatID)
	})
	m.press("a", settingsActPresenceRemembers)
	return env, m
}

func settingsRemembersSeedLore(t *testing.T, chatID int64, items ...string) {
	t.Helper()
	if _, err := grouplore.ReplaceIf(context.Background(), chatID, grouplore.Lore{}, items, 1); err != nil {
		t.Fatalf("seed lore: %v", err)
	}
}

func settingsRemembersSeedFollowup(t *testing.T, chatID int64) {
	t.Helper()
	_, err := followup.Add(context.Background(), followup.Entry{
		ChatID: chatID, UserID: 77, MessageID: 5, What: "a dentist visit",
		EventOn: "2026-12-05", DueAt: time.Now().Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("seed follow-up: %v", err)
	}
}

func settingsRemembersLoreItems(t *testing.T, chatID int64) int {
	t.Helper()
	got, err := grouplore.Get(context.Background(), chatID)
	if err != nil {
		t.Fatalf("grouplore.Get: %v", err)
	}
	return len(got.Items)
}

// TestSettingsRemembers: the Personality page has a full-width Remembers row and eight rows; the sub-page
// draws the state lines, the counts, the notice and the hint with rows [1 1 1 1 1 2], or [1 1 1 1 1 1 1 2] with lore
// stored (Clear, then the read-only Show lore row of P38-07); Back returns to the Personality page; opening writes nothing.
func TestSettingsRemembers(t *testing.T) {
	t.Run("the Personality row opens the sub-page and opening writes nothing", func(t *testing.T) {
		env, m := newSettingsPersonalityEnv(t)
		m.press("a", settingsActPresencePersonality)
		_, keyboard := m.last()
		if len(keyboard) != 8 {
			t.Errorf("the Personality page has %d rows, want 8", len(keyboard))
		}
		button, ok := m.markedButton("settings_btn_pf_remembers")
		if !ok {
			t.Fatal("the Personality page has no Remembers row")
		}
		lbBtn, okLB := m.markedButton("settings_btn_pf_lorebook")
		if !okLB {
			t.Fatal("the Personality page has no Lorebook button")
		}
		paired := false
		for _, row := range keyboard {
			if len(row) == 2 && row[0].Text == lbBtn.Text && row[1].Text == button.Text {
				paired = true
			}
		}
		if !paired {
			t.Fatal("Lorebook and Remembers do not share one row")
		}
		m.tap(button)
		text, keyboard := m.last()
		for _, key := range []string{"settings_pm_intro", "settings_pm_lore_line", "settings_pm_line_summaries", "settings_pm_followups_line", "settings_pm_counts", "settings_pm_notice", "settings_pm_hint", "settings_pm_hint_summaries"} {
			if !containsMarker(text, key) {
				t.Errorf("the sub-page lacks %s:\n%s", key, text)
			}
		}
		if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{1, 1, 1, 1, 1, 2}) {
			t.Errorf("row widths = %v, want [1 1 1 1 1 2] with no lore", widths)
		}
		back, ok := settingsButtonByMarker(keyboard, "settings_btn_back")
		if !ok || settingsButtonFields(t, back)["a"] != settingsActPresencePersonality {
			t.Errorf("Back must return to the Personality page: %v", back)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("opening the sub-page created %d presence rows", got)
		}
	})

	t.Run("lore stored adds the Clear and Show lore rows", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		settingsRemembersSeedLore(t, env.chat.Id, "Fridays are quiz night", "The cat is called Pixel")
		m.press("a", settingsActPresenceRemembers)
		_, keyboard := m.last()
		if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{1, 1, 1, 1, 1, 1, 1, 2}) {
			t.Errorf("row widths = %v, want [1 1 1 1 1 1 1 2] with lore stored", widths)
		}
		if _, ok := settingsButtonByMarker(keyboard, "settings_btn_pm_clear"); !ok {
			t.Error("no Clear lore button with lore stored")
		}
	})

	t.Run("the counts line carries both numbers", func(t *testing.T) {
		withRealLocales(t)
		tr := i18n.MustNewTranslator("en")
		v := settingsView{Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1009999999999999", GroupID: -1009999999999999, GroupTitle: "G"}
		screen := renderSettingsPresenceRemembers(v, presence.Settings{}, settingsRemembersState{LoreItems: 2, Followups: 3}, "")
		if !strings.Contains(screen.Text, "Lore items kept: 2. Follow-ups waiting: 3.") {
			t.Errorf("the counts line is wrong:\n%s", screen.Text)
		}
	})

	t.Run("the state lines and toggles follow the stored switches", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		ctx := context.Background()
		if err := presence.SetLoreEnabled(ctx, env.chat.Id, true, 1); err != nil {
			t.Fatal(err)
		}
		m.press("a", settingsActPresenceRemembers)
		button, ok := m.markedButton("settings_btn_pm_lore")
		if !ok {
			t.Fatal("no lore toggle")
		}
		if fields := settingsButtonFields(t, button); fields["t"] != settingsPresenceControlLore || fields["v"] != "0" {
			t.Errorf("a stored-on lore toggle must target Off: %v", fields)
		}
		follow, ok := m.markedButton("settings_btn_pm_followups")
		if !ok {
			t.Fatal("no follow-ups toggle")
		}
		if fields := settingsButtonFields(t, follow); fields["t"] != settingsPresenceControlFollowups || fields["v"] != "1" {
			t.Errorf("a stored-off follow-ups toggle must target On: %v", fields)
		}
	})
}

// TestSettingsRememberGates: turning lore on needs the owner's Conversations then Message log, follow-ups
// Conversations then Memory; Off always works; an unreadable owner switch is the cannot-open edit.
func TestSettingsRememberGates(t *testing.T) {
	lore := func(v string) []string {
		return []string{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlLore, "v", v}
	}
	follow := func(v string) []string {
		return []string{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlFollowups, "v", v}
	}
	for _, tc := range []struct {
		name                    string
		conv, log, memories     bool
		wantLore, wantFollowups string
	}{
		{"conversations off", false, true, true, "settings_ps_need_owner", "settings_ps_need_owner"},
		{"log off", true, false, true, "settings_ps_need_log", ""},
		{"memories off", true, true, false, "", "settings_pm_need_memories"},
		{"all on", true, true, true, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, m := settingsRemembersMenu(t, tc.conv, tc.log, tc.memories)
			if tc.wantLore != "" {
				settingsSpeakingAlert(t, env, m, tc.wantLore, lore("1")...)
			} else {
				m.press(lore("1")...)
				if !settingsPresenceStored(t, env.chat.Id).LoreEnabled {
					t.Error("lore was not turned on with its gate open")
				}
			}
			if tc.wantFollowups != "" {
				settingsSpeakingAlert(t, env, m, tc.wantFollowups, follow("1")...)
			} else {
				m.press(follow("1")...)
				if !settingsPresenceStored(t, env.chat.Id).FollowupsEnabled {
					t.Error("follow-ups were not turned on with their gate open")
				}
			}
			if tc.wantLore != "" || tc.wantFollowups != "" {
				got := settingsPresenceStored(t, env.chat.Id)
				if (tc.wantLore != "" && got.LoreEnabled) || (tc.wantFollowups != "" && got.FollowupsEnabled) {
					t.Errorf("a refused enable wrote %+v", got)
				}
			}
		})
	}

	t.Run("Off always works with every owner switch off", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, false, false, false)
		ctx := context.Background()
		if err := presence.SetLoreEnabled(ctx, env.chat.Id, true, 1); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetFollowupsEnabled(ctx, env.chat.Id, true, 1); err != nil {
			t.Fatal(err)
		}
		settingsRemembersSeedLore(t, env.chat.Id, "Fridays are quiz night")
		settingsRemembersSeedFollowup(t, env.chat.Id)
		m.press(lore("0")...)
		m.press(follow("0")...)
		if got := settingsPresenceStored(t, env.chat.Id); got.LoreEnabled || got.FollowupsEnabled {
			t.Errorf("Off was refused: %+v", got)
		}
		if got := settingsRemembersLoreItems(t, env.chat.Id); got != 0 {
			t.Errorf("turning lore off left %d items", got)
		}
		if got, err := followup.CountChat(ctx, env.chat.Id); err != nil || got != 0 {
			t.Errorf("turning follow-ups off left %d, %v", got, err)
		}
	})

	t.Run("turning lore on clears leftovers first", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		settingsRemembersSeedLore(t, env.chat.Id, "A leftover from an earlier switch")
		m.press(lore("1")...)
		if got := settingsRemembersLoreItems(t, env.chat.Id); got != 0 {
			t.Errorf("turning lore on kept %d leftover items", got)
		}
	})

	t.Run("a press of the stored value writes nothing", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		var writes atomic.Int32
		mreqSwap(t, &presenceWrites.LoreEnabled, func(context.Context, int64, bool, int64) error { writes.Add(1); return nil })
		mreqSwap(t, &presenceWrites.FollowupsEnabled, func(context.Context, int64, bool, int64) error { writes.Add(1); return nil })
		m.press(lore("0")...)
		m.press(follow("0")...)
		if got := writes.Load(); got != 0 {
			t.Errorf("presses of the stored values made %d writes", got)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("presses of the stored values created %d presence rows", got)
		}
	})

	t.Run("an unreadable owner switch is the cannot-open edit", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		mreqSwap(t, &settingsPresenceChatRead, func(context.Context, int64) (chatconv.Settings, error) {
			return chatconv.Settings{}, errors.New("chatconv down")
		})
		m.press(lore("1")...)
		if text, _ := m.last(); !containsMarker(text, "settings_cannot_open") {
			t.Errorf("an unreadable owner setting drew:\n%s", text)
		}
		m.press(follow("1")...)
		if text, _ := m.last(); !containsMarker(text, "settings_cannot_open") {
			t.Errorf("an unreadable owner setting drew:\n%s", text)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("an unreadable owner setting still wrote %d presence rows", got)
		}
	})

	t.Run("a failed write redraws the stored state with the save-failed notice", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		mreqSwap(t, &presenceWrites.LoreEnabled, func(context.Context, int64, bool, int64) error { return errors.New("db down") })
		m.press(lore("1")...)
		if text, _ := m.last(); !containsMarker(text, "common_settings_save_failed") {
			t.Errorf("a failed save drew:\n%s", text)
		}
		if settingsPresenceStored(t, env.chat.Id).LoreEnabled {
			t.Error("a failed write turned lore on")
		}
	})
}

// TestSettingsRememberClear: Clear is a two-tap card; Yes empties the lore, an expired Yes clears nothing,
// and a group with no lore has no Clear button and a stale ask writes nothing.
func TestSettingsRememberClear(t *testing.T) {
	t.Run("ask draws the card and Yes clears", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		settingsRemembersSeedLore(t, env.chat.Id, "Fridays are quiz night")
		m.press("a", settingsActPresenceRemembers)
		clear, ok := m.markedButton("settings_btn_pm_clear")
		if !ok {
			t.Fatal("no Clear button")
		}
		m.tap(clear)
		text, keyboard := m.last()
		if !containsMarker(text, "settings_pm_clear_ask") {
			t.Fatalf("the ask did not draw the card:\n%s", text)
		}
		yes, ok := settingsButtonByMarker(keyboard, "settings_btn_yes")
		if !ok {
			t.Fatal("the card has no Yes")
		}
		fields := settingsButtonFields(t, yes)
		if fields["a"] != settingsActPresenceLoreClearYes || fields["e"] == "" {
			t.Errorf("Yes carries %v, want a=pj with an expiry", fields)
		}
		no, ok := settingsButtonByMarker(keyboard, "settings_btn_no")
		if !ok || settingsButtonFields(t, no)["a"] != settingsActPresenceRemembers {
			t.Errorf("No must return to the sub-page: %v", no)
		}
		if got := settingsRemembersLoreItems(t, env.chat.Id); got != 1 {
			t.Fatalf("the ask itself changed the lore to %d items", got)
		}
		m.tap(yes)
		if got := settingsRemembersLoreItems(t, env.chat.Id); got != 0 {
			t.Errorf("Yes left %d items", got)
		}
		if text, _ := m.last(); !containsMarker(text, "settings_pm_cleared") {
			t.Errorf("Yes did not redraw with the cleared notice:\n%s", text)
		}
	})

	t.Run("an expired Yes clears nothing", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		settingsRemembersSeedLore(t, env.chat.Id, "Fridays are quiz night")
		mreqSwap(t, &settingsCardLifetime, -10*time.Minute)
		m.press("a", settingsActPresenceLoreClearAsk)
		_, keyboard := m.last()
		yes, ok := settingsButtonByMarker(keyboard, "settings_btn_yes")
		if !ok {
			t.Fatal("the card has no Yes")
		}
		m.tap(yes)
		if got := settingsRemembersLoreItems(t, env.chat.Id); got != 1 {
			t.Errorf("an expired Yes cleared the lore (%d items left)", got)
		}
		if text, _ := m.last(); !containsMarker(text, "settings_card_expired") {
			t.Errorf("an expired Yes drew:\n%s", text)
		}
	})

	t.Run("Clear with no lore writes nothing", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		var clears atomic.Int32
		mreqSwap(t, &chatLoreClearChat, func(context.Context, int64) error { clears.Add(1); return nil })
		m.press("a", settingsActPresenceLoreClearAsk)
		if text, _ := m.last(); containsMarker(text, "settings_pm_clear_ask") {
			t.Errorf("an ask with no lore drew a card:\n%s", text)
		}
		m.press("a", settingsActPresenceLoreClearYes, "e", settingsCardExpiry(time.Now()))
		if got := clears.Load(); got != 0 {
			t.Errorf("a Clear with no lore made %d clears", got)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("a Clear with no lore created %d presence rows", got)
		}
	})

	t.Run("a failed clear keeps the lore and says so", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		settingsRemembersSeedLore(t, env.chat.Id, "Fridays are quiz night")
		mreqSwap(t, &chatLoreClearChat, func(context.Context, int64) error { return errors.New("db down") })
		m.press("a", settingsActPresenceLoreClearYes, "e", settingsCardExpiry(time.Now()))
		if text, _ := m.last(); !containsMarker(text, "common_settings_save_failed") {
			t.Errorf("a failed clear drew:\n%s", text)
		}
		if got := settingsRemembersLoreItems(t, env.chat.Id); got != 1 {
			t.Errorf("a failed clear left %d items", got)
		}
	})
}

// TestSettingsRemembersForged: forged, extended and group-menu presses are refused with the invalid-request
// alert; the page actions are refused in step 1 with no lookup.
func TestSettingsRemembersForged(t *testing.T) {
	env, m := settingsRemembersMenu(t, true, true, true)
	lookups := func() int { return len(env.fake.callsFor("getChatMember")) }
	wantInvalid := func(name string, press func()) {
		t.Helper()
		before := lookups()
		press()
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
			t.Errorf("%s answered %q (alert %v), want the invalid-request alert", name, answer, alert)
		}
		if got := lookups(); got != before {
			t.Errorf("%s made %d getChatMember calls, want 0", name, got-before)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("%s wrote %d presence rows", name, got)
		}
	}
	good := settingsCardExpiry(time.Now())
	for _, code := range []string{settingsActPresenceRemembers, settingsActPresenceLoreClearAsk} {
		wantInvalid(code+" with an extra key", func() { m.press("a", code, "x", "1") })
	}
	wantInvalid("pj with an extra key", func() { m.press("a", settingsActPresenceLoreClearYes, "e", good, "x", "1") })
	wantInvalid("pj without e", func() { m.press("a", settingsActPresenceLoreClearYes) })
	for _, e := range []string{"", "0", "-1", "x", "01x", "99999999999999999999"} {
		wantInvalid("pj with e="+e, func() { m.press("a", settingsActPresenceLoreClearYes, "e", e) })
	}
	for _, control := range []string{settingsPresenceControlLore, settingsPresenceControlSummaries, settingsPresenceControlSlang, settingsPresenceControlFollowups, settingsPresenceControlRoomMemory} {
		for _, v := range []string{"2", "-1", "", "x", "01"} {
			wantInvalid(fmt.Sprintf("%s v=%q", control, v), func() {
				m.press("a", settingsActToggle, "p", settingsPagePresence, "t", control, "v", v)
			})
		}
		wantInvalid(control+" with st", func() {
			m.press("a", settingsActSet, "p", settingsPagePresence, "t", control, "v", "1")
		})
	}

	// A group menu's press (u in place of c): the page actions are refused in step 1 with no lookup; a control
	// has no owner field of its own to check there, so its press is refused by the page right after the
	// pipeline's live admin check and writes nothing.
	groupMsg := env.openMenu(m.user)
	for name, kv := range map[string][]string{
		"open": {"a", settingsActPresenceRemembers},
		"ask":  {"a", settingsActPresenceLoreClearAsk},
		"yes":  {"a", settingsActPresenceLoreClearYes, "e", good},
	} {
		wantInvalid("a group menu's "+name, func() { env.press(m.user, groupMsg, env.groupFields(m.user, kv...)) })
	}
	for name, control := range map[string]string{
		"lore":        settingsPresenceControlLore,
		"summaries":   settingsPresenceControlSummaries,
		"slang":       settingsPresenceControlSlang,
		"follow-ups":  settingsPresenceControlFollowups,
		"room memory": settingsPresenceControlRoomMemory,
	} {
		env.press(m.user, groupMsg, env.groupFields(m.user, "a", settingsActToggle, "p", settingsPagePresence, "t", control, "v", "1"))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
			t.Errorf("a group menu's %s toggle answered %q (alert %v), want the invalid-request alert", name, answer, alert)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("a group menu's %s toggle wrote %d presence rows", name, got)
		}
	}
}

// TestSettingsAuthorityRemembers: an administrator without can_change_info opens the sub-page but every
// write is the settings_no_change_info alert with nothing written.
func TestSettingsAuthorityRemembers(t *testing.T) {
	env, _ := newSettingsPersonalityEnv(t)
	settingsSpeakingOwner(t, env, true, true)
	if err := chatconv.SetMemoriesEnabled(context.Background(), env.chat.Id, true, 1); err != nil {
		t.Fatal(err)
	}
	chatID := env.chat.Id
	t.Cleanup(func() {
		_ = grouplore.DeleteChat(context.Background(), chatID)
		_ = followup.DeleteChat(context.Background(), chatID)
	})
	settingsRemembersSeedLore(t, chatID, "Fridays are quiz night")
	listEditAdmin(env.settingsEnv, env.chat, env.admin, false)
	m := settingsListOpenMenuPage(env, env.chat, env.admin, settingsPagePresence)
	m.press("a", settingsActPresencePersonality)
	m.press("a", settingsActPresenceRemembers)
	if text, _ := m.last(); !containsMarker(text, "settings_pm_intro") {
		t.Fatalf("an administrator without can_change_info could not open the sub-page:\n%s", text)
	}
	expiry := settingsCardExpiry(time.Now())
	for _, kv := range [][]string{
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlLore, "v", "1"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlSummaries, "v", "1"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlSlang, "v", "1"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlFollowups, "v", "1"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlRoomMemory, "v", "1"},
		{"a", settingsActPresenceLoreClearAsk},
		{"a", settingsActPresenceLoreClearYes, "e", expiry},
	} {
		settingsSpeakingAlert(t, env, m, "settings_no_change_info", kv...)
	}
	if got := settingsPresenceRows(t, chatID); got != 0 {
		t.Errorf("refused presses wrote %d presence rows", got)
	}
	if got := settingsRemembersLoreItems(t, chatID); got != 1 {
		t.Errorf("a refused Clear left %d lore items, want 1", got)
	}
}

// TestSettingsRemembersStaffGroup: a Staff Group gets the generic invalid-request alert on every press and an
// unreadable Staff Group row is the cannot-open edit, with nothing read or written.
func TestSettingsRemembersStaffGroup(t *testing.T) {
	env, m := settingsRemembersMenu(t, true, true, true)
	settingsRemembersSeedLore(t, env.chat.Id, "Fridays are quiz night")
	var reads atomic.Int32
	mreqSwap(t, &settingsRemembersLoreRead, func(ctx context.Context, chatID int64) (grouplore.Lore, error) {
		reads.Add(1)
		return grouplore.Get(ctx, chatID)
	})
	var clears atomic.Int32
	mreqSwap(t, &chatLoreClearChat, func(context.Context, int64) error { clears.Add(1); return nil })
	expiry := settingsCardExpiry(time.Now())
	presses := [][]string{
		{"a", settingsActPresenceRemembers},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlLore, "v", "1"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlSummaries, "v", "1"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlSlang, "v", "1"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlFollowups, "v", "1"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlRoomMemory, "v", "1"},
		{"a", settingsActPresenceLoreClearAsk},
		{"a", settingsActPresenceLoreClearYes, "e", expiry},
	}
	mreqSwap(t, &settingsPresenceStaffLookup, func(int64) (*models.StaffGroup, error) {
		return &models.StaffGroup{ChatID: env.chat.Id}, nil
	})
	for _, kv := range presses {
		settingsSpeakingAlert(t, env, m, "common_callback_invalid_request", kv...)
	}
	mreqSwap(t, &settingsPresenceStaffLookup, func(int64) (*models.StaffGroup, error) { return nil, errors.New("db down") })
	for _, kv := range presses {
		m.press(kv...)
		if text, _ := m.last(); !containsMarker(text, "settings_cannot_open") {
			t.Errorf("an unreadable Staff Group row drew for %v:\n%s", kv, text)
		}
	}
	if got := reads.Load(); got != 0 {
		t.Errorf("a Staff Group press read the lore %d times", got)
	}
	if got := clears.Load(); got != 0 {
		t.Errorf("a Staff Group press cleared the lore %d times", got)
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("a Staff Group wrote %d presence rows", got)
	}
}

func settingsRemembersWorstScreens(tr *i18n.Translator, v settingsView) map[string]settingsScreen {
	warn := settingsNoticeWarn(settingsText(tr, "common_settings_save_failed"))
	full := settingsRemembersState{LoreItems: grouplore.MaxItems, Followups: followup.MaxOpenPerChat, LoreUnlocked: true, FollowupsUnlocked: true, RoomUnlocked: true}
	on := presence.Settings{LoreEnabled: true, SlangEnabled: true, SummariesEnabled: true, FollowupsEnabled: true, RoomMemoryEnabled: true}
	return map[string]settingsScreen{
		"empty":             renderSettingsPresenceRemembers(v, presence.Settings{}, settingsRemembersState{}, ""),
		"full, warn notice": renderSettingsPresenceRemembers(v, on, full, warn),
		"switches on, locked": renderSettingsPresenceRemembers(v, on, settingsRemembersState{
			LoreItems: grouplore.MaxItems, Followups: 99999,
		}, warn),
		"card":                               renderSettingsPresenceLoreClearCard(v),
		"personality with the Remembers row": renderSettingsPresencePersonality(v, presence.Settings{ReactTopics: strings.Repeat("Ж&", 10)}, true, ""),
	}
}

// TestSettingsRemembersCallbackBytes: every button of the sub-page, the card and the Personality page's new
// row is at most 64 bytes at a 14-character chat ID and a 10-digit user ID, in every state.
func TestSettingsRemembersCallbackBytes(t *testing.T) {
	tr := i18n.MustNewTranslator("en")
	for viewName, v := range settingsBlacklistWorstViews(tr) {
		for name, screen := range settingsRemembersWorstScreens(tr, v) {
			if screen.Omitted != 0 {
				t.Errorf("%s %s omitted %d buttons", viewName, name, screen.Omitted)
			}
			for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
				if n := len(button.CallbackData); n < 1 || n > 64 {
					t.Errorf("%s %s: %q carries %d bytes", viewName, name, button.Text, n)
				}
			}
		}
	}
}

// TestSettingsRemembersPageFitsEveryLocale holds every screen inside 3800 UTF-16 units with at most 8 rows,
// two-column cells at most 20 code points and full-width buttons at most 40, in all 8 languages.
func TestSettingsRemembersPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	for _, code := range memberReqScreenLanguages {
		tr := i18n.MustNewTranslator(code)
		for viewName, v := range settingsBlacklistWorstViews(tr) {
			v.GroupTitle = strings.Repeat("Ж", 64)
			for name, screen := range settingsRemembersWorstScreens(tr, v) {
				if units := panelUTF16Len(screen.Text); units == 0 || units > 3800 {
					t.Errorf("%s %s %s is %d UTF-16 units", code, viewName, name, units)
				}
				if rows := len(screen.Keyboard.InlineKeyboard); rows > 8 {
					t.Errorf("%s %s %s has %d rows, want at most 8", code, viewName, name, rows)
				}
				for _, row := range screen.Keyboard.InlineKeyboard {
					for _, button := range row {
						limit := 40
						if len(row) > 1 {
							limit = 20
						}
						if n := utf8.RuneCountInString(button.Text); n > limit {
							t.Errorf("%s %s %s: %q is %d code points in a row of %d, ceiling %d", code, viewName, name, button.Text, n, len(row), limit)
						}
					}
				}
			}
		}
	}
}

// TestPhase38Codes: the sub-page's three action codes belong to page pr and no other page or core action,
// the two controls are registered with the Phase 37 toggle shape, and the page and Main row counts are
// unchanged.
func TestPhase38Codes(t *testing.T) {
	if len(settingsPages) != 36 {
		t.Errorf("registered pages = %d, want 36 (Phase 49 added lb, Phase 50 added kb)", len(settingsPages))
	}
	if settingsMainOwnerRows != 18 {
		t.Errorf("settingsMainOwnerRows = %d, want 18", settingsMainOwnerRows)
	}
	for code, want := range map[string]string{
		settingsActPresenceRemembers:    "pm",
		settingsActPresenceLoreClearAsk: "pq",
		settingsActPresenceLoreClearYes: "pj",
	} {
		if code != want {
			t.Errorf("action code = %q, want %q", code, want)
		}
		entry, ok := settingsActions[code]
		if !ok || entry.pageKey != settingsPagePresence {
			t.Errorf("code %q maps to %+v (registered %v), want page %q", code, entry, ok, settingsPagePresence)
		}
		if slices.Contains(settingsCoreActions, code) {
			t.Errorf("code %q collides with a core action", code)
		}
		for key, page := range settingsPages {
			if key == settingsPagePresence {
				continue
			}
			if _, dup := page.Actions[code]; dup {
				t.Errorf("code %q collides with page %q", code, key)
			}
		}
	}
	pr, _ := settingsPageByKey(settingsPagePresence)
	for control, want := range map[string]string{
		settingsPresenceControlLore:       "lo",
		settingsPresenceControlSummaries:  "su",
		settingsPresenceControlFollowups:  "fu",
		settingsPresenceControlRoomMemory: "rm",
	} {
		if control != want {
			t.Errorf("control code = %q, want %q", control, want)
		}
		def, ok := pr.Controls[control]
		if !ok {
			t.Errorf("control %q is not registered on page %q", control, settingsPagePresence)
			continue
		}
		if def.Right != settingsRightChangeInfo {
			t.Errorf("control %q right = %v, want settingsRightChangeInfo", control, def.Right)
		}
		if !slices.Equal(def.Actions, []string{settingsActToggle}) {
			t.Errorf("control %q actions = %v, want [%s]", control, def.Actions, settingsActToggle)
		}
		if def.Validate == nil || !def.Validate("0") || !def.Validate("1") || def.Validate("2") || def.Validate("") {
			t.Errorf("control %q does not validate like settingsEditSwitchValue", control)
		}
	}
	for code, right := range map[string]settingsRight{
		settingsActPresenceRemembers:    settingsRightAdmin,
		settingsActPresenceLoreClearAsk: settingsRightChangeInfo,
		settingsActPresenceLoreClearYes: settingsRightChangeInfo,
	} {
		if got := pr.Actions[code].Right; got != right {
			t.Errorf("action %q right = %v, want %v", code, got, right)
		}
	}
}

// TestSettingsRememberRoomMemory (MEM-03): the room memory switch needs the owner's Conversations, then
// Message log, then Memory; turning it on stores the admins' switch only, turning it off always works, writes no
// deletion of any note, a press of the stored value writes nothing, and the sub-page keeps its six rows and its
// callbacks inside 64 bytes.
func TestSettingsRememberRoomMemory(t *testing.T) {
	room := func(v string) []string {
		return []string{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlRoomMemory, "v", v}
	}
	for _, tc := range []struct {
		name                string
		conv, log, memories bool
		want                string
	}{
		{"conversations off", false, true, true, "settings_ps_need_owner"},
		{"log off", true, false, true, "settings_ps_need_log"},
		{"memories off", true, true, false, "settings_pm_need_memories"},
		{"all on", true, true, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, m := settingsRemembersMenu(t, tc.conv, tc.log, tc.memories)
			if tc.want != "" {
				settingsSpeakingAlert(t, env, m, tc.want, room("1")...)
				if settingsPresenceStored(t, env.chat.Id).RoomMemoryEnabled {
					t.Error("a refused enable stored the switch")
				}
				return
			}
			m.press(room("1")...)
			if !settingsPresenceStored(t, env.chat.Id).RoomMemoryEnabled {
				t.Fatal("room memory was not turned on with its gate open")
			}
			button, ok := m.markedButton("settings_btn_pm_room")
			if !ok {
				t.Fatal("no room memory toggle")
			}
			if fields := settingsButtonFields(t, button); fields["t"] != settingsPresenceControlRoomMemory || fields["v"] != "0" || len(button.CallbackData) > 64 {
				t.Errorf("a stored-on room memory toggle must target Off in at most 64 bytes: %v", fields)
			}
			_, keyboard := m.last()
			if rows := len(keyboard); rows > 6 {
				t.Errorf("the sub-page has %d rows, want at most 6", rows)
			}
		})
	}

	t.Run("Off always works and deletes no note", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, false, false, false)
		ctx := context.Background()
		if err := presence.SetRoomMemoryEnabled(ctx, env.chat.Id, true, 1); err != nil {
			t.Fatal(err)
		}
		chatMemorySeed(t, env.chat.Id, 77, "Keeps bees")
		t.Cleanup(func() { _ = membermem.DeleteChat(context.Background(), env.chat.Id) })
		m.press(room("0")...)
		if settingsPresenceStored(t, env.chat.Id).RoomMemoryEnabled {
			t.Error("Off was refused with every owner switch off")
		}
		if got := chatMemoryNotes(t, env.chat.Id, 77); len(got) != 1 {
			t.Errorf("turning room memory off changed the stored notes: %q", got)
		}
	})

	t.Run("a press of the stored value writes nothing", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		var writes atomic.Int32
		mreqSwap(t, &presenceWrites.RoomMemoryEnabled, func(context.Context, int64, bool, int64) error { writes.Add(1); return nil })
		m.press(room("0")...)
		if writes.Load() != 0 {
			t.Errorf("a press of the stored value made %d writes", writes.Load())
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("a press of the stored value created %d presence rows", got)
		}
	})

	t.Run("an unreadable owner switch is the cannot-open edit", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, true)
		mreqSwap(t, &settingsPresenceChatRead, func(context.Context, int64) (chatconv.Settings, error) {
			return chatconv.Settings{}, errors.New("chatconv down")
		})
		m.press(room("1")...)
		if text, _ := m.last(); !containsMarker(text, "settings_cannot_open") {
			t.Errorf("an unreadable owner setting drew:\n%s", text)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("an unreadable owner setting still wrote %d presence rows", got)
		}
	})

	t.Run("a switch stored on with an owner switch off says it is inactive", func(t *testing.T) {
		withRealLocales(t)
		tr := i18n.MustNewTranslator("en")
		v := settingsView{Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1009999999999999", GroupID: -1009999999999999, GroupTitle: "G"}
		stored := presence.Settings{RoomMemoryEnabled: true}
		locked := renderSettingsPresenceRemembers(v, stored, settingsRemembersState{LoreUnlocked: true, FollowupsUnlocked: true}, "")
		open := renderSettingsPresenceRemembers(v, stored, settingsRemembersState{LoreUnlocked: true, FollowupsUnlocked: true, RoomUnlocked: true}, "")
		note := settingsText(tr, "settings_pm_inactive_note")
		if !strings.Contains(locked.Text, note) || strings.Contains(open.Text, note) {
			t.Errorf("the inactive note must show for a locked stored room switch only:\nLOCKED:\n%s\nOPEN:\n%s", locked.Text, open.Text)
		}
		if !strings.Contains(open.Text, "Room memory: ✅ On") {
			t.Errorf("the room memory line is missing:\n%s", open.Text)
		}
	})
}

// TestSettingsRememberSummaries covers the Summaries switch on the Remembers sub-page:
// owner gates (Conversations, then Message log), Off deleting stored summaries even when locked,
// On clearing leftovers first, idempotent presses writing nothing, failed saves, and button bounds.
func TestSettingsRememberSummaries(t *testing.T) {
	summaries := func(v string) []string {
		return []string{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlSummaries, "v", v}
	}
	seedSummary := func(t *testing.T, chatID int64) {
		t.Helper()
		t.Cleanup(func() { _ = topicsummary.DeleteChat(context.Background(), chatID) })
		if _, err := topicsummary.ReplaceIf(context.Background(), chatID, 4, topicsummary.Summary{}, "Weekend hiking topic summary.", 15); err != nil {
			t.Fatalf("seed summary: %v", err)
		}
	}
	summaryCount := func(t *testing.T, chatID int64) int {
		t.Helper()
		s, err := topicsummary.Get(context.Background(), chatID, 4)
		if err != nil {
			t.Fatalf("topicsummary.Get: %v", err)
		}
		if s.Text == "" {
			return 0
		}
		return 1
	}

	for _, tc := range []struct {
		name      string
		conv, log bool
		want      string
	}{
		{"conversations off", false, true, "settings_ps_need_owner"},
		{"log off", true, false, "settings_ps_need_log"},
		{"both on", true, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, m := settingsRemembersMenu(t, tc.conv, tc.log, false)
			if tc.want != "" {
				settingsSpeakingAlert(t, env, m, tc.want, summaries("1")...)
				if settingsPresenceStored(t, env.chat.Id).SummariesEnabled {
					t.Error("a refused enable stored the switch")
				}
				return
			}
			m.press(summaries("1")...)
			if !settingsPresenceStored(t, env.chat.Id).SummariesEnabled {
				t.Fatal("summaries was not turned on with its gate open")
			}
			button, ok := m.markedButton("settings_btn_pm_summaries")
			if !ok {
				t.Fatal("no summaries toggle")
			}
			if fields := settingsButtonFields(t, button); fields["t"] != settingsPresenceControlSummaries || fields["v"] != "0" || len(button.CallbackData) > 64 {
				t.Errorf("a stored-on summaries toggle must target Off in at most 64 bytes: %v", fields)
			}
			text, keyboard := m.last()
			if !containsMarker(text, "settings_pm_line_summaries") || !containsMarker(text, "settings_pm_hint_summaries") {
				t.Errorf("missing summary body lines:\n%s", text)
			}
			if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{1, 1, 1, 1, 1, 2}) {
				t.Errorf("row widths = %v, want [1 1 1 1 1 2]", widths)
			}
		})
	}

	t.Run("Off always works and deletes stored summaries", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, false, false, false)
		if err := presence.SetSummariesEnabled(context.Background(), env.chat.Id, true, 1); err != nil {
			t.Fatal(err)
		}
		seedSummary(t, env.chat.Id)
		m.press(summaries("0")...)
		if settingsPresenceStored(t, env.chat.Id).SummariesEnabled {
			t.Error("Off was refused with owner switches off")
		}
		if got := summaryCount(t, env.chat.Id); got != 0 {
			t.Errorf("Off left %d topic summaries", got)
		}
	})

	t.Run("turning summaries on clears leftovers first", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, false)
		seedSummary(t, env.chat.Id)
		m.press(summaries("1")...)
		if got := summaryCount(t, env.chat.Id); got != 0 {
			t.Errorf("On kept %d leftover topic summaries", got)
		}
	})

	t.Run("a press of the stored value writes nothing", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, false)
		var writes atomic.Int32
		mreqSwap(t, &presenceWrites.SummariesEnabled, func(context.Context, int64, bool, int64) error { writes.Add(1); return nil })
		m.press(summaries("0")...)
		if writes.Load() != 0 {
			t.Errorf("a press of the stored value made %d writes", writes.Load())
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("a press of the stored value created %d presence rows", got)
		}
	})

	t.Run("a failed write redraws stored state with save-failed notice", func(t *testing.T) {
		env, m := settingsRemembersMenu(t, true, true, false)
		mreqSwap(t, &presenceWrites.SummariesEnabled, func(context.Context, int64, bool, int64) error { return errors.New("db down") })
		m.press(summaries("1")...)
		if text, _ := m.last(); !containsMarker(text, "common_settings_save_failed") {
			t.Errorf("a failed save drew:\n%s", text)
		}
		if settingsPresenceStored(t, env.chat.Id).SummariesEnabled {
			t.Error("a failed write turned summaries on")
		}
	})
}
