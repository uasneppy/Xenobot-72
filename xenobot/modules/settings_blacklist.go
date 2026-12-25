package modules

import (
	"context"
	"html"
	"slices"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	"github.com/uasneppy/Xenobot-72/xenobot/db/filteropts"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/wordmatch"
)

// The Blacklist page of the settings menu (page b, Phase 19) is a table of the list engine
// (settings_list.go) plus the action screen. It lists the chat's blacklisted words eight a page, deletes one
// behind a two-tap card that binds the row, and sets the action every word carries through
// applyBlacklistAction, the function /blacklistaction uses, a timed mute or ban with its duration included
// (Phase 26, D-21: the timed row and the shared duration screen). It reads through the fresh, chat-scoped,
// non-creating readers of the blacklists repository, never through the command's cached getter, which hides
// its read error. It is private-only: a menu opened in the group shows only the framework's note.

const (
	// settingsPageBlacklist is the p value of the Blacklist page.
	settingsPageBlacklist = "b"
	// settingsActBlacklistOpen opens the action screen (no field besides the owner), settingsActBlacklistSet sets the
	// action of every word (the field v, one of blacklistActionValues).
	settingsActBlacklistOpen = "bo"
	settingsActBlacklistSet  = "bs"
	// settingsActBlacklistDuration opens the shared duration screen of a Timed mute or Timed ban cell (field k,
	// settingsFloodTimedMute or settingsFloodTimedBan); settingsActBlacklistTimed sets that timed action with a
	// preset's seconds for every word (fields k and v, a preset of settingsDurationPresets).
	settingsActBlacklistDuration = "bd"
	settingsActBlacklistTimed    = "bz"
	// settingsActBlacklistCatch is the press of the Catch disguised words switch (field v, "0" or "1").
	settingsActBlacklistCatch = "bf"
	// settingsBlacklistActionMaxRunes caps a stored action value that has no option word when it is shown.
	settingsBlacklistActionMaxRunes = 16
	// settingsBlacklistApplyTimeout bounds the writes of one typed message: a message holds at most about two thousand
	// words, each one insert.
	settingsBlacklistApplyTimeout = 30 * time.Second
)

// The reads of the page, variables only so a test can count or fail them. Each adapts the repository's
// row to the engine's entry.
var (
	// settingsBlacklistRead lists the chat's words with their actions.
	settingsBlacklistRead = func(ctx context.Context, chatID int64) ([]settingsListEntry, error) {
		rows, err := blacklists.ListBlacklistEntriesFresh(ctx, chatID)
		if err != nil {
			return nil, err
		}
		entries := make([]settingsListEntry, 0, len(rows))
		for _, row := range rows {
			entries = append(entries, settingsBlacklistEntryOf(row))
		}
		return entries, nil
	}
	// settingsBlacklistEntry reads one word by ID, only when it belongs to the chat.
	settingsBlacklistEntry = func(ctx context.Context, chatID, id int64) (*settingsListEntry, error) {
		row, err := blacklists.GetBlacklistEntryFresh(ctx, chatID, id)
		if err != nil || row == nil {
			return nil, err
		}
		entry := settingsBlacklistEntryOf(*row)
		return &entry, nil
	}
	// settingsBlacklistCount counts the chat's words.
	settingsBlacklistCount = func(ctx context.Context, chatID int64) (int, error) {
		n, err := blacklists.CountBlacklistFresh(ctx, chatID)
		return int(n), err
	}
)

// settingsBlacklistEntryOf is the engine's entry of a stored word.
func settingsBlacklistEntryOf(row models.BlacklistSettings) settingsListEntry {
	return settingsListEntry{ID: int64(row.ID), Text: row.Word, Shown: blacklistShown(row), Action: row.Action, Secs: row.ActionSecs}
}

// settingsBlacklistActionWord is the word of a stored action: the four option words of the commands, the
// Delete only word for none, and any other stored value (tban, tmute, delete) as stored, capped and escaped.
func settingsBlacklistActionWord(tr *i18n.Translator, action string) string {
	switch action {
	case "warn":
		return settingsText(tr, "settings_opt_warn")
	case "mute":
		return settingsText(tr, "settings_opt_mute")
	case "kick":
		return settingsText(tr, "settings_opt_kick")
	case "ban":
		return settingsText(tr, "settings_opt_ban")
	case "none":
		return settingsText(tr, "settings_bl_opt_none")
	}
	runes := []rune(action)
	if len(runes) > settingsBlacklistActionMaxRunes {
		action = string(runes[:settingsBlacklistActionMaxRunes])
	}
	return html.EscapeString(action)
}

// settingsBlacklistEntryWord is the word of a stored action and its seconds: an effective timed action reads
// settingsTimedWord ("Timed mute, 1 hour(s)", a duration no preset holds included), anything else
// settingsBlacklistActionWord (a timed action stored with no duration as stored).
func settingsBlacklistEntryWord(tr *i18n.Translator, action string, secs int) string {
	if word, ok := settingsTimedWord(tr, action, secs); ok {
		return word
	}
	return settingsBlacklistActionWord(tr, action)
}

// settingsBlacklistUniformAction returns the one action and seconds every word has, and false when the words
// differ in either or there are none: the page claims a single action only when it is true of every word (C-02,
// D-21).
func settingsBlacklistUniformAction(entries []settingsListEntry) (string, int, bool) {
	if len(entries) == 0 {
		return "", 0, false
	}
	for _, e := range entries[1:] {
		if e.Action != entries[0].Action || e.Secs != entries[0].Secs {
			return "", 0, false
		}
	}
	return entries[0].Action, entries[0].Secs, true
}

// settingsBlacklistActionLine is the action line of the list page and of the action screen: the action when
// every word has it, Mixed when they differ, no line for an empty list.
func settingsBlacklistActionLine(v settingsView, entries []settingsListEntry) []string {
	if len(entries) == 0 {
		return nil
	}
	word := settingsText(v.Tr, "settings_bl_action_mixed")
	if action, secs, ok := settingsBlacklistUniformAction(entries); ok {
		word = settingsBlacklistEntryWord(v.Tr, action, secs)
	}
	return []string{settingsText(v.Tr, "settings_bl_action_line", i18n.TranslationParams{"action": word})}
}

// settingsBlacklistValue is one stored value of the words: the action and its seconds.
type settingsBlacklistValue struct {
	Action string
	Secs   int
}

// settingsBlacklistActionCounts counts the words by stored action and seconds.
func settingsBlacklistActionCounts(entries []settingsListEntry) map[settingsBlacklistValue]int {
	counts := make(map[settingsBlacklistValue]int)
	for _, e := range entries {
		counts[settingsBlacklistValue{Action: e.Action, Secs: e.Secs}]++
	}
	return counts
}

// settingsBlacklistActionsSorted lists the stored values of the words, most words first, ties by action and then
// by seconds.
func settingsBlacklistActionsSorted(counts map[settingsBlacklistValue]int) []settingsBlacklistValue {
	values := make([]settingsBlacklistValue, 0, len(counts))
	for value := range counts {
		values = append(values, value)
	}
	slices.SortFunc(values, func(a, b settingsBlacklistValue) int {
		if counts[a] != counts[b] {
			return counts[b] - counts[a]
		}
		if c := strings.Compare(a.Action, b.Action); c != 0 {
			return c
		}
		return a.Secs - b.Secs
	})
	return values
}

// settingsBlacklistActs reports whether a uniform stored value is one the page offers: an action of
// blacklistActionValues with seconds 0, or an effective timed action. Anything else is drawn as stored with the
// inert line.
func settingsBlacklistActs(action string, secs int) bool {
	if slices.Contains(blacklistActionValues, action) {
		return secs == 0
	}
	return slices.Contains(blacklistTimedActions, action) && autoActionEffective(action, secs)
}

// settingsBlacklistActionBody is the action screen's body: the intro, the action line, one count line per stored
// action and seconds (most words first) and the mixed hint when the words differ, the inert line for a uniform stored
// value the page does not offer (settingsBlacklistActs: a timed action with no duration, a value the command never
// writes), a blank line and the hint. An empty list has the intro and the no-words line only (U-10).
func settingsBlacklistActionBody(v settingsView, entries []settingsListEntry) []string {
	body := []string{settingsText(v.Tr, "settings_bl_action_intro")}
	if len(entries) == 0 {
		return append(body, "", settingsText(v.Tr, "settings_bl_action_no_words"))
	}
	body = append(body, settingsBlacklistActionLine(v, entries)...)
	counts := settingsBlacklistActionCounts(entries)
	if len(counts) > 1 {
		for _, value := range settingsBlacklistActionsSorted(counts) {
			body = append(body, settingsText(v.Tr, "settings_bl_action_count", i18n.TranslationParams{
				"action": settingsBlacklistEntryWord(v.Tr, value.Action, value.Secs), "n": counts[value],
			}))
		}
		body = append(body, settingsText(v.Tr, "settings_bl_action_mixed_hint"))
	} else if action, secs, _ := settingsBlacklistUniformAction(entries); !settingsBlacklistActs(action, secs) {
		body = append(body, settingsText(v.Tr, "settings_bl_action_inert"))
	}
	return append(body, "", settingsText(v.Tr, "settings_bl_action_hint"))
}

// settingsBlacklistChoiceRow builds one row of the action choices: each button sets its own value for every word, the
// one every word already has is marked, and the labels are the option words.
func settingsBlacklistChoiceRow(k *settingsKeyboard, selected string, values ...string) []gotgbot.InlineKeyboardButton {
	row := make([]gotgbot.InlineKeyboardButton, 0, len(values))
	for _, value := range values {
		label := settingsBlacklistActionWord(k.view.Tr, value)
		if value == selected {
			label = settingsSelectedPrefix + label
		}
		if button, ok := k.button(label, map[string]string{"a": settingsActBlacklistSet, "v": value}); ok {
			row = append(row, button)
		}
	}
	return row
}

// settingsBlacklistTimedRow builds the timed row [Timed mute | Timed ban]: each cell opens the shared duration screen
// of its action (bd), and the cell of the effective timed action every word has (timed, its k) is marked.
func settingsBlacklistTimedRow(k *settingsKeyboard, timed string) []gotgbot.InlineKeyboardButton {
	var row []gotgbot.InlineKeyboardButton
	for _, cell := range []struct{ k, key string }{
		{settingsFloodTimedMute, "settings_opt_tmute"},
		{settingsFloodTimedBan, "settings_opt_tban"},
	} {
		label := settingsText(k.view.Tr, cell.key)
		if cell.k == timed {
			label = settingsSelectedPrefix + label
		}
		if button, ok := k.button(label, map[string]string{"a": settingsActBlacklistDuration, "k": cell.k}); ok {
			row = append(row, button)
		}
	}
	return row
}

// settingsBlacklistSelected is the plain value and the timed cell an action screen marks: the uniform action of
// blacklistActionValues with seconds 0, or the k of a uniform effective timed action; nothing for mixed words, a
// timed action with no duration or a value the page does not offer.
func settingsBlacklistSelected(entries []settingsListEntry) (plain, timed string) {
	action, secs, ok := settingsBlacklistUniformAction(entries)
	if !ok || !settingsBlacklistActs(action, secs) {
		return "", ""
	}
	switch action {
	case "tmute":
		return "", settingsFloodTimedMute
	case "tban":
		return "", settingsFloodTimedBan
	}
	return action, ""
}

// renderSettingsBlacklistAction draws the action screen (Screen 3): the body, the two choice rows and the timed row
// (rows [3 2 2 2] with the navigation) with a check mark only on the action and seconds every word has, and Back to
// the list (page 1) and Close. An empty list has no choices. It is pure.
func renderSettingsBlacklistAction(v settingsView, entries []settingsListEntry, notice string) settingsScreen {
	k := newSettingsKeyboard(v)
	if len(entries) > 0 {
		selected, timed := settingsBlacklistSelected(entries)
		k.row(settingsBlacklistChoiceRow(k, selected, "warn", "mute", "kick")...)
		k.row(settingsBlacklistChoiceRow(k, selected, "ban", "none")...)
		k.row(settingsBlacklistTimedRow(k, timed)...)
	}
	var nav []gotgbot.InlineKeyboardButton
	if back, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{"a": settingsActOpen, "p": settingsPageBlacklist}); ok {
		nav = append(nav, back)
	}
	if closeButton, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{"a": settingsActClose}); ok {
		nav = append(nav, closeButton)
	}
	k.row(nav...)
	return k.screen(settingsCompose(v, "settings_page_blacklist", settingsBlacklistActionBody(v, entries), notice, false))
}

// settingsBlacklistDrawAction reads the list fresh and draws the action screen with the notice.
func settingsBlacklistDrawAction(p *settingsPress, notice string) (settingsScreen, error) {
	def, _ := settingsListByPage(settingsPageBlacklist)
	entries, err := settingsListLoad(p, def)
	if err != nil {
		return settingsScreen{}, err
	}
	return renderSettingsBlacklistAction(p.view(), entries, notice), nil
}

// settingsBlacklistRunOpen handles bo: a fresh read and the action screen.
func settingsBlacklistRunOpen(p *settingsPress) *settingsScreen {
	screen, err := settingsBlacklistDrawAction(p, "")
	if err != nil {
		log.Warnf("[Settings] the blacklist action screen of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	return &screen
}

// settingsBlacklistRunSet handles bs: the action of every word through applyBlacklistAction, the function
// /blacklistaction uses, then the action screen from a fresh read. A press of the action every word has writes the
// same rows again and shows no notice; an empty list answers the no-words notice; a failed save redraws the stored
// state with the save-failed notice.
func settingsBlacklistRunSet(p *settingsPress) *settingsScreen {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	return settingsBlacklistRedrawSet(p, applyBlacklistAction(ctx, p.group.Id, p.fields["v"], 0).Outcome)
}

// settingsBlacklistNotice is the notice of an action write: the no-words line, the save-failed line, or none for a
// stored action (a press of the action every word has writes the same rows again and shows no notice). ok is false for
// an outcome step 1 cannot let through (an unknown action or a bad duration).
func settingsBlacklistNotice(tr *i18n.Translator, outcome blacklistActionOutcome) (string, bool) {
	switch outcome {
	case blacklistActionNoWords:
		return settingsNoticeWarn(settingsText(tr, "settings_bl_action_no_words")), true
	case blacklistActionSaveFailed:
		return settingsNoticeWarn(settingsText(tr, "common_settings_save_failed")), true
	case blacklistActionUnknown, blacklistActionBadDuration:
		return "", false
	}
	return "", true
}

// settingsBlacklistRedrawSet answers the press of an action write and redraws the action screen from a fresh read
// with the outcome's notice, the one ending of bs and bz.
func settingsBlacklistRedrawSet(p *settingsPress, outcome blacklistActionOutcome) *settingsScreen {
	notice, ok := settingsBlacklistNotice(p.tr, outcome)
	if !ok {
		// Unreachable: step 1 only lets the command's own values and the presets through.
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	p.answer("", false)
	screen, err := settingsBlacklistDrawAction(p, notice)
	if err != nil {
		log.Warnf("[Settings] the blacklist action screen of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	return &screen
}

// settingsBlacklistRunDuration handles bd: a fresh read and the shared duration screen of the timed action k names,
// whose presets press bz with the same k, with the preset every word has marked only while that timed action is
// every word's and effective, and Back to the action screen. An unreadable list is the cannot-open edit.
func settingsBlacklistRunDuration(p *settingsPress) *settingsScreen {
	k := p.fields["k"]
	mode, ok := settingsFloodTimedMode(k)
	if !ok {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	def, _ := settingsListByPage(settingsPageBlacklist)
	entries, err := settingsListLoad(p, def)
	if err != nil {
		log.Warnf("[Settings] the blacklist duration screen of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	action, secs, _ := settingsBlacklistUniformAction(entries)
	return settingsTimedDurationScreenBack(p.view(), "settings_page_blacklist", settingsActBlacklistTimed, k, mode,
		action, secs, map[string]string{"a": settingsActBlacklistOpen})
}

// settingsBlacklistRunTimed handles bz: the timed action k names with the preset's seconds for every word through
// applyBlacklistAction, the function /blacklistaction uses, then the action screen from a fresh read with the same
// notices as bs.
func settingsBlacklistRunTimed(p *settingsPress) *settingsScreen {
	mode, okMode := settingsFloodTimedMode(p.fields["k"])
	secs, okSecs := settingsDurationPreset(p.fields["v"])
	if !okMode || !okSecs {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	return settingsBlacklistRedrawSet(p, applyBlacklistAction(ctx, p.group.Id, mode, secs).Outcome)
}

// settingsBlacklistAddRow is the part of the row after the pager that follows the Add button: the Action button on a
// list with words, nothing on an empty one (U-10).
func settingsBlacklistAddRow(k *settingsKeyboard, entries []settingsListEntry) []gotgbot.InlineKeyboardButton {
	if len(entries) == 0 {
		return nil
	}
	button, ok := k.button(settingsText(k.view.Tr, "settings_btn_bl_action"), map[string]string{"a": settingsActBlacklistOpen})
	if !ok {
		return nil
	}
	return []gotgbot.InlineKeyboardButton{button}
}

// settingsBlacklistCatchRead is the fresh state of the Catch disguised words switch.
func settingsBlacklistCatchRead(ctx context.Context, chatID int64) (bool, error) {
	options, err := filteropts.GetFresh(ctx, chatID)
	return options.CatchDisguised, err
}

// settingsBlacklistRunCatch handles bf: the switch through applyCatchDisguised, then page 1 redrawn from a fresh
// read of the list and of the switch; a failed save redraws the stored state with the save-failed notice.
func settingsBlacklistRunCatch(p *settingsPress) *settingsScreen {
	def, _ := settingsListByPage(settingsPageBlacklist)
	type state struct {
		entries []settingsListEntry
		on      bool
	}
	return settingsToggleSet(p, p.fields["v"],
		func(ctx context.Context) (state, error) {
			entries, err := settingsListLoad(p, def)
			if err != nil {
				return state{}, err
			}
			on, err := def.Switch.Read(ctx, p.group.Id)
			return state{entries: entries, on: on}, err
		},
		func(ctx context.Context, before state, on bool) settingsToggleResult[state] {
			if applyCatchDisguised(ctx, p.group.Id, on, p.query.From.Id) != nil {
				return settingsToggleResult[state]{Key: "common_settings_save_failed"}
			}
			// Not Stored: the helper reads the page again.
			return settingsToggleResult[state]{}
		},
		func(s state, notice string) settingsScreen {
			v := p.view()
			v.ListSwitch = &s.on
			return renderSettingsList(v, def, s.entries, 1, notice)
		})
}

// settingsBlacklistActions are the page's own actions: the action screen, the action set, the duration screen and the
// timed action set.
func settingsBlacklistActions() map[string]settingsPageAction {
	return map[string]settingsPageAction{
		settingsActBlacklistOpen: {
			Right:    settingsRightAdmin,
			Validate: settingsListPrivateField,
			Run:      settingsBlacklistRunOpen,
		},
		settingsActBlacklistCatch: {
			Fields: []string{"v"},
			Right:  settingsRightRestrictBotRestrict,
			Validate: func(fields map[string]string) bool {
				return settingsListPrivateField(fields) && settingsEditSwitchValue(fields["v"])
			},
			Run: settingsBlacklistRunCatch,
		},
		settingsActBlacklistSet: {
			Fields: []string{"v"},
			Right:  settingsRightRestrictBotRestrict,
			Validate: func(fields map[string]string) bool {
				return settingsListPrivateField(fields) && slices.Contains(blacklistActionValues, fields["v"])
			},
			Run: settingsBlacklistRunSet,
		},
		// The timed row (Phase 26, D-21): a cell opens the shared duration screen with the live admin check alone; a
		// preset stores the timed action for every word with the ninth right, as /blacklistaction asks.
		settingsActBlacklistDuration: {
			Fields: []string{"k"},
			Right:  settingsRightAdmin,
			Validate: func(fields map[string]string) bool {
				return settingsListPrivateField(fields) && settingsFloodDurationFields(fields)
			},
			Run: settingsBlacklistRunDuration,
		},
		settingsActBlacklistTimed: {
			Fields: []string{"k", "v"},
			Right:  settingsRightRestrictBotRestrict,
			Validate: func(fields map[string]string) bool {
				return settingsListPrivateField(fields) && settingsFloodTimedFields(fields)
			},
			Run: settingsBlacklistRunTimed,
		},
	}
}

// settingsBlacklistRemove deletes one word by its row ID through applyBlacklistRemoveByID, the function the
// delete of the command's rows shares with the page: one conditional DELETE by (id, chat) and the cache drop.
func settingsBlacklistRemove(ctx context.Context, chatID, id int64) settingsListRemoval {
	result := applyBlacklistRemoveByID(ctx, chatID, id)
	switch result.Outcome {
	case blacklistRemovedByID:
		return settingsListRemoval{Outcome: settingsListRemoved, Text: result.Entry.Word, Shown: result.Entry.Shown()}
	case blacklistRemoveGone:
		return settingsListRemoval{Outcome: settingsListRemoveGone}
	}
	return settingsListRemoval{Outcome: settingsListRemoveFailed}
}

// settingsBlacklistPrompt is the lines of the add prompt before its footer (Screen 5): what the owner is asked to send
// and the rules a word must meet.
func settingsBlacklistPrompt(v settingsView, _ string) []string {
	return []string{
		settingsText(v.Tr, "settings_bl_wait"),
		settingsText(v.Tr, "settings_bl_wait_rules", i18n.TranslationParams{"max": listKeywordMaxRunes}),
	}
}

// settingsBlacklistCounts is how many of the typed words fell into each category: the page words only counts, never a
// word (U-7).
type settingsBlacklistCounts struct {
	Added, Already, TooLong, TooBroad, OverLimit, Failed int
}

// settingsBlacklistCountsOf is the counts of an apply result.
func settingsBlacklistCountsOf(result blacklistAddResult) settingsBlacklistCounts {
	return settingsBlacklistCounts{
		Added:     len(result.Added),
		Already:   len(result.Already),
		TooLong:   len(result.TooLong),
		TooBroad:  len(result.TooBroad),
		OverLimit: result.OverLimit,
		Failed:    result.Failed,
	}
}

// settingsBlacklistCountLines is one line per non-zero category, in the order Added, Already, Too long, Too broad,
// Failed.
func settingsBlacklistCountLines(tr *i18n.Translator, c settingsBlacklistCounts) []string {
	var lines []string
	for _, line := range []struct {
		key    string
		n      int
		params i18n.TranslationParams
	}{
		{"settings_bl_saved_added", c.Added, i18n.TranslationParams{"n": c.Added}},
		{"settings_bl_saved_already", c.Already, i18n.TranslationParams{"n": c.Already}},
		{"settings_bl_saved_too_long", c.TooLong, i18n.TranslationParams{"n": c.TooLong, "max": listKeywordMaxRunes}},
		{"settings_bl_saved_too_broad", c.TooBroad, i18n.TranslationParams{"n": c.TooBroad}},
		{"blacklists_blacklist_word_limit", c.OverLimit, i18n.TranslationParams{"n": c.OverLimit, "max": blacklists.MaxWords}},
		{"settings_bl_saved_failed", c.Failed, i18n.TranslationParams{"n": c.Failed}},
	} {
		if line.n > 0 {
			lines = append(lines, settingsText(tr, line.key, line.params))
		}
	}
	return lines
}

// settingsBlacklistSavedNotice is the notice of the saved page: the success mark on the first count line, the other
// non-zero categories on their own lines and, for a message cut from an album, the album note.
func settingsBlacklistSavedNotice(tr *i18n.Translator, c settingsBlacklistCounts, album bool) string {
	lines := settingsBlacklistCountLines(tr, c)
	if len(lines) == 0 {
		return ""
	}
	notice := settingsNoticeOK(lines[0])
	for _, line := range lines[1:] {
		notice += "\n" + line
	}
	if album {
		notice += "\n" + settingsText(tr, "settings_edit_album_cut")
	}
	return notice
}

// settingsBlacklistRefusalText is the reply to a message with no addable word: the first line, then one line per
// non-zero category.
func settingsBlacklistRefusalText(tr *i18n.Translator, c settingsBlacklistCounts) string {
	text := settingsText(tr, "settings_bl_refuse_none")
	for _, line := range settingsBlacklistCountLines(tr, c) {
		text += "\n" + line
	}
	return text
}

// settingsBlacklistTypedWords splits the typed text as /addblacklist does (wordmatch.Split), keeping each entry as
// typed and counting a repeat once (entries with the same letters are one, whatever their case, stars and quotes).
func settingsBlacklistTypedWords(text string) []string {
	seen := make(map[string]struct{})
	var words []string
	for _, word := range wordmatch.Split(text) {
		key := wordmatch.Parse(word).Word
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		words = append(words, word)
	}
	return words
}

// settingsBlacklistRows is the engine's fresh read as the rows applyBlacklistAdd takes.
func settingsBlacklistRows(entries []settingsListEntry) models.BlacklistSettingsSlice {
	rows := make(models.BlacklistSettingsSlice, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, &models.BlacklistSettings{Word: e.Text, Action: e.Action, ActionSecs: e.Secs})
	}
	return rows
}

// settingsBlacklistPrecheck sorts the typed words against the fresh list the way applyBlacklistAdd does and reports the
// counts of what would be refused and how many words are addable, so a message with nothing to add is refused before
// the wait is claimed.
func settingsBlacklistPrecheck(words []string, existing models.BlacklistSettingsSlice) (settingsBlacklistCounts, int) {
	var counts settingsBlacklistCounts
	listed := make(map[string]struct{}, len(existing))
	for _, word := range blacklistWords(existing) {
		listed[word] = struct{}{}
	}
	valid, tooLong := blacklistSortWords(words)
	counts.TooLong = len(tooLong)
	addable := 0
	for _, word := range valid {
		letters := wordmatch.Parse(word).Word
		switch _, isListed := listed[letters]; {
		case keywordTooBroad(letters):
			counts.TooBroad++
		case isListed:
			counts.Already++
		default:
			addable++
		}
	}
	return counts, addable
}

// settingsBlacklistTyped is the door's handler of a typed reply to the Blacklist wait (UI-SPEC section 6, one step):
// the words are the text or caption of the message, split and de-duplicated, sorted against a fresh read, and, when at
// least one is addable, claimed and stored through applyBlacklistAdd, the function /addblacklist stores through. A message
// with no word, or none addable, is refused with the wait kept; a write that fails for every word releases the claim.
func settingsBlacklistTyped(r *settingsInputReply, _ settingsListPart) {
	words := settingsBlacklistTypedWords(r.msg.GetText())
	if len(words) == 0 {
		r.refuse(r.text("settings_edit_refuse_need_text"))
		return
	}
	readCtx, cancelRead := context.WithTimeout(context.Background(), settingsReadTimeout)
	entries, err := settingsBlacklistRead(readCtx, r.wait.GroupID)
	cancelRead()
	if err != nil {
		log.Warnf("[Settings] the blacklist of chat %d could not be read for a typed reply: %v", r.wait.GroupID, err)
		r.keep("settings_check_failed")
		return
	}
	existing := settingsBlacklistRows(entries)
	counts, addable := settingsBlacklistPrecheck(words, existing)
	if addable == 0 {
		r.refuse(settingsBlacklistRefusalText(r.tr, counts))
		return
	}
	claim, claimed := r.claimWait()
	if !claimed {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsBlacklistApplyTimeout)
	defer cancel()
	result := applyBlacklistAdd(ctx, r.wait.GroupID, words, existing)
	counts = settingsBlacklistCountsOf(result)
	if result.Outcome != blacklistAdded {
		r.releaseWait(claim)
		if result.Outcome == blacklistAddSaveFailed {
			log.Errorf("[Settings] the typed blacklist words of chat %d could not be saved for user %d", r.wait.GroupID, r.user.Id)
			r.refuse(r.text("common_settings_save_failed"))
			return
		}
		// Another admin listed every word between the read and the write: nothing is left to add.
		r.refuse(settingsBlacklistRefusalText(r.tr, counts))
		return
	}
	r.finishWait(claim)
	log.Infof("[Settings] user %d added %d typed words to the blacklist of chat %d", r.user.Id, counts.Added, r.wait.GroupID)
	r.sendSavedList(*r.list, result.Added[0], settingsBlacklistSavedNotice(r.tr, counts, settingsInputIsAlbum(r.msg)))
	r.closePrompt()
}

// settingsBlacklistDef is the table of the Blacklist page.
func settingsBlacklistDef() settingsListDef {
	return settingsListDef{
		Key:       settingsPageBlacklist,
		Order:     46,
		Icon:      "🔤",
		TitleKey:  "settings_page_blacklist",
		PagerCode: "bp",
		AskCode:   "bx",
		YesCode:   "by",
		// Every blacklist write declares the right /addblacklist asks for (D-03, M42).
		Right:        settingsRightRestrictBotRestrict,
		Remove:       settingsBlacklistRemove,
		DeleteAskKey: "settings_bl_delete_ask",
		RemovedKey:   "settings_bl_removed",
		EntryParam:   "word",
		Read: func(ctx context.Context, chatID int64) ([]settingsListEntry, error) {
			return settingsBlacklistRead(ctx, chatID)
		},
		Entry: func(ctx context.Context, chatID, id int64) (*settingsListEntry, error) {
			return settingsBlacklistEntry(ctx, chatID, id)
		},
		Count: func(ctx context.Context, chatID int64) (int, error) { return settingsBlacklistCount(ctx, chatID) },
		Switch: &settingsListSwitch{
			Code:     settingsActBlacklistCatch,
			LineKey:  "settings_bl_catch_line",
			LabelKey: "settings_btn_bl_catch",
			Read:     settingsBlacklistCatchRead,
		},
		AddCode:     "bn",
		CancelCode:  "bc",
		AddKey:      "settings_btn_bl_add",
		Prompt:      settingsBlacklistPrompt,
		Typed:       settingsBlacklistTyped,
		IntroKey:    "settings_bl_intro",
		CountKey:    "settings_bl_count",
		EmptyKey:    "settings_bl_empty",
		BodyExtra:   settingsBlacklistActionLine,
		AddRowExtra: settingsBlacklistAddRow,
		Actions:     settingsBlacklistActions(),
		// A notice refusal of an action write (the bot cannot restrict) redraws the action screen it came from.
		Redraw: map[string]func(*settingsPress, string) (settingsScreen, error){
			settingsActBlacklistSet:      settingsBlacklistDrawAction,
			settingsActBlacklistTimed:    settingsBlacklistDrawAction,
			settingsActBlacklistDuration: settingsBlacklistDrawAction,
		},
	}
}

func init() {
	registerSettingsList(settingsBlacklistDef())
}
