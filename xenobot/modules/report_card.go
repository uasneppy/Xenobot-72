package modules

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reportcards"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reports"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/callbackcodec"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

// Report cards (Phase 53): one card per reported message. The stored row (reportcards) holds the
// votes, what was done and whether the card is closed; the card is always redrawn from it. A button
// carries only the report's ID. When the row cannot be written, the card of before (report|v1) is
// posted.

const (
	reportCardVersion = "v2"
	reportCardPrefix  = "report|" + reportCardVersion + "|"

	// reportLimit reports per member per reportLimitWindow are taken; without Redis there is no limit.
	reportLimit       = 3
	reportLimitWindow = 10 * time.Minute

	// reportCardGrace is how long a report may be without a card before it counts as lost.
	reportCardGrace = time.Minute

	reportHistorySpan  = 90 * 24 * time.Hour
	reportMuteDuration = "1h"
)

// reportTimeout bounds a report's or a press's database and Telegram reads, and each redraw of its own.
// A variable only so a test can shorten it.
var reportTimeout = 10 * time.Second

// The card's buttons, the a field of report|v2.
const (
	reportActMute     = "mute"
	reportActWarn     = "warn"
	reportActKick     = "kick"
	reportActBan      = "ban"
	reportActDelete   = "delete"
	reportActHistory  = "history"
	reportActResolved = "resolved"
)

var reportActions = []string{
	reportActMute, reportActWarn, reportActKick, reportActBan, reportActDelete, reportActHistory, reportActResolved,
}

// reportCloses are the actions that close a card.
func reportCloses(action string) bool {
	return action != reportActWarn && action != reportActDelete
}

func reportCardData(action string, id int64) string {
	data, err := callbackcodec.EncodeVersion("report", reportCardVersion,
		map[string]string{"a": action, "i": strconv.FormatInt(id, 10)})
	if err != nil {
		log.Warnf("[Reports] a button of report %d does not fit: %v", id, err)
	}
	return data
}

// reportDecode reads a button's data: exactly a and i. It is not authenticated and authorizes
// nothing.
func reportDecode(data string) (action string, id int64, ok bool) {
	decoded, err := callbackcodec.DecodeVersion(data, reportCardVersion)
	if err != nil || len(decoded.Fields) != 2 || !slices.Contains(reportActions, decoded.Fields["a"]) {
		return "", 0, false
	}
	id, err = strconv.ParseInt(decoded.Fields["i"], 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != decoded.Fields["i"] {
		return "", 0, false
	}
	return decoded.Fields["a"], id, true
}

var reportLimitScript = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if n == 1 then redis.call('PEXPIRE', KEYS[1], ARGV[1]) end
return n
`)

// reportWithinLimit counts one report of the member and reports whether it is within the limit.
func reportWithinLimit(chatID, userID int64) bool {
	client := modRedisClient()
	if client == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	key := fmt.Sprintf("xenobot:report:limit:{%d}:%d", chatID, userID)
	n, err := reportLimitScript.Run(ctx, client, []string{key}, reportLimitWindow.Milliseconds()).Int()
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Reports] the report limit was not counted: %s", chatRedisErrClass(err))
		return true
	}
	return n <= reportLimit
}

// reportPosting is one /report or @admin that passed every refusal.
type reportPosting struct {
	b                  *gotgbot.Bot
	ctx                *ext.Context
	tr                 *i18n.Translator
	chat               *gotgbot.Chat
	reporter, reported *gotgbot.User
	messageID          int64
	admins             []int64
	reason             string // the words after /report, for the log
}

// reportPost opens or joins the message's report and posts or redraws its card.
func reportPost(b *gotgbot.Bot, ctx *ext.Context, reporter, reported *gotgbot.User, messageID int64, admins []int64) error {
	p := reportPosting{
		b: b, ctx: ctx, tr: i18n.MustNewTranslator(lang.GetLanguage(ctx)), chat: ctx.EffectiveChat,
		reporter: reporter, reported: reported, messageID: messageID, admins: admins,
	}
	// An @admin is in a message with words of its own, which are no reason.
	if name, ok := botCommandName(b, ctx.EffectiveMessage); ok && name == "report" {
		p.reason = commandTrailingText(ctx.EffectiveMessage)
	}
	if !reportWithinLimit(p.chat.Id, reporter.Id) {
		// Only the command goes: an @admin is in a message with words of its own.
		if name, ok := botCommandName(b, ctx.EffectiveMessage); ok && name == "report" && chat_status.CanBotDelete(b, ctx, nil) {
			if _, err := ctx.EffectiveMessage.Delete(b, nil); err != nil {
				log.WithField("chat_id", p.chat.Id).Debugf("[Reports] a report over the limit was not deleted: %s", forwardBlockErrClass(err))
			}
		}
		return ext.EndGroups
	}

	callCtx, cancel := context.WithTimeout(context.Background(), reportTimeout)
	defer cancel()
	// Twice: a report whose card is lost is closed, and the message is reported anew.
	for range 2 {
		r, votes, created, voted, err := reportcards.Open(callCtx, p.chat.Id, messageID, reported.Id, reporter.Id)
		switch {
		case err != nil:
			log.Warnf("[Reports] a report in chat %d was not stored: %s", p.chat.Id, escalationErrClass(err))
			return p.postPlain()
		case created:
			return p.postCard(callCtx, r.ID)
		case r.CardMessageID == 0 && time.Since(r.CreatedAt) < reportCardGrace:
			return ext.EndGroups // being posted right now; its poster draws this vote
		case r.CardMessageID != 0 && !voted:
			// A repeat changes nothing, unless the card is gone and the report would be lost.
			if !p.cardGone(callCtx, r) {
				return ext.EndGroups
			}
		case r.CardMessageID != 0:
			if !reportRedraw(callCtx, b, p.chat, p.tr, r.ID) {
				p.ping(callCtx, r.ID, r.CardMessageID, votes)
				return ext.EndGroups
			}
		}
		if _, err := reportcards.Close(callCtx, r.ID); err != nil {
			log.Warnf("[Reports] report %d was not closed: %s", r.ID, escalationErrClass(err))
			return p.postPlain()
		}
	}
	return ext.EndGroups
}

// cardGone reports whether Telegram no longer has the card. Setting the buttons it already has
// changes nothing on a card that is there.
func (p reportPosting) cardGone(ctx context.Context, r reportcards.Report) bool {
	_, _, err := p.b.EditMessageReplyMarkupWithContext(ctx, &gotgbot.EditMessageReplyMarkupOpts{
		ChatId: p.chat.Id, MessageId: r.CardMessageID,
		ReplyMarkup: reportCardKeyboard(p.tr, p.chat, r.ID, r.MessageID, false),
	})
	if isCardGone(err) {
		return true
	}
	// A press that closed the report meanwhile must not get its buttons back.
	if now, _, err := reportcards.Read(ctx, r.ID); err == nil && now.State != reportcards.StateOpen {
		return reportRedraw(ctx, p.b, p.chat, p.tr, r.ID)
	}
	return false
}

// isCardGone reports Telegram's answer for a message that is no more.
func isCardGone(err error) bool {
	var tgErr *gotgbot.TelegramError
	return errors.As(err, &tgErr) && strings.Contains(tgErr.Description, "message to edit not found")
}

// postCard posts the card of a new report.
func (p reportPosting) postCard(ctx context.Context, id int64) error {
	pingAfter := reportPingAfter(ctx, p.chat.Id)
	text := p.text()
	if pingAfter <= 1 {
		// The card carries the mentions, so it is the ping: claimed before anyone can see the report.
		if _, err := reportcards.ClaimPing(ctx, id); err != nil {
			log.Warnf("[Reports] the ping of report %d was not claimed: %s", id, escalationErrClass(err))
		}
		text += reportMentions(p.admins)
	}
	sent, err := p.send(text, reportCardKeyboard(p.tr, p.chat, id, p.messageID, false))
	if err != nil {
		log.Error(err)
		if _, closeErr := reportcards.Close(ctx, id); closeErr != nil {
			log.Warnf("[Reports] report %d was not closed: %s", id, escalationErrClass(closeErr))
		}
		return err
	}
	p.log()

	if err := reportcards.SetCard(ctx, id, sent.MessageId); err != nil {
		log.Warnf("[Reports] the card of report %d in chat %d was not stored: %s", id, p.chat.Id, escalationErrClass(err))
		p.fallBack(ctx, id, sent.MessageId)
		return ext.EndGroups
	}
	// Votes that came while the card was being posted.
	_, reporters, err := reportcards.Read(ctx, id)
	if err != nil {
		log.Warnf("[Reports] report %d was not read: %s", id, escalationErrClass(err))
	} else if len(reporters) > 1 {
		reportRedraw(ctx, p.b, p.chat, p.tr, id)
		p.ping(ctx, id, sent.MessageId, len(reporters))
	}
	return ext.EndGroups
}

// log posts the report to the log channel.
func (p reportPosting) log() {
	reporter, reported := *p.reporter, *p.reported
	logAction(p.b, p.chat, logchannels.CategoryReports, func(logView) logPost {
		return reportLogPost(&reporter, &reported, p.reason, showsUpJumpURL(p.chat.Id, p.messageID))
	})
}

// reportLogPost is the log post of a report; reason and link may be empty.
func reportLogPost(reporter, reported *gotgbot.User, reason, link string) logPost {
	return logPost{
		Icon: "🆘", Tag: "REPORT",
		Lines: []logLine{
			{"log_l_who", logUser(reporter)},
			{"log_l_whom", logUser(reported)},
			{"log_l_reason", logText(reason, staffLogReasonMaxRunes)},
		},
		Link: link, IDs: []int64{reported.Id, reporter.Id},
	}
}

// text is today's card, without mentions.
func (p reportPosting) text() string {
	return reportCardText(p.tr, formatting.MentionHtml(p.reporter.Id, p.reporter.FirstName),
		formatting.MentionHtml(p.reported.Id, p.reported.FirstName), false, 1, nil)
}

// send posts a card as a reply to the reported message.
func (p reportPosting) send(text string, keyboard gotgbot.InlineKeyboardMarkup) (*gotgbot.Message, error) {
	return p.ctx.EffectiveMessage.Reply(p.b, text, &gotgbot.SendMessageOpts{
		ParseMode:       formatting.HTML,
		ReplyParameters: &gotgbot.ReplyParameters{MessageId: p.messageID, AllowSendingWithoutReply: true},
		ReplyMarkup:     keyboard,
	})
}

// postPlain posts the card of before the tables: its buttons carry the target themselves.
func (p reportPosting) postPlain() error {
	_, err := p.send(p.text()+reportMentions(p.admins), reportPlainKeyboard(p.tr, p.chat, p.reported.Id, p.messageID))
	if err != nil {
		log.Error(err)
		return err
	}
	p.log()
	return ext.EndGroups
}

// fallBack turns a card whose row cannot find it into the card of before.
func (p reportPosting) fallBack(ctx context.Context, id, cardID int64) {
	if _, err := reportcards.Close(ctx, id); err != nil {
		log.Warnf("[Reports] report %d was not closed: %s", id, escalationErrClass(err))
	}
	_, _, err := p.b.EditMessageTextWithContext(ctx, &gotgbot.EditMessageTextOpts{
		ChatId: p.chat.Id, MessageId: cardID, ParseMode: formatting.HTML, Text: p.text() + reportMentions(p.admins),
		ReplyMarkup: reportPlainKeyboard(p.tr, p.chat, p.reported.Id, p.messageID),
	})
	if err != nil {
		log.WithField("chat_id", p.chat.Id).Warnf("[Reports] a card could not be replaced: %s", forwardBlockErrClass(err))
	}
}

// ping mentions the admins in a reply to the card, once, when enough people have reported.
func (p reportPosting) ping(ctx context.Context, id, cardID int64, votes int) {
	if votes < reportPingAfter(ctx, p.chat.Id) {
		return
	}
	won, err := reportcards.ClaimPing(ctx, id)
	if err != nil {
		log.Warnf("[Reports] the ping of report %d was not claimed: %s", id, escalationErrClass(err))
	}
	if !won {
		return
	}
	var thread int64
	if msg := p.ctx.EffectiveMessage; msg.IsTopicMessage {
		thread = msg.MessageThreadId
	}
	text := settingsText(p.tr, "reports_ping", i18n.TranslationParams{"n": votes}) + reportMentions(p.admins)
	_, err = p.b.SendMessageWithContext(ctx, p.chat.Id, text, &gotgbot.SendMessageOpts{
		ParseMode: formatting.HTML, MessageThreadId: thread,
		ReplyParameters: &gotgbot.ReplyParameters{MessageId: cardID, AllowSendingWithoutReply: true},
	})
	if err != nil {
		log.WithField("chat_id", p.chat.Id).Warnf("[Reports] the admins were not mentioned: %s", forwardBlockErrClass(err))
		// Telegram answered that it did not send it, so a later vote pings. An unsure answer keeps the claim.
		var tgErr *gotgbot.TelegramError
		if errors.As(err, &tgErr) && tgErr.Code >= 400 && tgErr.Code <= 499 {
			ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
			defer cancel()
			if err := reportcards.ReleasePing(ctx, id); err != nil {
				log.Warnf("[Reports] the ping of report %d was not given back: %s", id, escalationErrClass(err))
			}
		}
	}
}

// reportPingAfter is the chat's threshold; one that cannot be read is 1, which pings at once.
func reportPingAfter(ctx context.Context, chatID int64) int {
	n, err := reports.PingAfter(ctx, chatID)
	if err != nil {
		log.Warnf("[Reports] the threshold of chat %d could not be read: %s", chatID, escalationErrClass(err))
		return reports.DefaultPingAfter
	}
	return n
}

// reportAdminIDs are the chat's administrators.
func reportAdminIDs(b *gotgbot.Bot, chatID int64) []int64 {
	ok, admins := cache.GetAdminCacheList(chatID)
	if !ok {
		admins = cache.LoadAdminCache(b, chatID)
	}
	ids := make([]int64, 0, len(admins.UserInfo))
	for i := range admins.UserInfo {
		ids = append(ids, admins.UserInfo[i].User.Id)
	}
	return ids
}

// reportMentions are invisible mentions of the admins who take reports.
func reportMentions(admins []int64) string {
	var sb strings.Builder
	for _, id := range admins {
		if reports.GetUserReportSettings(id).Status {
			sb.WriteString(formatting.MentionHtml(id, "\u2063"))
		}
	}
	return sb.String()
}

// reportCardText is a card without its mentions: today's text, the count once more than one person
// reported, and what was done.
func reportCardText(tr *i18n.Translator, reporter, reported string, closed bool, votes int, lines []string) string {
	key := "reports_message_template"
	if closed {
		key = "reports_closed_template"
	}
	template, _ := tr.GetString(key)
	text := fmt.Sprintf(template, reporter, reported)
	if votes > 1 {
		text += "\n" + settingsText(tr, "reports_votes", i18n.TranslationParams{"n": votes})
	}
	for _, line := range lines {
		text += "\n• " + line
	}
	return text
}

// reportName mentions a user by the stored name, or by the ID when none is stored.
func reportName(userID int64) string {
	_, name, _ := extraction.GetUserInfo(userID)
	return formatting.MentionHtml(userID, cmp.Or(plainName(name), strconv.FormatInt(userID, 10)))
}

// reportRedraw draws a report's card from its row. It draws again when the row changed meanwhile, so
// of two edits at once the last one shows everything. gone is true when the card message is no more.
func reportRedraw(ctx context.Context, b *gotgbot.Bot, chat *gotgbot.Chat, tr *i18n.Translator, id int64) (gone bool) {
	drawn := ""
	for range 3 {
		r, reporters, err := reportcards.Read(ctx, id)
		if err != nil || len(reporters) == 0 || r.CardMessageID == 0 {
			if err != nil {
				log.Warnf("[Reports] report %d was not read: %s", id, escalationErrClass(err))
			}
			return false
		}
		closed := r.State != reportcards.StateOpen
		text := reportCardText(tr, reportName(reporters[0]), reportName(r.TargetID), closed, len(reporters), r.Lines())
		if !closed && reportPingAfter(ctx, chat.Id) <= 1 {
			// An edit notifies nobody; the mentions stay so the card keeps them.
			text += reportMentions(reportAdminIDs(b, chat.Id))
		}
		if text == drawn {
			return false
		}
		keyboard := reportCardKeyboard(tr, chat, r.ID, r.MessageID, closed)
		if r.Did(reportActBan) {
			if row := wipeRow(tr, chat.Id, r.TargetID, false); row != nil {
				keyboard.InlineKeyboard = append(keyboard.InlineKeyboard, row)
			}
		}
		_, _, err = b.EditMessageTextWithContext(ctx, &gotgbot.EditMessageTextOpts{
			ChatId: chat.Id, MessageId: r.CardMessageID, Text: text, ParseMode: formatting.HTML, ReplyMarkup: keyboard,
		})
		if err != nil {
			if isCardGone(err) {
				return true
			}
			log.WithField("chat_id", chat.Id).Debugf("[Reports] a card was not edited: %s", forwardBlockErrClass(err))
			return false
		}
		drawn = text
	}
	return false
}

// reportCardKeyboard is the card's buttons; a closed card keeps only the link to the message.
func reportCardKeyboard(tr *i18n.Translator, chat *gotgbot.Chat, id, messageID int64, closed bool) gotgbot.InlineKeyboardMarkup {
	link := []gotgbot.InlineKeyboardButton{{
		Text: settingsText(tr, "reports_button_message"), Url: chat_status.GetMessageLinkFromMessageId(chat, messageID),
	}}
	if closed {
		return gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{link}}
	}
	button := func(key, action string) gotgbot.InlineKeyboardButton {
		return gotgbot.InlineKeyboardButton{Text: settingsText(tr, key), CallbackData: reportCardData(action, id)}
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
		link,
		{button("reports_button_mute", reportActMute), button("reports_button_warn", reportActWarn)},
		{button("reports_button_kick", reportActKick), button("reports_button_ban", reportActBan)},
		{button("reports_button_delete", reportActDelete), button("reports_button_history", reportActHistory)},
		{button("reports_button_resolved", reportActResolved)},
	}}
}

// reportPlainKeyboard is the keyboard of report|v1.
func reportPlainKeyboard(tr *i18n.Translator, chat *gotgbot.Chat, targetID, messageID int64) gotgbot.InlineKeyboardMarkup {
	button := func(key, action string) gotgbot.InlineKeyboardButton {
		return gotgbot.InlineKeyboardButton{
			Text: settingsText(tr, key),
			CallbackData: encodeCallbackData("report", map[string]string{
				"a": action, "u": strconv.FormatInt(targetID, 10), "m": strconv.FormatInt(messageID, 10),
			}),
		}
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
		{{Text: settingsText(tr, "reports_button_message"), Url: chat_status.GetMessageLinkFromMessageId(chat, messageID)}},
		{button("reports_button_kick", "kick"), button("reports_button_ban", "ban")},
		{button("reports_button_delete", "delete")},
		{button("reports_button_resolved", "resolved")},
	}}
}

// cardPress is one press of a report|v2 button.
type cardPress struct {
	b         *gotgbot.Bot
	ctx       *ext.Context
	callCtx   context.Context
	tr        *i18n.Translator // the group's language
	chat      *gotgbot.Chat
	presser   *gotgbot.User
	anonymous bool
	canDelete bool // the presser holds the right to delete messages
	action    string
	report    reportcards.Report
	failKey   string // what to answer when the action did not happen, when not the usual line
}

// reportCardPress does what a card button asks and answers the press exactly once.
func reportCardPress(b *gotgbot.Bot, ctx *ext.Context, query *gotgbot.CallbackQuery) error {
	defer error_handling.RecoverFromPanic("reportCardPress", "Reports")
	callCtx, cancel := context.WithTimeout(context.Background(), reportTimeout)
	defer cancel()
	p := cardPress{
		b: b, ctx: ctx, callCtx: callCtx, tr: i18n.MustNewTranslator(lang.GetLanguage(ctx)),
		chat: ctx.EffectiveChat, presser: &query.From,
	}
	text, alert := p.apply(query)
	if _, err := query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: text, ShowAlert: alert}); err != nil {
		log.WithField("user_id", query.From.Id).Debugf("[Reports] a button was not answered: %s", forwardBlockErrClass(err))
	}
	return ext.EndGroups
}

func (p *cardPress) refuse(key string) (string, bool) {
	return settingsText(p.tr, key), true
}

// apply checks a press in order (the data, the row's own card, the presser's live rights, the open
// report, the bot's rights, the target's live status), takes the action and does it.
func (p *cardPress) apply(query *gotgbot.CallbackQuery) (text string, alert bool) {
	action, id, ok := reportDecode(query.Data)
	if !ok || query.Message == nil || p.chat == nil || query.Message.GetChat().Id != p.chat.Id {
		return p.refuse("reports_unavailable")
	}
	report, err := reportcards.GetByCard(p.callCtx, p.chat.Id, query.Message.GetMessageId())
	if err != nil || report == nil || report.ID != id {
		return p.refuse("reports_unavailable")
	}
	p.action, p.report = action, *report
	if key := p.presserRefusal(); key != "" {
		return p.refuse(key)
	}
	if action == reportActHistory {
		return p.history()
	}
	if report.State != reportcards.StateOpen {
		p.redraw()
		return p.refuse("reports_already_closed")
	}
	if action != reportActResolved {
		if key := p.botRefusal(); key != "" {
			return p.refuse(key)
		}
	}
	// Deleting a message punishes nobody, so like /del it asks nothing about who wrote it.
	if action != reportActResolved && action != reportActDelete {
		if key := p.targetRefusal(); key != "" {
			return p.refuse(key)
		}
	}
	return p.run()
}

// presserRefusal asks Telegram, live, whether the presser holds the right the button's command asks
// for, and returns the refusal's key or "".
func (p *cardPress) presserRefusal() string {
	member, err := lockdownLivePresserContext(p.callCtx, p.b, p.chat.Id, p.presser.Id)
	if err != nil {
		return "common_member_check_failed"
	}
	p.anonymous, p.canDelete = member.IsAnonymous, memberMayDelete(member)
	switch p.action {
	case reportActHistory, reportActResolved:
		if member.Status != gotgbot.ChatMemberStatusCreator && member.Status != gotgbot.ChatMemberStatusAdministrator {
			return "chat_status_user_admin_button_error"
		}
	case reportActDelete:
		if !p.canDelete {
			return "chat_status_delete_button_error"
		}
	default:
		if staffIssuerSkipReason(member) != "" {
			return "chat_status_restrict_button_error"
		}
	}
	return ""
}

func (p *cardPress) botRefusal() string {
	if p.action == reportActDelete {
		if !chat_status.CanBotDelete(p.b, p.ctx, p.chat) {
			return "chat_status_bot_delete_error"
		}
		return ""
	}
	if !chat_status.CanBotRestrict(p.b, p.ctx, p.chat) {
		return "chat_status_bot_restrict_error"
	}
	return ""
}

// redraw draws the card from its row with its own time, however long the action took.
func (p *cardPress) redraw() {
	ctx, cancel := context.WithTimeout(context.Background(), reportTimeout)
	defer cancel()
	reportRedraw(ctx, p.b, p.chat, p.tr, p.report.ID)
}

// targetRefusal reads the reported member live: a card can outlive a promotion, so the bot, the
// Telegram service accounts and administrators are never acted on. A mute, warn or kick also needs
// the member in the group.
func (p *cardPress) targetRefusal() string {
	id := p.report.TargetID
	if id <= 0 || id == p.b.Id || staffServiceUserIDs[id] {
		return "common_cannot_target_admin"
	}
	member, err := p.b.GetChatMemberWithContext(p.callCtx, p.chat.Id, id, nil)
	if err != nil || member == nil {
		return "common_member_check_failed"
	}
	switch member.GetStatus() {
	case gotgbot.ChatMemberStatusCreator, gotgbot.ChatMemberStatusAdministrator:
		return "common_cannot_target_admin"
	}
	if p.action != reportActBan && !memberRecordInChat(member) {
		return "common_user_not_in_chat"
	}
	return ""
}

// run takes the action for this press, does it, gives it back when it did not happen and redraws the
// card from the row.
func (p *cardPress) run() (text string, alert bool) {
	won, err := reportcards.Claim(p.callCtx, p.report.ID, p.action, p.line(), reportCloses(p.action))
	if err != nil {
		log.Warnf("[Reports] an action on report %d was not stored: %s", p.report.ID, escalationErrClass(err))
		return p.refuse("reports_action_failed")
	}
	if !won {
		p.redraw()
		return p.refuse("reports_already_done")
	}
	done := p.perform()
	if !done {
		ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
		defer cancel()
		if err := reportcards.Release(ctx, p.report.ID, p.action, reportCloses(p.action)); err != nil {
			log.Warnf("[Reports] an action on report %d was not given back: %s", p.report.ID, escalationErrClass(err))
		}
	}
	p.redraw()
	if done && p.action == reportActResolved {
		p.logClosed()
	}
	if !done {
		return p.refuse(cmp.Or(p.failKey, "reports_action_failed"))
	}
	return settingsText(p.tr, reportDoneKeys[p.action]), false
}

var reportDoneKeys = map[string]string{
	reportActMute: "reports_success_mute", reportActWarn: "reports_success_warn", reportActKick: "reports_success_kick",
	reportActBan: "reports_success_ban", reportActDelete: "reports_success_delete",
	reportActResolved: "reports_resolved_success",
}

var reportLineKeys = map[string]string{
	reportActMute: "reports_done_mute", reportActWarn: "reports_done_warn", reportActKick: "reports_done_kick",
	reportActBan: "reports_done_ban", reportActDelete: "reports_done_delete", reportActResolved: "reports_done_resolved",
}

// logClosed posts that the report was marked resolved; without its reporters when they cannot be read.
func (p *cardPress) logClosed() {
	by := logKnown(logActor{Anonymous: true})
	if !p.anonymous {
		by = logKnown(logActorFrom(*p.presser))
	}
	_, reporters, err := reportcards.Read(p.callCtx, p.report.ID)
	if err != nil {
		log.Warnf("[Reports] report %d was not read for the log: %s", p.report.ID, escalationErrClass(err))
	}
	logReportClosed(p.b, p.chat, by, p.report.TargetID, p.report.MessageID, reporters)
}

// line is what the card says was done and by whom; an anonymous admin is not named.
func (p *cardPress) line() string {
	name := formatting.MentionHtml(p.presser.Id, p.presser.FirstName)
	if p.anonymous {
		name = settingsText(p.tr, "eventmsg_admin_anon")
	}
	return settingsText(p.tr, reportLineKeys[p.action], i18n.TranslationParams{"name": name})
}

// perform does the claimed action and reports whether it took effect.
func (p *cardPress) perform() bool {
	target := p.report.TargetID
	var err error
	switch p.action {
	case reportActMute:
		return p.mute()
	case reportActWarn:
		return p.warn()
	case reportActKick:
		if err = kickMember(p.b, p.chat.Id, target); err == nil {
			p.record(modEntry{Action: modrecords.ActionKick, MessageID: p.removeAfter()})
		}
	case reportActBan:
		if _, err = p.chat.BanMember(p.b, target, nil); err == nil {
			p.record(modEntry{Action: modrecords.ActionBan, MessageID: p.removeAfter()})
		}
	case reportActDelete:
		removed := reportRemove(p.b, p.chat.Id, target, p.report.MessageID)
		if removed.err == nil && !removed.confirmed {
			// Already gone, or too old: nothing was deleted, so no line says who did.
			p.failKey = "reports_not_deleted"
			return false
		}
		if err = removed.err; err == nil && removed.first {
			p.record(modEntry{Action: modrecords.ActionDelete, MessageID: p.report.MessageID})
		}
	}
	if err != nil {
		log.WithField("chat_id", p.chat.Id).Warnf("[Reports] %s of report %d failed: %s", p.action, p.report.ID, forwardBlockErrClass(err))
		return false
	}
	return true
}

// reportRemove deletes a reported message with its album and, once it is gone, takes it out of what the AI keeps.
func reportRemove(b *gotgbot.Bot, chatID, targetID, messageID int64) modRemoval {
	item := modItem{chatID: chatID, msgID: messageID, senderID: targetID, group: modAlbumOf(chatID, messageID)}
	removed := modRemoveModerated(b, item, modDeleteSingle(b, chatID, messageID))
	if removed.gone {
		chatForgetModerated(chatID, messageID)
	}
	return removed
}

// removeAfter deletes the reported message once its sender is kicked or banned, when both the presser
// and the bot may delete messages. It returns the message's ID, 0 when it was not deleted: the
// punishment stands either way.
func (p *cardPress) removeAfter() int64 {
	if !p.canDelete || !chat_status.CanBotDelete(p.b, p.ctx, p.chat) {
		return 0
	}
	removed := reportRemove(p.b, p.chat.Id, p.report.TargetID, p.report.MessageID)
	if removed.err != nil {
		log.WithField("chat_id", p.chat.Id).Warnf("[Reports] the message of report %d was not deleted: %s", p.report.ID, forwardBlockErrClass(removed.err))
	}
	if !removed.confirmed {
		return 0
	}
	return p.report.MessageID
}

// record stores what a button did, as the presser's action.
func (p *cardPress) record(e modEntry) {
	e.Chat, e.TargetID, e.Source = p.chat, p.report.TargetID, modrecords.SourceReport
	e.guardID = p.presser.Id
	_, e.TargetName, _ = extraction.GetUserInfo(e.TargetID)
	if p.anonymous {
		e.ActorKind = modrecords.ActorAnonAdmin
	} else {
		e.ActorKind, e.Actor = modrecords.ActorAdmin, p.presser
	}
	recordModeration(p.b, e)
}

// mute runs /tmute 1h with the reason "Reported message", without the escalation ladder.
func (p *cardPress) mute() bool {
	if p.anonymous {
		markAnonymousActor(p.ctx)
	}
	c := &moderationCtx{
		Bot: p.b, Chat: p.chat, Msg: p.ctx.EffectiveMessage, User: p.presser, Ctx: p.ctx, Tr: p.tr, Module: &mutesModule,
	}
	cmd := moderationTmute(&mutesModule)
	t := target{userID: p.report.TargetID, reason: reportMuteDuration + " " + settingsText(p.tr, "reports_reason")}
	if err := cmd.execute(c, &t); !t.applied {
		log.WithField("chat_id", p.chat.Id).Warnf("[Reports] mute of report %d failed: %s", p.report.ID, forwardBlockErrClass(err))
		return false
	}
	if err := cmd.reply(c, &t); err != nil {
		log.WithField("chat_id", p.chat.Id).Warnf("[Reports] the mute of report %d was not announced: %s", p.report.ID, forwardBlockErrClass(err))
	}
	p.record(modEntry{Action: modrecords.ActionMute, Reason: t.reason, Until: t.untilDate})
	return true
}

// warn runs /warn with the reason "Reported message".
func (p *cardPress) warn() bool {
	if p.anonymous {
		markAnonymousActor(p.ctx)
	}
	res, err := warnsModule.warnAndPost(p.b, p.ctx, p.report.TargetID, settingsText(p.tr, "reports_reason"), "warn", warnSourceReport)
	if err != nil && !errors.Is(err, ext.EndGroups) {
		log.WithField("chat_id", p.chat.Id).Warnf("[Reports] warn of report %d: %s", p.report.ID, forwardBlockErrClass(err))
	}
	return res.Recorded
}

// history answers the presser, and nobody else, with the member's last 90 days.
func (p *cardPress) history() (string, bool) {
	counts, err := modrecords.CountStanding(p.callCtx, p.chat.Id, p.report.TargetID, time.Now().Add(-reportHistorySpan))
	if err != nil {
		log.Warnf("[Reports] the history of report %d was not read: %s", p.report.ID, escalationErrClass(err))
		return p.refuse("reports_history_failed")
	}
	return settingsText(p.tr, "reports_history", i18n.TranslationParams{
		"warns": counts[modrecords.ActionWarn], "mutes": counts[modrecords.ActionMute],
		"kicks": counts[modrecords.ActionKick], "bans": counts[modrecords.ActionBan],
	}), true
}
