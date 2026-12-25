package modules

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// This file is the page registry and the shared renderer of the settings menu. Everything
// here is pure: it builds text and keyboards from a view and never reads a database or
// calls Telegram, except settingsMainEntries, which asks each page for its state.

const (
	// settingsBoundLabel is the label of a step button whose target equals the current
	// value, which only happens at a bound. It keeps valid callback data.
	settingsBoundLabel = "·"
	// settingsSelectedPrefix marks the selected option of a choice row.
	settingsSelectedPrefix = "✅ "
	// settingsUnknownState stands in a Main page status line whose state could not be read.
	settingsUnknownState = "❔"
	// settingsNameToken stands for the opener's escaped name until after translation.
	settingsNameToken = "<<settings-name>>"
	// settingsGroupToken stands for the escaped group title until after translation.
	settingsGroupToken = "<<settings-group>>"
	// settingsNoticeWarnIcon and settingsNoticeOKIcon start the notice line of a refusal
	// and of a success.
	settingsNoticeWarnIcon = "⚠️ "
	settingsNoticeOKIcon   = "✅ "
)

// settingsView is everything a renderer needs to know about the menu it draws.
type settingsView struct {
	Tr *i18n.Translator
	// Private is true for a menu opened in a private chat.
	Private bool
	// OwnerKey is "c" (private menu) or "u" (group menu); OwnerValue is its decimal value.
	// Every button carries the pair.
	OwnerKey, OwnerValue string
	GroupID              int64
	GroupTitle           string
	// OpenerName is the opener's full name, escaped by the renderer; empty names nobody.
	OpenerName string
	Now        time.Time
	// Creator is true for a private menu whose presser is, by the live member record of the
	// press, the creator of the group being configured. Only that person sees the Staff
	// Group's title and chat ID on the Staff Group page (D-32); a group menu is never Creator.
	Creator bool
	// Owner is true when the presser's live member record is the creator of the group being
	// configured, in a group menu and in a private one. It is distinct from Creator, which stays
	// "a private menu of the creator" and gates only the Staff Group title (D-32): Owner decides
	// whether the owner-only pages (Access) are drawn at all.
	Owner bool
	// ListSwitch is the stored state of a list page's switch (settingsListDef.Switch); nil draws none.
	ListSwitch *bool
	// ListLink is the count behind a list page's link row (settingsListDef.Link); 0 draws none.
	ListLink int
}

// settingsScreen is one drawn message: its HTML text and keyboard. Omitted counts buttons
// left out because their callback data did not fit; a worst-case test fails on any.
type settingsScreen struct {
	Text     string
	Keyboard gotgbot.InlineKeyboardMarkup
	Omitted  int
}

// settingsText translates key and logs a missing key; a typo'd key is an empty message.
func settingsText(tr *i18n.Translator, key string, params ...i18n.TranslationParams) string {
	if tr == nil {
		log.Errorf("[Settings] translate %s: no translator", key)
		return ""
	}
	text, err := tr.GetString(key, params...)
	if err != nil {
		log.Errorf("[Settings] translate %s: %v", key, err)
	}
	return text
}

// settingsNoticeWarn is the notice line of a refusal or a failure. Empty text gives no
// notice.
func settingsNoticeWarn(text string) string {
	if text == "" {
		return ""
	}
	return settingsNoticeWarnIcon + text
}

// settingsNoticeOK is the notice line of a success that needs a word (link, unlink, lift).
func settingsNoticeOK(text string) string {
	if text == "" {
		return ""
	}
	return settingsNoticeOKIcon + text
}

// settingsStateWord is "✅ On" or "❌ Off" in the view's language.
func settingsStateWord(tr *i18n.Translator, on bool) string {
	if on {
		return "✅ " + settingsText(tr, "common_status_on")
	}
	return "❌ " + settingsText(tr, "common_status_off")
}

// settingsStateIcon is the check mark of a switch that is on and the cross of one that is off,
// the icon alone: an editor switch button carries it and its body line carries the word.
func settingsStateIcon(on bool) string {
	if on {
		return "✅"
	}
	return "❌"
}

// settingsParseNumber reads a non-negative whole number of 1 to maxDigits ASCII digits.
// A sign, a space, a letter or a non-ASCII digit is refused.
func settingsParseNumber(v string, maxDigits int) (int, bool) {
	if v == "" || len(v) > maxDigits {
		return 0, false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, false
	}
	return n, true
}

// settingsCompose writes a page: the header (the Main header when titleKey is empty, else
// the header naming the page whose title is titleKey), the group line, one blank line, the
// body lines, and when there is a notice or an updated line one blank line and the footer
// (the notice first). The group title is capped at 64 runes and escaped here, after
// translation, so a title never passes through the translator.
func settingsCompose(v settingsView, titleKey string, body []string, notice string, updated bool) string {
	var sb strings.Builder
	if titleKey == "" {
		sb.WriteString(settingsText(v.Tr, "settings_header_main"))
	} else {
		page := settingsText(v.Tr, titleKey)
		sb.WriteString(settingsText(v.Tr, "settings_header", i18n.TranslationParams{"page": page}))
	}
	sb.WriteString("\n<b>")
	sb.WriteString(staffDisplayTitle(v.GroupTitle))
	sb.WriteString("</b> <code>")
	sb.WriteString(strconv.FormatInt(v.GroupID, 10))
	sb.WriteString("</code>")

	if len(body) > 0 {
		sb.WriteString("\n\n")
		sb.WriteString(strings.Join(body, "\n"))
	}

	var footer []string
	if notice != "" {
		footer = append(footer, notice)
	}
	if updated {
		now := v.Now
		if now.IsZero() {
			now = time.Now()
		}
		footer = append(footer, settingsText(v.Tr, "staff_panel_updated", i18n.TranslationParams{
			"time": formatChatTime(now, chatClockOf(v.GroupID), "15:04:05"),
		}))
	}
	if len(footer) > 0 {
		sb.WriteString("\n\n")
		sb.WriteString(strings.Join(footer, "\n"))
	}
	return sb.String()
}

// settingsKeyboard collects the rows of one screen. Every button it builds carries the
// view's owner field, and a button whose data does not fit 64 bytes is counted and logged,
// never dropped silently.
type settingsKeyboard struct {
	view    settingsView
	rows    [][]gotgbot.InlineKeyboardButton
	omitted int
}

// newSettingsKeyboard starts an empty keyboard for view.
func newSettingsKeyboard(view settingsView) *settingsKeyboard {
	return &settingsKeyboard{view: view}
}

// button builds a callback button: fields plus the owner field, encoded in the settings
// namespace. It returns false when the data does not fit.
func (k *settingsKeyboard) button(label string, fields map[string]string) (gotgbot.InlineKeyboardButton, bool) {
	all := make(map[string]string, len(fields)+1)
	maps.Copy(all, fields)
	if k.view.OwnerKey != "" {
		all[k.view.OwnerKey] = k.view.OwnerValue
	}
	data := encodeCallbackData(settingsCallbackNamespace, all)
	if data == "" {
		log.Errorf("[Settings] button skipped: callback data does not fit (action %q)", fields["a"])
		k.omitted++
		return gotgbot.InlineKeyboardButton{}, false
	}
	return gotgbot.InlineKeyboardButton{Text: label, CallbackData: data}, true
}

// row appends one keyboard row; an empty row is not added.
func (k *settingsKeyboard) row(buttons ...gotgbot.InlineKeyboardButton) {
	if len(buttons) == 0 {
		return
	}
	k.rows = append(k.rows, buttons)
}

// settingsHubGroupsButton is the private Main page's way back to the group list: the shub|v1
// press `a=lp&v=1` that settingsHubCallback answers by redrawing the list at page 1 in the same
// message. It returns false when the data does not fit 64 bytes, which it always does.
func settingsHubGroupsButton(tr *i18n.Translator) (gotgbot.InlineKeyboardButton, bool) {
	data := encodeCallbackData(settingsHubNamespace, map[string]string{"a": settingsHubActPage, "v": "1"})
	if data == "" {
		return gotgbot.InlineKeyboardButton{}, false
	}
	return gotgbot.InlineKeyboardButton{Text: settingsText(tr, "settings_btn_groups"), CallbackData: data}, true
}

// navRow appends the navigation row, which is always the last row. The Main page of a private
// menu ends with Groups (back to the list) and Close, the Main page of a group menu with Close
// alone, and every other page with Back and Close (D-20).
func (k *settingsKeyboard) navRow(main bool) {
	k.navRowBack(main, nil)
}

func (k *settingsKeyboard) navRowBack(main bool, backFields map[string]string) {
	var buttons []gotgbot.InlineKeyboardButton
	switch {
	case !main:
		fields := backFields
		if len(fields) == 0 {
			fields = map[string]string{"a": settingsActBack}
		}
		if back, ok := k.button(settingsText(k.view.Tr, "settings_btn_back"), fields); ok {
			buttons = append(buttons, back)
		}
	case k.view.Private:
		if groups, ok := settingsHubGroupsButton(k.view.Tr); ok {
			buttons = append(buttons, groups)
		} else {
			log.Errorf("[Settings] Groups button skipped: callback data does not fit")
			k.omitted++
		}
	}
	if closeButton, ok := k.button(settingsText(k.view.Tr, "settings_btn_close"), map[string]string{"a": settingsActClose}); ok {
		buttons = append(buttons, closeButton)
	}
	k.row(buttons...)
}

// screen finishes the keyboard into a screen with the given text.
func (k *settingsKeyboard) screen(text string) settingsScreen {
	return settingsScreen{
		Text:     text,
		Keyboard: gotgbot.InlineKeyboardMarkup{InlineKeyboard: k.rows},
		Omitted:  k.omitted,
	}
}

// settingsStepLabel is "+N" or "−N" (a true minus sign) for a step button.
func settingsStepLabel(step int) string {
	if step < 0 {
		return "−" + strconv.Itoa(-step)
	}
	return "+" + strconv.Itoa(step)
}

// settingsStepperRow builds a stepper row: the negative steps, the value button, then the
// positive steps. Each step button sends the absolute target value clamp(current+step), so
// a double tap is harmless; a target equal to the current value (only possible at a bound)
// is labelled "·" and keeps valid data. The value button redraws the page.
func settingsStepperRow(
	k *settingsKeyboard, page, control string, current int, steps []int, clamp func(int) int, valueLabel string,
) []gotgbot.InlineKeyboardButton {
	var row []gotgbot.InlineKeyboardButton
	placed := false
	place := func() {
		placed = true
		if button, ok := k.button(valueLabel, map[string]string{"a": settingsActOpen, "p": page}); ok {
			row = append(row, button)
		}
	}
	for _, step := range steps {
		if step > 0 && !placed {
			place()
		}
		target := clamp(current + step)
		label := settingsStepLabel(step)
		if target == current {
			label = settingsBoundLabel
		}
		fields := map[string]string{
			"a": settingsActSet, "p": page, "t": control, "v": strconv.Itoa(target),
		}
		if button, ok := k.button(label, fields); ok {
			row = append(row, button)
		}
	}
	if !placed {
		place()
	}
	return row
}

// settingsOption is one choice of a choice row: the value sent in v and the label shown.
type settingsOption struct {
	Value, Label string
}

// settingsChoiceRow builds a row with one button per option. The selected option's label is
// prefixed "✅ "; each button sends its own value as the absolute target.
func settingsChoiceRow(
	k *settingsKeyboard, page, control string, options []settingsOption, selected string,
) []gotgbot.InlineKeyboardButton {
	row := make([]gotgbot.InlineKeyboardButton, 0, len(options))
	for _, option := range options {
		label := option.Label
		if option.Value == selected {
			label = settingsSelectedPrefix + label
		}
		fields := map[string]string{
			"a": settingsActSet, "p": page, "t": control, "v": option.Value,
		}
		if button, ok := k.button(label, fields); ok {
			row = append(row, button)
		}
	}
	return row
}

// settingsToggleButton builds a one-button row (empty when the data does not fit) whose
// label is the caller's, showing the current state. It sends the absolute target, "0" when
// the switch is on and "1" when it is off, so a double tap is harmless.
func settingsToggleButton(k *settingsKeyboard, page, control, label string, on bool) []gotgbot.InlineKeyboardButton {
	target := "1"
	if on {
		target = "0"
	}
	fields := map[string]string{"a": settingsActToggle, "p": page, "t": control, "v": target}
	if button, ok := k.button(label, fields); ok {
		return []gotgbot.InlineKeyboardButton{button}
	}
	return nil
}

// settingsPage is one entry of the page registry. A page file registers itself from its
// own init with registerSettingsPage; adding a page never edits this file.
type settingsPage struct {
	// Key is the p value in callback data.
	Key string
	// Order sorts the Main page grid (Staff Group 10, Lockdown 20, Captcha 30,
	// Antiflood 40).
	Order int
	Icon  string
	// TitleKey is the locale key of the page name (a literal at the registration).
	TitleKey string
	// MainState is the state word shown on the page's line of the Main status block. It makes database reads
	// only, no Telegram call, and takes no press so the private entry can draw the same
	// Main page. ok is false when the state could not be read.
	MainState func(b *gotgbot.Bot, tr *i18n.Translator, group *gotgbot.Chat) (state string, ok bool)
	// Open draws the page. An error is the cannot-open edit.
	Open func(p *settingsPress, notice string) (settingsScreen, error)
	// Controls are the tg and st targets, by t.
	Controls map[string]settingsControl
	// Actions are the page-specific action codes, by a.
	Actions map[string]settingsPageAction
	// OwnerOnly marks a page drawn and opened only for the live creator of the group: Main
	// leaves it out for anyone else without reading its state, and openPage refuses it with
	// settings_access_owner_only. Main gives such a page its own full-width row after the grid.
	OwnerOnly bool
	// Hidden, when set, is true for a group in which the page does not exist: Main leaves it out
	// without calling MainState and openPage refuses it. Nil keeps the page in every group.
	Hidden func(group *gotgbot.Chat) bool
	// PrivateOnly marks a page that exists only in the bot's private chat (the three list pages,
	// D-01). In a menu opened in the group Main reads settings_state_private_only on its line without
	// calling MainState, and opening the page draws the group note with the Open in private row
	// without calling Open, so no page code and no database read runs there. A private menu calls
	// MainState and Open as for every page.
	PrivateOnly bool
	// PrivateNoteKey is the locale key of the one line a PrivateOnly page shows in a menu opened in the
	// group, in place of its own screen. Empty keeps settings_entries_group_note, the list pages' line.
	PrivateNoteKey string
	// OffMain marks a page omitted from the Main grid and status block (reached from another page).
	OffMain bool
	// First marks a page Main draws on its own full-width row above the grid, its status line first.
	First bool
}

// settingsControl is one toggle or setting of a page.
type settingsControl struct {
	Right settingsRight
	// Set applies the absolute value v and returns the screen to draw. A nil screen means
	// the handler already answered (a bound toast) and nothing is edited.
	Set func(p *settingsPress, value string) *settingsScreen
	// Validate is an optional strict check of the absolute value v. It runs in step 1 of the
	// press pipeline, after the allow-list check and before any I/O, and a false answer refuses
	// the press as an invalid request. Nil keeps the old behaviour: any non-empty v is allowed
	// and Set judges it.
	Validate func(value string) bool
	// Actions is an optional allow-list of the core action codes the control accepts, "tg" and "st".
	// A press with any other code is refused in step 1, before any I/O. Nil keeps the old behaviour:
	// the control accepts both.
	Actions []string
}

// settingsPageAction is a page-specific action. Fields are the extra keys the callback may
// carry besides a and the owner; they are allowed, not required, unless Validate says
// otherwise, and Run parses them strictly.
type settingsPageAction struct {
	Fields []string
	Right  settingsRight
	// Validate is an optional strict check of the action's own fields. It runs with the rest
	// of step 1, after the allow-list check and before any I/O, and a false answer refuses
	// the press as an invalid request. Nil means the fields are allowed and not required, as
	// before.
	Validate func(fields map[string]string) bool
	Run      func(p *settingsPress) *settingsScreen
}

// settingsActionEntry maps a page action code back to its page.
type settingsActionEntry struct {
	pageKey string
	action  settingsPageAction
}

var (
	settingsPages   = map[string]settingsPage{}
	settingsActions = map[string]settingsActionEntry{}
)

// settingsCoreActions are the action codes the dispatcher itself owns.
var settingsCoreActions = []string{
	settingsActOpenHere, settingsActOpen, settingsActBack, settingsActClose,
	settingsActToggle, settingsActSet, settingsActCancel, settingsActPick,
}

// registerSettingsPage adds a page to the registry. It panics at init on an empty or
// duplicate page key, a duplicate page action code, or a page action code that equals a
// core code: a clash would route a press to the wrong handler.
func registerSettingsPage(pg settingsPage) {
	if pg.Key == "" {
		panic("settings: page registered without a key")
	}
	if _, dup := settingsPages[pg.Key]; dup {
		panic("settings: duplicate page key " + pg.Key)
	}
	for code, action := range pg.Actions {
		if slices.Contains(settingsCoreActions, code) {
			panic("settings: page " + pg.Key + " action code " + code + " is a core code")
		}
		if owner, dup := settingsActions[code]; dup {
			panic("settings: page action code " + code + " of page " + pg.Key + " is already used by page " + owner.pageKey)
		}
		settingsActions[code] = settingsActionEntry{pageKey: pg.Key, action: action}
	}
	settingsPages[pg.Key] = pg
}

// settingsPagesInOrder returns the registered pages sorted by Order, then Key.
func settingsPagesInOrder() []settingsPage {
	pages := make([]settingsPage, 0, len(settingsPages))
	for _, pg := range settingsPages {
		pages = append(pages, pg)
	}
	slices.SortFunc(pages, func(a, b settingsPage) int {
		if a.Order != b.Order {
			return a.Order - b.Order
		}
		return strings.Compare(a.Key, b.Key)
	})
	return pages
}

// settingsPageByKey finds a registered page.
func settingsPageByKey(key string) (settingsPage, bool) {
	pg, ok := settingsPages[key]
	return pg, ok
}

// settingsMainEntry is one button of the Main page.
type settingsMainEntry struct {
	Key, Icon, Title, State string
	// Known is false when the state could not be read.
	Known bool
	// OwnerOnly is copied from the page: the entry is drawn on its own full-width row after the
	// grid and its status line comes last.
	OwnerOnly bool
	// First is copied from the page: the same, before the grid.
	First bool
}

// settingsMainEntries asks every registered page for its Main state, in page order. It
// makes the database reads of the pages; the renderer stays pure. An OwnerOnly page is skipped
// entirely, without a MainState call, unless viewerIsOwner holds (D-08). private says whether the menu
// is the bot's private chat: a PrivateOnly page then reads its own state, and in a group menu it reads
// the fixed word with no MainState call (D-01, M39).
func settingsMainEntries(b *gotgbot.Bot, tr *i18n.Translator, group *gotgbot.Chat, viewerIsOwner, private bool) []settingsMainEntry {
	pages := settingsPagesInOrder()
	entries := make([]settingsMainEntry, 0, len(pages))
	for _, pg := range pages {
		if pg.OffMain {
			continue
		}
		if pg.OwnerOnly && !viewerIsOwner {
			continue
		}
		if pg.Hidden != nil && pg.Hidden(group) {
			continue
		}
		entry := settingsMainEntry{
			Key: pg.Key, Icon: pg.Icon, Title: settingsText(tr, pg.TitleKey), OwnerOnly: pg.OwnerOnly, First: pg.First,
		}
		switch {
		case pg.PrivateOnly && !private:
			entry.State, entry.Known = settingsText(tr, "settings_state_private_only"), true
		case pg.MainState != nil:
			entry.State, entry.Known = pg.MainState(b, tr, group)
		}
		entries = append(entries, entry)
	}
	return entries
}

// renderSettingsMain draws the Main page. The body is the hint, the opener's name in a group
// menu and, when at least one page is visible, a blank line and the status block: one
// status line per page in the keyboard's order. The keyboard is each First page on its own full-width
// row, then a two-column grid of "icon name" buttons filled left to right in the order given (an odd
// last one stays alone on a full-width row), then each owner-only page on its own full-width row,
// then the navigation row. The state sits in the body, never in a button, and is spliced as the
// page's MainState returned it, which never names the Staff Group (D-21).
func renderSettingsMain(v settingsView, entries []settingsMainEntry, notice string) settingsScreen {
	body := []string{settingsText(v.Tr, "settings_main_hint")}
	if !v.Private && v.OpenerName != "" {
		owner := settingsText(v.Tr, "settings_main_owner", i18n.TranslationParams{"name": settingsNameToken})
		body = append(body, lockdownSplice(owner, settingsNameToken, staffDisplayTitle(v.OpenerName)))
	}

	var first, grid, anchored []settingsMainEntry
	for _, entry := range entries {
		switch {
		case entry.First:
			first = append(first, entry)
		case entry.OwnerOnly:
			anchored = append(anchored, entry)
		default:
			grid = append(grid, entry)
		}
	}
	ordered := slices.Concat(first, grid, anchored)
	if len(ordered) > 0 {
		body = append(body, "")
	}
	for _, entry := range ordered {
		state := settingsUnknownState
		if entry.Known {
			state = entry.State
		}
		body = append(body, settingsText(v.Tr, "settings_main_state_line", i18n.TranslationParams{
			"icon": entry.Icon, "page": entry.Title, "state": state,
		}))
	}

	k := newSettingsKeyboard(v)
	fullWidth := func(entries []settingsMainEntry) {
		for _, entry := range entries {
			if button, ok := k.button(entry.Icon+" "+entry.Title, map[string]string{"a": settingsActOpen, "p": entry.Key}); ok {
				k.row(button)
			}
		}
	}
	fullWidth(first)
	var pair []gotgbot.InlineKeyboardButton
	for _, entry := range grid {
		if button, ok := k.button(entry.Icon+" "+entry.Title, map[string]string{"a": settingsActOpen, "p": entry.Key}); ok {
			pair = append(pair, button)
		}
		if len(pair) == 2 {
			k.row(pair...)
			pair = nil
		}
	}
	k.row(pair...)
	fullWidth(anchored)
	k.navRow(true)
	return k.screen(settingsCompose(v, "", body, notice, false))
}
