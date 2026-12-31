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
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

func settingsRitualsMenu(t *testing.T, conv, logOn bool) (*settingsListEnv, *settingsBlacklistMenu) {
	t.Helper()
	env, m := settingsSpeakingMenu(t, conv, logOn)
	m.press("a", settingsActPresenceRituals)
	return env, m
}

func settingsRitualsAlert(t *testing.T, env *settingsListEnv, m *settingsBlacklistMenu, want string, kv ...string) {
	t.Helper()
	settingsSpeakingAlert(t, env, m, want, kv...)
}

func TestSettingsRituals(t *testing.T) {
	t.Run("Gestures opens Rituals & Digest with zero DB writes and Back returns to Gestures", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, true, true)
		_, kb := m.last()
		ritualsBtn, ok := settingsButtonByMarker(kb, "settings_btn_pa_rituals")
		if !ok {
			t.Fatalf("Gestures page missing Rituals & Digest button: %+v", kb)
		}
		m.tap(ritualsBtn)
		text, kb := m.last()
		for _, want := range []string{
			"settings_pi_title", "settings_pi_intro",
			"settings_pi_morning_line", "settings_pi_night_line",
			"settings_pi_digest_line", "settings_pi_topic_general",
			"settings_pi_hint",
		} {
			if !containsMarker(text, want) {
				t.Errorf("pi screen lacks %s:\n%s", want, text)
			}
		}
		if widths := settingsListRowWidths(kb); !slices.Equal(widths, []int{2, 2, 1, 2, 1, 2}) {
			t.Errorf("pi default row widths = %v, want [2 2 1 2 1 2]", widths)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("opening pi created %d presence rows", got)
		}
		back, ok := settingsButtonByMarker(kb, "settings_btn_back")
		if !ok || settingsButtonFields(t, back)["a"] != settingsActPresenceGestures {
			t.Errorf("pi Back must target pa, got %+v", back)
		}
	})

	t.Run("steppers cycle bounds and po unlinks RitualThreadID to 0", func(t *testing.T) {
		env, m := settingsRitualsMenu(t, true, true)
		ctx := context.Background()
		if err := presence.SetRitualThreadID(ctx, env.chat.Id, 4567, 1); err != nil {
			t.Fatal(err)
		}
		m.press("a", settingsActPresenceRituals)
		text, kb := m.last()
		if !containsMarker(text, "settings_pi_topic_set") || !strings.Contains(text, "4567") {
			t.Errorf("linked pi screen missing topic 4567:\n%s", text)
		}
		if widths := settingsListRowWidths(kb); !slices.Equal(widths, []int{2, 2, 1, 2, 1, 1, 2}) {
			t.Errorf("linked pi row widths = %v, want [2 2 1 2 1 1 2]", widths)
		}

		// Step rh 7 -> 8 -> ... -> 12 -> 5
		m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlMorningHour, "v", "12")
		if got := settingsPresenceStored(t, env.chat.Id).RitualMorningHour; got != 12 {
			t.Fatalf("rh=12 stored %d", got)
		}
		m.press("a", settingsActPresenceRituals)
		_, kb = m.last()
		rhBtn, _ := settingsChatFind(t, kb, func(f map[string]string) bool {
			return f["t"] == settingsPresenceControlMorningHour
		})
		if got := settingsButtonFields(t, rhBtn)["v"]; got != "5" {
			t.Errorf("morning hour after 12 targets %q, want 5", got)
		}

		// Step nh 22 -> 23 -> 18
		m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlNightHour, "v", "23")
		if got := settingsPresenceStored(t, env.chat.Id).RitualNightHour; got != 23 {
			t.Fatalf("nh=23 stored %d", got)
		}
		_, kb = m.last()
		nhBtn, _ := settingsChatFind(t, kb, func(f map[string]string) bool {
			return f["t"] == settingsPresenceControlNightHour
		})
		if got := settingsButtonFields(t, nhBtn)["v"]; got != "18" {
			t.Errorf("night hour after 23 targets %q, want 18", got)
		}

		// Step wy 0 -> 1 -> 6 -> 0 and wh {9,12,18,20,21}
		m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlDigestWeekday, "v", "6")
		if got := settingsPresenceStored(t, env.chat.Id).DigestWeekday; got != 6 {
			t.Fatalf("wy=6 stored %d", got)
		}
		_, kb = m.last()
		wyBtn, _ := settingsChatFind(t, kb, func(f map[string]string) bool {
			return f["t"] == settingsPresenceControlDigestWeekday
		})
		if got := settingsButtonFields(t, wyBtn)["v"]; got != "0" {
			t.Errorf("digest weekday after 6 targets %q, want 0", got)
		}

		m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlDigestHour, "v", "21")
		if got := settingsPresenceStored(t, env.chat.Id).DigestHour; got != 21 {
			t.Fatalf("wh=21 stored %d", got)
		}
		_, kb = m.last()
		whBtn, _ := settingsChatFind(t, kb, func(f map[string]string) bool {
			return f["t"] == settingsPresenceControlDigestHour
		})
		if got := settingsButtonFields(t, whBtn)["v"]; got != "9" {
			t.Errorf("digest hour after 21 targets %q, want 9", got)
		}

		// Unlink topic po -> clears RitualThreadID to 0 and hides po row.
		unlinkBtn, ok := settingsChatFind(t, kb, func(f map[string]string) bool {
			return f["a"] == settingsActPresenceRitualUnlink
		})
		if !ok {
			t.Fatalf("linked pi missing po unlink button: %+v", kb)
		}
		m.tap(unlinkBtn)
		text, kb = m.last()
		if !containsMarker(text, "ritual_unset_done") || !containsMarker(text, "settings_pi_topic_general") {
			t.Errorf("after po unlink screen:\n%s", text)
		}
		if got := settingsPresenceStored(t, env.chat.Id).RitualThreadID; got != 0 {
			t.Errorf("after po unlink RitualThreadID = %d, want 0", got)
		}
		if widths := settingsListRowWidths(kb); !slices.Equal(widths, []int{2, 2, 1, 2, 1, 2}) {
			t.Errorf("unlinked pi row widths = %v, want [2 2 1 2 1 2]", widths)
		}

		// Idempotent press writes nothing; write error shows common_settings_save_failed.
		var writes atomic.Int32
		origMorning := presenceWrites.RitualMorningHour
		presenceWrites.RitualMorningHour = func(ctx context.Context, chatID int64, hour int, by int64) error {
			writes.Add(1)
			return origMorning(ctx, chatID, hour, by)
		}
		t.Cleanup(func() { presenceWrites.RitualMorningHour = origMorning })
		m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlMorningHour, "v", "12")
		if writes.Load() != 0 {
			t.Errorf("idempotent rh=12 made %d writes, want 0", writes.Load())
		}
		presenceWrites.RitualMorningHour = func(context.Context, int64, int, int64) error { return errors.New("rh db down") }
		m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlMorningHour, "v", "5")
		if errText, _ := m.last(); !containsMarker(errText, "common_settings_save_failed") {
			t.Errorf("rh write error drew:\n%s", errText)
		}
	})
}

func TestSettingsRitualsGates(t *testing.T) {
	t.Run("both off: rn/rg need conv, wd needs conv, steppers and Off always work", func(t *testing.T) {
		env, m := settingsRitualsMenu(t, false, false)
		settingsRitualsAlert(t, env, m, "settings_ps_need_owner", "a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlMorning, "v", "1")
		settingsRitualsAlert(t, env, m, "settings_ps_need_owner", "a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlNight, "v", "1")
		settingsRitualsAlert(t, env, m, "settings_ps_need_owner", "a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlWeeklyDigest, "v", "1")
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Fatalf("refused enables created %d presence rows", got)
		}
		// Off always works even while owner switches are off.
		ctx := context.Background()
		for _, fn := range []func(context.Context, int64, bool, int64) error{
			presence.SetRitualMorning, presence.SetRitualNight, presence.SetWeeklyDigest,
		} {
			if err := fn(ctx, env.chat.Id, true, 1); err != nil {
				t.Fatal(err)
			}
		}
		for _, ctrl := range []string{settingsPresenceControlMorning, settingsPresenceControlNight, settingsPresenceControlWeeklyDigest} {
			m.press("a", settingsActToggle, "p", settingsPagePresence, "t", ctrl, "v", "0")
		}
		stored := settingsPresenceStored(t, env.chat.Id)
		if stored.RitualMorning || stored.RitualNight || stored.WeeklyDigest {
			t.Errorf("Off was refused when locked: %+v", stored)
		}
	})

	t.Run("conv on log off: rn and rg unlock, wd refuses with settings_ps_need_log", func(t *testing.T) {
		env, m := settingsRitualsMenu(t, true, false)
		m.press("a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlMorning, "v", "1")
		m.press("a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlNight, "v", "1")
		settingsRitualsAlert(t, env, m, "settings_ps_need_log", "a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlWeeklyDigest, "v", "1")
		stored := settingsPresenceStored(t, env.chat.Id)
		if !stored.RitualMorning || !stored.RitualNight || stored.WeeklyDigest {
			t.Errorf("conv=true log=false stored %+v", stored)
		}
	})

	t.Run("both on: wd unlocks and pa summarizes 3 on", func(t *testing.T) {
		env, m := settingsRitualsMenu(t, true, true)
		for _, ctrl := range []string{settingsPresenceControlMorning, settingsPresenceControlNight, settingsPresenceControlWeeklyDigest} {
			m.press("a", settingsActToggle, "p", settingsPagePresence, "t", ctrl, "v", "1")
		}
		stored := settingsPresenceStored(t, env.chat.Id)
		if !stored.RitualMorning || !stored.RitualNight || !stored.WeeklyDigest {
			t.Fatalf("both unlocked stored %+v", stored)
		}
		m.press("a", settingsActPresenceGestures)
		paText, _ := m.last()
		if !containsMarker(paText, "settings_pa_rituals_line") || !strings.Contains(paText, staffMarker("settings_state_presence_on")+" 3") {
			t.Errorf("pa missing Rituals 3 on:\n%s", paText)
		}
	})

	t.Run("unreadable owner setting fails closed with zero writes", func(t *testing.T) {
		env, m := settingsRitualsMenu(t, true, true)
		mreqSwap(t, &settingsPresenceChatRead, func(context.Context, int64) (chatconv.Settings, error) {
			return chatconv.Settings{}, errors.New("chatconv down")
		})
		for _, ctrl := range []string{settingsPresenceControlMorning, settingsPresenceControlWeeklyDigest} {
			m.press("a", settingsActToggle, "p", settingsPagePresence, "t", ctrl, "v", "1")
			if text, _ := m.last(); !containsMarker(text, "settings_cannot_open") {
				t.Errorf("%s failed-open drew:\n%s", ctrl, text)
			}
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("fail-closed created %d rows", got)
		}
	})
}

func TestSettingsRitualsForged(t *testing.T) {
	env, m := settingsRitualsMenu(t, true, true)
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

	for _, bad := range []string{"", "4", "05", "13", "-1", "x"} {
		wantInvalid("rh v="+bad, func() {
			m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlMorningHour, "v", bad)
		})
	}
	for _, bad := range []string{"", "17", "24", "018", "-1", "x"} {
		wantInvalid("nh v="+bad, func() {
			m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlNightHour, "v", bad)
		})
	}
	for _, bad := range []string{"", "7", "01", "-1", "x"} {
		wantInvalid("wy v="+bad, func() {
			m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlDigestWeekday, "v", bad)
		})
	}
	for _, bad := range []string{"", "8", "10", "19", "22", "09", "-1", "x"} {
		wantInvalid("wh v="+bad, func() {
			m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlDigestHour, "v", bad)
		})
	}
	for _, ctrl := range []string{settingsPresenceControlMorningHour, settingsPresenceControlNightHour, settingsPresenceControlDigestWeekday, settingsPresenceControlDigestHour} {
		wantInvalid(ctrl+" with tg", func() { m.press("a", settingsActToggle, "p", settingsPagePresence, "t", ctrl, "v", "1") })
	}
	for _, ctrl := range []string{settingsPresenceControlMorning, settingsPresenceControlNight, settingsPresenceControlWeeklyDigest} {
		wantInvalid(ctrl+" with st", func() { m.press("a", settingsActSet, "p", settingsPagePresence, "t", ctrl, "v", "1") })
	}
	wantInvalid("pi with extra key", func() { m.press("a", settingsActPresenceRituals, "x", "1") })
	wantInvalid("po with extra key", func() { m.press("a", settingsActPresenceRitualUnlink, "x", "1") })

	groupMsg := env.openMenu(m.user)
	wantInvalid("group menu pi", func() { env.press(m.user, groupMsg, env.groupFields(m.user, "a", settingsActPresenceRituals)) })
	wantInvalid("group menu po", func() { env.press(m.user, groupMsg, env.groupFields(m.user, "a", settingsActPresenceRitualUnlink)) })
}

func TestSettingsAuthorityRituals(t *testing.T) {
	env, _ := newSettingsPersonalityEnv(t)
	settingsSpeakingOwner(t, env, true, true)
	if err := presence.SetRitualThreadID(context.Background(), env.chat.Id, 99, 1); err != nil {
		t.Fatal(err)
	}
	listEditAdmin(env.settingsEnv, env.chat, env.admin, false)
	m := settingsListOpenMenuPage(env, env.chat, env.admin, settingsPagePresence)
	m.press("a", settingsActPresenceRituals)
	if text, _ := m.last(); !containsMarker(text, "settings_pi_intro") {
		t.Fatalf("admin without can_change_info could not open pi:\n%s", text)
	}
	for _, kv := range [][]string{
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlMorning, "v", "1"},
		{"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlMorningHour, "v", "8"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlNight, "v", "1"},
		{"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlNightHour, "v", "20"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlWeeklyDigest, "v", "1"},
		{"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlDigestWeekday, "v", "3"},
		{"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlDigestHour, "v", "18"},
		{"a", settingsActPresenceRitualUnlink},
	} {
		settingsRitualsAlert(t, env, m, "settings_no_change_info", kv...)
	}
	if got := settingsPresenceStored(t, env.chat.Id); got.RitualMorning || got.RitualThreadID != 99 {
		t.Errorf("read-only admin mutated rituals: %+v", got)
	}
}

func TestSettingsRitualsStaffGroup(t *testing.T) {
	env, m := settingsRitualsMenu(t, true, true)
	mreqSwap(t, &settingsPresenceStaffLookup, func(int64) (*models.StaffGroup, error) {
		return &models.StaffGroup{ChatID: env.chat.Id}, nil
	})
	for _, kv := range [][]string{
		{"a", settingsActPresenceRituals},
		{"a", settingsActPresenceRitualUnlink},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlMorning, "v", "1"},
		{"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlMorningHour, "v", "8"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlWeeklyDigest, "v", "1"},
	} {
		settingsRitualsAlert(t, env, m, "common_callback_invalid_request", kv...)
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("Staff Group presses wrote %d rows", got)
	}
}

func TestSettingsRitualsCallbackBytes(t *testing.T) {
	withRealLocales(t)
	tr := i18n.MustNewTranslator("en")
	v := settingsView{
		Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1009999999999999",
		GroupID: -1009999999999999, GroupTitle: strings.Repeat("Ж", 64), OpenerName: "N", Owner: true,
	}
	for _, thread := range []int64{0, 1234567890} {
		for _, on := range []bool{false, true} {
			stored := presence.Settings{
				RitualMorning: on, RitualMorningHour: 12,
				RitualNight: on, RitualNightHour: 23,
				WeeklyDigest: on, DigestWeekday: 6, DigestHour: 21,
				RitualThreadID: thread,
			}
			screen := renderSettingsPresenceRituals(v, stored, on, on, "")
			if screen.Omitted != 0 {
				t.Errorf("pi thread=%d on=%t omitted %d buttons", thread, on, screen.Omitted)
			}
			for _, btn := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
				if n := len(btn.CallbackData); n < 1 || n > 64 {
					t.Errorf("pi button %q has %d bytes", btn.Text, n)
				}
			}
		}
	}
}

func TestSettingsRitualsPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	for _, code := range memberReqScreenLanguages {
		tr := i18n.MustNewTranslator(code)
		v := settingsBlacklistWorstViews(tr)["private"]
		v.GroupTitle = strings.Repeat("Ж", 64)
		warn := settingsNoticeWarn(settingsText(tr, "common_settings_save_failed"))
		for _, tc := range []struct {
			name     string
			stored   presence.Settings
			wantRows int
		}{
			{
				name: "default unlinked",
				stored: presence.Settings{
					RitualMorningHour: 12, RitualNightHour: 23, DigestWeekday: 4, DigestHour: 21,
				},
				wantRows: 6,
			},
			{
				name: "linked all on",
				stored: presence.Settings{
					RitualMorning: true, RitualMorningHour: 12,
					RitualNight: true, RitualNightHour: 23,
					WeeklyDigest: true, DigestWeekday: 4, DigestHour: 21,
					RitualThreadID: 1234567,
				},
				wantRows: 7,
			},
		} {
			screen := renderSettingsPresenceRituals(v, tc.stored, false, false, warn)
			if units := panelUTF16Len(screen.Text); units == 0 || units > 3800 {
				t.Errorf("%s pi %s is %d UTF-16 units", code, tc.name, units)
			}
			if rows := len(screen.Keyboard.InlineKeyboard); rows != tc.wantRows {
				t.Errorf("%s pi %s rows = %d, want %d", code, tc.name, rows, tc.wantRows)
			}
			for _, row := range screen.Keyboard.InlineKeyboard {
				limit := 40
				if len(row) > 1 {
					limit = 20
				}
				for _, btn := range row {
					if n := utf8.RuneCountInString(btn.Text); n > limit {
						t.Errorf("%s pi %s: %q is %d code points in row of %d (ceiling %d)", code, tc.name, btn.Text, n, len(row), limit)
					}
				}
			}
		}
	}
}

func TestPhase45RitualsCodes(t *testing.T) {
	if len(settingsPages) != 39 {
		t.Errorf("registered pages = %d, want 39", len(settingsPages))
	}
	if settingsMainOwnerRows != 18 {
		t.Errorf("settingsMainOwnerRows = %d, want 18", settingsMainOwnerRows)
	}
	if settingsActPresenceRituals != "pi" || settingsActPresenceRitualUnlink != "po" {
		t.Errorf("ritual actions = (%q, %q), want (pi, po)", settingsActPresenceRituals, settingsActPresenceRitualUnlink)
	}
	pr, _ := settingsPageByKey(settingsPagePresence)
	for _, code := range []string{settingsActPresenceRituals, settingsActPresenceRitualUnlink} {
		entry, ok := settingsActions[code]
		if !ok || entry.pageKey != settingsPagePresence {
			t.Errorf("action %q maps to %+v (registered %v)", code, entry, ok)
		}
		if slices.Contains(settingsCoreActions, code) {
			t.Errorf("action %q collides with core", code)
		}
		for key, page := range settingsPages {
			if key != settingsPagePresence {
				if _, dup := page.Actions[code]; dup {
					t.Errorf("action %q collides with page %q", code, key)
				}
			}
		}
	}
	for _, ctrl := range []string{
		settingsPresenceControlActiveFloor,
		settingsPresenceControlChimeMedia,
		settingsPresenceControlChimeMediaDrop,
		settingsPresenceControlMorning,
		settingsPresenceControlMorningHour,
		settingsPresenceControlNight,
		settingsPresenceControlNightHour,
		settingsPresenceControlWeeklyDigest,
		settingsPresenceControlDigestWeekday,
		settingsPresenceControlDigestHour,
	} {
		def, ok := pr.Controls[ctrl]
		if !ok || def.Right != settingsRightChangeInfo {
			t.Errorf("control %q = %+v (ok=%v), want registered with settingsRightChangeInfo", ctrl, def, ok)
		}
	}
	if fmt.Sprintf("%s,%s,%s,%s,%s,%s,%s,%s,%s,%s",
		settingsPresenceControlActiveFloor,
		settingsPresenceControlChimeMedia,
		settingsPresenceControlChimeMediaDrop,
		settingsPresenceControlMorning,
		settingsPresenceControlMorningHour,
		settingsPresenceControlNight,
		settingsPresenceControlNightHour,
		settingsPresenceControlWeeklyDigest,
		settingsPresenceControlDigestWeekday,
		settingsPresenceControlDigestHour,
	) != "af,cm,md,rn,rh,rg,nh,wd,wy,wh" {
		t.Fatal("unexpected Phase 45 control code value")
	}
}
