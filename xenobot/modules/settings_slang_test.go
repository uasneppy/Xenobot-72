//go:build testtools

package modules

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/slang"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// seedSlang stores waiting proposals directly, one per term.
func seedSlang(t *testing.T, chatID int64, terms ...string) []slang.Proposal {
	t.Helper()
	for _, term := range terms {
		row := models.ChatSlangProposal{ChatID: chatID, Term: term, TermKey: slang.Fold(term),
			Meaning: "meaning of " + term, State: models.SlangNew, CreatedAt: time.Now()}
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatalf("seed slang: %v", err)
		}
	}
	t.Cleanup(func() { slangTestCleanup(t, chatID) })
	got, err := slang.Waiting(context.Background(), chatID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// settingsSlangMenu is the Lorebook page of a fresh private menu opened by the group's owner.
func settingsSlangMenu(t *testing.T, terms ...string) (*settingsListEnv, *settingsBlacklistMenu, []slang.Proposal) {
	t.Helper()
	env := newSettingsLorebookEnv(t)
	owner := settingsFiltersOwner(env, env.chat)
	t.Cleanup(func() { settingsLorebookClearWait(t, env, owner.Id) })
	proposals := seedSlang(t, env.chat.Id, terms...)
	m := settingsListOpenMenuPage(env, env.chat, owner, settingsPageLorebook)
	return env, m, proposals
}

func slangEntries(t *testing.T, chatID int64) []lorebook.Entry {
	t.Helper()
	book, err := lorebook.GetFresh(context.Background(), chatID)
	if err != nil {
		t.Fatal(err)
	}
	return book.Entries
}

func TestSettingsSlang(t *testing.T) {
	ctx := context.Background()
	id := func(p slang.Proposal) string { return strconv.FormatInt(p.ID, 10) }

	t.Run("no row without suggestions", func(t *testing.T) {
		_, m, _ := settingsSlangMenu(t)
		if _, ok := m.markedButton("settings_btn_lb_slang"); ok {
			t.Error("a Suggested words row with nothing waiting")
		}
	})

	t.Run("list, Add, stale press, Never", func(t *testing.T) {
		env, m, proposals := settingsSlangMenu(t, "kvitka", "bunker <x>")
		link, ok := m.markedButton("settings_btn_lb_slang")
		if !ok {
			t.Fatal("no Suggested words row")
		}
		m.tap(link)
		text, keyboard := m.last()
		for _, want := range []string{"1. <code>kvitka</code>: meaning of kvitka", "bunker &lt;x&gt;", staffMarker("settings_sl_intro")} {
			if !strings.Contains(text, want) {
				t.Errorf("the list lacks %q:\n%s", want, text)
			}
		}
		if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{3, 3, 2}) {
			t.Errorf("row widths = %v, want [3 3 2]", widths)
		}

		kvitka := proposals[0]
		m.press("a", settingsSlangActAdd, "r", id(kvitka), "v", "1")
		if text, _ := m.last(); !containsMarker(text, "settings_sl_added") || strings.Contains(text, "<code>kvitka</code>: meaning") {
			t.Errorf("after Add:\n%s", text)
		}
		entries := slangEntries(t, env.chat.Id)
		if len(entries) != 1 || entries[0].Title != "kvitka" || entries[0].Content != "meaning of kvitka" ||
			!slices.Equal(entries[0].Keys, []string{"kvitka"}) || !entries[0].Enabled {
			t.Fatalf("entries = %+v", entries)
		}

		// The same press again changes nothing and says so.
		m.press("a", settingsSlangActAdd, "r", id(kvitka), "v", "1")
		if text, _ := m.last(); !containsMarker(text, "settings_sl_gone") {
			t.Errorf("a stale Add did not say so:\n%s", text)
		}
		if got := slangEntries(t, env.chat.Id); len(got) != 1 {
			t.Errorf("entries after a stale Add = %d", len(got))
		}

		m.press("a", settingsSlangActNever, "r", id(proposals[1]), "v", "1")
		if text, _ := m.last(); !containsMarker(text, "settings_sl_never_done") || !containsMarker(text, "settings_sl_empty") {
			t.Errorf("after Never:\n%s", text)
		}
		m.press("a", settingsSlangActNever, "r", id(proposals[1]), "v", "1")
		if text, _ := m.last(); !containsMarker(text, "settings_sl_gone") {
			t.Errorf("a stale Never did not say so:\n%s", text)
		}
		var states []string
		if err := db.DB.Model(&models.ChatSlangProposal{}).Where("chat_id = ?", env.chat.Id).Pluck("state", &states).Error; err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(states, []string{models.SlangNever}) {
			t.Errorf("states = %v", states)
		}
	})

	t.Run("a full lorebook keeps the suggestion", func(t *testing.T) {
		env, m, proposals := settingsSlangMenu(t, "kvitka")
		for i := range lorebook.MaxEntries {
			if _, err := lorebook.Add(ctx, env.chat.Id, lorebook.Entry{Title: "t" + strconv.Itoa(i), Content: "x", ChancePct: 100}, 1); err != nil {
				t.Fatal(err)
			}
		}
		m.press("a", settingsSlangActAdd, "r", id(proposals[0]), "v", "1")
		if text, _ := m.last(); !containsMarker(text, "settings_lb_refuse_cap") || !strings.Contains(text, "<code>kvitka</code>") {
			t.Errorf("a full lorebook:\n%s", text)
		}
	})

	t.Run("Edit saves the admin's meaning, Cancel keeps the suggestion", func(t *testing.T) {
		env, m, proposals := settingsSlangMenu(t, "kvitka")
		m.press("a", settingsSlangActWrite, "r", id(proposals[0]), "v", "1")
		text, _ := m.last()
		for _, key := range []string{"settings_lb_title_line", "settings_sl_suggested", "settings_sl_wait"} {
			if !containsMarker(text, key) {
				t.Errorf("the prompt lacks %s:\n%s", key, text)
			}
		}
		m.press("a", settingsLorebookActCancel, "t", settingsSlangPart)
		if got, _ := slang.Waiting(ctx, env.chat.Id); len(got) != 1 {
			t.Fatalf("Cancel removed the suggestion: %+v", got)
		}
		settingsEditWaitGone(t, env.settingsEnv, m.user)

		m.press("a", settingsSlangActWrite, "r", id(proposals[0]), "v", "1")
		before := len(env.fake.sentTo(m.user.Id))
		settingsListDoorSay(env, m.user, "the old flower pot")
		reply := settingsListDoorReply(t, env, m.user, before, "settings_sl_added", "settings_lb_count")
		if !strings.Contains(sentText(reply), "<code>kvitka</code>") {
			t.Errorf("the reply lacks the term:\n%s", sentText(reply))
		}
		entries := slangEntries(t, env.chat.Id)
		if len(entries) != 1 || entries[0].Content != "the old flower pot" || entries[0].Title != "kvitka" {
			t.Fatalf("entries = %+v", entries)
		}
		if got, _ := slang.Waiting(ctx, env.chat.Id); len(got) != 0 {
			t.Errorf("waiting = %+v", got)
		}
		settingsEditWaitGone(t, env.settingsEnv, m.user)
	})

	t.Run("forged and unauthorised presses write nothing", func(t *testing.T) {
		env, m, proposals := settingsSlangMenu(t, "kvitka")
		row := id(proposals[0])
		for _, kv := range [][]string{
			{"a", settingsSlangActAdd, "r", "0", "v", "1"},
			{"a", settingsSlangActNever, "r", row},
			{"a", settingsSlangActWrite, "r", row, "v", "1", "x", "1"},
			{"a", settingsLorebookActSlang, "v", "x"},
		} {
			settingsSpeakingAlert(t, env, m, "common_callback_invalid_request", kv...)
		}
		groupMsg := env.openMenu(m.user)
		env.press(m.user, groupMsg, env.groupFields(m.user, "a", settingsSlangActAdd, "r", row, "v", "1"))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
			t.Errorf("a group menu's Add answered %q", answer)
		}
		listEditAdmin(env.settingsEnv, env.chat, env.admin, false)
		am := settingsListOpenMenuPage(env, env.chat, env.admin, settingsPageLorebook)
		am.press("a", settingsLorebookActSlang, "v", "1")
		if text, _ := am.last(); !containsMarker(text, "settings_sl_intro") {
			t.Errorf("an administrator without can_change_info could not read the list:\n%s", text)
		}
		for _, act := range []string{settingsSlangActAdd, settingsSlangActWrite, settingsSlangActNever} {
			settingsSpeakingAlert(t, env, am, "settings_no_change_info", "a", act, "r", row, "v", "1")
		}
		mreqSwap(t, &settingsLorebookStaffLookup, func(int64) (*models.StaffGroup, error) {
			return &models.StaffGroup{ChatID: env.chat.Id}, nil
		})
		settingsSpeakingAlert(t, env, m, "common_callback_invalid_request", "a", settingsSlangActAdd, "r", row, "v", "1")
		if got, _ := slang.Waiting(ctx, env.chat.Id); len(got) != 1 {
			t.Errorf("waiting = %+v", got)
		}
		if got := slangEntries(t, env.chat.Id); len(got) != 0 {
			t.Errorf("entries = %+v", got)
		}
	})
}

// TestSettingsSlangSwitch: Group slang needs what Lore needs and Lore itself; turning it, Lore, the Message log
// or Conversations off deletes the waiting suggestions and keeps the refused ones.
func TestSettingsSlangSwitch(t *testing.T) {
	ctx := context.Background()
	toggle := func(control, v string) []string {
		return []string{"a", settingsActToggle, "p", settingsPagePresence, "t", control, "v", v}
	}
	waiting := func(t *testing.T, chatID int64) int {
		n, err := slang.CountWaiting(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	env, m := settingsRemembersMenu(t, true, true, true)
	chatID := env.chat.Id
	settingsSpeakingAlert(t, env, m, "settings_pm_need_lore", toggle(settingsPresenceControlSlang, "1")...)
	m.press(toggle(settingsPresenceControlLore, "1")...)
	m.press(toggle(settingsPresenceControlSlang, "1")...)
	if !settingsPresenceStored(t, chatID).SlangEnabled {
		t.Fatal("Group slang was not turned on")
	}
	if text, _ := m.last(); !containsMarker(text, "settings_pm_line_slang") || !containsMarker(text, "settings_pm_notice_slang") {
		t.Errorf("the page lacks the slang line or the disclosure:\n%s", text)
	}

	// Group slang stored on while Lore is off can do nothing, and the page says so.
	if text, _ := m.last(); containsMarker(text, "settings_pm_inactive_note") {
		t.Errorf("an inactive note with Lore and Group slang on:\n%s", text)
	}
	m.press(toggle(settingsPresenceControlLore, "0")...)
	if text, _ := m.last(); !containsMarker(text, "settings_pm_inactive_note") {
		t.Errorf("Group slang on with Lore off draws no inactive note:\n%s", text)
	}
	m.press(toggle(settingsPresenceControlLore, "1")...)

	seedSlang(t, chatID, "kvitka", "bunker")
	if _, err := slang.Never(ctx, chatID, seedSlang(t, chatID)[0].ID); err != nil {
		t.Fatal(err)
	}
	rows := func() int64 {
		var n int64
		db.DB.Model(&models.ChatSlangProposal{}).Where("chat_id = ?", chatID).Count(&n)
		return n
	}
	m.press(toggle(settingsPresenceControlSlang, "0")...)
	if waiting(t, chatID) != 0 || rows() != 1 {
		t.Errorf("after Off: waiting %d, rows %d, want 0 and the refused one", waiting(t, chatID), rows())
	}

	for name, off := range map[string]func() error{
		"lore off": func() error {
			r := applyPresenceLoreEnabled(ctx, chatID, false, 1)
			return r.Err
		},
		"message log off":   func() error { return applyChatLog(ctx, chatID, false, 1).Err },
		"conversations off": func() error { return applyChatEnabled(ctx, chatID, false, 1).Err },
	} {
		seedSlang(t, chatID, "w"+strconv.Itoa(len(name)))
		if err := off(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if waiting(t, chatID) != 0 {
			t.Errorf("%s left %d suggestions waiting", name, waiting(t, chatID))
		}
		if err := chatconv.SetEnabled(ctx, chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		if err := chatconv.SetLogEnabled(ctx, chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetLoreEnabled(ctx, chatID, true, 1); err != nil {
			t.Fatal(err)
		}
	}
}

// TestSettingsSlangFits: the list, the prompt and the Lorebook page with its Suggested words row fit 3800
// UTF-16 units, 8 rows, the button widths and 64 bytes of callback data in every language.
func TestSettingsSlangFits(t *testing.T) {
	withRealLocales(t)
	def := settingsLorebookDef()
	proposals := make([]slang.Proposal, slang.MaxWaiting)
	for i := range proposals {
		proposals[i] = slang.Proposal{ID: 99999999999999900 + int64(i), Term: strings.Repeat("&", slang.MaxTermRunes),
			Meaning: strings.Repeat("&", slang.MaxMeaningRunes)}
	}
	entries := make([]settingsListEntry, lorebook.MaxEntries)
	for i := range entries {
		entries[i] = settingsListEntry{ID: 99999999999999900 + int64(i), Text: strings.Repeat("&", lorebook.MaxTitleRunes), Detail: "bunker"}
	}
	for _, code := range memberReqScreenLanguages {
		tr := i18n.MustNewTranslator(code)
		v := settingsView{Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1001234567890",
			GroupID: -1001234567890, GroupTitle: strings.Repeat("Ж", 64), OpenerName: "Admin", ListLink: slang.MaxWaiting}
		screens := map[string]settingsScreen{
			"page 1":    renderSettingsSlang(v, proposals, 1, settingsNoticeOK(settingsListEntryText(tr, "settings_sl_added", "title", proposals[0].Term))),
			"page 2":    renderSettingsSlang(v, proposals, 2, ""),
			"last page": renderSettingsSlang(v, proposals, 99, ""),
			"prompt":    renderSettingsSlangPrompt(v, proposals[0], time.Now(), true),
			"lorebook":  renderSettingsList(v, def, entries, 2, ""),
		}
		for name, screen := range screens {
			if units := panelUTF16Len(screen.Text); units == 0 || units > 3800 {
				t.Errorf("%s %s is %d UTF-16 units", code, name, units)
			}
			if screen.Omitted != 0 {
				t.Errorf("%s %s omitted %d buttons", code, name, screen.Omitted)
			}
			if rows := len(screen.Keyboard.InlineKeyboard); rows > 8 {
				t.Errorf("%s %s has %d rows", code, name, rows)
			}
			for _, row := range screen.Keyboard.InlineKeyboard {
				for _, b := range row {
					if len(b.CallbackData) > 64 {
						t.Errorf("%s %s: %q carries %d bytes", code, name, b.Text, len(b.CallbackData))
					}
					limit := 40
					if len(row) > 1 {
						limit = 20
					}
					if n := utf8.RuneCountInString(b.Text); n > limit && !strings.HasPrefix(b.Text, "🗑") {
						t.Errorf("%s %s: %q is %d code points", code, name, b.Text, n)
					}
				}
			}
		}
	}
}
