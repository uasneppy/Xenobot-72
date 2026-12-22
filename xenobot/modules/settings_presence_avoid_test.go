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

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// settingsAvoidMenu opens the Avoided phrases list of a fresh group through the Speaking up page's own row.
func settingsAvoidMenu(t *testing.T) (*settingsListEnv, *settingsBlacklistMenu) {
	t.Helper()
	env, m := settingsSpeakingMenu(t, false, false)
	button, ok := m.markedButton("settings_btn_pv_open")
	if !ok {
		t.Fatal("the Speaking up page has no Avoided phrases row")
	}
	m.tap(button)
	return env, m
}

func settingsAvoidStored(t *testing.T, chatID int64) []presence.AvoidPhrase {
	t.Helper()
	return settingsPresenceStored(t, chatID).AvoidPhraseList()
}

func settingsAvoidSeed(t *testing.T, chatID int64, list ...presence.AvoidPhrase) {
	t.Helper()
	if err := presence.SetAvoidPhrases(context.Background(), chatID, list, 1); err != nil {
		t.Fatalf("SetAvoidPhrases: %v", err)
	}
}

func settingsAvoidWorstList(n int) []presence.AvoidPhrase {
	list := make([]presence.AvoidPhrase, 0, n)
	for i := range n {
		// 60 runes of an escaping character, made distinct by a digit pair near the front.
		phrase := fmt.Sprintf("%02d", i) + strings.Repeat("&", presence.MaxAvoidPhraseRunes-2)
		list = append(list, presence.AvoidPhrase{Action: presence.AvoidSilent, Phrase: phrase})
	}
	return list
}

func settingsAvoidSay(env *settingsListEnv, m *settingsBlacklistMenu, text string) []string {
	return settingsMediaSay(env, m, gotgbot.Message{Text: text})
}

// settingsAvoidWait presses Add on the open list, so the menu's user has a wait.
func settingsAvoidWait(t *testing.T, env *settingsListEnv, m *settingsBlacklistMenu) {
	t.Helper()
	add, ok := m.markedButton("settings_btn_pv_add")
	if !ok {
		t.Fatal("the list has no Add button")
	}
	m.tap(add)
	if !env.redis.Exists(settingsInputKey(m.user.Id)) {
		t.Fatal("Add wrote no wait")
	}
}

// TestSettingsAvoided: the Speaking up page's row opens the private list; Add starts a typed wait whose phrase is
// stored with the action Cut; an entry screen sets Cut, Retry or Silent and deletes; a refused phrase and a
// duplicate keep the wait; a stale hash redraws the list; a failed write changes nothing.
func TestSettingsAvoided(t *testing.T) {
	t.Run("opens empty from Speaking up, writing nothing", func(t *testing.T) {
		env, m := settingsAvoidMenu(t)
		text, keyboard := m.last()
		for _, key := range []string{"settings_pv_title", "settings_pv_intro", "settings_pv_empty", "settings_pv_hint"} {
			if !containsMarker(text, key) {
				t.Errorf("the list lacks %s:\n%s", key, text)
			}
		}
		if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{1, 2}) {
			t.Errorf("the empty list row widths = %v, want [1 2]", widths)
		}
		if back, ok := settingsButtonByMarker(keyboard, "settings_btn_back"); !ok || settingsButtonFields(t, back)["a"] != settingsActPresenceSpeaking {
			t.Errorf("Back must return to Speaking up: %v", back)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("opening wrote %d presence rows", got)
		}
	})

	t.Run("add, set the action, delete", func(t *testing.T) {
		env, m := settingsAvoidMenu(t)
		settingsAvoidWait(t, env, m)
		text, keyboard := m.last()
		if !containsMarker(text, "settings_pv_wait") || len(keyboard) != 1 || len(keyboard[0]) != 1 {
			t.Fatalf("Add drew:\n%s\n%v", text, keyboard)
		}
		if fields := settingsButtonFields(t, keyboard[0][0]); fields["a"] != settingsActPresenceAvoidCancel || fields["t"] != settingsPresencePartAvoid {
			t.Errorf("the prompt's Cancel carries %v, want a=yt t=y", fields)
		}
		// Refusals keep the wait: too short, a line break, refused wording, then a good phrase.
		for name, say := range map[string]struct{ text, want string }{
			"too short":    {"x", "settings_pv_refuse_length"},
			"too long":     {strings.Repeat("a", presence.MaxAvoidPhraseRunes+1), "settings_pv_refuse_length"},
			"a line break": {"one\ntwo", "settings_pv_refuse_length"},
			"lexical":      {"nigger", "settings_pv_refuse_lexical"},
		} {
			replies := settingsAvoidSay(env, m, say.text)
			if len(replies) != 1 || !strings.Contains(replies[0], staffMarker(say.want)) {
				t.Errorf("%s answered %q, want %s", name, replies, say.want)
			}
			settingsEditWaitKept(t, env.settingsEnv, m.user)
		}
		if got := settingsAvoidStored(t, env.chat.Id); len(got) != 0 {
			t.Fatalf("refused phrases stored %+v", got)
		}
		replies := settingsAvoidSay(env, m, "  As an AI  ")
		settingsMediaWant(t, replies, "settings_pv_saved")
		settingsMediaWant(t, replies, "settings_pv_item")
		settingsEditWaitGone(t, env.settingsEnv, m.user)
		if got := settingsAvoidStored(t, env.chat.Id); len(got) != 1 || got[0] != (presence.AvoidPhrase{Action: presence.AvoidCut, Phrase: "As an AI"}) {
			t.Fatalf("stored %+v, want the one phrase with Cut", got)
		}

		// A duplicate in any letter case keeps the wait.
		m.press("a", settingsActPresenceAvoid)
		settingsAvoidWait(t, env, m)
		replies = settingsAvoidSay(env, m, "as an ai")
		if len(replies) != 1 || !strings.Contains(replies[0], staffMarker("settings_pv_refuse_exists")) {
			t.Errorf("a duplicate answered %q", replies)
		}
		settingsEditWaitKept(t, env.settingsEnv, m.user)
		m.press("a", settingsActPresenceAvoidCancel, "t", settingsPresencePartAvoid)
		settingsEditWaitGone(t, env.settingsEnv, m.user)
		if text, _ := m.last(); !containsMarker(text, "settings_pv_title") || !containsMarker(text, "settings_edit_cancelled") {
			t.Errorf("Cancel drew:\n%s", text)
		}

		// The entry screen.
		h := settingsAvoidHash("As an AI")
		m.press("a", settingsActPresenceAvoidEntry, "h", h)
		text, keyboard = m.last()
		if !containsMarker(text, "settings_pv_entry") || !strings.Contains(text, "As an AI") {
			t.Fatalf("the entry screen drew:\n%s", text)
		}
		if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{3, 1, 2}) {
			t.Errorf("the entry row widths = %v, want [3 1 2]", widths)
		}
		if back, ok := settingsButtonByMarker(keyboard, "settings_btn_back"); !ok || settingsButtonFields(t, back)["a"] != settingsActPresenceAvoid {
			t.Errorf("the entry's Back must return to the list: %v", back)
		}
		m.press("a", settingsActPresenceAvoidSet, "h", h, "v", "r")
		if got := settingsAvoidStored(t, env.chat.Id); len(got) != 1 || got[0].Action != presence.AvoidRetry {
			t.Fatalf("after Retry stored %+v", got)
		}
		text, keyboard = m.last()
		if !strings.Contains(text, staffMarker("settings_pv_action_retry")) {
			t.Errorf("the entry does not show Retry:\n%s", text)
		}
		if marked := settingsSelectedMarked(keyboard); marked != 1 {
			t.Errorf("%d choices are marked, want 1", marked)
		}
		m.press("a", settingsActPresenceAvoidSet, "h", h, "v", "s")
		if got := settingsAvoidStored(t, env.chat.Id); got[0].Action != presence.AvoidSilent {
			t.Fatalf("after Silent stored %+v", got)
		}

		m.press("a", settingsActPresenceAvoidRemove, "h", h)
		if text, _ := m.last(); !containsMarker(text, "settings_pv_removed") || !containsMarker(text, "settings_pv_empty") {
			t.Errorf("a delete drew:\n%s", text)
		}
		if got := settingsAvoidStored(t, env.chat.Id); len(got) != 0 {
			t.Errorf("after the delete stored %+v", got)
		}
		// A second press, or a stale entry press, redraws the list with the already-removed notice.
		for _, kv := range [][]string{
			{"a", settingsActPresenceAvoidRemove, "h", h},
			{"a", settingsActPresenceAvoidEntry, "h", h},
			{"a", settingsActPresenceAvoidSet, "h", h, "v", "c"},
		} {
			m.press(kv...)
			if text, _ := m.last(); !containsMarker(text, "settings_entries_already_removed") || !containsMarker(text, "settings_pv_title") {
				t.Errorf("a stale %v drew:\n%s", kv, text)
			}
		}
	})

	t.Run("a full list hides Add, refuses a stale Add and ends a wait the list filled meanwhile", func(t *testing.T) {
		env, m := settingsAvoidMenu(t)
		settingsAvoidSeed(t, env.chat.Id, settingsAvoidWorstList(presence.MaxAvoidPhrases-1)...)
		m.press("a", settingsActPresenceAvoid)
		settingsAvoidWait(t, env, m)
		settingsAvoidSeed(t, env.chat.Id, settingsAvoidWorstList(presence.MaxAvoidPhrases)...) // another admin fills it
		replies := settingsAvoidSay(env, m, "one more")
		settingsMediaWant(t, replies, "settings_pv_refuse_full")
		settingsMediaWant(t, replies, "settings_edit_wait_stopped")
		settingsEditWaitGone(t, env.settingsEnv, m.user)
		m.press("a", settingsActPresenceAvoid)
		if _, ok := m.markedButton("settings_btn_pv_add"); ok {
			t.Error("a full list still draws Add")
		}
		m.press("a", settingsActPresenceAvoidAdd)
		if text, _ := m.last(); !containsMarker(text, "settings_pv_refuse_full") {
			t.Errorf("a stale Add drew:\n%s", text)
		}
		if env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Error("a stale Add wrote a wait")
		}
	})

	t.Run("a failed write changes nothing", func(t *testing.T) {
		env, m := settingsAvoidMenu(t)
		settingsAvoidSeed(t, env.chat.Id, presence.AvoidPhrase{Action: presence.AvoidCut, Phrase: "keep me"})
		settingsAvoidWait(t, env, m)
		orig := presenceWrites.AvoidPhrases
		t.Cleanup(func() { presenceWrites.AvoidPhrases = orig })
		presenceWrites.AvoidPhrases = func(context.Context, int64, int64, func([]presence.AvoidPhrase) ([]presence.AvoidPhrase, bool)) ([]presence.AvoidPhrase, bool, error) {
			return nil, false, errors.New("db down")
		}
		replies := settingsAvoidSay(env, m, "new phrase")
		settingsMediaWant(t, replies, "common_settings_save_failed")
		settingsEditWaitKept(t, env.settingsEnv, m.user)
		h := settingsAvoidHash("keep me")
		m.press("a", settingsActPresenceAvoidSet, "h", h, "v", "s")
		if text, _ := m.last(); !containsMarker(text, "common_settings_save_failed") {
			t.Errorf("a failed set drew:\n%s", text)
		}
		m.press("a", settingsActPresenceAvoidRemove, "h", h)
		if text, _ := m.last(); !containsMarker(text, "common_settings_save_failed") {
			t.Errorf("a failed delete drew:\n%s", text)
		}
		if got := settingsAvoidStored(t, env.chat.Id); len(got) != 1 || got[0].Action != presence.AvoidCut {
			t.Errorf("stored %+v, want the seeded phrase untouched", got)
		}
	})
}

// TestSettingsAvoidedKeepsAChangeMadeMeanwhile: a delete, an action change and a typed add each change the list
// as it is stored at the moment of the write, not the list the press read for its screen, so another admin's
// change that lands in between is kept (a deleted phrase stays deleted, an added one stays added).
func TestSettingsAvoidedKeepsAChangeMadeMeanwhile(t *testing.T) {
	env, m := settingsAvoidMenu(t)
	chatID := env.chat.Id
	settingsAvoidSeed(t, chatID,
		presence.AvoidPhrase{Action: presence.AvoidCut, Phrase: "keep me"},
		presence.AvoidPhrase{Action: presence.AvoidCut, Phrase: "drop me"})

	// meanwhile runs once, after the handler has read the list for its screen and before its own change.
	var meanwhile func([]presence.AvoidPhrase) ([]presence.AvoidPhrase, bool)
	mreqSwap(t, &presenceWrites.AvoidPhrases, func(ctx context.Context, chatID, by int64, mutate func([]presence.AvoidPhrase) ([]presence.AvoidPhrase, bool)) ([]presence.AvoidPhrase, bool, error) {
		if other := meanwhile; other != nil {
			meanwhile = nil
			if _, written, err := presence.ModifyAvoidPhrases(ctx, chatID, 2, other); err != nil || !written {
				t.Errorf("the other admin's change = %v, %v", written, err)
			}
		}
		return presence.ModifyAvoidPhrases(ctx, chatID, by, mutate)
	})
	stored := func() map[string]string {
		got := map[string]string{}
		for _, p := range settingsAvoidStored(t, chatID) {
			got[p.Phrase] = p.Action
		}
		return got
	}

	// This admin deletes "drop me" while the other adds a phrase.
	meanwhile = func(cur []presence.AvoidPhrase) ([]presence.AvoidPhrase, bool) {
		return append(cur, presence.AvoidPhrase{Action: presence.AvoidRetry, Phrase: "added meanwhile"}), true
	}
	m.press("a", settingsActPresenceAvoidRemove, "h", settingsAvoidHash("drop me"))
	if text, _ := m.last(); !containsMarker(text, "settings_pv_removed") {
		t.Errorf("the delete drew:\n%s", text)
	}
	if got := stored(); len(got) != 2 || got["keep me"] != presence.AvoidCut || got["added meanwhile"] != presence.AvoidRetry {
		t.Fatalf("after a delete beside an add stored %v, want keep me and added meanwhile", got)
	}

	// This admin sets an action while the other deletes another phrase: it stays deleted.
	meanwhile = func(cur []presence.AvoidPhrase) ([]presence.AvoidPhrase, bool) {
		i := settingsAvoidFind(cur, settingsAvoidHash("added meanwhile"))
		if i < 0 {
			return nil, false
		}
		return append(cur[:i], cur[i+1:]...), true
	}
	m.press("a", settingsActPresenceAvoidSet, "h", settingsAvoidHash("keep me"), "v", "s")
	if got := stored(); len(got) != 1 || got["keep me"] != presence.AvoidSilent {
		t.Fatalf("after an action change beside a delete stored %v, want keep me alone with Silent", got)
	}

	// This admin types a phrase while the other changes an action: both are kept.
	m.press("a", settingsActPresenceAvoid)
	settingsAvoidWait(t, env, m)
	meanwhile = func(cur []presence.AvoidPhrase) ([]presence.AvoidPhrase, bool) {
		i := settingsAvoidFind(cur, settingsAvoidHash("keep me"))
		if i < 0 {
			return nil, false
		}
		cur[i].Action = presence.AvoidRetry
		return cur, true
	}
	settingsMediaWant(t, settingsAvoidSay(env, m, "typed phrase"), "settings_pv_saved")
	if got := stored(); len(got) != 2 || got["keep me"] != presence.AvoidRetry || got["typed phrase"] != presence.AvoidCut {
		t.Fatalf("after a typed add beside an action change stored %v, want both", got)
	}

	// A delete of a phrase the other admin deleted a moment before writes nothing and says so.
	meanwhile = func(cur []presence.AvoidPhrase) ([]presence.AvoidPhrase, bool) {
		i := settingsAvoidFind(cur, settingsAvoidHash("typed phrase"))
		if i < 0 {
			return nil, false
		}
		return append(cur[:i], cur[i+1:]...), true
	}
	m.press("a", settingsActPresenceAvoidRemove, "h", settingsAvoidHash("typed phrase"))
	if text, _ := m.last(); !containsMarker(text, "settings_entries_already_removed") {
		t.Errorf("a delete of a phrase deleted meanwhile drew:\n%s", text)
	}
	if got := stored(); len(got) != 1 || got["keep me"] != presence.AvoidRetry {
		t.Fatalf("after two deletes of one phrase stored %v, want keep me alone", got)
	}
}

// settingsSelectedMarked counts the buttons whose label carries the selected prefix.
func settingsSelectedMarked(keyboard [][]gotgbot.InlineKeyboardButton) int {
	n := 0
	for _, b := range settingsAllButtons(keyboard) {
		if strings.Contains(b.Text, strings.TrimSpace(settingsSelectedPrefix)) {
			n++
		}
	}
	return n
}

func settingsAvoidAllPresses(h string) [][]string {
	return [][]string{
		{"a", settingsActPresenceAvoid},
		{"a", settingsActPresenceAvoidAdd},
		{"a", settingsActPresenceAvoidCancel, "t", settingsPresencePartAvoid},
		{"a", settingsActPresenceAvoidEntry, "h", h},
		{"a", settingsActPresenceAvoidSet, "h", h, "v", "r"},
		{"a", settingsActPresenceAvoidRemove, "h", h},
	}
}

// TestSettingsAvoidedForged: a forged field, a missing owner field and a group menu's press are refused in step 1
// with no getChatMember.
func TestSettingsAvoidedForged(t *testing.T) {
	env, m := settingsAvoidMenu(t)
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
	}
	good := settingsAvoidHash("as an ai")
	for name, kv := range map[string][]string{
		"ya with an extra key":     {"a", settingsActPresenceAvoid, "x", "1"},
		"yp with an extra key":     {"a", settingsActPresenceAvoidAdd, "t", "y"},
		"yt without t":             {"a", settingsActPresenceAvoidCancel},
		"yt with another part":     {"a", settingsActPresenceAvoidCancel, "t", settingsPresencePartMedia},
		"ye without h":             {"a", settingsActPresenceAvoidEntry},
		"ye short hash":            {"a", settingsActPresenceAvoidEntry, "h", good[:7]},
		"ye long hash":             {"a", settingsActPresenceAvoidEntry, "h", good + "0"},
		"ye upper-case hash":       {"a", settingsActPresenceAvoidEntry, "h", strings.ToUpper("abcdef12")},
		"ye non-hex hash":          {"a", settingsActPresenceAvoidEntry, "h", "abcdefgh"},
		"ye with an extra key":     {"a", settingsActPresenceAvoidEntry, "h", good, "v", "c"},
		"ys without v":             {"a", settingsActPresenceAvoidSet, "h", good},
		"ys with a bad v":          {"a", settingsActPresenceAvoidSet, "h", good, "v", "x"},
		"ys with a word v":         {"a", settingsActPresenceAvoidSet, "h", good, "v", "cut"},
		"ys with a malformed h":    {"a", settingsActPresenceAvoidSet, "h", "zz", "v", "c"},
		"ys with an extra key":     {"a", settingsActPresenceAvoidSet, "h", good, "v", "c", "x", "1"},
		"yr without h":             {"a", settingsActPresenceAvoidRemove},
		"yr with a malformed h":    {"a", settingsActPresenceAvoidRemove, "h", "1"},
		"yr with an extra key":     {"a", settingsActPresenceAvoidRemove, "h", good, "v", "c"},
		"yt with an extra key":     {"a", settingsActPresenceAvoidCancel, "t", settingsPresencePartAvoid, "h", good},
		"ys with a numeric h of 9": {"a", settingsActPresenceAvoidSet, "h", "123456789", "v", "c"},
	} {
		wantInvalid(name, func() { m.press(kv...) })
	}
	groupMsg := env.openMenu(m.user)
	for _, kv := range settingsAvoidAllPresses(good) {
		wantInvalid("a group menu's "+kv[1], func() { env.press(m.user, groupMsg, env.groupFields(m.user, kv...)) })
	}
	if env.redis.Exists(settingsInputKey(m.user.Id)) {
		t.Error("a forged press wrote a wait")
	}
}

// TestSettingsAuthorityAvoided: without can_change_info an administrator opens the list and an entry, while Add,
// Set and Delete are the settings_no_change_info alert with nothing written.
func TestSettingsAuthorityAvoided(t *testing.T) {
	env, _ := newSettingsPersonalityEnv(t)
	settingsAvoidSeed(t, env.chat.Id, presence.AvoidPhrase{Action: presence.AvoidCut, Phrase: "as an ai"})
	listEditAdmin(env.settingsEnv, env.chat, env.admin, false)
	m := settingsListOpenMenuPage(env, env.chat, env.admin, settingsPagePresence)
	h := settingsAvoidHash("as an ai")
	m.press("a", settingsActPresenceAvoid)
	if text, _ := m.last(); !containsMarker(text, "settings_pv_title") {
		t.Fatalf("an administrator without can_change_info could not open the list:\n%s", text)
	}
	m.press("a", settingsActPresenceAvoidEntry, "h", h)
	if text, _ := m.last(); !containsMarker(text, "settings_pv_entry") {
		t.Fatalf("an administrator without can_change_info could not open an entry:\n%s", text)
	}
	settingsSpeakingAlert(t, env, m, "settings_no_change_info", "a", settingsActPresenceAvoidAdd)
	settingsSpeakingAlert(t, env, m, "settings_no_change_info", "a", settingsActPresenceAvoidSet, "h", h, "v", "s")
	settingsSpeakingAlert(t, env, m, "settings_no_change_info", "a", settingsActPresenceAvoidRemove, "h", h)
	if env.redis.Exists(settingsInputKey(m.user.Id)) {
		t.Error("a refused Add wrote a wait")
	}
	if got := settingsAvoidStored(t, env.chat.Id); len(got) != 1 || got[0].Action != presence.AvoidCut {
		t.Errorf("a refused action changed the list: %+v", got)
	}
}

// TestSettingsAvoidedStaffGroup: a Staff Group refuses every press, and a reply that cannot be told apart from
// one ends the wait and stores nothing.
func TestSettingsAvoidedStaffGroup(t *testing.T) {
	env, m := settingsAvoidMenu(t)
	settingsAvoidWait(t, env, m)
	mreqSwap(t, &settingsPresenceStaffLookup, func(int64) (*models.StaffGroup, error) { return nil, errors.New("db down") })
	replies := settingsAvoidSay(env, m, "as an ai")
	settingsMediaWant(t, replies, "common_callback_invalid_request")
	settingsMediaWant(t, replies, "settings_edit_wait_stopped")
	settingsEditWaitGone(t, env.settingsEnv, m.user)
	if got := settingsAvoidStored(t, env.chat.Id); len(got) != 0 {
		t.Errorf("a reply in a group that may be a Staff Group stored %+v", got)
	}
	mreqSwap(t, &settingsPresenceStaffLookup, func(int64) (*models.StaffGroup, error) {
		return &models.StaffGroup{ChatID: env.chat.Id}, nil
	})
	for _, kv := range settingsAvoidAllPresses(settingsAvoidHash("as an ai")) {
		settingsSpeakingAlert(t, env, m, "common_callback_invalid_request", kv...)
	}
	if env.redis.Exists(settingsInputKey(m.user.Id)) {
		t.Error("a Staff Group press wrote a wait")
	}
}

// TestSettingsAvoidedCallbackBytes: every button of the three screens and the prompt fits Telegram's 64 bytes at
// a 14-character chat ID, in a private and a group view.
func TestSettingsAvoidedCallbackBytes(t *testing.T) {
	withRealLocales(t)
	tr := i18n.MustNewTranslator("en")
	worst := settingsAvoidWorstList(presence.MaxAvoidPhrases)
	for viewName, v := range settingsBlacklistWorstViews(tr) {
		screens := map[string]settingsScreen{
			"empty":  renderSettingsPresenceAvoid(v, nil, ""),
			"full":   renderSettingsPresenceAvoid(v, worst, ""),
			"entry":  renderSettingsPresenceAvoidEntry(v, worst[0], ""),
			"prompt": renderSettingsPresenceAvoidPrompt(v, time.Now(), true),
			"speak":  renderSettingsPresenceSpeaking(v, presence.Settings{}, true, true, ""),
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
	}
}

// TestSettingsAvoidedPageFitsEveryLocale: 20 phrases of 60 escaping characters fit 3800 UTF-16 units, cells stay
// within 20 code points (40 full width) and the row counts hold in all 8 languages.
func TestSettingsAvoidedPageFitsEveryLocale(t *testing.T) {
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
	for _, code := range memberReqScreenLanguages {
		tr := i18n.MustNewTranslator(code)
		warn := settingsNoticeWarn(settingsText(tr, "settings_pv_refuse_full", i18n.TranslationParams{"max": presence.MaxAvoidPhrases}))
		v := settingsBlacklistWorstViews(tr)["private"]
		v.GroupTitle = strings.Repeat("Ж", 64)
		check(t, code, "empty", renderSettingsPresenceAvoid(v, nil, warn), 2)
		check(t, code, "nineteen", renderSettingsPresenceAvoid(v, settingsAvoidWorstList(presence.MaxAvoidPhrases-1), warn), 6)
		check(t, code, "full", renderSettingsPresenceAvoid(v, settingsAvoidWorstList(presence.MaxAvoidPhrases), warn), 5)
		for _, a := range []string{presence.AvoidCut, presence.AvoidRetry, presence.AvoidSilent} {
			entry := presence.AvoidPhrase{Action: a, Phrase: strings.Repeat("&", presence.MaxAvoidPhraseRunes)}
			check(t, code, "entry "+a, renderSettingsPresenceAvoidEntry(v, entry, warn), 3)
		}
		check(t, code, "prompt", renderSettingsPresenceAvoidPrompt(v, time.Now(), true), 1)
		check(t, code, "speaking", renderSettingsPresenceSpeaking(v, presence.Settings{CharacterCard: strings.Repeat("&", 400)}, false, false, warn), 8)
	}
}

// TestPhase48Codes: the six action codes belong to page pr alone, no core action, the typed part y is registered
// with its Cancel and right, and the page and Main counts are unchanged.
func TestPhase48Codes(t *testing.T) {
	if len(settingsPages) != 34 {
		t.Errorf("registered pages = %d, want 34", len(settingsPages))
	}
	if settingsMainOwnerRows != 17 {
		t.Errorf("settingsMainOwnerRows = %d, want 17", settingsMainOwnerRows)
	}
	pr, _ := settingsPageByKey(settingsPagePresence)
	for code, right := range map[string]settingsRight{
		"ya": settingsRightAdmin, "yp": settingsRightChangeInfo, "yt": settingsRightAdmin,
		"ye": settingsRightAdmin, "ys": settingsRightChangeInfo, "yr": settingsRightChangeInfo,
	} {
		entry, ok := settingsActions[code]
		if !ok || entry.pageKey != settingsPagePresence {
			t.Errorf("code %q maps to %+v (registered %v), want page %q", code, entry, ok, settingsPagePresence)
		}
		if slices.Contains(settingsCoreActions, code) {
			t.Errorf("code %q collides with a core action", code)
		}
		for key, page := range settingsPages {
			if _, dup := page.Actions[code]; dup && key != settingsPagePresence {
				t.Errorf("code %q collides with page %q", code, key)
			}
		}
		if got := pr.Actions[code].Right; got != right {
			t.Errorf("action %q right = %v, want %v", code, got, right)
		}
	}
	for got, want := range map[string]string{
		settingsActPresenceAvoid: "ya", settingsActPresenceAvoidAdd: "yp", settingsActPresenceAvoidCancel: "yt",
		settingsActPresenceAvoidEntry: "ye", settingsActPresenceAvoidSet: "ys", settingsActPresenceAvoidRemove: "yr",
		settingsPresencePartAvoid: "y",
	} {
		if got != want {
			t.Errorf("a code or part = %q, want %q", got, want)
		}
	}
	typed, ok := settingsTypedLookup(settingsPagePresence, settingsPresencePartAvoid)
	if !ok || typed.CancelCode != settingsActPresenceAvoidCancel || typed.Right != settingsRightChangeInfo ||
		typed.WaitEndedKey != "settings_pv_wait_ended" || typed.Typed == nil {
		t.Errorf("the avoided phrase wait is registered as %+v (found %v)", typed, ok)
	}
	if !settingsInputValidPart(settingsPagePresence, settingsPresencePartAvoid) {
		t.Error("part y is not a valid typed part of page pr")
	}
}
