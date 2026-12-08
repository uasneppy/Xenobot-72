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
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reminder"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// settingsGesturesMenu opens the Presence page of a fresh private menu, sets the owner's Conversations and
// Message log switches, and presses the Gestures cell (pa). It removes the group's reminders and media at the
// end of the test.
func settingsGesturesMenu(t *testing.T, conv, log bool) (*settingsListEnv, *settingsBlacklistMenu) {
	t.Helper()
	env, m := newSettingsPersonalityEnv(t)
	settingsSpeakingOwner(t, env, conv, log)
	chatID := env.chat.Id
	t.Cleanup(func() {
		_ = reminder.DeleteChat(context.Background(), chatID)
		_ = presence.DeleteMediaChat(context.Background(), chatID)
	})
	m.press("a", settingsActPresenceGestures)
	return env, m
}

// settingsGesturesToggle is the press of one switch with the absolute target v.
func settingsGesturesToggle(control, v string) []string {
	return []string{"a", settingsActToggle, "p", settingsPagePresence, "t", control, "v", v}
}

// settingsGesturesLinkArchive links (and enables) a Highlights Archive destination for the group.
func settingsGesturesLinkArchive(t *testing.T, chatID int64) {
	t.Helper()
	ctx := context.Background()
	if err := presence.SetArchiveTarget(ctx, chatID, -1009900112233, 0, 1); err != nil {
		t.Fatalf("SetArchiveTarget: %v", err)
	}
	if err := presence.SetArchiveEnabled(ctx, chatID, true, 1); err != nil {
		t.Fatalf("SetArchiveEnabled: %v", err)
	}
}

// settingsGesturesAllOn is a stored row with every switch of the sub-page on.
func settingsGesturesAllOn() presence.Settings {
	return presence.Settings{
		ReactTranslate: true, ReactRemind: true, ReactHighlight: true,
		MediaBanter: true, RitualMorning: true, RitualNight: true,
	}
}

// TestSettingsGestures: the Presence page keeps eight rows with the archive row made of two cells; the
// Gestures cell opens the sub-page, which draws the six state lines, the admin note, the disclosure and the
// hint over six full-width toggles and the navigation row; Back returns to the Presence page; opening writes
// nothing.
func TestSettingsGestures(t *testing.T) {
	t.Run("the archive row opens the sub-page and opening writes nothing", func(t *testing.T) {
		env, m := newSettingsPersonalityEnv(t)
		_, keyboard := m.last()
		if len(keyboard) != 8 {
			t.Errorf("the Presence page has %d rows, want 8", len(keyboard))
		}
		archive, ok := settingsButtonByMarker(keyboard, "settings_btn_pr_archive")
		gestures, ok2 := settingsButtonByMarker(keyboard, "settings_btn_pr_gestures")
		if !ok || !ok2 {
			t.Fatalf("the Presence page lacks the archive or the Gestures cell: %v %v", ok, ok2)
		}
		paired := false
		for _, row := range keyboard {
			if len(row) == 2 && row[0].Text == archive.Text && row[1].Text == gestures.Text {
				paired = true
			}
		}
		if !paired {
			t.Fatal("the archive and Gestures cells must share one row of two, archive first")
		}
		if got := settingsButtonFields(t, archive)["a"]; got != settingsActPresenceHighlights {
			t.Errorf("the archive cell presses a=%s, want %s", got, settingsActPresenceHighlights)
		}
		m.tap(gestures)
		text, keyboard := m.last()
		for _, key := range []string{
			"settings_pa_intro", "settings_pa_translate_line", "settings_pa_remind_line", "settings_pa_highlight_line",
			"settings_pa_media_line", "settings_pa_rituals_line",
			"settings_pa_admin_note", "settings_pa_notice", "settings_pa_hint",
		} {
			if !containsMarker(text, key) {
				t.Errorf("the sub-page lacks %s:\n%s", key, text)
			}
		}
		if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{1, 1, 1, 1, 1, 1, 2}) {
			t.Errorf("row widths = %v, want [1 1 1 1 1 1 2] (Phase 45 moved rn/rg to pi and added Rituals & Digest row)", widths)
		}
		if ritualsBtn, ok := settingsButtonByMarker(keyboard, "settings_btn_pa_rituals"); !ok || settingsButtonFields(t, ritualsBtn)["a"] != settingsActPresenceRituals {
			t.Errorf("the Gestures sub-page lacks the Rituals & Digest button to pi: %v", ritualsBtn)
		}
		back, ok := settingsButtonByMarker(keyboard, "settings_btn_back")
		if fields := settingsButtonFields(t, back); !ok || fields["a"] != settingsActOpen || fields["p"] != settingsPagePresence {
			t.Errorf("Back must return to the Presence page: %v", back)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("opening the sub-page created %d presence rows", got)
		}
	})

	t.Run("each toggle targets the opposite of the stored value", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, true, true)
		if err := presence.SetReactRemind(context.Background(), env.chat.Id, true, 1); err != nil {
			t.Fatal(err)
		}
		m.press("a", settingsActPresenceGestures)
		for _, sw := range settingsGesturesSwitches() {
			button, ok := m.markedButton(sw.buttonKey)
			if !ok {
				t.Fatalf("no %s toggle", sw.control)
			}
			want := "1"
			if sw.control == settingsPresenceControlRemind {
				want = "0"
			}
			if fields := settingsButtonFields(t, button); fields["t"] != sw.control || fields["v"] != want || fields["a"] != settingsActToggle {
				t.Errorf("toggle %s carries %v, want t=%s v=%s", sw.control, fields, sw.control, want)
			}
		}
	})

	t.Run("the media line counts the stored items", func(t *testing.T) {
		withRealLocales(t)
		tr := i18n.MustNewTranslator("en")
		v := settingsView{Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1009999999999999", GroupID: -1009999999999999, GroupTitle: "G"}
		screen := renderSettingsPresenceGestures(v, presence.Settings{MediaBanter: true}, settingsGesturesState{MediaItems: 7, ConvUnlocked: true}, "")
		if !strings.Contains(screen.Text, "Stickers and GIFs: ✅ On (7 added)") {
			t.Errorf("the media line is wrong:\n%s", screen.Text)
		}
	})

	t.Run("the inactive notes follow the owner switches and the archive", func(t *testing.T) {
		on := settingsGesturesAllOn()
		linked := on
		linked.ArchiveEnabled, linked.ArchiveChatID = true, -1009900112233
		for _, tc := range []struct {
			name   string
			stored presence.Settings
			st     settingsGesturesState
			want   []string
		}{
			{"everything locked", on, settingsGesturesState{}, []string{"settings_pa_inactive_translate", "settings_pa_inactive_highlight", "settings_pa_inactive_ai"}},
			{"log off, archive linked", linked, settingsGesturesState{ConvUnlocked: true}, []string{"settings_pa_inactive_translate"}},
			{"archive linked but off", func() presence.Settings { s := linked; s.ArchiveEnabled = false; return s }(), settingsGesturesState{ConvUnlocked: true, LogUnlocked: true}, []string{"settings_pa_inactive_highlight"}},
			{"everything can act", linked, settingsGesturesState{ConvUnlocked: true, LogUnlocked: true}, nil},
			{"every switch off", presence.Settings{}, settingsGesturesState{}, nil},
		} {
			if got := settingsGesturesInactive(tc.stored, tc.st); !slices.Equal(got, tc.want) {
				t.Errorf("%s: notes = %v, want %v", tc.name, got, tc.want)
			}
		}
	})
}

// TestSettingsGesturesGates: turning translate on needs the owner's Conversations then Message log, the stickers
// and GIFs and the two daily lines Conversations, highlight a linked archive, remind nothing; Off always works and
// Remind Off deletes the waiting reminders; an unreadable owner switch or media list is the cannot-open edit; a
// press of the stored value writes nothing; a failed write redraws with the save-failed notice.
func TestSettingsGesturesGates(t *testing.T) {
	for _, tc := range []struct {
		name          string
		conv, log     bool
		archiveLinked bool
		want          map[string]string // control -> refusal key, "" when the press stores On
	}{
		{"conversations off", false, true, false, map[string]string{
			settingsPresenceControlTranslate: "settings_ps_need_owner", settingsPresenceControlRemind: "",
			settingsPresenceControlHighlight: "settings_ph_need_target", settingsPresenceControlMedia: "settings_ps_need_owner",
			settingsPresenceControlMorning: "settings_ps_need_owner", settingsPresenceControlNight: "settings_ps_need_owner",
		}},
		{"log off, archive linked", true, false, true, map[string]string{
			settingsPresenceControlTranslate: "settings_ps_need_log", settingsPresenceControlRemind: "",
			settingsPresenceControlHighlight: "", settingsPresenceControlMedia: "",
			settingsPresenceControlMorning: "", settingsPresenceControlNight: "",
		}},
		{"everything open", true, true, true, map[string]string{
			settingsPresenceControlTranslate: "", settingsPresenceControlRemind: "", settingsPresenceControlHighlight: "",
			settingsPresenceControlMedia: "", settingsPresenceControlMorning: "", settingsPresenceControlNight: "",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, m := settingsGesturesMenu(t, tc.conv, tc.log)
			if tc.archiveLinked {
				settingsGesturesLinkArchive(t, env.chat.Id)
			}
			for _, sw := range settingsGesturesSwitches() {
				refusal := tc.want[sw.control]
				if refusal != "" {
					settingsSpeakingAlert(t, env, m, refusal, settingsGesturesToggle(sw.control, "1")...)
					if sw.read(settingsPresenceStored(t, env.chat.Id)) {
						t.Errorf("a refused %s was stored on", sw.control)
					}
					continue
				}
				m.press(settingsGesturesToggle(sw.control, "1")...)
				if !sw.read(settingsPresenceStored(t, env.chat.Id)) {
					t.Errorf("%s was not turned on with its gate open", sw.control)
				}
			}
		})
	}

	t.Run("Off always works and Remind Off deletes the reminders", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, false, false)
		ctx := context.Background()
		for _, sw := range settingsGesturesSwitches() {
			write := map[string]func(context.Context, int64, bool, int64) error{
				settingsPresenceControlTranslate: presence.SetReactTranslate, settingsPresenceControlRemind: presence.SetReactRemind,
				settingsPresenceControlHighlight: presence.SetReactHighlight, settingsPresenceControlMedia: presence.SetMediaBanter,
			}[sw.control]
			if err := write(ctx, env.chat.Id, true, 1); err != nil {
				t.Fatal(err)
			}
		}
		showsUpSeedReminder(t, env.chat.Id, 5, 41, false)
		for _, sw := range settingsGesturesSwitches() {
			m.press(settingsGesturesToggle(sw.control, "0")...)
		}
		got := settingsPresenceStored(t, env.chat.Id)
		for _, sw := range settingsGesturesSwitches() {
			if sw.read(got) {
				t.Errorf("Off was refused for %s", sw.control)
			}
		}
		if n := showsUpReminderCount(t, env.chat.Id); n != 0 {
			t.Errorf("Remind Off left %d reminders", n)
		}
	})

	t.Run("a press of the stored value writes nothing", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, true, true)
		var writes atomic.Int32
		count := func(context.Context, int64, bool, int64) error { writes.Add(1); return nil }
		for _, field := range []*func(context.Context, int64, bool, int64) error{
			&presenceWrites.ReactTranslate, &presenceWrites.ReactRemind, &presenceWrites.ReactHighlight,
			&presenceWrites.MediaBanter,
		} {
			mreqSwap(t, field, count)
		}
		for _, sw := range settingsGesturesSwitches() {
			m.press(settingsGesturesToggle(sw.control, "0")...)
		}
		if got := writes.Load(); got != 0 {
			t.Errorf("presses of the stored values made %d writes", got)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("presses of the stored values created %d presence rows", got)
		}
	})

	t.Run("an unreadable owner switch is the cannot-open edit", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, true, true)
		mreqSwap(t, &settingsPresenceChatRead, func(context.Context, int64) (chatconv.Settings, error) {
			return chatconv.Settings{}, errors.New("chatconv down")
		})
		for _, control := range []string{settingsPresenceControlTranslate, settingsPresenceControlMedia} {
			m.press(settingsGesturesToggle(control, "1")...)
			if text, _ := m.last(); !containsMarker(text, "settings_cannot_open") {
				t.Errorf("an unreadable owner setting drew for %s:\n%s", control, text)
			}
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("an unreadable owner setting still wrote %d presence rows", got)
		}
	})

	t.Run("an unreadable media list is the cannot-open edit", func(t *testing.T) {
		_, m := settingsGesturesMenu(t, true, true)
		mreqSwap(t, &settingsGesturesMediaList, func(context.Context, int64) ([]models.ChatPresenceMedia, error) {
			return nil, errors.New("db down")
		})
		m.press("a", settingsActPresenceGestures)
		if text, _ := m.last(); !containsMarker(text, "settings_cannot_open") {
			t.Errorf("an unreadable media list drew:\n%s", text)
		}
	})

	t.Run("a failed write redraws the stored state with the save-failed notice", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, true, true)
		mreqSwap(t, &presenceWrites.ReactTranslate, func(context.Context, int64, bool, int64) error { return errors.New("db down") })
		m.press(settingsGesturesToggle(settingsPresenceControlTranslate, "1")...)
		if text, _ := m.last(); !containsMarker(text, "common_settings_save_failed") {
			t.Errorf("a failed save drew:\n%s", text)
		}
		if settingsPresenceStored(t, env.chat.Id).ReactTranslate {
			t.Error("a failed write turned translate on")
		}
	})
}

// TestSettingsGesturesForged: forged, extended and group-menu presses are refused with the invalid-request
// alert and write nothing; the page action is refused in step 1 with no lookup.
func TestSettingsGesturesForged(t *testing.T) {
	env, m := settingsGesturesMenu(t, true, true)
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
	wantInvalid("pa with an extra key", func() { m.press("a", settingsActPresenceGestures, "x", "1") })
	for _, sw := range settingsGesturesSwitches() {
		for _, v := range []string{"2", "-1", "", "x", "01"} {
			wantInvalid(fmt.Sprintf("%s v=%q", sw.control, v), func() { m.press(settingsGesturesToggle(sw.control, v)...) })
		}
		wantInvalid(sw.control+" with st", func() {
			m.press("a", settingsActSet, "p", settingsPagePresence, "t", sw.control, "v", "1")
		})
	}

	// A group menu's press (u in place of c): the page action is refused in step 1 with no lookup; a control has
	// no owner field of its own to check there, so its press is refused by the page right after the pipeline's
	// live admin check and writes nothing.
	groupMsg := env.openMenu(m.user)
	wantInvalid("a group menu's open", func() { env.press(m.user, groupMsg, env.groupFields(m.user, "a", settingsActPresenceGestures)) })
	for _, sw := range settingsGesturesSwitches() {
		env.press(m.user, groupMsg, env.groupFields(m.user, settingsGesturesToggle(sw.control, "1")...))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
			t.Errorf("a group menu's %s toggle answered %q (alert %v), want the invalid-request alert", sw.control, answer, alert)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("a group menu's %s toggle wrote %d presence rows", sw.control, got)
		}
	}
}

// TestSettingsAuthorityGestures: an administrator without can_change_info opens the sub-page but every switch is
// the settings_no_change_info alert with nothing written.
func TestSettingsAuthorityGestures(t *testing.T) {
	env, _ := newSettingsPersonalityEnv(t)
	settingsSpeakingOwner(t, env, true, true)
	settingsGesturesLinkArchive(t, env.chat.Id)
	listEditAdmin(env.settingsEnv, env.chat, env.admin, false)
	m := settingsListOpenMenuPage(env, env.chat, env.admin, settingsPagePresence)
	m.press("a", settingsActPresenceGestures)
	if text, _ := m.last(); !containsMarker(text, "settings_pa_intro") {
		t.Fatalf("an administrator without can_change_info could not open the sub-page:\n%s", text)
	}
	for _, sw := range settingsGesturesSwitches() {
		settingsSpeakingAlert(t, env, m, "settings_no_change_info", settingsGesturesToggle(sw.control, "1")...)
		if sw.read(settingsPresenceStored(t, env.chat.Id)) {
			t.Errorf("a refused %s was stored on", sw.control)
		}
	}
}

// TestSettingsGesturesStaffGroup: a Staff Group gets the generic invalid-request alert on every press and an
// unreadable Staff Group row is the cannot-open edit, with nothing read or written.
func TestSettingsGesturesStaffGroup(t *testing.T) {
	env, m := settingsGesturesMenu(t, true, true)
	var reads atomic.Int32
	mreqSwap(t, &settingsGesturesMediaList, func(ctx context.Context, chatID int64) ([]models.ChatPresenceMedia, error) {
		reads.Add(1)
		return presence.ListMedia(ctx, chatID)
	})
	presses := [][]string{{"a", settingsActPresenceGestures}}
	for _, sw := range settingsGesturesSwitches() {
		presses = append(presses, settingsGesturesToggle(sw.control, "1"))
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
		t.Errorf("a Staff Group press read the media list %d times", got)
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("a Staff Group wrote %d presence rows", got)
	}
}

// settingsGesturesCombos is every stored combination of the six switches (64), with the archive unlinked.
func settingsGesturesCombos() []presence.Settings {
	out := make([]presence.Settings, 0, 64)
	for mask := range 64 {
		out = append(out, presence.Settings{
			ReactTranslate: mask&1 != 0, ReactRemind: mask&2 != 0, ReactHighlight: mask&4 != 0,
			MediaBanter: mask&8 != 0, RitualMorning: mask&16 != 0, RitualNight: mask&32 != 0,
		})
	}
	return out
}

// TestSettingsGesturesCallbackBytes: every button of the sub-page and of the Presence page's paired row is at
// most 64 bytes at a 14-character chat ID and a 10-digit user ID, in every state.
func TestSettingsGesturesCallbackBytes(t *testing.T) {
	withRealLocales(t)
	tr := i18n.MustNewTranslator("en")
	for viewName, v := range settingsBlacklistWorstViews(tr) {
		screens := map[string]settingsScreen{
			"all off":     renderSettingsPresenceGestures(v, presence.Settings{}, settingsGesturesState{}, ""),
			"all on":      renderSettingsPresenceGestures(v, settingsGesturesAllOn(), settingsGesturesState{MediaItems: presence.MaxMedia}, ""),
			"presence":    renderSettingsPresence(v, presence.Settings{}, true, ""),
			"media empty": renderSettingsPresenceMedia(v, nil, false, ""),
			"media nine":  renderSettingsPresenceMedia(v, settingsMediaWorstItems(presence.MaxMedia-1), true, ""),
			"media full":  renderSettingsPresenceMedia(v, settingsMediaWorstItems(presence.MaxMedia), true, ""),
			"prompt":      renderSettingsPresenceMediaPrompt(v, time.Now(), true),
		}
		for name, screen := range screens {
			if screen.Omitted != 0 {
				t.Errorf("%s %s omitted %d buttons", viewName, name, screen.Omitted)
			}
			for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
				if n := len(button.CallbackData); n < 1 || n > 64 {
					t.Errorf("%s %s: %q carries %d bytes", viewName, name, button.Text, n)
				}
			}
		}
		if viewName != "private" {
			continue
		}
		// The largest button is a delete (pn) or mood (pp) at a 14-character chat ID and a 17-digit row ID.
		largest := 0
		for _, button := range settingsAllButtons(screens["media nine"].Keyboard.InlineKeyboard) {
			if settingsButtonFields(t, button)["a"] == settingsActPresenceMediaRemove {
				largest = max(largest, len(button.CallbackData))
			}
		}
		if largest != 53 {
			t.Errorf("the largest pn button is %d bytes, want 53", largest)
		}
	}
}

// TestSettingsGesturesPageFitsEveryLocale draws the sub-page in the private menu it lives in, in all stored
// combinations of its four switches in the longest state (the owner switches locked and the archive unlinked, so every
// inactive note a combination can show is shown, the media count at the cap, the save-failed notice and a 64-rune
// title), once more with every switch on and everything unlocked, and the Presence page in its stored states, in all 8
// languages: each fits 3800 UTF-16 units, two-column cells are at most 20 code points and full-width buttons at most
// 40 (the 6-button 1-row mood bar on pe uses emoji icons <= 20 code points). The sub-page has 7 rows and the Presence page 8.
func TestSettingsGesturesPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	check := func(t *testing.T, code, name string, screen settingsScreen, wantRows int) {
		t.Helper()
		if units := panelUTF16Len(screen.Text); units == 0 || units > 3800 {
			t.Errorf("%s %s is %d UTF-16 units", code, name, units)
		}
		if rows := len(screen.Keyboard.InlineKeyboard); rows != wantRows {
			t.Errorf("%s %s has %d rows, want %d", code, name, rows, wantRows)
		}
		for _, row := range screen.Keyboard.InlineKeyboard {
			for _, button := range row {
				limit := 40
				if len(row) > 1 {
					limit = 20
				}
				if n := utf8.RuneCountInString(button.Text); n > limit {
					t.Errorf("%s %s: %q is %d code points in a row of %d, ceiling %d", code, name, button.Text, n, len(row), limit)
				}
			}
		}
	}
	unlocked := settingsGesturesAllOn()
	unlocked.ArchiveEnabled, unlocked.ArchiveChatID = true, -1009900112233
	for _, code := range memberReqScreenLanguages {
		tr := i18n.MustNewTranslator(code)
		warn := settingsNoticeWarn(settingsText(tr, "common_settings_save_failed"))
		v := settingsBlacklistWorstViews(tr)["private"]
		v.GroupTitle = strings.Repeat("Ж", 64)
		locked := settingsGesturesState{MediaItems: presence.MaxMedia}
		for i, stored := range settingsGesturesCombos() {
			check(t, code, fmt.Sprintf("combo %d", i), renderSettingsPresenceGestures(v, stored, locked, warn), 7)
		}
		check(t, code, "unlocked", renderSettingsPresenceGestures(v, unlocked,
			settingsGesturesState{MediaItems: presence.MaxMedia, ConvUnlocked: true, LogUnlocked: true}, warn), 7)
		full := settingsNoticeWarn(settingsText(tr, "settings_pe_refuse_full", i18n.TranslationParams{"max": presence.MaxMedia}))
		for n, rows := range map[int]int{0: 3, presence.MaxMedia - 1: 6, presence.MaxMedia: 5} {
			check(t, code, fmt.Sprintf("media %d", n), renderSettingsPresenceMedia(v, settingsMediaWorstItems(n), true, full), rows)
		}
		check(t, code, "prompt", renderSettingsPresenceMediaPrompt(v, time.Now(), true), 1)
		for _, convUnlocked := range []bool{false, true} {
			stored := presence.Settings{ConsensusEnabled: true, RetractEnabled: true, CatStickerEnabled: true, AIReactMode: presence.AIReactModeMedium}
			check(t, code, "presence", renderSettingsPresence(v, stored, convUnlocked, warn), 8)
		}
	}
}

// TestPhase39Codes: the Gestures sub-page's action code belongs to page pr and no other page or core action, the
// four switches are registered on pr with the toggle shape, and the page and Main row counts are unchanged.
func TestPhase39Codes(t *testing.T) {
	if len(settingsPages) != 31 {
		t.Errorf("registered pages = %d, want 31 (Phase 39 adds no page)", len(settingsPages))
	}
	if settingsMainOwnerRows != 17 {
		t.Errorf("settingsMainOwnerRows = %d, want 17", settingsMainOwnerRows)
	}
	pr, _ := settingsPageByKey(settingsPagePresence)
	for code, right := range map[string]settingsRight{
		settingsActPresenceGestures: settingsRightAdmin, settingsActPresenceMedia: settingsRightAdmin,
		settingsActPresenceMediaAdd: settingsRightChangeInfo, settingsActPresenceMediaCancel: settingsRightAdmin,
		settingsActPresenceMediaRemove: settingsRightChangeInfo, settingsActPresenceMediaMood: settingsRightChangeInfo,
	} {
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
		if got := pr.Actions[code].Right; got != right {
			t.Errorf("action %q right = %v, want %v", code, got, right)
		}
	}
	if settingsActPresenceGestures != "pa" {
		t.Errorf("the Gestures action code = %q, want pa", settingsActPresenceGestures)
	}
	for got, want := range map[string]string{
		settingsActPresenceMedia: "pe", settingsActPresenceMediaAdd: "pd",
		settingsActPresenceMediaCancel: "pz", settingsActPresenceMediaRemove: "pn",
		settingsActPresenceMediaMood: "pp",
	} {
		if got != want {
			t.Errorf("a media action code = %q, want %q", got, want)
		}
	}
	typed, ok := settingsTypedLookup(settingsPagePresence, settingsPresencePartMedia)
	if !ok || settingsPresencePartMedia != "g" || typed.Part != "g" || typed.CancelCode != settingsActPresenceMediaCancel ||
		typed.Right != settingsRightChangeInfo || typed.WaitEndedKey != "settings_pa_wait_ended" || typed.Typed == nil {
		t.Errorf("the media wait is registered as %+v (found %v), want part g, Cancel pz, settingsRightChangeInfo and settings_pa_wait_ended", typed, ok)
	}
	want := []string{"tw", "rq", "hg", "mz"}
	var got []string
	for _, sw := range settingsGesturesSwitches() {
		got = append(got, sw.control)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the Gestures controls are %v, want %v", got, want)
	}
	for _, control := range want {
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
		for key, page := range settingsPages {
			if key == settingsPagePresence {
				continue
			}
			if _, dup := page.Controls[control]; dup {
				t.Errorf("control %q collides with page %q", control, key)
			}
		}
	}
}
