//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberactivity"
	"github.com/uasneppy/Xenobot-72/xenobot/db/milestones"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// settingsCommunityCleanup removes the group's Phase 47 rows at the end of the test.
func settingsCommunityCleanup(t *testing.T, chatID int64) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		_ = birthdays.DeleteChat(ctx, chatID)
		_ = milestones.DeleteChat(ctx, chatID)
		_ = memberactivity.DeleteChat(ctx, chatID)
	})
}

// settingsCommunityMenu is the private Presence menu of a group whose owner switches are off (no Conversations
// or Message log is needed by this page), with pc and then cb opened.
func settingsCommunityMenu(t *testing.T) (*settingsListEnv, *settingsBlacklistMenu) {
	t.Helper()
	env, m := newSettingsPersonalityEnv(t)
	settingsSpeakingOwner(t, env, false, false)
	settingsCommunityCleanup(t, env.chat.Id)
	m.press("a", settingsActPresenceRoom)
	m.press("a", settingsActPresenceCommunity)
	return env, m
}

// settingsCommunityToggle is the press of one switch with the absolute target v.
func settingsCommunityToggle(control, v string) []string {
	return []string{"a", settingsActToggle, "p", settingsPagePresence, "t", control, "v", v}
}

// settingsCommunityHour is the press of the hour stepper with the absolute target v.
func settingsCommunityHour(v string) []string {
	return []string{"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlBirthdayHour, "v", v}
}

// settingsCommunityHourTarget reads the value the drawn hour stepper would send next.
func settingsCommunityHourTarget(t *testing.T, m *settingsBlacklistMenu) string {
	t.Helper()
	_, kb := m.last()
	btn, ok := settingsChatFind(t, kb, func(f map[string]string) bool { return f["t"] == settingsPresenceControlBirthdayHour })
	if !ok {
		t.Fatalf("no hour stepper drawn: %+v", kb)
	}
	return settingsButtonFields(t, btn)["v"]
}

// TestSettingsCommunity: pc opens cb from its last full-width row; cb draws the three lines, the notice and the
// hint in rows [2 1 1 2] with Back to pc; opening writes nothing; the Birthdays switch writes through its apply
// helper and Off erases the group's birthdays; the hour stepper cycles 6..12; Milestones and Welcome-backs erase
// their own rows; a press of the stored value writes nothing and a failed write says so.
func TestSettingsCommunity(t *testing.T) {
	t.Run("pc opens cb and opening writes nothing", func(t *testing.T) {
		env, m := newSettingsPersonalityEnv(t)
		settingsSpeakingOwner(t, env, false, false)
		m.press("a", settingsActPresenceRoom)
		_, kb := m.last()
		if len(kb) != 8 {
			t.Fatalf("pc has %d rows, want 8", len(kb))
		}
		btn, ok := settingsButtonByMarker(kb, "settings_btn_pc_community")
		if !ok || settingsButtonFields(t, btn)["a"] != settingsActPresenceCommunity {
			t.Fatalf("pc lacks the community button (a=cb): %+v", kb)
		}
		m.tap(btn)
		text, kb := m.last()
		for _, want := range []string{
			"settings_cb_title", "settings_cb_intro", "settings_cb_birthdays_line", "settings_cb_milestones_line",
			"settings_cb_welcomeback_line", "settings_cb_notice", "settings_cb_hint",
		} {
			if !containsMarker(text, want) {
				t.Errorf("cb lacks %s:\n%s", want, text)
			}
		}
		if widths := settingsListRowWidths(kb); !slices.Equal(widths, []int{2, 1, 1, 2}) {
			t.Errorf("cb row widths = %v, want [2 1 1 2]", widths)
		}
		back, ok := settingsButtonByMarker(kb, "settings_btn_back")
		if !ok || settingsButtonFields(t, back)["a"] != settingsActPresenceRoom {
			t.Errorf("cb Back must target pc, got %+v", back)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("opening pc and cb created %d presence rows", got)
		}
	})

	t.Run("Birthdays writes through the apply helper and Off erases the group's birthdays", func(t *testing.T) {
		env, m := settingsCommunityMenu(t)
		sw := communitySwitchTable()[0]
		m.press(settingsCommunityToggle(settingsPresenceControlBirthdays, "1")...)
		if !settingsPresenceStored(t, env.chat.Id).BirthdaysEnabled {
			t.Fatal("Birthdays On was not stored")
		}
		text, kb := m.last()
		if !containsMarker(text, "settings_cb_birthdays_line") {
			t.Fatalf("cb not redrawn:\n%s", text)
		}
		btn, _ := settingsChatFind(t, kb, func(f map[string]string) bool { return f["t"] == settingsPresenceControlBirthdays })
		if got := settingsButtonFields(t, btn)["v"]; got != "0" {
			t.Errorf("the on cell targets %q, want 0", got)
		}

		var writes atomic.Int32
		orig := presenceWrites.BirthdaysEnabled
		presenceWrites.BirthdaysEnabled = func(ctx context.Context, chatID int64, on bool, by int64) error {
			writes.Add(1)
			return orig(ctx, chatID, on, by)
		}
		t.Cleanup(func() { presenceWrites.BirthdaysEnabled = orig })
		m.press(settingsCommunityToggle(settingsPresenceControlBirthdays, "1")...)
		if writes.Load() != 0 {
			t.Errorf("a press of the stored value made %d writes", writes.Load())
		}

		sw.seed(t, env.chat.Id)
		m.press(settingsCommunityToggle(settingsPresenceControlBirthdays, "0")...)
		if settingsPresenceStored(t, env.chat.Id).BirthdaysEnabled {
			t.Error("Birthdays Off was not stored")
		}
		if n := sw.count(t, env.chat.Id); n != 0 {
			t.Errorf("Birthdays Off left %d birthday rows", n)
		}

		presenceWrites.BirthdaysEnabled = func(context.Context, int64, bool, int64) error { return errors.New("bd db down") }
		m.press(settingsCommunityToggle(settingsPresenceControlBirthdays, "1")...)
		if errText, _ := m.last(); !containsMarker(errText, "common_settings_save_failed") {
			t.Errorf("a failed write drew:\n%s", errText)
		}
	})

	t.Run("the hour stepper cycles 6 to 12 and wraps, and a bad write says so", func(t *testing.T) {
		env, m := settingsCommunityMenu(t)
		if got := settingsCommunityHourTarget(t, m); got != "10" {
			t.Errorf("the default hour 9 steps to %q, want 10", got)
		}
		for _, step := range [][2]string{{"10", "11"}, {"11", "12"}, {"12", "6"}, {"6", "7"}} {
			m.press(settingsCommunityHour(step[0])...)
			if got := settingsPresenceStored(t, env.chat.Id).BirthdayHour; strconv.Itoa(got) != step[0] {
				t.Fatalf("hour %s stored %d", step[0], got)
			}
			if got := settingsCommunityHourTarget(t, m); got != step[1] {
				t.Errorf("after %s the stepper targets %q, want %s", step[0], got, step[1])
			}
		}
		orig := presenceWrites.BirthdayHour
		presenceWrites.BirthdayHour = func(context.Context, int64, int, int64) error { return errors.New("bh db down") }
		t.Cleanup(func() { presenceWrites.BirthdayHour = orig })
		m.press(settingsCommunityHour("8")...)
		if errText, _ := m.last(); !containsMarker(errText, "common_settings_save_failed") {
			t.Errorf("a failed hour write drew:\n%s", errText)
		}
	})

	t.Run("Milestones and Welcome-backs erase only their own group's rows when turned off", func(t *testing.T) {
		env, m := settingsCommunityMenu(t)
		other := uniqueModuleChatID()
		settingsCommunityCleanup(t, other)
		for i, control := range map[int]string{1: settingsPresenceControlMilestones, 2: settingsPresenceControlWelcomeBack} {
			sw := communitySwitchTable()[i]
			m.press(settingsCommunityToggle(control, "1")...)
			if !sw.read(settingsPresenceStored(t, env.chat.Id)) {
				t.Fatalf("%s On was not stored", sw.name)
			}
			sw.seed(t, env.chat.Id)
			sw.seed(t, other)
			m.press(settingsCommunityToggle(control, "0")...)
			if sw.read(settingsPresenceStored(t, env.chat.Id)) {
				t.Errorf("%s Off was not stored", sw.name)
			}
			if n := sw.count(t, env.chat.Id); n != 0 {
				t.Errorf("%s Off left %d rows", sw.name, n)
			}
			if n := sw.count(t, other); n != 1 {
				t.Errorf("%s Off touched another group: %d rows, want 1", sw.name, n)
			}
		}
	})
}

// TestSettingsCommunityForged: every forged form of the page's presses is refused in step 1 with no member lookup (a
// group menu's control press is the one exception: the Set function refuses it before any read or write).
func TestSettingsCommunityForged(t *testing.T) {
	env, m := settingsCommunityMenu(t)
	lookups := func() int { return len(env.fake.callsFor("getChatMember")) }
	wantInvalid := func(name string, press func()) {
		t.Helper()
		before := lookups()
		press()
		if ans, alert := env.lastAnswer(); !alert || !strings.Contains(ans, staffMarker("common_callback_invalid_request")) {
			t.Errorf("%s answered %q (alert=%v), want common_callback_invalid_request", name, ans, alert)
		}
		if got := lookups(); got != before {
			t.Errorf("%s made %d getChatMember calls, want 0", name, got-before)
		}
	}
	for _, bad := range []string{"", "5", "13", "09", "006", "-1", "x", "+9"} {
		wantInvalid("bh v="+bad, func() { m.press(settingsCommunityHour(bad)...) })
	}
	for _, ctrl := range []string{settingsPresenceControlBirthdays, settingsPresenceControlMilestones, settingsPresenceControlWelcomeBack} {
		for _, bad := range []string{"", "2", "01", "x"} {
			wantInvalid(ctrl+" v="+bad, func() { m.press(settingsCommunityToggle(ctrl, bad)...) })
		}
		wantInvalid(ctrl+" with st", func() { m.press("a", settingsActSet, "p", settingsPagePresence, "t", ctrl, "v", "1") })
	}
	wantInvalid("bh with tg", func() { m.press(settingsCommunityToggle(settingsPresenceControlBirthdayHour, "9")...) })
	wantInvalid("cb with an extra key", func() { m.press("a", settingsActPresenceCommunity, "x", "1") })
	groupMsg := env.openMenu(m.user)
	wantInvalid("group menu cb", func() { env.press(m.user, groupMsg, env.groupFields(m.user, "a", settingsActPresenceCommunity)) })
	// A control carries no step-1 check of the menu kind (its Validate sees only v), so a group menu's control
	// press passes the member check and is refused by the Set function before any read or write.
	env.press(m.user, groupMsg, env.groupFields(m.user, settingsCommunityToggle(settingsPresenceControlBirthdays, "1")...))
	if ans, alert := env.lastAnswer(); !alert || !strings.Contains(ans, staffMarker("common_callback_invalid_request")) {
		t.Errorf("group menu bd answered %q (alert=%v), want common_callback_invalid_request", ans, alert)
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("forged presses wrote %d presence rows", got)
	}
}

// TestSettingsAuthorityCommunity: an administrator without can_change_info opens cb but every write is the
// settings_no_change_info alert; an administrator the owner gate refuses is refused at the gate; the creator writes
// (TestSettingsCommunity). The page needs no Owner Conversations switch (P47-08).
func TestSettingsAuthorityCommunity(t *testing.T) {
	resetSettingsOwnerMemo(t)
	env, _ := newSettingsPersonalityEnv(t)
	settingsSpeakingOwner(t, env, false, false)
	settingsCommunityCleanup(t, env.chat.Id)
	listEditAdmin(env.settingsEnv, env.chat, env.admin, false)
	m := settingsListOpenMenuPage(env, env.chat, env.admin, settingsPagePresence)
	m.press("a", settingsActPresenceCommunity)
	if text, _ := m.last(); !containsMarker(text, "settings_cb_intro") {
		t.Fatalf("an administrator without can_change_info could not open cb:\n%s", text)
	}
	writes := [][]string{
		settingsCommunityToggle(settingsPresenceControlBirthdays, "1"),
		settingsCommunityHour("8"),
		settingsCommunityToggle(settingsPresenceControlMilestones, "1"),
		settingsCommunityToggle(settingsPresenceControlWelcomeBack, "1"),
	}
	for _, kv := range writes {
		settingsSpeakingAlert(t, env, m, "settings_no_change_info", kv...)
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("a read-only administrator wrote %d presence rows", got)
	}

	// With can_change_info back, an administrator the owner gate refuses is refused at the press.
	env.newOwner(env.chat)
	listEditAdmin(env.settingsEnv, env.chat, env.admin, true)
	env.setAdminsAllowed(env.chat.Id, false)
	for _, kv := range writes {
		settingsSpeakingAlert(t, env, m, "settings_gate_owner_only", kv...)
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("a gated administrator wrote %d presence rows", got)
	}
}

// TestSettingsCommunityStaffGroup: in a Staff Group every cb press is refused before any read or write.
func TestSettingsCommunityStaffGroup(t *testing.T) {
	env, m := settingsCommunityMenu(t)
	mreqSwap(t, &settingsPresenceStaffLookup, func(int64) (*models.StaffGroup, error) {
		return &models.StaffGroup{ChatID: env.chat.Id}, nil
	})
	for _, kv := range [][]string{
		{"a", settingsActPresenceCommunity},
		settingsCommunityToggle(settingsPresenceControlBirthdays, "1"),
		settingsCommunityHour("8"),
		settingsCommunityToggle(settingsPresenceControlMilestones, "1"),
		settingsCommunityToggle(settingsPresenceControlWelcomeBack, "1"),
	} {
		settingsSpeakingAlert(t, env, m, "common_callback_invalid_request", kv...)
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("Staff Group presses wrote %d presence rows", got)
	}
}

// TestSettingsCommunityCallbackBytes: every button of cb and of pc stays within 64 bytes at the worst chat ID in
// every stored state.
func TestSettingsCommunityCallbackBytes(t *testing.T) {
	withRealLocales(t)
	tr := i18n.MustNewTranslator("en")
	v := settingsView{
		Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1009999999999999",
		GroupID: -1009999999999999, GroupTitle: strings.Repeat("Ж", 64), OpenerName: "N", Owner: true,
	}
	for _, on := range []bool{false, true} {
		for hour := presence.MinBirthdayHour; hour <= presence.MaxBirthdayHour; hour++ {
			stored := presence.Settings{BirthdaysEnabled: on, BirthdayHour: hour, MilestonesEnabled: on, WelcomeBackEnabled: on}
			for name, screen := range map[string]settingsScreen{
				"cb": renderSettingsPresenceCommunity(v, stored, ""),
				"pc": renderSettingsPresenceRoomCatchup(v, stored, on, on, ""),
			} {
				if screen.Omitted != 0 {
					t.Errorf("%s on=%t hour=%d omitted %d buttons", name, on, hour, screen.Omitted)
				}
				for _, btn := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
					if n := len(btn.CallbackData); n < 1 || n > 64 {
						t.Errorf("%s button %q has %d bytes", name, btn.Text, n)
					}
				}
			}
		}
	}
}

// TestPhase47Codes: cb belongs to page pr alone and is no core action; bd, bh, ms and wb are controls of pr with
// the can_change_info right and the expected core actions; the page and row counts the grid tests pin are unchanged.
func TestPhase47Codes(t *testing.T) {
	if len(settingsPages) != 31 || settingsMainOwnerRows != 17 {
		t.Errorf("pages = %d, owner rows = %d, want 31 and 17", len(settingsPages), settingsMainOwnerRows)
	}
	if settingsActPresenceCommunity != "cb" {
		t.Errorf("settingsActPresenceCommunity = %q, want cb", settingsActPresenceCommunity)
	}
	entry, ok := settingsActions[settingsActPresenceCommunity]
	if !ok || entry.pageKey != settingsPagePresence {
		t.Errorf("action cb maps to %+v (registered %v)", entry, ok)
	}
	if slices.Contains(settingsCoreActions, settingsActPresenceCommunity) {
		t.Error("action cb collides with a core action")
	}
	for key, page := range settingsPages {
		if _, dup := page.Actions[settingsActPresenceCommunity]; dup && key != settingsPagePresence {
			t.Errorf("action cb is also registered by page %q", key)
		}
	}
	pr, _ := settingsPageByKey(settingsPagePresence)
	for ctrl, actions := range map[string][]string{
		settingsPresenceControlBirthdays:    {settingsActToggle},
		settingsPresenceControlBirthdayHour: {settingsActSet},
		settingsPresenceControlMilestones:   {settingsActToggle},
		settingsPresenceControlWelcomeBack:  {settingsActToggle},
	} {
		def, ok := pr.Controls[ctrl]
		if !ok || def.Right != settingsRightChangeInfo || !slices.Equal(def.Actions, actions) {
			t.Errorf("control %q = %+v (ok=%v), want settingsRightChangeInfo with actions %v", ctrl, def, ok, actions)
		}
	}
	if got := strings.Join([]string{
		settingsPresenceControlBirthdays, settingsPresenceControlBirthdayHour,
		settingsPresenceControlMilestones, settingsPresenceControlWelcomeBack,
	}, ","); got != "bd,bh,ms,wb" {
		t.Errorf("control codes = %s, want bd,bh,ms,wb", got)
	}
}

// TestSettingsCommunityPageFitsEveryLocale: cb in all 8 languages, every stored combination of the three switches
// and the hours 6 and 12, under the longest notice, fits 3800 UTF-16 units in rows [2 1 1 2], with half-width cells
// of at most 20 code points and full-width buttons of at most 40.
func TestSettingsCommunityPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	for _, code := range memberReqScreenLanguages {
		tr := i18n.MustNewTranslator(code)
		v := settingsBlacklistWorstViews(tr)["private"]
		v.GroupTitle = strings.Repeat("Ж", 64)
		warn := settingsNoticeWarn(settingsText(tr, "common_settings_save_failed"))
		for mask := range 8 {
			for _, hour := range []int{presence.MinBirthdayHour, presence.MaxBirthdayHour} {
				stored := presence.Settings{
					BirthdaysEnabled: mask&1 != 0, MilestonesEnabled: mask&2 != 0, WelcomeBackEnabled: mask&4 != 0,
					BirthdayHour: hour,
				}
				screen := renderSettingsPresenceCommunity(v, stored, warn)
				if units := panelUTF16Len(screen.Text); units == 0 || units > 3800 {
					t.Errorf("%s cb mask=%d hour=%d is %d UTF-16 units", code, mask, hour, units)
				}
				if widths := settingsListRowWidths(screen.Keyboard.InlineKeyboard); !slices.Equal(widths, []int{2, 1, 1, 2}) {
					t.Errorf("%s cb mask=%d hour=%d row widths = %v, want [2 1 1 2]", code, mask, hour, widths)
				}
				for _, row := range screen.Keyboard.InlineKeyboard {
					limit := 40
					if len(row) > 1 {
						limit = 20
					}
					for _, btn := range row {
						if n := utf8.RuneCountInString(btn.Text); n > limit {
							t.Errorf("%s cb mask=%d: %q is %d code points in a row of %d (ceiling %d)", code, mask, btn.Text, n, len(row), limit)
						}
					}
				}
			}
		}
	}
}
