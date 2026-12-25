package modules

import (
	"context"
	"html"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lockdown"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

const (
	maxStaffDisplayTitleRunes = 64
	maxStaffButtonTitleRunes  = 20

	// staffPanelBuildTimeout bounds one whole live panel build.
	staffPanelBuildTimeout = 45 * time.Second

	// staffPanelPageSize is the number of linked groups on one panel page.
	staffPanelPageSize = 8
	// staffPanelMaxUTF16 caps the panel text, measured in UTF-16 code units on
	// the HTML source. Telegram allows 4096 characters after parsing, so this
	// leaves room for the entity markup.
	staffPanelMaxUTF16 = 3800
)

// staffLinkRow is one linked group as shown in the Staff Group panel. Later
// plans add per-row fields (member counts, recent actions).
type staffLinkRow struct {
	Link models.StaffGroupLink
	// Health is the bot health found by the live check; it is only meaningful
	// when HealthKnown is true.
	Health string
	// HealthKnown is false when the live bot lookup gave no answer.
	HealthKnown bool
	// OwnerState is OwnerMatch when the live owner check passed and OwnerUnknown
	// when it could not be completed.
	OwnerState chat_status.OwnerResult
	// LockedSince is when the group's lockdown was confirmed; the zero time means
	// the group is not locked. It carries no reason and no name, because those
	// belong to the group's own admins (D-17).
	LockedSince time.Time
	// CheckedAt is when the live check was made; the zero time means it was not.
	CheckedAt time.Time
}

// staffStatus is one yes / no / unknown answer shown as an icon in a panel row.
type staffStatus int

const (
	staffStatusYes staffStatus = iota
	staffStatusNo
	staffStatusUnknown
)

// staffStatusIcon maps a status to its icon. The icons are not localized; every
// word around them is.
func staffStatusIcon(state staffStatus) string {
	switch state {
	case staffStatusYes:
		return "✅"
	case staffStatusNo:
		return "❌"
	default:
		return "❔"
	}
}

// staffDisplayTitle caps a stored title at 64 runes and HTML-escapes it for
// safe interpolation into a Telegram HTML message.
func staffDisplayTitle(title string) string {
	if utf8.RuneCountInString(title) > maxStaffDisplayTitleRunes {
		title = string([]rune(title)[:maxStaffDisplayTitleRunes])
	}
	return html.EscapeString(title)
}

// staffButtonTitle shortens a stored title to 20 runes for a button label. Button
// text is plain, so unlike staffDisplayTitle it is not HTML-escaped.
func staffButtonTitle(title string) string {
	title = strings.TrimSpace(title)
	if utf8.RuneCountInString(title) > maxStaffButtonTitleRunes {
		title = string([]rune(title)[:maxStaffButtonTitleRunes])
	}
	return title
}

// staffAddGroupURL builds the t.me link behind the Add group button. It opens
// Telegram's group picker and asks for the restrict-members and delete-messages
// admin rights in the same step. The payload is stf_ plus the decimal of the
// negated Staff Group chat ID, at most 23 characters of A-Za-z0-9_-. URL buttons
// cannot be limited to one presser, so authority is enforced when /start@bot
// arrives in the picked group (D-17), never from this link.
func staffAddGroupURL(botUsername string, staffChatID int64) string {
	return "https://t.me/" + botUsername + "?startgroup=stf_" +
		strconv.FormatInt(-staffChatID, 10) + "&admin=restrict_members+delete_messages"
}

// staffRowStatuses derives the three icons of a row: the bot is an admin of the
// group, the bot can restrict members there, and the owner still matches.
func staffRowStatuses(row staffLinkRow) (bot, restrict, owner staffStatus) {
	owner = staffStatusYes
	if row.OwnerState != chat_status.OwnerMatch {
		owner = staffStatusUnknown
	}
	if !row.HealthKnown {
		return staffStatusUnknown, staffStatusUnknown, owner
	}
	switch row.Health {
	case models.StaffHealthOK:
		return staffStatusYes, staffStatusYes, owner
	case models.StaffHealthBotCannotRestrict:
		return staffStatusYes, staffStatusNo, owner
	default:
		return staffStatusNo, staffStatusNo, owner
	}
}

// staffRowReason returns the one reason line of a broken row, or "" for a healthy
// one. A bot problem outranks an unverifiable owner. Every case reads a literal
// locale key so make check-translations sees it.
func staffRowReason(tr *i18n.Translator, row staffLinkRow) string {
	if row.HealthKnown {
		var reason string
		switch row.Health {
		case models.StaffHealthBotMissing:
			reason, _ = tr.GetString("staff_panel_reason_bot_missing")
		case models.StaffHealthBotNotAdmin:
			reason, _ = tr.GetString("staff_panel_reason_bot_not_admin")
		case models.StaffHealthBotCannotRestrict:
			reason, _ = tr.GetString("staff_panel_reason_bot_cannot_restrict")
		}
		if reason != "" {
			return reason
		}
	}
	if row.OwnerState != chat_status.OwnerMatch {
		reason, _ := tr.GetString("staff_panel_reason_owner_unknown")
		return reason
	}
	return ""
}

// renderStaffRowHead renders the first line of a linked group's row: its escaped
// title and its chat ID in code. The title is written straight into the text,
// never through the translator. It is the only part of a row that names the
// linked group, which is why the settings menu prints renderStaffRowStatus alone
// under its own header (D-29).
func renderStaffRowHead(row staffLinkRow) string {
	var sb strings.Builder
	sb.WriteString(staffDisplayTitle(row.Link.GroupTitle))
	sb.WriteString(" <code>")
	sb.WriteString(strconv.FormatInt(row.Link.GroupChatID, 10))
	sb.WriteString("</code>")
	return sb.String()
}

// renderStaffRowStatus renders the health of a linked group's row without ever
// naming the group: its status line, a reason line when it is broken, and one
// lockdown line when the group is locked. It holds only icons, locale text and a
// time in the Staff Group's zone, never the group's title or chat ID, so a group's own menu can print
// it under its own header (D-21, D-29). The lockdown line shows only when it began
// (in the Staff Group's zone), never why or who started it (D-17), and it is independent of the reason
// line, so a locked group the bot left shows both (D-22).
func renderStaffRowStatus(tr *i18n.Translator, row staffLinkRow) string {
	bot, restrict, owner := staffRowStatuses(row)
	status, _ := tr.GetString("staff_panel_row_status", i18n.TranslationParams{
		"bot":      staffStatusIcon(bot),
		"restrict": staffStatusIcon(restrict),
		"owner":    staffStatusIcon(owner),
	})
	var sb strings.Builder
	sb.WriteString(status)
	if reason := staffRowReason(tr, row); reason != "" {
		sb.WriteString("\n")
		sb.WriteString(reason)
	}
	if !row.LockedSince.IsZero() {
		locked, _ := tr.GetString("staff_panel_row_lockdown", i18n.TranslationParams{
			"since": formatChatTime(row.LockedSince, chatClockOf(row.Link.StaffChatID), "2 Jan 15:04"),
		})
		sb.WriteString("\n")
		sb.WriteString(locked)
	}
	return sb.String()
}

// renderStaffRow renders one linked group: the head (escaped title and ID), a
// newline and the status piece (status line, reason line and lockdown line).
func renderStaffRow(tr *i18n.Translator, row staffLinkRow) string {
	return renderStaffRowHead(row) + "\n" + renderStaffRowStatus(tr, row)
}

// staffPanelView is everything composeStaffPanelText needs to lay out one page.
type staffPanelView struct {
	staffGroup models.StaffGroup
	// total is the number of linked groups over all pages.
	total int
	// shown are the rows written into the text, in order.
	shown []staffLinkRow
	// hidden counts rows of this page left out to fit the length cap.
	hidden      int
	page, pages int
	updatedAt   time.Time
	helpAsHint  bool
	// limit is the length cap of the text in UTF-16 code units. Zero means
	// staffPanelMaxUTF16, so /staff, Refresh and paging are unchanged; the
	// settings page sets a smaller one to fit its header and footer inside the
	// same 3800 units.
	limit int
}

// composeStaffPanelText lays out the panel text of one page: the help (or its
// short hint), the chat ID, the links header and page line, the rows, a note for
// rows left out, the legend and the time of the check.
func composeStaffPanelText(tr *i18n.Translator, v staffPanelView) string {
	var sb strings.Builder

	if v.helpAsHint {
		hint, _ := tr.GetString("staff_panel_help_hint")
		sb.WriteString(hint)
	} else {
		help, _ := tr.GetString("staff_help_msg")
		sb.WriteString(formatting.ToTelegramHTML(help))
	}

	chatLine, _ := tr.GetString("staff_panel_chat_id", i18n.TranslationParams{
		"chat_id": v.staffGroup.ChatID,
	})
	sb.WriteString("\n\n")
	sb.WriteString(chatLine)

	if v.total == 0 {
		noLinks, _ := tr.GetString("staff_panel_no_links")
		sb.WriteString("\n")
		sb.WriteString(noLinks)
	} else {
		header, _ := tr.GetString("staff_panel_links_header", i18n.TranslationParams{
			"count": v.total,
		})
		sb.WriteString("\n")
		sb.WriteString(header)
	}
	if v.pages > 1 {
		pageLine, _ := tr.GetString("staff_panel_page", i18n.TranslationParams{
			"page":  v.page + 1,
			"pages": v.pages,
		})
		sb.WriteString("\n")
		sb.WriteString(pageLine)
	}
	for _, row := range v.shown {
		sb.WriteString("\n\n")
		sb.WriteString(renderStaffRow(tr, row))
	}
	if v.hidden > 0 {
		truncated, _ := tr.GetString("staff_panel_truncated", i18n.TranslationParams{
			"count": v.hidden,
		})
		sb.WriteString("\n\n")
		sb.WriteString(truncated)
	}

	if v.total > 0 {
		legend, _ := tr.GetString("staff_panel_legend")
		sb.WriteString("\n\n")
		sb.WriteString(legend)
	}
	updated, _ := tr.GetString("staff_panel_updated", i18n.TranslationParams{
		"time": formatChatTime(v.updatedAt, chatClockOf(v.staffGroup.ChatID), "15:04:05"),
	})
	sb.WriteString("\n")
	sb.WriteString(updated)
	return sb.String()
}

// staffPanelTextFor returns the text of a page that fits the length cap (the
// view's limit, or staffPanelMaxUTF16 when it is zero), measured in UTF-16 code
// units on the HTML source. The help is swapped for its short hint when the page
// is too long with it, and rows are then dropped from the end of the page, with a
// note, until it fits. It also returns the rows that stayed in.
func staffPanelTextFor(tr *i18n.Translator, v staffPanelView) (string, []staffLinkRow) {
	limit := v.limit
	if limit <= 0 {
		limit = staffPanelMaxUTF16
	}
	fits := func(text string) bool { return len(utf16.Encode([]rune(text))) <= limit }

	pageRows := v.shown
	text := composeStaffPanelText(tr, v)
	if fits(text) {
		return text, v.shown
	}
	v.helpAsHint = true
	text = composeStaffPanelText(tr, v)
	for !fits(text) && len(v.shown) > 0 {
		v.shown = v.shown[:len(v.shown)-1]
		v.hidden = len(pageRows) - len(v.shown)
		text = composeStaffPanelText(tr, v)
	}
	return text, v.shown
}

// renderStaffPanel builds the text and keyboard of one page of the /staff panel.
// It is pure: it performs no I/O, so the Phase 9 settings menu can reuse it. The
// text has the help, the chat ID, the page's linked groups with their live
// status, a legend and the time of the check, and stays within
// staffPanelMaxUTF16 UTF-16 code units. The keyboard has the Add group button
// first (when the bot has a username), then Refresh, then Recent actions, then Blocked Sources, then one
// Unlink button per group shown, then Prev and Next when there are other pages.
// page is clamped into range.
func renderStaffPanel(
	tr *i18n.Translator,
	staffGroup models.StaffGroup,
	rows []staffLinkRow,
	botUsername string,
	page int,
	updatedAt time.Time,
) (string, gotgbot.InlineKeyboardMarkup) {
	page, pages, start, end := staffPageBounds(len(rows), page)

	text, shown := staffPanelTextFor(tr, staffPanelView{
		staffGroup: staffGroup,
		total:      len(rows),
		shown:      rows[start:end],
		page:       page,
		pages:      pages,
		updatedAt:  updatedAt,
	})

	var keyboard gotgbot.InlineKeyboardMarkup
	if botUsername != "" {
		addLabel, _ := tr.GetString("staff_panel_add_group_button")
		keyboard.InlineKeyboard = [][]gotgbot.InlineKeyboardButton{{
			{Text: addLabel, Url: staffAddGroupURL(botUsername, staffGroup.ChatID)},
		}}
	}
	if refresh, ok := staffRefreshButton(tr, page); ok {
		keyboard.InlineKeyboard = append(keyboard.InlineKeyboard, []gotgbot.InlineKeyboardButton{refresh})
	}
	if recent, ok := staffRecentButton(tr); ok {
		keyboard.InlineKeyboard = append(keyboard.InlineKeyboard, []gotgbot.InlineKeyboardButton{recent})
	}
	if blocked, ok := staffFwdBlockButton(tr); ok {
		keyboard.InlineKeyboard = append(keyboard.InlineKeyboard, []gotgbot.InlineKeyboardButton{blocked})
	}
	for _, row := range shown {
		if button, ok := staffUnlinkButton(tr, row.Link); ok {
			keyboard.InlineKeyboard = append(keyboard.InlineKeyboard, []gotgbot.InlineKeyboardButton{button})
		}
	}
	if paging := staffPagingRow(tr, page, pages); len(paging) > 0 {
		keyboard.InlineKeyboard = append(keyboard.InlineKeyboard, paging)
	}
	return text, keyboard
}

// staffPagingRow builds the Prev and Next buttons of a page: Prev when there is a
// page before it, Next when there is one after. A button whose data does not fit
// Telegram's 64 bytes is left out and logged.
func staffPagingRow(tr *i18n.Translator, page, pages int) []gotgbot.InlineKeyboardButton {
	var row []gotgbot.InlineKeyboardButton
	add := func(target int, label string) {
		data := encodeCallbackData(staffCallbackNamespace, map[string]string{
			"a": staffActPage,
			"p": strconv.Itoa(target),
		})
		if data == "" {
			log.Warnf("[Staff] paging button for page %d skipped: callback data does not fit", target)
			return
		}
		row = append(row, gotgbot.InlineKeyboardButton{Text: label, CallbackData: data})
	}
	if page > 0 {
		prev, _ := tr.GetString("staff_panel_prev")
		add(page-1, prev)
	}
	if page < pages-1 {
		next, _ := tr.GetString("staff_panel_next")
		add(page+1, next)
	}
	return row
}

// staffRefreshButton builds the Refresh button. Its data names the page to
// rebuild; ok is false when the data does not fit Telegram's 64 bytes.
func staffRefreshButton(tr *i18n.Translator, page int) (gotgbot.InlineKeyboardButton, bool) {
	data := encodeCallbackData(staffCallbackNamespace, map[string]string{
		"a": staffActRefresh,
		"p": strconv.Itoa(page),
	})
	if data == "" {
		log.Warnf("[Staff] refresh button for page %d skipped: callback data does not fit", page)
		return gotgbot.InlineKeyboardButton{}, false
	}
	label, _ := tr.GetString("staff_panel_refresh_button")
	return gotgbot.InlineKeyboardButton{Text: label, CallbackData: data}, true
}

// staffUnlinkButton builds the Unlink button of one linked group. The callback
// carries only the link's row ID; the handler loads the row, so nothing in the
// data is trusted. When the data does not fit Telegram's 64 bytes the button is
// left out and the failure logged, so no dead button ships.
func staffUnlinkButton(tr *i18n.Translator, link models.StaffGroupLink) (gotgbot.InlineKeyboardButton, bool) {
	data := encodeCallbackData(staffCallbackNamespace, map[string]string{
		"a": staffActUnlinkAsk,
		"l": strconv.FormatUint(uint64(link.ID), 10),
	})
	if data == "" {
		log.Warnf("[Staff] unlink button for link %d skipped: callback data does not fit", link.ID)
		return gotgbot.InlineKeyboardButton{}, false
	}
	// The title is user-controlled and the translator runs a printf-style pass
	// over interpolated text, so it is spliced in after translation.
	label, _ := tr.GetString("staff_panel_unlink_button", i18n.TranslationParams{"group": staffGroupTitleToken})
	label = strings.Replace(label, staffGroupTitleToken, staffButtonTitle(link.GroupTitle), 1)
	return gotgbot.InlineKeyboardButton{Text: label, CallbackData: data}, true
}

// staffRowKeep is how long a link's live check is shown again before it is made anew, unless
// the stored link changed meanwhile. A variable so a test can change it.
var staffRowKeep = 30 * time.Second

// staffRowCache holds the last live check of each link and the Staff Groups whose panel is
// being checked right now, on this replica.
var staffRowCache struct {
	mu       sync.Mutex
	rows     map[uint]staffLinkRow
	checking map[int64]bool
}

// staffRowStored returns the kept check of link when it is still usable, with the link as it is
// stored now.
func staffRowStored(link models.StaffGroupLink) (staffLinkRow, bool) {
	staffRowCache.mu.Lock()
	defer staffRowCache.mu.Unlock()
	row, ok := staffRowCache.rows[link.ID]
	if !ok || time.Since(row.CheckedAt) >= staffRowKeep || row.Link.StaffChatID != link.StaffChatID ||
		row.Link.GroupChatID != link.GroupChatID || row.Link.OwnerUserID != link.OwnerUserID || row.Link.Health != link.Health {
		return staffLinkRow{}, false
	}
	row.Link = link
	return row, true
}

func staffRowStore(row staffLinkRow) {
	staffRowCache.mu.Lock()
	defer staffRowCache.mu.Unlock()
	if staffRowCache.rows == nil {
		staffRowCache.rows = make(map[uint]staffLinkRow)
	}
	if len(staffRowCache.rows) >= 1000 {
		for id, old := range staffRowCache.rows {
			if time.Since(old.CheckedAt) >= staffRowKeep {
				delete(staffRowCache.rows, id)
			}
		}
	}
	if row.HealthKnown {
		// The check stored this health, so the link reads it from now on.
		row.Link.Health = row.Health
	}
	staffRowCache.rows[row.Link.ID] = row
}

// staffCheckBegin claims the one live check a Staff Group's panels may have running at a time.
func staffCheckBegin(staffChat int64) bool {
	staffRowCache.mu.Lock()
	defer staffRowCache.mu.Unlock()
	if staffRowCache.checking[staffChat] {
		return false
	}
	if staffRowCache.checking == nil {
		staffRowCache.checking = make(map[int64]bool)
	}
	staffRowCache.checking[staffChat] = true
	return true
}

func staffCheckEnd(staffChat int64) {
	staffRowCache.mu.Lock()
	defer staffRowCache.mu.Unlock()
	delete(staffRowCache.checking, staffChat)
}

// staffPageBounds clamps page and returns it with the page count and the page's range of rows.
func staffPageBounds(total, page int) (clamped, pages, start, end int) {
	pages = max((total+staffPanelPageSize-1)/staffPanelPageSize, 1)
	clamped = min(max(page, 0), pages-1)
	start = clamped * staffPanelPageSize
	return clamped, pages, start, min(start+staffPanelPageSize, total)
}

// staffPageCheckedAt is the time of the oldest check a page shows, now when it shows none.
func staffPageCheckedAt(rows []staffLinkRow, page int, now time.Time) time.Time {
	_, _, start, end := staffPageBounds(len(rows), page)
	for _, row := range rows[start:end] {
		if !row.CheckedAt.IsZero() && row.CheckedAt.Before(now) {
			now = row.CheckedAt
		}
	}
	return now
}

// buildStaffPanelRows returns the rows of links, all of one Staff Group, in their order (link
// id ascending), with the ones on page checked live. The rows of other pages are unchecked.
// A check made in the last staffRowKeep is used again, and while another panel of the same
// Staff Group is being checked nothing new is asked: what is not known shows as unknown.
//
// For each link the owner side goes through recheckLink, which removes the link
// and posts its notice when the owner changed (such a row is dropped, and the next one that
// moves onto the page is checked), and the bot
// side goes through chat_status.FetchBotMember and applyLinkHealth, which records
// the health and posts one heads-up when it changed. Both share one owner pass, so
// a page of N links makes at most 2N+1 Telegram calls, with at most 4 in flight.
// A check that gets no answer keeps its row
// and shows it as unknown; a cancelled ctx skips the remaining checks the same
// way.
func buildStaffPanelRows(ctx context.Context, b *gotgbot.Bot, links []models.StaffGroupLink, page int) []staffLinkRow {
	rows := make([]staffLinkRow, len(links))
	for i, link := range links {
		rows[i] = staffLinkRow{Link: link, OwnerState: chat_status.OwnerUnknown}
	}
	pass := newStaffOwnerPass()
	done := make(map[uint]bool, staffPanelPageSize)
	began, asked := false, false
	for {
		_, _, start, end := staffPageBounds(len(rows), page)
		var ask []int
		for i := start; i < end; i++ {
			if done[rows[i].Link.ID] {
				continue
			}
			done[rows[i].Link.ID] = true
			if row, ok := staffRowStored(rows[i].Link); ok {
				rows[i] = row
				continue
			}
			ask = append(ask, i)
		}
		if len(ask) == 0 {
			return rows
		}
		if !asked {
			asked = true
			if began = staffCheckBegin(links[0].StaffChatID); began {
				defer staffCheckEnd(links[0].StaffChatID)
			}
		}
		if !began {
			return rows
		}
		gone := checkStaffRows(ctx, b, pass, rows, ask)
		if len(gone) == 0 {
			return rows
		}
		rows = slices.DeleteFunc(rows, func(row staffLinkRow) bool { return gone[row.Link.ID] })
	}
}

// checkStaffRows makes the live checks of the rows at the given places, in place, and returns
// the links that are no longer there.
func checkStaffRows(ctx context.Context, b *gotgbot.Bot, pass *staffOwnerPass, rows []staffLinkRow, ask []int) map[uint]bool {
	removed := make([]bool, len(ask))
	var group errgroup.Group
	group.SetLimit(4) // at most 4 live Telegram checks in flight (T-01-29)
	for n, i := range ask {
		group.Go(func() error {
			// A panic leaves this link unknown until the next refresh.
			defer error_handling.RecoverFromPanic("checkStaffRows", "Staff")
			if ctx.Err() != nil {
				return nil
			}
			row := rows[i]
			switch recheckLink(b, row.Link, pass) {
			case staffRecheckRemoved, staffRecheckGone:
				removed[n] = true
				return nil
			case staffRecheckOK:
				row.OwnerState = chat_status.OwnerMatch
			}
			member, result, err := chat_status.FetchBotMember(b, row.Link.GroupChatID)
			if result == chat_status.BotMemberUnknown {
				log.Warnf("[Staff] panel: bot lookup in group %d failed: %v", row.Link.GroupChatID, err)
			} else {
				row.Health = staffHealthFromBot(member, result)
				row.HealthKnown = true
				applyLinkHealth(b, row.Link, row.Health)
			}
			row.CheckedAt = time.Now()
			staffRowStore(row)
			rows[i] = row
			return nil
		})
	}
	_ = group.Wait()
	gone := make(map[uint]bool)
	for n, i := range ask {
		if removed[n] {
			gone[rows[i].Link.ID] = true
		}
	}
	return gone
}

// markLockedRows sets LockedSince on every row whose group has a confirmed active
// lockdown, from one batch query over all the rows' groups, so renderStaffPanel stays
// pure. A failed query is logged and the panel is shown without markers.
func markLockedRows(rows []staffLinkRow) {
	if len(rows) == 0 {
		return
	}
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.Link.GroupChatID
	}
	locked, err := lockdown.ListActiveByChatsFresh(ids)
	if err != nil {
		log.Warnf("[Staff] panel: lockdown lookup failed, showing no lockdown markers: %v", err)
		return
	}
	for i := range rows {
		rows[i].LockedSince = locked[rows[i].Link.GroupChatID]
	}
}

// buildStaffPanel loads the linked groups of staffGroup straight from the
// database, checks the given page live and renders it. It is shared by /staff,
// Refresh and the buttons that re-render the panel in place.
func buildStaffPanel(
	b *gotgbot.Bot,
	tr *i18n.Translator,
	staffGroup models.StaffGroup,
	page int,
) (string, gotgbot.InlineKeyboardMarkup, error) {
	links, err := staff.ListLinksByStaffFresh(staffGroup.ChatID)
	if err != nil {
		return "", gotgbot.InlineKeyboardMarkup{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), staffPanelBuildTimeout)
	defer cancel()
	rows := buildStaffPanelRows(ctx, b, links, page)
	markLockedRows(rows)
	text, keyboard := renderStaffPanel(tr, staffGroup, rows, b.Username, page, staffPageCheckedAt(rows, page, time.Now()))
	return text, keyboard, nil
}

// isMessageNotModified reports whether err is Telegram's answer to an edit that
// would change nothing. The message already shows what was asked for, so callers
// treat it as success. The text is matched case-insensitively.
func isMessageNotModified(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "message is not modified")
}

// staffPanelRefresh handles the Refresh button: it rebuilds the page the button
// names (buildStaffPanelRows), and edits the same message in place. See staffPanelRebuild for the
// authority it requires.
func (m moduleStruct) staffPanelRefresh(
	b *gotgbot.Bot,
	query *gotgbot.CallbackQuery,
	tr *i18n.Translator,
	fields map[string]string,
) error {
	return m.staffPanelRebuild(b, query, tr, fields)
}

// staffPanelPage handles the Prev and Next buttons with the same authority as
// Refresh: it rebuilds the requested page live and edits the message in place.
func (m moduleStruct) staffPanelPage(
	b *gotgbot.Bot,
	query *gotgbot.CallbackQuery,
	tr *i18n.Translator,
	fields map[string]string,
) error {
	return m.staffPanelRebuild(b, query, tr, fields)
}

// staffPanelRebuild is the shared body of Refresh and paging. Any current member
// of the Staff Group may press the buttons. The chat is the one the button sits
// in, which must be a Staff Group, and the presser's membership is checked live.
// The press is answered exactly once, then the panel is rebuilt live and the same
// message is edited in place.
func (moduleStruct) staffPanelRebuild(
	b *gotgbot.Bot,
	query *gotgbot.CallbackQuery,
	tr *i18n.Translator,
	fields map[string]string,
) error {
	chat := query.Message.GetChat()
	group, err := staff.GetStaffGroupFresh(chat.Id)
	if err != nil {
		text, _ := tr.GetString("staff_check_failed")
		answerStaffCallback(b, query, text, true)
		return ext.EndGroups
	}
	if group == nil {
		text, _ := tr.GetString("staff_cb_expired")
		answerStaffCallback(b, query, text, false)
		return ext.EndGroups
	}

	member, err := chat_status.IsUserInChatWithError(b, &chat, query.From.Id)
	if err != nil {
		log.Warnf("[Staff] panel press: membership check of user %d in chat %d failed: %v", query.From.Id, chat.Id, err)
		text, _ := tr.GetString("staff_check_failed")
		answerStaffCallback(b, query, text, true)
		return ext.EndGroups
	}
	if !member {
		text, _ := tr.GetString("staff_cb_members_only")
		answerStaffCallback(b, query, text, true)
		return ext.EndGroups
	}

	// Answer before the live checks: they can outlast the callback's validity.
	answerStaffCallback(b, query, "", false)

	page, _ := strconv.Atoi(fields["p"])
	text, keyboard, err := buildStaffPanel(b, tr, *group, page)
	if err != nil {
		log.Errorf("[Staff] panel press: build panel of chat %d: %v", chat.Id, err)
		return ext.EndGroups
	}
	_ = editStaffMessage(b, query.Message, text, keyboard)
	return ext.EndGroups
}
