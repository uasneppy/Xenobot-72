package modules

import (
	"context"
	"errors"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// /memories (Phase 46, MEM-02) is the member's private inspector of the notes the conversation feature keeps
// about them. A note is private member data: it is shown only in the member's own private chat, only after a
// live getChatMember proved the member is still in that group (an error, a left or kicked member and a
// restricted non-member all read as "no": fail closed), never in a group, a log line, callback data or a
// provider request. The daily memory's count and "Don't write about me" need no membership where a point is
// linked to the presser or they opted out there: commenters and unseen leavers are written about too. Every database call is scoped to (chat, the pressing member's own user ID).

const (
	// memCallbackNamespace is the callback namespace of the inspector's buttons (mem|v1|...).
	memCallbackNamespace = "mem"
	// memDeepLinkPrefix is the /start payload prefix the group's "open in private" button carries.
	memDeepLinkPrefix = "mem_"
	// memMaxGroupsInspect bounds the live membership checks one list draw makes.
	memMaxGroupsInspect = 20
	// memGroupsPerPage is how many group buttons one page of the list shows.
	memGroupsPerPage = 6
	// memButtonsPerRow is how many delete buttons a row holds.
	memButtonsPerRow = 4
	// memHandlerTimeout bounds one command, deep link or button press.
	memHandlerTimeout = 10 * time.Second
	// memChatIDMaxLen is the longest chat ID text a callback or payload may carry.
	memChatIDMaxLen = 20
)

// Callback actions of the inspector.
const (
	memActClose  = "x"
	memActList   = "l"
	memActOpen   = "o"
	memActDelete = "d"
	memActAsk    = "q"
	memActYes    = "y"
	// memActOptOut is "Don't write about me" (v 1) and its undo (v 0).
	memActOptOut = "w"
)

// memActionFields is the exact field set each action carries; anything else is refused before any I/O.
var memActionFields = map[string][]string{
	memActClose:  {"a"},
	memActList:   {"a", "p"},
	memActOpen:   {"a", "c"},
	memActAsk:    {"a", "c"},
	memActYes:    {"a", "c"},
	memActDelete: {"a", "c", "h"},
	memActOptOut: {"a", "c", "v"},
}

// memListCooldown is the least time between two draws of one member's group list: a list draw re-proves the
// membership of up to memMaxGroupsInspect groups on the fleet-wide conversation pacer, so a member who resends
// /memories or taps Prev, Next and Back in a loop must not be able to spend that budget (review WR-02). A
// variable only so a test can change it; 0 or less turns the throttle off.
var memListCooldown = 3 * time.Second

// Test seams over the member notes repository.
var (
	memoriesListByUser   = membermem.ListByUser
	memoriesGetNotes     = membermem.Get
	memoriesDeleteByHash = membermem.DeleteNoteByHash
	// The daily memory's part of the inspector.
	memoriesDaysCount  = chatDaysCountAbout
	memoriesDaysChats  = daymem.ChatsAbout
	memoriesWishChats  = daymem.OptedOutChats
	memoriesOptedOut   = daymem.OptedOut
	memoriesSetOptOut  = daymem.SetOptOut
	memoriesDaysForget = chatDaysForgetMember
)

// memoriesDaysCountOf and memoriesDaysForgetOf go by name only for a proved member (R67): anybody else could
// rename themself to search the memory by word or to delete points of others.
func memoriesDaysCountOf(ctx context.Context, chatID, userID int64, member bool) (int, error) {
	if !member {
		return daymem.CountAbout(ctx, chatID, userID)
	}
	return memoriesDaysCount(ctx, chatID, userID)
}

func memoriesDaysForgetOf(ctx context.Context, chatID, userID int64, member bool) error {
	if !member {
		_, err := chatDaysForgetLinked(ctx, chatID, userID)
		return err
	}
	_, err := memoriesDaysForget(ctx, chatID, userID)
	return err
}

// memoriesHashPattern is the shape of a note hash: exactly 8 lower-case hex characters.
var memoriesHashPattern = regexp.MustCompile(`^[0-9a-f]{8}$`)

var errMemoriesNoMember = errors.New("getChatMember returned no member")

// memListCooldownKey is one member's list-draw cooldown (xenobot:chat:mem:view:cd:<user>), a single key with no
// chat in it because the list spans the member's groups.
func memListCooldownKey(userID int64) string {
	return chatKeyPrefix + "mem:view:cd:" + strconv.FormatInt(userID, 10)
}

// memoriesListingAllowed claims the member's list-draw cooldown (SET NX). It is a cost control and not a privacy
// gate (every note still needs its live membership check), so it fails open: no Redis client, or a Redis error,
// allows the draw and the pacer's own limits apply. A refused draw is never silent (review WR-02): a button press
// is answered with the memories_wait toast and the command with one plain reply (memoriesListingNotify), and
// neither makes a membership call.
func memoriesListingAllowed(ctx context.Context, userID int64) bool {
	client := chatRedisClient()
	if client == nil || memListCooldown <= 0 {
		return true
	}
	setCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	won, err := client.SetNX(setCtx, memListCooldownKey(userID), "1", memListCooldown).Result()
	return err != nil || won
}

// memoriesListingNotify claims the right to tell the member, once per cooldown window, that a repeated /memories
// was refused (SET NX on a second key with the cooldown's own lifetime), so a member who resends the command in
// a loop gets one plain reply and not a reply per resend. It fails closed: no client or a Redis error says nothing.
func memoriesListingNotify(ctx context.Context, userID int64) bool {
	client := chatRedisClient()
	if client == nil || memListCooldown <= 0 {
		return false
	}
	setCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	won, err := client.SetNX(setCtx, memListCooldownKey(userID)+":told", "1", memListCooldown).Result()
	return err == nil && won
}

// memoriesDesc is /memories: every member may run it, in a group (it answers there with no note and no count)
// or in the bot's private chat. It works whatever the owner's switches say, like /forgetme, so a member can
// always see and remove their notes.
var memoriesDesc = helpers.CommandDescriptor{
	Name:           "memories",
	Disableable:    true,
	RequiredChecks: []helpers.CheckFunc{helpers.CheckDisabled("memories")},
}

// memoriesGroup is one group the member is still in and is remembered in: the lexguard-clean notes (a blocked
// note is never shown; Clear all still deletes it), what the daily memory holds about them and the group's title
// as a plain label.
type memoriesGroup struct {
	chatID int64
	title  string
	notes  []string
	days   memoriesDays
	// member is whether a live check proved the membership; without it nothing of the notes is shown.
	member bool
}

// memoriesDays is what the daily memory says about one member of one group. A count or a wish that could not be
// read is unread, never zero.
type memoriesDays struct {
	points   int
	optedOut bool
	unread   bool
}

func memoriesDaysOf(ctx context.Context, chatID, userID int64, member bool) memoriesDays {
	var d memoriesDays
	points, err := memoriesDaysCountOf(ctx, chatID, userID, member)
	out, outErr := memoriesOptedOut(ctx, chatID)
	if err != nil || outErr != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Warn("[Chat] /memories could not read the daily memory")
		d.unread = true
	}
	d.points, d.optedOut = points, out[userID]
	return d
}

// memoriesHoldsDays reports whether the group's daily memory holds a point linked to the user or their opt-out,
// which opens its count and opt-out to somebody who cannot be proved a member. Both are the user's own, so
// somebody with neither learns nothing about a group. A name alone never opens it.
func memoriesHoldsDays(ctx context.Context, chatID, userID int64) bool {
	linked, err := daymem.CountAbout(ctx, chatID, userID)
	if err == nil && linked > 0 {
		return true
	}
	out, err := memoriesOptedOut(ctx, chatID)
	return err == nil && out[userID]
}

// memoriesScreen is one message of the inspector: HTML text and its inline keyboard.
type memoriesScreen struct {
	text string
	rows [][]gotgbot.InlineKeyboardButton
}

func (s memoriesScreen) markup() gotgbot.InlineKeyboardMarkup {
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: s.rows}
}

// memoriesParseChatID reads a group's chat ID from a payload or callback field: negative, digits only.
func memoriesParseChatID(raw string) (int64, bool) {
	if raw == "" || len(raw) > memChatIDMaxLen {
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id >= 0 || strconv.FormatInt(id, 10) != raw {
		return 0, false
	}
	return id, true
}

// memoriesVerifyActiveMember asks Telegram live, through the feature's pacer, whether the user is still in the
// group: creator, administrator, member, or restricted with is_member. Any error, a left or kicked status,
// a restricted non-member and anything unknown is false. It logs the IDs and the error class only.
func memoriesVerifyActiveMember(ctx context.Context, b *gotgbot.Bot, chatID, userID int64) bool {
	if chatID >= 0 || userID <= 0 || ctx.Err() != nil {
		return false
	}
	var member gotgbot.MergedChatMember
	err := chatPaced(ctx, chatID, func(callCtx context.Context) error {
		got, err := b.GetChatMemberWithContext(callCtx, chatID, userID, nil)
		if err != nil {
			return err
		}
		if got == nil {
			return errMemoriesNoMember
		}
		member = got.MergeChatMember()
		return nil
	})
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debugf("[Chat] /memories could not verify the member: %s", chatSendErrClass(err))
		return false
	}
	switch member.Status {
	case gotgbot.ChatMemberStatusCreator, gotgbot.ChatMemberStatusAdministrator, gotgbot.ChatMemberStatusMember:
		return true
	case gotgbot.ChatMemberStatusRestricted:
		return member.IsMember
	}
	return false
}

// memoriesTitle is the group's title as a plain label (cut and collapsed like the settings list), the chat ID
// when none is stored.
func memoriesTitle(ctx context.Context, chatID int64) string {
	title := ""
	if row, err := chats.GetChatBasicInfoCachedContext(ctx, chatID); err == nil && row != nil {
		title = row.ChatName
	}
	return settingsHubLabel(title, chatID)
}

// memoriesGroups lists the groups the member is remembered in, by notes or by the daily memory, each once: at
// most memMaxGroupsInspect are inspected. A group whose membership check fails is listed only for its daily
// memory, without notes. daysUnread is true when the groups of the daily memory could not be listed.
func memoriesGroups(ctx context.Context, b *gotgbot.Bot, userID int64) (out []memoriesGroup, daysUnread bool, err error) {
	entries, err := memoriesListByUser(ctx, userID)
	if err != nil {
		return nil, false, err
	}
	about, aboutErr := memoriesDaysChats(ctx, userID)
	// The groups where the member asked not to be written about, so that the wish can be seen and taken back.
	wished, wishErr := memoriesWishChats(ctx, userID)
	if aboutErr = errors.Join(aboutErr, wishErr); aboutErr != nil {
		log.WithField("user_id", userID).Warn("[Chat] /memories could not list the groups of the daily memory")
	}
	var ids []int64
	notes := make(map[int64][]string, len(entries))
	for _, entry := range entries {
		if clean := chatFilterLexClean(entry.Notes); len(clean) > 0 {
			ids = append(ids, entry.ChatID)
			notes[entry.ChatID] = clean
		}
	}
	for _, chatID := range slices.Concat(about, wished) {
		if _, listed := notes[chatID]; !listed && !slices.Contains(ids, chatID) {
			ids = append(ids, chatID)
		}
	}
	inspected := 0
	for _, chatID := range ids {
		if chatID >= 0 {
			continue
		}
		if inspected++; inspected > memMaxGroupsInspect {
			break
		}
		g := memoriesGroup{chatID: chatID, member: memoriesVerifyActiveMember(ctx, b, chatID, userID)}
		if g.member {
			g.notes = notes[chatID]
		} else if !slices.Contains(about, chatID) && !slices.Contains(wished, chatID) {
			continue
		}
		g.title = memoriesTitle(ctx, chatID)
		out = append(out, g)
	}
	return out, aboutErr != nil, nil
}

// memoriesButton builds a callback button, or nothing when the data did not encode (a dead button is never drawn).
func memoriesButton(label string, fields map[string]string) (gotgbot.InlineKeyboardButton, bool) {
	data := encodeCallbackData(memCallbackNamespace, fields)
	if data == "" {
		return gotgbot.InlineKeyboardButton{}, false
	}
	return gotgbot.InlineKeyboardButton{Text: label, CallbackData: data}, true
}

// memoriesRow collects the buttons that encoded into one row; an empty row is dropped.
func memoriesRow(rows [][]gotgbot.InlineKeyboardButton, buttons ...func() (gotgbot.InlineKeyboardButton, bool)) [][]gotgbot.InlineKeyboardButton {
	var row []gotgbot.InlineKeyboardButton
	for _, build := range buttons {
		if button, ok := build(); ok {
			row = append(row, button)
		}
	}
	if len(row) == 0 {
		return rows
	}
	return append(rows, row)
}

func memoriesBtn(label string, fields map[string]string) func() (gotgbot.InlineKeyboardButton, bool) {
	return func() (gotgbot.InlineKeyboardButton, bool) { return memoriesButton(label, fields) }
}

func memoriesCloseRow(tr *i18n.Translator, rows [][]gotgbot.InlineKeyboardButton) [][]gotgbot.InlineKeyboardButton {
	return memoriesRow(rows, memoriesBtn(settingsText(tr, "settings_btn_close"), map[string]string{"a": memActClose}))
}

// memoriesTextScreen is a message with only a Close button.
func memoriesTextScreen(tr *i18n.Translator, text string) memoriesScreen {
	return memoriesScreen{text: text, rows: memoriesCloseRow(tr, nil)}
}

func memoriesEmptyScreen(tr *i18n.Translator, notice string) memoriesScreen {
	text := settingsText(tr, "memories_pm_empty")
	if notice != "" {
		text = notice + "\n\n" + text
	}
	return memoriesTextScreen(tr, text)
}

// memoriesUnavailableScreen is the one opaque answer for a group the member cannot be proved to be in: it
// says nothing about whether the group exists or keeps any note.
func memoriesUnavailableScreen(tr *i18n.Translator) memoriesScreen {
	return memoriesScreen{text: settingsText(tr, "memories_pm_unavailable")}
}

// memoriesListScreen is the group picker, memGroupsPerPage a page.
func memoriesListScreen(tr *i18n.Translator, groups []memoriesGroup, page int, notice string) memoriesScreen {
	pages := (len(groups) + memGroupsPerPage - 1) / memGroupsPerPage
	page = min(max(page, 1), max(pages, 1))
	text := settingsText(tr, "memories_pm_list_intro")
	if notice != "" {
		text = notice + "\n\n" + text
	}
	if pages > 1 {
		text += "\n\n" + settingsText(tr, "staff_panel_page", i18n.TranslationParams{"page": page, "pages": pages})
	}
	var rows [][]gotgbot.InlineKeyboardButton
	start := (page - 1) * memGroupsPerPage
	for _, g := range groups[start:min(start+memGroupsPerPage, len(groups))] {
		label := g.title
		if len(g.notes) > 0 {
			label = settingsText(tr, "memories_pm_group_btn", i18n.TranslationParams{"group": g.title, "count": len(g.notes)})
		}
		rows = memoriesRow(rows, memoriesBtn(label, map[string]string{"a": memActOpen, "c": strconv.FormatInt(g.chatID, 10)}))
	}
	var nav []func() (gotgbot.InlineKeyboardButton, bool)
	if page > 1 {
		nav = append(nav, memoriesBtn(settingsText(tr, "staff_panel_prev"), map[string]string{"a": memActList, "p": strconv.Itoa(page - 1)}))
	}
	if page < pages {
		nav = append(nav, memoriesBtn(settingsText(tr, "staff_panel_next"), map[string]string{"a": memActList, "p": strconv.Itoa(page + 1)}))
	}
	rows = memoriesRow(rows, nav...)
	return memoriesScreen{text: text, rows: memoriesCloseRow(tr, rows)}
}

// memoriesGroupScreen is one group: the notes, numbered, HTML-escaped, each with a delete button that names the
// note by its hash (never its text), then Clear all when there are notes, what the daily memory holds with its
// own button, Back and Close.
func memoriesGroupScreen(tr *i18n.Translator, g memoriesGroup, notice string) memoriesScreen {
	escaped := html.EscapeString(g.title)
	var b strings.Builder
	if notice != "" {
		b.WriteString(notice + "\n\n")
	}
	chat := strconv.FormatInt(g.chatID, 10)
	var rows [][]gotgbot.InlineKeyboardButton
	if !g.member {
		b.WriteString(settingsText(tr, "memories_pm_group_header", i18n.TranslationParams{"group": escaped}))
	} else if len(g.notes) == 0 {
		b.WriteString(settingsText(tr, "memories_pm_group_empty", i18n.TranslationParams{"group": escaped}))
	} else {
		b.WriteString(settingsText(tr, "memories_pm_group_header", i18n.TranslationParams{"group": escaped}))
		b.WriteString("\n\n")
		var row []func() (gotgbot.InlineKeyboardButton, bool)
		for i, note := range g.notes {
			n := strconv.Itoa(i + 1)
			b.WriteString(n + ". " + html.EscapeString(note) + "\n")
			row = append(row, memoriesBtn("🗑 "+n, map[string]string{"a": memActDelete, "c": chat, "h": membermem.NoteHash(note)}))
			if len(row) == memButtonsPerRow || i == len(g.notes)-1 {
				rows = memoriesRow(rows, row...)
				row = nil
			}
		}
		b.WriteString("\n" + settingsText(tr, "memories_pm_group_hint"))
		rows = memoriesRow(rows, memoriesBtn(settingsText(tr, "memories_btn_clear_all"), map[string]string{"a": memActAsk, "c": chat}))
	}

	days := g.days
	b.WriteString("\n\n")
	if days.unread {
		b.WriteString(settingsText(tr, "memories_days_unread"))
	} else {
		b.WriteString(settingsText(tr, "memories_days_count", i18n.TranslationParams{"count": days.points}))
		// /forgetme is sent in the group, which only a member can.
		if days.points > 0 && g.member {
			b.WriteString(" " + settingsText(tr, "memories_days_forgetme"))
		}
	}
	if days.optedOut {
		b.WriteString("\n" + settingsText(tr, "memories_days_opted_out"))
		rows = memoriesRow(rows, memoriesBtn(settingsText(tr, "memories_btn_optin"), map[string]string{"a": memActOptOut, "c": chat, "v": "0"}))
	} else {
		// An unread wish offers to set it, which is safe to press twice.
		rows = memoriesRow(rows, memoriesBtn(settingsText(tr, "memories_btn_optout"), map[string]string{"a": memActOptOut, "c": chat, "v": "1"}))
	}
	rows = memoriesRow(rows,
		memoriesBtn(settingsText(tr, "settings_btn_back"), map[string]string{"a": memActList, "p": "1"}),
		memoriesBtn(settingsText(tr, "settings_btn_close"), map[string]string{"a": memActClose}))
	return memoriesScreen{text: b.String(), rows: rows}
}

// memoriesGroupOf is one group's screen read afresh, for a member already proved to be in it.
func memoriesGroupOf(ctx context.Context, tr *i18n.Translator, userID, chatID int64, member bool, notes []string, notice string) memoriesScreen {
	return memoriesGroupScreen(tr, memoriesGroup{
		chatID: chatID, title: memoriesTitle(ctx, chatID), notes: notes, member: member,
		days: memoriesDaysOf(ctx, chatID, userID, member),
	}, notice)
}

// memoriesAskScreen is the two-tap confirmation of Clear all.
func memoriesAskScreen(ctx context.Context, tr *i18n.Translator, chatID int64) memoriesScreen {
	chat := strconv.FormatInt(chatID, 10)
	text := settingsText(tr, "memories_clear_ask", i18n.TranslationParams{"group": html.EscapeString(memoriesTitle(ctx, chatID))})
	rows := memoriesRow(nil,
		memoriesBtn(settingsText(tr, "settings_btn_yes"), map[string]string{"a": memActYes, "c": chat}),
		memoriesBtn(settingsText(tr, "settings_btn_no"), map[string]string{"a": memActOpen, "c": chat}))
	return memoriesScreen{text: text, rows: rows}
}

// memoriesHome is the inspector's first screen: the group picker, the one group's notes when there is only one
// (unless forceList), or the empty state. A failed read is the opaque unavailable screen.
func memoriesHome(ctx context.Context, b *gotgbot.Bot, tr *i18n.Translator, userID int64, page int, forceList bool, notice string) memoriesScreen {
	groups, daysUnread, err := memoriesGroups(ctx, b, userID)
	if err != nil {
		log.WithField("user_id", userID).Warn("[Chat] /memories could not read the member's notes")
		return memoriesUnavailableScreen(tr)
	}
	if daysUnread {
		notice = strings.TrimSpace(notice + "\n" + settingsText(tr, "memories_days_unread"))
	}
	switch {
	case len(groups) == 0:
		return memoriesEmptyScreen(tr, notice)
	case len(groups) == 1 && !forceList:
		g := groups[0]
		g.days = memoriesDaysOf(ctx, g.chatID, userID, g.member)
		return memoriesGroupScreen(tr, g, notice)
	}
	return memoriesListScreen(tr, groups, page, notice)
}

// memoriesGroupView is one group's screen for a member whose membership is proved live: the notes, or that group's
// own empty state, and what the daily memory holds; without that proof only the daily memory, and only where
// memoriesHoldsDays. It is false otherwise, and when the notes cannot be read (fail closed).
func memoriesGroupView(ctx context.Context, b *gotgbot.Bot, tr *i18n.Translator, userID, chatID int64) (memoriesScreen, bool) {
	if !memoriesVerifyActiveMember(ctx, b, chatID, userID) {
		if chatID >= 0 || !memoriesHoldsDays(ctx, chatID, userID) {
			return memoriesScreen{}, false
		}
		return memoriesGroupOf(ctx, tr, userID, chatID, false, nil, ""), true
	}
	notes, err := memoriesGetNotes(ctx, chatID, userID)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Warn("[Chat] /memories could not read the member's notes")
		return memoriesScreen{}, false
	}
	return memoriesGroupOf(ctx, tr, userID, chatID, true, chatFilterLexClean(notes), ""), true
}

// memoriesSend sends a screen to a private chat.
func memoriesSend(ctx context.Context, b *gotgbot.Bot, chatID int64, s memoriesScreen) error {
	opts := &gotgbot.SendMessageOpts{ParseMode: "HTML", LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true}}
	if len(s.rows) > 0 {
		opts.ReplyMarkup = s.markup()
	}
	return chatPaced(ctx, chatID, func(callCtx context.Context) error {
		_, err := b.SendMessageWithContext(callCtx, chatID, s.text, opts)
		return err
	})
}

// memoriesCommand answers /memories. In the bot's private chat it opens the inspector. In a group it never
// posts a note or a count: it sends that group's inspector to the member's private chat and says so, or, when
// the private chat cannot be reached (the member never started the bot, or blocked it), answers with a button
// that opens it. Every reply is sent inside the handler, so the command deletion cannot run before it.
func (moduleStruct) memoriesCommand(c *helpers.CommandContext) error {
	userID, ok := raidFloodSenderCounts(c.Bot, c.Ctx)
	if !ok || c.User.IsBot {
		return ext.EndGroups
	}
	ctx, cancel := context.WithTimeout(context.Background(), memHandlerTimeout)
	defer cancel()
	switch c.Chat.Type {
	case "private":
		if !memoriesListingAllowed(ctx, userID) {
			// A repeat inside the cooldown draws nothing and checks no membership; the member is told once
			// per window why (review WR-02).
			if memoriesListingNotify(ctx, userID) {
				if err := memoriesSend(ctx, c.Bot, c.Chat.Id, memoriesScreen{text: settingsText(c.Tr, "memories_wait")}); err != nil {
					log.WithField("user_id", userID).Debugf("[Chat] /memories could not answer a repeat: %s", chatSendErrClass(err))
				}
			}
			return ext.EndGroups
		}
		if err := memoriesSend(ctx, c.Bot, c.Chat.Id, memoriesHome(ctx, c.Bot, c.Tr, userID, 1, false, "")); err != nil {
			log.WithField("user_id", userID).Debugf("[Chat] /memories could not answer in private: %s", chatSendErrClass(err))
		}
	case "group", "supergroup":
		memoriesGroupCommand(ctx, c, userID)
	}
	return ext.EndGroups
}

// memoriesGroupCommand is the group branch of /memories. The private message is in the group's language, like a
// private brief.
func memoriesGroupCommand(ctx context.Context, c *helpers.CommandContext, userID int64) {
	delivered := false
	if screen, ok := memoriesGroupView(ctx, c.Bot, c.Tr, userID, c.Chat.Id); ok {
		err := memoriesSend(ctx, c.Bot, userID, screen)
		delivered = err == nil
		if err != nil {
			log.WithFields(log.Fields{"chat_id": c.Chat.Id, "user_id": userID}).Debugf("[Chat] /memories could not reach the member in private: %s", chatSendErrClass(err))
		}
	}
	opts := &gotgbot.SendMessageOpts{ParseMode: "HTML"}
	key := "memories_group_sent_pm"
	if !delivered {
		key = "memories_group_open_pm"
		url := "https://t.me/" + strings.TrimPrefix(c.Bot.Username, "@") + "?start=" + memDeepLinkPrefix + strconv.FormatInt(c.Chat.Id, 10)
		opts.ReplyMarkup = gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
			{Text: settingsText(c.Tr, "memories_btn_open_pm"), Url: url},
		}}}
	}
	text, err := c.Tr.GetString(key)
	if err != nil || strings.TrimSpace(text) == "" {
		return
	}
	if _, err := c.Msg.Reply(c.Bot, text, opts); err != nil {
		log.WithField("chat_id", c.Chat.Id).Debugf("[Chat] the /memories answer could not be sent: %s", chatSendErrClass(err))
	}
}

// memoriesDeepLinkHandler opens the inspector from /start mem_<chat ID>. The payload is attacker-controlled text
// that authorizes nothing: it is parsed strictly, and a named group is shown only when a live check proves the
// sender is still in it. A group they are not in, a payload that does not parse and any failed check get the one
// opaque unavailable text, a bare payload that names no group included. It makes one live check, the named group's.
func (moduleStruct) memoriesDeepLinkHandler(b *gotgbot.Bot, ctx *ext.Context, user *gotgbot.User, arg string) error {
	if ctx == nil || ctx.EffectiveChat == nil || ctx.EffectiveChat.Type != "private" || user == nil || user.Id != ctx.EffectiveChat.Id || user.IsBot {
		return ext.EndGroups
	}
	tr := ctxTr(ctx)
	callCtx, cancel := context.WithTimeout(context.Background(), memHandlerTimeout)
	defer cancel()
	screen := memoriesUnavailableScreen(tr)
	if chatID, valid := memoriesParseChatID(strings.TrimPrefix(arg, memDeepLinkPrefix)); valid {
		if view, ok := memoriesGroupView(callCtx, b, tr, user.Id, chatID); ok {
			screen = view
		}
	}
	if err := memoriesSend(callCtx, b, ctx.EffectiveChat.Id, screen); err != nil {
		log.WithField("user_id", user.Id).Debugf("[Chat] /memories could not answer the deep link: %s", chatSendErrClass(err))
	}
	return ext.EndGroups
}

// memoriesPress is one button press of the inspector, already known to come from the member's own private chat.
type memoriesPress struct {
	b        *gotgbot.Bot
	query    *gotgbot.CallbackQuery
	tr       *i18n.Translator
	userID   int64
	chatID   int64 // the private chat the message sits in
	msgID    int64
	answered bool
}

// answer answers the callback query once; later calls do nothing.
func (p *memoriesPress) answer(ctx context.Context, text string, alert bool) {
	if p.answered {
		return
	}
	p.answered = true
	if _, err := p.b.AnswerCallbackQueryWithContext(ctx, p.query.Id, &gotgbot.AnswerCallbackQueryOpts{Text: text, ShowAlert: alert}); err != nil {
		log.WithField("user_id", p.userID).Debugf("[Chat] /memories could not answer a button: %s", chatSendErrClass(err))
	}
}

// edit replaces the pressed message with a screen.
func (p *memoriesPress) edit(ctx context.Context, s memoriesScreen) {
	_, _, err := p.b.EditMessageTextWithContext(ctx, &gotgbot.EditMessageTextOpts{
		ChatId: p.chatID, MessageId: p.msgID, Text: s.text, ParseMode: "HTML",
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true}, ReplyMarkup: s.markup(),
	})
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "not modified") {
		log.WithField("user_id", p.userID).Debugf("[Chat] /memories could not edit its message: %s", chatSendErrClass(err))
	}
}

func (p *memoriesPress) unavailable(ctx context.Context) {
	p.answer(ctx, settingsText(p.tr, "memories_unavailable"), true)
}

// memoriesDecode checks the callback's field set against its action before any I/O and returns the action's fields.
func memoriesDecode(data string) (map[string]string, bool) {
	decoded, ok := decodeCallbackData(data, memCallbackNamespace)
	if !ok {
		return nil, false
	}
	want, known := memActionFields[decoded.Fields["a"]]
	if !known || len(decoded.Fields) != len(want) {
		return nil, false
	}
	for _, key := range want {
		if _, present := decoded.Fields[key]; !present {
			return nil, false
		}
	}
	if v, set := decoded.Fields["v"]; set && v != "0" && v != "1" {
		return nil, false
	}
	if hash, named := decoded.Fields["h"]; named && !memoriesHashPattern.MatchString(hash) {
		return nil, false
	}
	return decoded.Fields, true
}

// memoriesCallback handles every button of the inspector. Each press is checked in this order: the press is in
// a private chat that is the presser's own, the data decodes with exactly its action's fields, and for an action
// naming a group a live check proves the presser is still in it. Every database call is scoped to that group and
// the presser's own user ID, and the query is answered exactly once.
func (moduleStruct) memoriesCallback(b *gotgbot.Bot, ctx *ext.Context) error {
	defer error_handling.RecoverFromPanic("memories", "memoriesCallback")
	query := ctx.CallbackQuery
	if query == nil {
		return ext.EndGroups
	}
	callCtx, cancel := context.WithTimeout(context.Background(), memHandlerTimeout)
	defer cancel()
	p := &memoriesPress{b: b, query: query, tr: ctxTr(ctx), userID: query.From.Id}
	defer func() { p.answer(callCtx, "", false) }()

	chat := ctx.EffectiveChat
	if chat == nil || chat.Type != "private" || query.From.Id == 0 || chat.Id != query.From.Id || query.Message == nil {
		p.unavailable(callCtx)
		return ext.EndGroups
	}
	if msgChat := query.Message.GetChat(); msgChat.Type != "private" || msgChat.Id != query.From.Id {
		p.unavailable(callCtx)
		return ext.EndGroups
	}
	p.chatID, p.msgID = chat.Id, query.Message.GetMessageId()
	fields, ok := memoriesDecode(query.Data)
	if !ok {
		p.unavailable(callCtx)
		return ext.EndGroups
	}
	switch fields["a"] {
	case memActClose:
		p.close(callCtx)
	case memActList:
		p.list(callCtx, fields["p"])
	default:
		target, valid := memoriesParseChatID(fields["c"])
		if !valid {
			p.unavailable(callCtx)
			return ext.EndGroups
		}
		switch fields["a"] {
		case memActOpen:
			p.open(callCtx, target)
		case memActOptOut:
			member := memoriesVerifyActiveMember(callCtx, b, target, p.userID)
			if !member && !memoriesHoldsDays(callCtx, target, p.userID) {
				p.unavailable(callCtx)
				return ext.EndGroups
			}
			p.optOut(callCtx, target, member, fields["v"] == "1")
		default:
			if !memoriesVerifyActiveMember(callCtx, b, target, p.userID) {
				p.unavailable(callCtx)
				return ext.EndGroups
			}
			p.group(callCtx, fields, target)
		}
	}
	return ext.EndGroups
}

func (p *memoriesPress) close(ctx context.Context) {
	p.answer(ctx, "", false)
	if ok, err := p.b.DeleteMessageWithContext(ctx, p.chatID, p.msgID, nil); err != nil || !ok {
		_, _, _ = p.b.EditMessageReplyMarkupWithContext(ctx, &gotgbot.EditMessageReplyMarkupOpts{ChatId: p.chatID, MessageId: p.msgID})
	}
}

func (p *memoriesPress) list(ctx context.Context, rawPage string) {
	page, err := strconv.Atoi(rawPage)
	if err != nil || page < 1 || len(rawPage) > 3 {
		p.unavailable(ctx)
		return
	}
	if !memoriesListingAllowed(ctx, p.userID) {
		// The one answer of the press says why nothing changed (review WR-02): a toast, no alert.
		p.answer(ctx, settingsText(p.tr, "memories_wait"), false)
		return
	}
	p.answer(ctx, "", false)
	p.edit(ctx, memoriesHome(ctx, p.b, p.tr, p.userID, page, true, ""))
}

// open shows one group's screen, which does its own checks.
func (p *memoriesPress) open(ctx context.Context, target int64) {
	view, ok := memoriesGroupView(ctx, p.b, p.tr, p.userID, target)
	if !ok {
		p.unavailable(ctx)
		return
	}
	p.answer(ctx, "", false)
	p.edit(ctx, view)
}

// group runs the actions on the notes of a group the presser was just proved to be in.
func (p *memoriesPress) group(ctx context.Context, fields map[string]string, target int64) {
	switch fields["a"] {
	case memActAsk:
		p.answer(ctx, "", false)
		p.edit(ctx, memoriesAskScreen(ctx, p.tr, target))
	case memActYes:
		p.clearAll(ctx, target)
	case memActDelete:
		p.deleteNote(ctx, target, fields["h"])
	}
}

// home redraws the list after a group's last note went. Inside the list-draw cooldown it shows notice alone, or
// the group's empty state, which ask Telegram nothing, so repeated presses cannot spend the pacer on membership checks.
func (p *memoriesPress) home(ctx context.Context, target int64, notice string) {
	if memoriesListingAllowed(ctx, p.userID) {
		p.edit(ctx, memoriesHome(ctx, p.b, p.tr, p.userID, 1, true, notice))
		return
	}
	if notice == "" {
		p.edit(ctx, memoriesGroupOf(ctx, p.tr, p.userID, target, true, nil, ""))
		return
	}
	p.edit(ctx, memoriesScreen{text: notice, rows: memoriesRow(nil,
		memoriesBtn(settingsText(p.tr, "settings_btn_back"), map[string]string{"a": memActList, "p": "1"}),
		memoriesBtn(settingsText(p.tr, "settings_btn_close"), map[string]string{"a": memActClose}))})
}

// deleteNote removes the one note whose hash the button carries, atomically, and redraws what is left. A note
// already gone (a second tap, a rewritten list) is a stale press that changes nothing.
func (p *memoriesPress) deleteNote(ctx context.Context, target int64, hash string) {
	deleted, remaining, err := memoriesDeleteByHash(ctx, target, p.userID, hash)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": target, "user_id": p.userID}).Warn("[Chat] /memories could not delete a note")
		p.answer(ctx, settingsText(p.tr, "memories_delete_failed"), true)
		return
	}
	key := "memories_note_stale"
	if deleted {
		key = "memories_note_deleted"
	}
	p.answer(ctx, settingsText(p.tr, key), false)
	if clean := chatFilterLexClean(remaining); len(clean) > 0 {
		p.edit(ctx, memoriesGroupOf(ctx, p.tr, p.userID, target, true, clean, ""))
		return
	}
	p.home(ctx, target, "")
}

// clearAll is the second tap of Clear all. The forget marker is written before the deletes, so a notes writer
// queued across the tap writes nothing back and the follow-up and reminder workers drop what a delete missed;
// it deletes the presser's notes, follow-ups and reminders of that one group. The presser is told it failed when
// the marker write or any of the three deletes failed (review WR-05, the way /forgetme answers), or when the
// notes are still there afterwards; "deleted" is said only for what was deleted.
func (p *memoriesPress) clearAll(ctx context.Context, target int64) {
	if err := chatForgetMemberStrict(ctx, target, p.userID, 0); err != nil {
		log.WithFields(log.Fields{"chat_id": target, "user_id": p.userID}).Warn("[Chat] /memories Clear all could not delete everything it keeps about the member")
		p.answer(ctx, settingsText(p.tr, "memories_delete_failed"), true)
		return
	}
	if left, err := memoriesGetNotes(ctx, target, p.userID); err != nil || len(left) > 0 {
		p.answer(ctx, settingsText(p.tr, "memories_delete_failed"), true)
		return
	}
	p.answer(ctx, "", false)
	p.home(ctx, target, settingsText(p.tr, "memories_cleared"))
}

// optOut records or takes back the wish not to be written about in one group. The wish is stored first, so a
// write in flight already leaves the member out; then what is there about them is deleted. A delete that failed
// keeps the wish and says that /forgetme finishes it. Taking the wish back brings nothing back.
func (p *memoriesPress) optOut(ctx context.Context, target int64, member, on bool) {
	fields := log.Fields{"chat_id": target, "user_id": p.userID}
	if err := memoriesSetOptOut(ctx, target, p.userID, on); err != nil {
		log.WithFields(fields).Warn("[Chat] /memories could not save a member's wish")
		p.answer(ctx, settingsText(p.tr, "memories_optout_failed"), true)
		return
	}
	key, alert := "memories_optin_done", false
	if on {
		key = "memories_optout_done"
		if err := memoriesDaysForgetOf(ctx, target, p.userID, member); err != nil {
			log.WithFields(fields).Warn("[Chat] /memories could not delete everything the daily memory holds about the member")
			key, alert = "memories_optout_partial", true
		}
	}
	p.answer(ctx, settingsText(p.tr, key), alert)
	var notes []string
	if member {
		var err error
		if notes, err = memoriesGetNotes(ctx, target, p.userID); err != nil {
			log.WithFields(fields).Warn("[Chat] /memories could not read the member's notes")
			return
		}
	}
	p.edit(ctx, memoriesGroupOf(ctx, p.tr, p.userID, target, member, chatFilterLexClean(notes), ""))
}
