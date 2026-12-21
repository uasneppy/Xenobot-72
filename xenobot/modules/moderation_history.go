package modules

import (
	"context"
	"errors"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// /history (Phase 51) sends an administrator the records about one target, in private only: the
// group sees one line that it was sent. The live check of the sender runs for the command and again
// for every button press, so a demoted admin and a forged press see nothing, not even whether
// records exist. /why (moderation_why.go) is the member's side of the same records.

const (
	histCallbackNamespace = "hist"
	historyPageSize       = 10
	// historyMaxUnits is the longest message, in UTF-16 units of the HTML that is sent.
	historyMaxUnits       = 3800
	historyMaxOffset      = 999999
	historyReasonRunes    = 100
	historyHandlerTimeout = 10 * time.Second
)

var historyModule = moduleStruct{moduleName: "History"}

// historyDesc is /history: administrators only, by a live check of the sender that sends an
// anonymous admin the proof prompt. It sits last so a disabled command costs no Telegram call.
var historyDesc = helpers.CommandDescriptor{
	Name:        "history",
	Disableable: true,
	RequiredChecks: []helpers.CheckFunc{
		helpers.CheckDisabled("history"), helpers.RequireGroup(), requireLockdownAuthority(false),
	},
}

// LoadHistory registers /history, /why, their buttons and the /why deep link.
func LoadHistory(dispatcher *ext.Dispatcher) {
	helpers.WrapCommand(dispatcher, historyDesc, historyModule.history)
	helpers.WrapCommand(dispatcher, whyDesc, historyModule.why)
	RegisterExactDeepLinkHandler(whyDeepLink, historyModule.whyDeepLink)
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix(histCallbackNamespace+"|"), historyModule.historyCallback))

	SetModuleEnabled(historyModule.moduleName, true)
	DefaultHelpRegistry().AltHelpOptions[historyModule.moduleName] = []string{"why"}
}

func init() {
	RegisterAnonymousAdminHandler("history", anonPipelineHandler(historyDesc, historyAnon))
	RegisterLegacyModule("History", 56, LoadHistory)
}

// historyAnon is the re-entry of /history after an anonymous admin's proof tap: the tapper is the
// sender, so the records go to their private chat.
func historyAnon(b *gotgbot.Bot, ctx *ext.Context) error {
	c, err := helpers.BuildCommandContext(b, ctx)
	if err != nil {
		return ext.EndGroups
	}
	return historyModule.history(c)
}

// historyPage is everything one page of the history shows.
type historyPage struct {
	chatID, targetID int64
	group            string // plain
	targetName       string // plain, may be empty
	counts           map[string]int
	rows             []modrecords.Record // newest first, from offset
	names            map[int64]string    // the stored names of the acting admins
	offset           int
	loc              *time.Location
}

func (p historyPage) total() int {
	total := 0
	for _, n := range p.counts {
		total += n
	}
	return total
}

func utf16Units(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// plainName is an untrusted name or title cut for display: no bidirectional controls, one line.
func plainName(s string) string {
	s = strings.Join(strings.Fields(memberReqStripBidi(s)), " ")
	runes := []rune(s)
	return string(runes[:min(len(runes), memberReqNameCap)])
}

// recordReason is a record's reason, stripped, cut and escaped; empty when there is none.
func recordReason(reason string) string {
	runes := []rune(strings.TrimSpace(memberReqStripBidi(reason)))
	if len(runes) > historyReasonRunes {
		runes = append(runes[:historyReasonRunes-1], '…')
	}
	return html.EscapeString(string(runes))
}

func recordDate(t time.Time, loc *time.Location) string {
	return formatChatTime(t, loc, "02.01.2006 15:04")
}

func recordActionWord(tr *i18n.Translator, action string) string {
	return settingsText(tr, "history_action_"+action)
}

// historyWho names who decided, as HTML.
func historyWho(tr *i18n.Translator, r modrecords.Record, names map[int64]string) string {
	switch r.ActorKind {
	case modrecords.ActorAdmin:
		name := plainName(names[r.ActorID])
		if name == "" {
			name = strconv.FormatInt(r.ActorID, 10)
		}
		return formatting.MentionHtml(r.ActorID, name)
	case modrecords.ActorAnonAdmin:
		return html.EscapeString(settingsText(tr, "eventmsg_admin_anon"))
	case modrecords.ActorAI:
		return settingsText(tr, "history_who_ai")
	case modrecords.ActorStaff:
		return settingsText(tr, "history_who_staff")
	}
	if key, ok := modLogRuleKeys[r.Source]; ok {
		return settingsText(tr, key)
	}
	return ""
}

func historyEntry(tr *i18n.Translator, p historyPage, r modrecords.Record) string {
	head := []string{recordDate(r.CreatedAt, p.loc), recordActionWord(tr, r.Action)}
	if who := historyWho(tr, r, p.names); who != "" {
		head = append(head, who)
	}
	lines := []string{"• " + strings.Join(head, " · ")}
	if reason := recordReason(r.Reason); reason != "" {
		lines = append(lines, settingsText(tr, "modlog_reason", i18n.TranslationParams{"reason": reason}))
	}
	if r.UntilAt != nil {
		lines = append(lines, settingsText(tr, "modlog_until", i18n.TranslationParams{"until": recordDate(*r.UntilAt, p.loc)}))
	}
	return strings.Join(lines, "\n")
}

// historyHeader is the part above the records, without the range line.
func historyHeader(tr *i18n.Translator, p historyPage) string {
	id := "<code>" + strconv.FormatInt(p.targetID, 10) + "</code>"
	user := id
	if name := plainName(p.targetName); name != "" {
		user = html.EscapeString(name)
		if p.targetID > 0 {
			user = formatting.MentionHtml(p.targetID, plainName(p.targetName))
		}
		user += " (" + id + ")"
	}
	text := settingsText(tr, "history_title", i18n.TranslationParams{"group": html.EscapeString(plainName(p.group))}) +
		"\n" + settingsText(tr, "history_user", i18n.TranslationParams{"user": user})
	if len(p.counts) == 0 {
		return text + "\n\n" + settingsText(tr, "history_none")
	}
	actions := make([]string, 0, len(p.counts))
	for action := range p.counts {
		actions = append(actions, action)
	}
	slices.Sort(actions)
	parts := make([]string, 0, len(actions))
	for _, action := range actions {
		parts = append(parts, settingsText(tr, modLogCountKeys[action], i18n.TranslationParams{"n": p.counts[action]}))
	}
	return text + "\n" + settingsText(tr, "history_totals", i18n.TranslationParams{"list": strings.Join(parts, ", ")})
}

// historyRoom is what the header leaves for records: the range line is measured at its longest.
func historyRoom(tr *i18n.Translator, p historyPage) int {
	longest := settingsText(tr, "history_range", i18n.TranslationParams{"from": historyMaxOffset, "to": historyMaxOffset, "total": historyMaxOffset})
	return historyMaxUnits - utf16Units(historyHeader(tr, p)) - utf16Units("\n\n"+longest)
}

// historyFit is how many of the rows, taken in the order given, fit a page.
func historyFit(tr *i18n.Translator, p historyPage, rows []modrecords.Record) int {
	room := historyRoom(tr, p)
	n := 0
	for _, r := range rows[:min(len(rows), historyPageSize)] {
		if room -= utf16Units("\n\n" + historyEntry(tr, p, r)); room < 0 {
			break
		}
		n++
	}
	return n
}

// historyRender is one page: the message, its pager and how many records it shows.
func historyRender(tr *i18n.Translator, p historyPage) (string, gotgbot.InlineKeyboardMarkup, int) {
	shown := historyFit(tr, p, p.rows)
	text := historyHeader(tr, p)
	for _, r := range p.rows[:shown] {
		text += "\n\n" + historyEntry(tr, p, r)
	}
	total := p.total()
	if shown > 0 {
		text += "\n\n" + settingsText(tr, "history_range", i18n.TranslationParams{"from": p.offset + 1, "to": p.offset + shown, "total": total})
	}
	var row []gotgbot.InlineKeyboardButton
	button := func(label string, offset int) {
		data := encodeCallbackData(histCallbackNamespace, map[string]string{
			"c": strconv.FormatInt(p.chatID, 10), "t": strconv.FormatInt(p.targetID, 10), "o": strconv.Itoa(offset),
		})
		if data != "" {
			row = append(row, gotgbot.InlineKeyboardButton{Text: settingsText(tr, label), CallbackData: data})
		}
	}
	if p.offset > 0 {
		button("staff_panel_prev", p.prevOffset(tr))
	}
	if next := p.offset + shown; next < total && next <= historyMaxOffset && shown > 0 {
		button("staff_panel_next", next)
	}
	markup := gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{}}
	if len(row) > 0 {
		markup.InlineKeyboard = append(markup.InlineKeyboard, row)
	}
	return text, markup, shown
}

// prevOffset is where the page before this one starts: as many records as fit, counted back from
// this page's first one, so paging back and forth leaves no record out.
func (p historyPage) prevOffset(tr *i18n.Translator) int {
	from := max(p.offset-historyPageSize, 0)
	ctx, cancel := context.WithTimeout(context.Background(), historyHandlerTimeout)
	defer cancel()
	before, err := modrecords.ListForTarget(ctx, p.chatID, p.targetID, from, p.offset-from)
	if err != nil || len(before) == 0 {
		return from
	}
	slices.Reverse(before)
	return p.offset - max(historyFit(tr, p, before), 1)
}

// historyRead reads one page. An offset past the last record shows the last ten.
func historyRead(ctx context.Context, chatID, targetID int64, offset int) (historyPage, error) {
	p := historyPage{chatID: chatID, targetID: targetID, names: map[int64]string{}, loc: chatClock(ctx, chatID)}
	counts, err := modrecords.CountForTarget(ctx, chatID, targetID, time.Time{})
	if err != nil {
		return p, err
	}
	p.counts = counts
	if total := p.total(); offset >= total {
		offset = max(total-historyPageSize, 0)
	}
	p.offset = offset
	if p.rows, err = modrecords.ListForTarget(ctx, chatID, targetID, offset, historyPageSize); err != nil {
		return p, err
	}
	p.group = memoriesTitle(ctx, chatID)
	_, p.targetName, _ = extraction.GetUserInfo(targetID)
	for _, r := range p.rows {
		if _, known := p.names[r.ActorID]; !known && r.ActorKind == modrecords.ActorAdmin {
			_, p.names[r.ActorID], _ = extraction.GetUserInfo(r.ActorID)
		}
	}
	return p, nil
}

// history answers /history: the target comes from the reply, an ID or an @name, the records go to
// the sender's private chat and the group learns only that they did.
func (moduleStruct) history(c *helpers.CommandContext) error {
	b, ctx := c.Bot, c.Ctx
	target := extraction.ExtractUser(b, ctx)
	switch target {
	case -1:
		return ext.EndGroups // the extraction has replied
	case 0:
		historyReply(c, "history_usage", nil)
		return ext.EndGroups
	}
	callCtx, cancel := context.WithTimeout(context.Background(), historyHandlerTimeout)
	defer cancel()
	page, err := historyRead(callCtx, c.Chat.Id, target, 0)
	if err == nil {
		text, markup, _ := historyRender(c.Tr, page)
		_, err = b.SendMessageWithContext(callCtx, c.User.Id, text, &gotgbot.SendMessageOpts{
			ParseMode: formatting.HTML, ReplyMarkup: markup,
			LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		})
	}
	var tgErr *gotgbot.TelegramError
	switch {
	case err == nil:
		historyReply(c, "history_sent", nil)
	case errors.As(err, &tgErr) && tgErr.Code == 403:
		historyReply(c, "history_start_first", &gotgbot.InlineKeyboardButton{
			Text: settingsText(c.Tr, "history_btn_start"), Url: "https://t.me/" + b.Username + "?start=history",
		})
	default:
		log.WithFields(log.Fields{"chat_id": c.Chat.Id, "user_id": c.User.Id}).Warnf("[History] not sent: %s", escalationErrClass(err))
		historyReply(c, "history_failed", nil)
	}
	return ext.EndGroups
}

// historyReply answers a command in its chat, with at most one URL button.
func historyReply(c *helpers.CommandContext, key string, button *gotgbot.InlineKeyboardButton) {
	opts := &gotgbot.SendMessageOpts{ParseMode: formatting.HTML}
	if button != nil {
		opts.ReplyMarkup = gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{*button}}}
	}
	if _, err := c.Msg.Reply(c.Bot, settingsText(c.Tr, key), opts); err != nil {
		log.WithField("chat_id", c.Chat.Id).Debugf("[History] the answer could not be sent: %s", escalationErrClass(err))
	}
}

// historyDecode reads a button's data: exactly c (a group's ID), t (a target) and o (an offset),
// each in its canonical form. The data is not authenticated, so this authorizes nothing.
func historyDecode(data string) (chatID, targetID int64, offset int, ok bool) {
	decoded, ok := decodeCallbackData(data, histCallbackNamespace)
	if !ok || len(decoded.Fields) != 3 {
		return 0, 0, 0, false
	}
	chatID, ok = memoriesParseChatID(decoded.Fields["c"])
	targetID, err := strconv.ParseInt(decoded.Fields["t"], 10, 64)
	if !ok || err != nil || targetID == 0 || strconv.FormatInt(targetID, 10) != decoded.Fields["t"] {
		return 0, 0, 0, false
	}
	offset, err = strconv.Atoi(decoded.Fields["o"])
	if err != nil || offset < 0 || offset > historyMaxOffset || strconv.Itoa(offset) != decoded.Fields["o"] {
		return 0, 0, 0, false
	}
	return chatID, targetID, offset, true
}

// historyCallback pages the history. A press counts only in the presser's own private chat, and
// only while a live check finds them an administrator of the group it names; every other press gets
// the same answer and no read of the records.
func (moduleStruct) historyCallback(b *gotgbot.Bot, ctx *ext.Context) error {
	defer error_handling.RecoverFromPanic("historyCallback", "History")
	query := ctx.CallbackQuery
	if query == nil {
		return ext.EndGroups
	}
	callCtx, cancel := context.WithTimeout(context.Background(), historyHandlerTimeout)
	defer cancel()
	tr := ctxTr(ctx)
	answer := &gotgbot.AnswerCallbackQueryOpts{Text: settingsText(tr, "history_unavailable"), ShowAlert: true}
	defer func() {
		if _, err := b.AnswerCallbackQueryWithContext(callCtx, query.Id, answer); err != nil {
			log.WithField("user_id", query.From.Id).Debugf("[History] a button was not answered: %s", escalationErrClass(err))
		}
	}()

	if query.Message == nil || query.From.Id <= 0 {
		return ext.EndGroups
	}
	if chat := query.Message.GetChat(); chat.Type != "private" || chat.Id != query.From.Id {
		return ext.EndGroups
	}
	chatID, targetID, offset, ok := historyDecode(query.Data)
	if !ok {
		return ext.EndGroups
	}
	member, err := lockdownLiveMemberContext(callCtx, b, chatID, query.From.Id)
	if err != nil || member.Status != gotgbot.ChatMemberStatusCreator && member.Status != gotgbot.ChatMemberStatusAdministrator {
		return ext.EndGroups
	}
	page, err := historyRead(callCtx, chatID, targetID, offset)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": query.From.Id}).Warnf("[History] not read: %s", escalationErrClass(err))
		answer.Text = settingsText(tr, "history_failed")
		return ext.EndGroups
	}
	text, markup, _ := historyRender(tr, page)
	_, _, err = b.EditMessageTextWithContext(callCtx, &gotgbot.EditMessageTextOpts{
		ChatId: query.From.Id, MessageId: query.Message.GetMessageId(), Text: text, ParseMode: formatting.HTML,
		ReplyMarkup: markup, LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	})
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "not modified") {
		log.WithField("user_id", query.From.Id).Debugf("[History] the message was not edited: %s", escalationErrClass(err))
	}
	answer = &gotgbot.AnswerCallbackQueryOpts{}
	return ext.EndGroups
}
