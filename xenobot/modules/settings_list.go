package modules

import (
	"cmp"
	"context"
	"html"
	"slices"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The list engine of the settings menu (Phase 19). The three list pages (Blacklist, Filters, Notes) are
// one engine and three tables: a settingsListDef names the page's codes, strings, rights and the seams
// that read and delete its entries, and settingsListPage builds the ordinary settingsPage from it. No
// renderer, validator or gate in this file asks which page it serves; the table drives everything, so
// adding a list is one table and one registration.
//
// A list page is private-only (D-01): it is registered with PrivateOnly, so a menu opened in the group
// shows only the framework's note and never runs any code here, and every list action requires the
// owner field c in step 1, so a press of a group menu is an invalid request before any I/O. An entry
// is a numbered body line and is never a button label (M44); its delete button carries the entry's
// row ID and its page, never any user text. Every draw reads the chat's list fresh, chat-scoped and
// with the error returned, sorts it and cuts the page in Go.

const (
	// settingsListPageSize is how many entries one page shows (D-05).
	settingsListPageSize = 8
	// settingsListLineMax is the longest entry, in code points, a list line shows before the ellipsis.
	settingsListLineMax = 32
	// settingsListCardMax is the longest entry a delete card or a notice shows before the ellipsis.
	settingsListCardMax = 100
	// settingsListIDMaxDigits is the longest row ID a delete button carries: a Yes with 17 digits is
	// exactly 64 bytes, so a longer ID would be a dead button (U-5).
	settingsListIDMaxDigits = 17
	// settingsListPageMaxDigits is the longest pager cursor v (U-4, F-6).
	settingsListPageMaxDigits = 4
	// settingsListEntryToken stands for the escaped entry text until after translation.
	settingsListEntryToken = "<<settings-entry>>"
	// settingsListEntryIcon starts the label of an entry-open button, followed by the entry's number.
	settingsListEntryIcon = "✏️ "
	// settingsListDeleteIcon starts the label of a delete button, followed by the entry's number.
	settingsListDeleteIcon = "🗑 "
	// settingsListAdminTagSep separates an entry from its admin tag on its line.
	settingsListAdminTagSep = " · "
)

// settingsListEntry is one row of a list as the engine sees it. Text is the stored word, keyword or name;
// Action is the blacklist word's stored action and Secs its seconds (the duration of a timed action, Phase 26;
// read only by the Blacklist page, zero on every other list page); AdminOnly is a note's admin-only flag.
type settingsListEntry struct {
	ID        int64
	Text      string
	AdminOnly bool
	Action    string
	Secs      int
	// Shown, when set, is what the page shows in place of Text, which stays what the list is sorted by (the
	// Blacklist page's words with their stars and quotes).
	Shown string
	// Detail, when set, follows the entry's text on its line after an arrow (the Reactions page's emoji). It is
	// escaped like the text and never reaches a button, callback data or a log line.
	Detail string
}

// shown is the entry as its line, its card and its notice name it.
func (e settingsListEntry) shown() string {
	if e.Shown != "" {
		return e.Shown
	}
	return e.Text
}

// settingsListRemoveOutcome is what a table's Remove did; its zero value is removed.
type settingsListRemoveOutcome int

const (
	// settingsListRemoved means the chat's row was deleted.
	settingsListRemoved settingsListRemoveOutcome = iota
	// settingsListRemoveGone means no row of the chat has the ID (already removed, never existed or another chat's).
	settingsListRemoveGone
	// settingsListRemoveFailed means the delete failed.
	settingsListRemoveFailed
)

// settingsListRemoval is what a table's Remove returns: the outcome, the stored text of the row that went
// and, when it differs, what the page showed for it.
type settingsListRemoval struct {
	Outcome settingsListRemoveOutcome
	Text    string
	Shown   string
}

// settingsListDef is the table of one list page.
type settingsListDef struct {
	// Key is the page's p value; Order, Icon and TitleKey place it on Main.
	Key      string
	Order    int
	Icon     string
	TitleKey string
	// PagerCode, AskCode and YesCode are the page's action codes: the pager (field v), the delete ask (r, v)
	// and the delete Yes (r, e). An empty AskCode or YesCode draws and registers no delete.
	PagerCode, AskCode, YesCode string
	// EntryCode, when non-empty, draws numbered edit buttons (fields r, v) before the delete rows.
	EntryCode string
	// Right is the right of the delete ask and Yes: the right of the command the delete mirrors.
	Right settingsRight
	// Read lists the chat's entries, fresh, chat-scoped and with the error returned; it creates nothing.
	Read func(ctx context.Context, chatID int64) ([]settingsListEntry, error)
	// Entry reads one entry by ID, only when it belongs to the chat: a missing and a foreign ID are nil, nil.
	Entry func(ctx context.Context, chatID, id int64) (*settingsListEntry, error)
	// Count is the Main state's count, one fresh chat-scoped count.
	Count func(ctx context.Context, chatID int64) (int, error)
	// CountMax, when positive, is the list's cap: the count reads n/CountMax on Main and {max} in the count line.
	CountMax int
	// Remove deletes one entry by ID, only when it belongs to the chat, through the command's apply function.
	Remove func(ctx context.Context, chatID, id int64) settingsListRemoval
	// IntroKey, CountKey and EmptyKey are the list screen's body keys; DeleteAskKey and RemovedKey the card's and
	// the notice's, each taking the entry under EntryParam; AdminTagKey, when set, tags an admin-only entry's line.
	IntroKey, CountKey, EmptyKey, DeleteAskKey, RemovedKey, AdminTagKey string
	EntryParam                                                          string
	// BodyExtra adds lines after the count line of a non-empty list (the blacklist's action line).
	BodyExtra func(v settingsView, entries []settingsListEntry) []string
	// AddRowExtra returns the buttons of the row after the pager that follow the Add button (the Action button); none
	// draws no extra button.
	AddRowExtra func(k *settingsKeyboard, entries []settingsListEntry) []gotgbot.InlineKeyboardButton
	// Switch, when set, is a switch of the whole list: a full-width row under the entries, on an empty list too,
	// with its line in the body. Its state is read with the entries and drawn from settingsView.ListSwitch.
	Switch *settingsListSwitch
	// Link, when set, is a row to another screen of the page, shown while it has something in it.
	Link *settingsListLink
	// AddCode, CancelCode and AddKey are the typed add's actions and the Add button's label key. An empty AddCode
	// draws and registers no Add. Prompt gives the lines of the add prompt before its footer for a part, and Typed is
	// the door's handler of a typed reply to the page's wait; both are set with AddCode.
	AddCode, CancelCode, AddKey string
	Prompt                      func(v settingsView, part string) []string
	Typed                       func(r *settingsInputReply, part settingsListPart)
	// TwoStep, when set, makes the page's add two typed messages (a keyword or name, then the content) run by the
	// engine's own flow; the page gives hooks only and Typed stays nil. AddGate, when set, is consulted before the
	// Add press writes a wait: a non-nil screen is drawn instead and no wait is created (the Filters cap).
	TwoStep *settingsListTwoStep
	AddGate func(p *settingsPress) *settingsScreen
	// Actions are the page's own action codes besides the engine's (the blacklist's action screen).
	Actions map[string]settingsPageAction
	// Hidden, when set, is true for a group in which the page does not exist (the Blocked sources page outside a Staff
	// Group): it is passed to the page, so Main leaves the page out and opening it is refused, and it also guards every
	// action of the table, so a forged press of a code of the page in such a group is an invalid request.
	Hidden func(group *gotgbot.Chat) bool
	// OffMain omits the page from Main while leaving open and actions working (the Lorebook page, P49-08).
	OffMain bool
	// LineMax overrides settingsListLineMax (32) when positive.
	LineMax int
	// DetailSep overrides settingsListDetailSep (" → ") when non-empty.
	DetailSep string
	// DetailEmptyKey, when non-empty, appends DetailSep + translated placeholder when Detail is empty.
	DetailEmptyKey string
	// BackFields overrides the list screen's Back button action when non-empty.
	BackFields map[string]string
	// Redraw maps an action code of the page to the screen a notice refusal of that action redraws, which
	// is page 1 unless the action says otherwise.
	Redraw map[string]func(p *settingsPress, notice string) (settingsScreen, error)
}

// settingsListSwitch is the switch of a list page. The page registers the action Code itself (field v, "0" or "1");
// LineKey is the body line and LabelKey the button, each taking {state}; Read is the fresh stored state.
type settingsListSwitch struct {
	Code, LineKey, LabelKey string
	Read                    func(ctx context.Context, chatID int64) (bool, error)
}

// settingsListLink is a list page's full-width row to another screen of the page: Code is its action (v is
// the page, 1), LabelKey takes {n}, and the count is read fresh with each draw. A count of 0 draws no row.
type settingsListLink struct {
	Code, LabelKey string
	Count          func(ctx context.Context, chatID int64) (int, error)
}

var (
	// settingsLists records every registered list table by page key.
	settingsLists = map[string]settingsListDef{}
)

// settingsListByPage finds the table of a list page.
func settingsListByPage(key string) (settingsListDef, bool) {
	def, ok := settingsLists[key]
	return def, ok
}

// registerSettingsList registers the page of a table and records the table.
func registerSettingsList(def settingsListDef) {
	registerSettingsPage(settingsListPage(def))
	settingsLists[def.Key] = def
}

// settingsListReader adapts a repository's fresh, chat-scoped list read to the engine's Read: each stored row becomes an
// entry through entryOf, and the read error is returned as it is.
func settingsListReader[R any](list func(ctx context.Context, chatID int64) ([]R, error), entryOf func(R) settingsListEntry) func(context.Context, int64) ([]settingsListEntry, error) {
	return func(ctx context.Context, chatID int64) ([]settingsListEntry, error) {
		rows, err := list(ctx, chatID)
		if err != nil {
			return nil, err
		}
		entries := make([]settingsListEntry, 0, len(rows))
		for _, row := range rows {
			entries = append(entries, entryOf(row))
		}
		return entries, nil
	}
}

// settingsListEntryReader adapts a repository's one-row read (a nil row for a missing or foreign ID) to the engine's Entry.
func settingsListEntryReader[R any](get func(ctx context.Context, chatID, id int64) (*R, error), entryOf func(R) settingsListEntry) func(context.Context, int64, int64) (*settingsListEntry, error) {
	return func(ctx context.Context, chatID, id int64) (*settingsListEntry, error) {
		row, err := get(ctx, chatID, id)
		if err != nil || row == nil {
			return nil, err
		}
		entry := entryOf(*row)
		return &entry, nil
	}
}

// settingsListCounter adapts a repository's fresh count to the engine's Count.
func settingsListCounter(count func(ctx context.Context, chatID int64) (int64, error)) func(context.Context, int64) (int, error) {
	return func(ctx context.Context, chatID int64) (int, error) {
		n, err := count(ctx, chatID)
		return int(n), err
	}
}

// settingsListSortKey is what an entry is ordered by: its lower-cased text.
func settingsListSortKey(e settingsListEntry) string {
	return strings.ToLower(e.Text)
}

// settingsListCompare orders entries by lower-cased text in code point order (a byte comparison of
// UTF-8, not locale collation), ties by row ID.
func settingsListCompare(a, b settingsListEntry) int {
	if c := strings.Compare(settingsListSortKey(a), settingsListSortKey(b)); c != 0 {
		return c
	}
	switch {
	case a.ID < b.ID:
		return -1
	case a.ID > b.ID:
		return 1
	}
	return 0
}

// settingsListSort returns the entries in the order a list draws them. The same entries give the
// same order on every redraw and on every replica. The lower-cased key of each entry is computed once, not
// twice per comparison, so a very long list costs one allocation per entry and not one per comparison
// (SEC-19-01); the order is exactly settingsListCompare's.
func settingsListSort(entries []settingsListEntry) []settingsListEntry {
	type keyed struct {
		key   string
		entry settingsListEntry
	}
	pairs := make([]keyed, len(entries))
	for i, e := range entries {
		pairs[i] = keyed{key: settingsListSortKey(e), entry: e}
	}
	slices.SortStableFunc(pairs, func(a, b keyed) int {
		if c := strings.Compare(a.key, b.key); c != 0 {
			return c
		}
		return cmp.Compare(a.entry.ID, b.entry.ID)
	})
	sorted := make([]settingsListEntry, len(pairs))
	for i, p := range pairs {
		sorted[i] = p.entry
	}
	return sorted
}

// settingsListPages is the number of pages of n entries: at least one.
func settingsListPages(n int) int {
	return max((n+settingsListPageSize-1)/settingsListPageSize, 1)
}

// settingsListClampPage keeps a requested page inside 1..pages of n entries.
func settingsListClampPage(page, n int) int {
	return min(max(page, 1), settingsListPages(n))
}

// settingsListLabel is the text of an entry in a line, a card or a notice: bidirectional controls
// stripped, line breaks and runs of whitespace collapsed to one space, cut by code points at max with an
// ellipsis appended when cut, then HTML-escaped, so an entity is never split. The result is spliced in
// after translation and never reaches a button label, callback data or a log line.
func settingsListLabel(text string, maxRunes int) string {
	label := strings.Join(strings.Fields(memberReqStripBidi(text)), " ")
	runes := []rune(label)
	if len(runes) > maxRunes {
		label = string(runes[:maxRunes]) + settingsHubEllipsis
	}
	return html.EscapeString(label)
}

// settingsListParseID reads a row ID of 1 to settingsListIDMaxDigits ASCII digits with no leading zero
// and no sign, positive. Anything else is refused.
func settingsListParseID(raw string) (int64, bool) {
	if len(raw) > settingsListIDMaxDigits || strings.HasPrefix(raw, "0") {
		return 0, false
	}
	return settingsCardNumber(raw)
}

// settingsListPrivateField reports whether a press carries the private owner field c: every list action
// requires it, so the same press of a group menu (which carries u) is refused in step 1.
func settingsListPrivateField(fields map[string]string) bool {
	return fields["c"] != ""
}

// settingsListPageField reads the pager cursor v of 1 to settingsListPageMaxDigits digits.
func settingsListPageField(fields map[string]string) (int, bool) {
	return settingsParseNumber(fields["v"], settingsListPageMaxDigits)
}

// settingsListCountText is the entry count a list's Main state shows: the digits, or n/max for a capped list.
func settingsListCountText(def settingsListDef, n int) string {
	if def.CountMax > 0 {
		return strconv.Itoa(n) + "/" + strconv.Itoa(def.CountMax)
	}
	return strconv.Itoa(n)
}

// settingsListMainState is the page's line of the Main page in a private menu: the fresh count in digits,
// or the unknown mark when it could not be read. It makes no Telegram call.
func settingsListMainState(def settingsListDef) func(*gotgbot.Bot, *i18n.Translator, *gotgbot.Chat) (string, bool) {
	return func(_ *gotgbot.Bot, _ *i18n.Translator, group *gotgbot.Chat) (string, bool) {
		ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
		defer cancel()
		n, err := def.Count(ctx, group.Id)
		if err != nil {
			return "", false
		}
		return settingsListCountText(def, n), true
	}
}

// settingsListEntryText translates key with the entry spliced in after translation: the entry is cut at
// settingsListCardMax, escaped and put where the template's param stood, so user text never passes through the translator.
func settingsListEntryText(tr *i18n.Translator, key, param, text string) string {
	raw := settingsText(tr, key, i18n.TranslationParams{param: settingsListEntryToken})
	return lockdownSplice(raw, settingsListEntryToken, settingsListLabel(text, settingsListCardMax))
}

// renderSettingsList draws one page of a list for a private menu from the whole sorted list: the intro, the
// count line and the table's extra lines, one numbered line per entry of the page, the page line when there is
// more than one page, the notice, the delete rows, the pager, the table's add row and the navigation row. An
// empty list has the intro and the empty line only. A page outside the list is clamped. It is pure.
func renderSettingsList(v settingsView, def settingsListDef, entries []settingsListEntry, page int, notice string) settingsScreen {
	k := newSettingsKeyboard(v)
	body := []string{settingsText(v.Tr, def.IntroKey)}
	if len(entries) == 0 {
		body = append(body, "", settingsText(v.Tr, def.EmptyKey))
		body = append(body, settingsListSwitchLine(v, def)...)
	} else {
		page = settingsListClampPage(page, len(entries))
		pages := settingsListPages(len(entries))
		body = append(body, settingsText(v.Tr, def.CountKey, i18n.TranslationParams{"n": len(entries), "max": def.CountMax}))
		if def.BodyExtra != nil {
			body = append(body, def.BodyExtra(v, entries)...)
		}
		body = append(body, settingsListSwitchLine(v, def)...)
		body = append(body, "")
		first := (page - 1) * settingsListPageSize
		shown := entries[first:min(first+settingsListPageSize, len(entries))]
		for i, e := range shown {
			body = append(body, settingsListLine(v, def, first+i+1, e))
		}
		if pages > 1 {
			body = append(body, "", settingsText(v.Tr, "staff_panel_page", i18n.TranslationParams{"page": page, "pages": pages}))
		}
		settingsListEntryRows(k, def, first, shown, page)
		settingsListDeleteRows(k, def, first, shown, page)
		settingsListPagerRow(k, def, page, pages)
	}
	settingsListSwitchRow(k, def)
	if def.Link != nil && v.ListLink > 0 {
		if button, ok := k.button(settingsText(v.Tr, def.Link.LabelKey, i18n.TranslationParams{"n": v.ListLink}),
			map[string]string{"a": def.Link.Code, "v": "1"}); ok {
			k.row(button)
		}
	}
	k.row(settingsListAddRow(k, def, entries)...)
	k.navRowBack(false, def.BackFields)
	return k.screen(settingsCompose(v, def.TitleKey, body, notice, false))
}

// settingsListSwitchLine is the body line of the page's switch, none without a switch or its state.
func settingsListSwitchLine(v settingsView, def settingsListDef) []string {
	if def.Switch == nil || v.ListSwitch == nil {
		return nil
	}
	return []string{settingsText(v.Tr, def.Switch.LineKey, i18n.TranslationParams{"state": settingsStateWord(v.Tr, *v.ListSwitch)})}
}

// settingsListSwitchRow adds the switch's full-width button, which carries the opposite of the stored state.
func settingsListSwitchRow(k *settingsKeyboard, def settingsListDef) {
	if def.Switch == nil || k.view.ListSwitch == nil {
		return
	}
	on := *k.view.ListSwitch
	target := "1"
	if on {
		target = "0"
	}
	label := settingsText(k.view.Tr, def.Switch.LabelKey, i18n.TranslationParams{"state": settingsStateIcon(on)})
	if button, ok := k.button(label, map[string]string{"a": def.Switch.Code, "v": target}); ok {
		k.row(button)
	}
}

// settingsListRender renders page of the list with the page's switch read fresh. The error is the read's.
func settingsListRender(v settingsView, def settingsListDef, chatID int64, entries []settingsListEntry, page int, notice string) (settingsScreen, error) {
	if def.Switch != nil {
		ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
		defer cancel()
		on, err := def.Switch.Read(ctx, chatID)
		if err != nil {
			return settingsScreen{}, err
		}
		v.ListSwitch = &on
	}
	if def.Link != nil {
		ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
		defer cancel()
		n, err := def.Link.Count(ctx, chatID)
		if err != nil {
			return settingsScreen{}, err
		}
		v.ListLink = n
	}
	return renderSettingsList(v, def, entries, page, notice), nil
}

// settingsListDetailSep joins an entry's text and its Detail on the entry's line.
const settingsListDetailSep = " → "

// settingsListLine is one entry's body line: its global number, its escaped text in code and, for an
// admin-only entry of a table that tags them, the tag.
func settingsListLine(v settingsView, def settingsListDef, number int, e settingsListEntry) string {
	lineMax := settingsListLineMax
	if def.LineMax > 0 {
		lineMax = def.LineMax
	}
	detailSep := settingsListDetailSep
	if def.DetailSep != "" {
		detailSep = def.DetailSep
	}
	line := strconv.Itoa(number) + ". <code>" + settingsListLabel(e.shown(), lineMax) + "</code>"
	switch {
	case e.Detail != "":
		line += detailSep + settingsListLabel(e.Detail, lineMax)
	case def.DetailEmptyKey != "":
		line += detailSep + settingsText(v.Tr, def.DetailEmptyKey)
	}
	if e.AdminOnly && def.AdminTagKey != "" {
		line += settingsListAdminTagSep + settingsText(v.Tr, def.AdminTagKey)
	}
	return line
}

// settingsListEntryRows adds numbered entry-open buttons ("✏️ N"), four to a row, carrying the
// entry's row ID and the page.
func settingsListEntryRows(k *settingsKeyboard, def settingsListDef, first int, shown []settingsListEntry, page int) {
	settingsListNumberedRows(k, def, def.EntryCode, settingsListEntryIcon, "entry", first, shown, page)
}

// settingsListDeleteRows adds the delete buttons of the page, four to a row, each labelled with the entry's
// global number and carrying its row ID and the page. A row whose ID has more digits than a Yes can carry
// gets no button and is counted in Omitted.
func settingsListDeleteRows(k *settingsKeyboard, def settingsListDef, first int, shown []settingsListEntry, page int) {
	settingsListNumberedRows(k, def, def.AskCode, settingsListDeleteIcon, "delete", first, shown, page)
}

// settingsListNumberedRows is the shared body of the entry and delete button rows: one button per entry
// labelled icon plus its global number, carrying action, row ID and page, four to a row.
func settingsListNumberedRows(k *settingsKeyboard, def settingsListDef, action, icon, noun string, first int, shown []settingsListEntry, page int) {
	if action == "" {
		return
	}
	var row []gotgbot.InlineKeyboardButton
	for i, e := range shown {
		id := strconv.FormatInt(e.ID, 10)
		if len(id) > settingsListIDMaxDigits {
			log.Errorf("[Settings] %s button of a %s list skipped: the row ID has %d digits", noun, def.Key, len(id))
			k.omitted++
			continue
		}
		label := icon + strconv.Itoa(first+i+1)
		if button, ok := k.button(label, map[string]string{"a": action, "r": id, "v": strconv.Itoa(page)}); ok {
			row = append(row, button)
		}
		if len(row) == 4 {
			k.row(row...)
			row = nil
		}
	}
	k.row(row...)
}

// settingsListPagerRow adds Prev only after page 1 and Next only before the last page, each carrying the
// absolute page, so there is no dead button.
func settingsListPagerRow(k *settingsKeyboard, def settingsListDef, page, pages int) {
	var buttons []gotgbot.InlineKeyboardButton
	if page > 1 {
		if prev, ok := k.button(settingsText(k.view.Tr, "staff_panel_prev"), map[string]string{"a": def.PagerCode, "v": strconv.Itoa(page - 1)}); ok {
			buttons = append(buttons, prev)
		}
	}
	if page < pages {
		if next, ok := k.button(settingsText(k.view.Tr, "staff_panel_next"), map[string]string{"a": def.PagerCode, "v": strconv.Itoa(page + 1)}); ok {
			buttons = append(buttons, next)
		}
	}
	k.row(buttons...)
}

// renderSettingsListCard draws the delete card of an entry: the question naming the entry (escaped, cut at
// settingsListCardMax), Yes carrying the entry's row ID and a fresh expiry, No returning to the page the ask
// came from, and the navigation row (Screen 4). It is pure.
func renderSettingsListCard(v settingsView, def settingsListDef, entry settingsListEntry, page int) settingsScreen {
	k := newSettingsKeyboard(v)
	settingsCardRowsTo(k,
		map[string]string{"a": def.YesCode, "r": strconv.FormatInt(entry.ID, 10)},
		map[string]string{"a": def.PagerCode, "v": strconv.Itoa(page)},
	)
	body := []string{settingsListEntryText(v.Tr, def.DeleteAskKey, def.EntryParam, entry.shown())}
	return k.screen(settingsCompose(v, def.TitleKey, body, "", false))
}

// settingsListLoad reads the chat's list, sorted. The error is the caller's cannot-open edit.
func settingsListLoad(p *settingsPress, def settingsListDef) ([]settingsListEntry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	entries, err := def.Read(ctx, p.group.Id)
	if err != nil {
		return nil, err
	}
	return settingsListSort(entries), nil
}

// settingsListDraw reads the list and draws page with the notice.
func settingsListDraw(p *settingsPress, def settingsListDef, page int, notice string) (settingsScreen, error) {
	entries, err := settingsListLoad(p, def)
	if err != nil {
		return settingsScreen{}, err
	}
	return settingsListRender(p.view(), def, p.group.Id, entries, page, notice)
}

// settingsListDrawHolding draws the page that holds the entry id (page 1 when it is gone).
func settingsListDrawHolding(p *settingsPress, def settingsListDef, id int64, notice string) (settingsScreen, error) {
	entries, err := settingsListLoad(p, def)
	if err != nil {
		return settingsScreen{}, err
	}
	page := 1
	if i := slices.IndexFunc(entries, func(e settingsListEntry) bool { return e.ID == id }); i >= 0 {
		page = i/settingsListPageSize + 1
	}
	return settingsListRender(p.view(), def, p.group.Id, entries, page, notice)
}

// settingsListDrawBefore draws the page where an entry with the given text and ID stood: the number of
// entries that sort before it, divided by the page size, plus one.
func settingsListDrawBefore(p *settingsPress, def settingsListDef, text string, id int64, notice string) (settingsScreen, error) {
	entries, err := settingsListLoad(p, def)
	if err != nil {
		return settingsScreen{}, err
	}
	gone := settingsListEntry{ID: id, Text: text}
	before := 0
	for _, e := range entries {
		if settingsListCompare(e, gone) < 0 {
			before++
		}
	}
	return settingsListRender(p.view(), def, p.group.Id, entries, before/settingsListPageSize+1, notice)
}

// settingsListShow turns a draw into the screen of a page action: a read error is the cannot-open edit and
// draws nothing more.
func settingsListShow(p *settingsPress, def settingsListDef, screen settingsScreen, err error) *settingsScreen {
	if err != nil {
		log.Warnf("[Settings] list page %q of chat %d could not be read: %v", def.Key, p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	return &screen
}

// settingsListOpen is the page's Open. A notice refusal of a page action redraws through Open too, so the
// screen is chosen from the press: the ask's page for the ask, the page holding the entry for the Yes, the
// table's own screen for an action it names, page 1 for everything else.
func settingsListOpen(def settingsListDef) func(*settingsPress, string) (settingsScreen, error) {
	return func(p *settingsPress, notice string) (settingsScreen, error) {
		if redraw, ok := def.Redraw[p.action]; ok {
			return redraw(p, notice)
		}
		switch {
		case def.AskCode != "" && p.action == def.AskCode:
			page, _ := settingsListPageField(p.fields)
			return settingsListDraw(p, def, page, notice)
		case def.YesCode != "" && p.action == def.YesCode:
			id, _ := settingsListParseID(p.fields["r"])
			return settingsListDrawHolding(p, def, id, notice)
		}
		return settingsListDraw(p, def, 1, notice)
	}
}

// settingsListRunPager handles the pager: page v, clamped to the list.
func settingsListRunPager(def settingsListDef) func(*settingsPress) *settingsScreen {
	return func(p *settingsPress) *settingsScreen {
		page, _ := settingsListPageField(p.fields)
		screen, err := settingsListDraw(p, def, page, "")
		return settingsListShow(p, def, screen, err)
	}
}

// settingsListRunAsk handles the delete ask: the entry is read fresh by (id, chat); a gone or foreign
// entry redraws page v with the already-removed notice and no card, else the card names it.
func settingsListRunAsk(def settingsListDef) func(*settingsPress) *settingsScreen {
	return func(p *settingsPress) *settingsScreen {
		id, _ := settingsListParseID(p.fields["r"])
		page, _ := settingsListPageField(p.fields)
		ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
		defer cancel()
		entry, err := def.Entry(ctx, p.group.Id, id)
		if err != nil {
			return settingsListShow(p, def, settingsScreen{}, err)
		}
		if entry == nil {
			screen, err := settingsListDraw(p, def, page, settingsNoticeWarn(settingsText(p.tr, "settings_entries_already_removed")))
			return settingsListShow(p, def, screen, err)
		}
		screen := renderSettingsListCard(p.view(), def, *entry, page)
		return &screen
	}
}

// settingsListRunYes handles the delete Yes: an expired minute deletes nothing, else the table's Remove
// deletes exactly the row the card carries, and the list is redrawn at the page where it stood.
func settingsListRunYes(def settingsListDef) func(*settingsPress) *settingsScreen {
	return func(p *settingsPress) *settingsScreen {
		id, _ := settingsListParseID(p.fields["r"])
		expired, ok := settingsCardExpired(p.fields)
		if !ok {
			p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
			return nil
		}
		if expired {
			screen, err := settingsListDrawHolding(p, def, id, settingsNoticeWarn(settingsText(p.tr, "settings_card_expired")))
			return settingsListShow(p, def, screen, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
		defer cancel()
		removal := def.Remove(ctx, p.group.Id, id)
		var (
			screen settingsScreen
			err    error
		)
		switch removal.Outcome {
		case settingsListRemoved:
			gone := settingsListEntry{Text: removal.Text, Shown: removal.Shown}
			notice := settingsNoticeOK(settingsListEntryText(p.tr, def.RemovedKey, def.EntryParam, gone.shown()))
			screen, err = settingsListDrawBefore(p, def, removal.Text, id, notice)
		case settingsListRemoveGone:
			screen, err = settingsListDraw(p, def, 1, settingsNoticeWarn(settingsText(p.tr, "settings_entries_already_removed")))
		case settingsListRemoveFailed:
			fallthrough
		default:
			screen, err = settingsListDrawHolding(p, def, id, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
		}
		p.answer("", false)
		return settingsListShow(p, def, screen, err)
	}
}

// settingsListActions builds the page's action table: the pager, the delete ask and Yes of the table and the
// table's own actions. Every action requires the owner field c, so a group menu never reaches it, and checks its own
// fields strictly in step 1.
func settingsListActions(def settingsListDef) map[string]settingsPageAction {
	actions := map[string]settingsPageAction{
		def.PagerCode: {
			Fields: []string{"v"},
			Right:  settingsRightAdmin,
			Validate: func(fields map[string]string) bool {
				_, ok := settingsListPageField(fields)
				return settingsListPrivateField(fields) && ok
			},
			Run: settingsListRunPager(def),
		},
	}
	if def.AskCode != "" {
		actions[def.AskCode] = settingsPageAction{
			Fields: []string{"r", "v"},
			Right:  def.Right,
			Validate: func(fields map[string]string) bool {
				_, idOK := settingsListParseID(fields["r"])
				_, pageOK := settingsListPageField(fields)
				return settingsListPrivateField(fields) && idOK && pageOK
			},
			Run: settingsListRunAsk(def),
		}
	}
	if def.YesCode != "" {
		actions[def.YesCode] = settingsPageAction{
			Fields: []string{"r", "e"},
			Right:  def.Right,
			Validate: func(fields map[string]string) bool {
				_, idOK := settingsListParseID(fields["r"])
				_, minuteOK := settingsCardNumber(fields["e"])
				return settingsListPrivateField(fields) && idOK && minuteOK
			},
			Run: settingsListRunYes(def),
		}
	}
	if def.AddCode != "" {
		for code, action := range settingsListAddActions(def) {
			actions[code] = action
		}
	}
	for code, action := range def.Actions {
		actions[code] = action
	}
	return actions
}

// settingsListPage builds the settings page of a table. It is pure: it registers nothing, so a test can
// install a page of its own table by swapping registry entries.
func settingsListPage(def settingsListDef) settingsPage {
	return settingsPage{
		Key:         def.Key,
		Order:       def.Order,
		Icon:        def.Icon,
		TitleKey:    def.TitleKey,
		PrivateOnly: true,
		Hidden:      def.Hidden,
		MainState:   settingsListMainState(def),
		Open:        settingsListOpen(def),
		Actions:     settingsListActions(def),
		OffMain:     def.OffMain,
	}
}

// settingsListCapGate is the AddGate of a capped list page: below max (a fresh count) Add may go on and it returns
// nil; at the cap page 1 is redrawn with the cap notice and no wait is created; a count that cannot be read is the
// cannot-open edit. count is called through the page's variable, so a test that swaps the seam is seen.
func settingsListCapGate(p *settingsPress, page string, count func(context.Context, int64) (int, error), maxEntries int, capText func(*i18n.Translator) string) *settingsScreen {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	n, err := count(ctx, p.group.Id)
	if err == nil && n < maxEntries {
		return nil
	}
	def, _ := settingsListByPage(page)
	var screen settingsScreen
	if err == nil {
		screen, err = settingsListDraw(p, def, 1, settingsNoticeWarn(capText(p.tr)))
	}
	if err != nil {
		log.Warnf("[Settings] the %s list of chat %d could not be counted for Add: %v", page, p.group.Id, err)
		p.answer(settingsText(p.tr, "settings_cannot_open_alert"), true)
		return &settingsScreen{Text: settingsText(p.tr, "settings_cannot_open")}
	}
	return &screen
}
