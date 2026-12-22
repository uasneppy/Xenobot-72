package modules

import (
	"cmp"
	"context"
	"errors"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// Corrections of the AI spam filter (Phase 53): the buttons under the log post of a deletion (and
// on /history) and /spam. A button carries only the record's ID; the group, the member and the text
// are read from the stored record and its evidence.

const (
	spamCallbackNamespace = "spam"
	spamHandlerTimeout    = 10 * time.Second
	// modEvidenceLife is how long the text of an AI deletion is kept beside its record.
	modEvidenceLife = 7 * 24 * time.Hour
)

// What a button does.
const (
	spamNotSpam = "good"
	spamBan     = "ban"
	spamRight   = "right"
	spamRepost  = "repost"
)

var spamActions = []string{spamNotSpam, spamBan, spamRight, spamRepost}

// spamMarkGet reads a group's verdict on a fingerprint. A variable only so a test can fail or
// count it.
var spamMarkGet = spammarks.Get

// aispamMark is the group's mark on a text the filter is about to ask the provider about, "" for
// none. A mark that cannot be read is none: the provider is asked.
func aispamMark(ctx context.Context, chatID int64, fingerprint string) string {
	if fingerprint == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, modRecordTimeout)
	defer cancel()
	verdict, err := spamMarkGet(ctx, chatID, fingerprint)
	if err != nil {
		log.Warnf("[AISpam] the mark of chat %d could not be read: %s", chatID, escalationErrClass(err))
		return ""
	}
	return verdict
}

// aispamEvidenceText is what is kept of a deleted message: "[photo]" for a picture, else the text,
// then what it quoted from another chat, marked with ">". It is cut to the stored length.
func aispamEvidenceText(task aispamTask) string {
	if task.pictureID != "" {
		return "[photo]"
	}
	text := task.text
	if task.quotedExternal != "" {
		text = joinNonEmpty(text, "> "+strings.ReplaceAll(task.quotedExternal, "\n", "\n> "))
	}
	if runes := []rune(text); len(runes) > modevidence.MaxTextRunes {
		text = string(runes[:modevidence.MaxTextRunes-1]) + "…"
	}
	return text
}

func spamData(what string, recordID int64) string {
	return encodeCallbackData(spamCallbackNamespace, map[string]string{"a": what, "r": strconv.FormatInt(recordID, 10)})
}

// spamDecode reads a button's data: exactly a (an action) and r (a record ID in its canonical
// form). The data is not authenticated, so this authorizes nothing.
func spamDecode(data string) (what string, recordID int64, ok bool) {
	decoded, ok := decodeCallbackData(data, spamCallbackNamespace)
	if !ok || len(decoded.Fields) != 2 || !slices.Contains(spamActions, decoded.Fields["a"]) {
		return "", 0, false
	}
	recordID, err := strconv.ParseInt(decoded.Fields["r"], 10, 64)
	if err != nil || recordID <= 0 || strconv.FormatInt(recordID, 10) != decoded.Fields["r"] {
		return "", 0, false
	}
	return decoded.Fields["a"], recordID, true
}

// spamPostButtons are the buttons under the log post of an AI deletion.
func spamPostButtons(tr *i18n.Translator, recordID int64) *gotgbot.InlineKeyboardMarkup {
	return &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
		{Text: settingsText(tr, "spam_btn_not_spam"), CallbackData: spamData(spamNotSpam, recordID)},
		{Text: settingsText(tr, "spam_btn_ban"), CallbackData: spamData(spamBan, recordID)},
	}}}
}

// spamCorrectable reports whether a record is an AI deletion nobody decided on yet.
func spamCorrectable(r modrecords.Record) bool {
	return spamJudged(r) && r.CorrectedAt == nil
}

// spamJudged reports whether a record is a verdict of the AI spam filter, the only kind the buttons
// act on.
func spamJudged(r modrecords.Record) bool {
	return r.Source == modrecords.SourceAISpam && r.Action == modrecords.ActionDelete && r.ActorKind == modrecords.ActorAI
}

// correctionPress is one press of a spam| button.
type correctionPress struct {
	ctx      context.Context
	query    *gotgbot.CallbackQuery
	tr       *i18n.Translator // the presser's language
	recordID int64
}

func (moduleStruct) spamCallback(b *gotgbot.Bot, ctx *ext.Context) error {
	defer error_handling.RecoverFromPanic("spamCallback", "AISpam")
	query := ctx.CallbackQuery
	if query == nil {
		return ext.EndGroups
	}
	what, recordID, ok := spamDecode(query.Data)
	callCtx, cancel := context.WithTimeout(context.Background(), spamHandlerTimeout)
	defer cancel()
	press := correctionPress{ctx: callCtx, query: query, recordID: recordID}
	press.tr = i18n.MustNewTranslator(lang.GetUserLanguage(callCtx, query.From.Id))
	if !ok {
		what = "" // answered like every other refusal
	}
	spamCorrect(b, press, what)
	return ext.EndGroups
}

// spamCorrect does what a button asks and answers the press exactly once. what is "good" (not
// spam), "ban", "right" (a practice verdict was right) or "repost".
func spamCorrect(b *gotgbot.Bot, press correctionPress, what string) {
	text := settingsText(press.tr, "spam_unavailable")
	defer func() {
		opts := &gotgbot.AnswerCallbackQueryOpts{Text: text, ShowAlert: true}
		if _, err := b.AnswerCallbackQueryWithContext(press.ctx, press.query.Id, opts); err != nil {
			log.WithField("user_id", press.query.From.Id).Debugf("[AISpam] a button was not answered: %s", escalationErrClass(err))
		}
	}()
	if answer := spamApply(b, press, what); answer != "" {
		text = answer
	}
}

// spamApply checks a press in order (the record, the place, the presser's live rights, then the
// one conditional update) and acts on it. It returns what to tell the presser, "" for a refusal.
func spamApply(b *gotgbot.Bot, press correctionPress, what string) string {
	query := press.query
	if what == "" || query.Message == nil || query.From.Id <= 0 {
		return ""
	}
	rec, err := modrecords.Get(press.ctx, press.recordID)
	if err != nil || rec == nil || !spamJudged(*rec) || !spamPlace(press.ctx, query, rec.ChatID) {
		return ""
	}
	presser, err := lockdownLiveMemberContext(press.ctx, b, rec.ChatID, query.From.Id)
	if err != nil || staffIssuerSkipReason(presser) != "" {
		return ""
	}
	switch what {
	case spamRepost:
		return spamDoRepost(b, press, rec)
	case spamRight:
		if !rec.Practice {
			return ""
		}
	case spamBan:
		if rec.Practice || spamProtected(b, rec) {
			return ""
		}
	}

	won, current, err := modrecords.Correct(press.ctx, rec.ID, query.From.Id, time.Now())
	if err != nil || current == nil {
		return ""
	}
	if !won {
		_, name, _ := extraction.GetUserInfo(current.CorrectedBy)
		name = cmp.Or(plainName(name), strconv.FormatInt(current.CorrectedBy, 10))
		return settingsText(press.tr, "spam_decided", i18n.TranslationParams{"name": name})
	}
	if what == spamBan {
		return spamDoBan(b, press, rec, presser.IsAnonymous)
	}
	return spamDoMark(b, press, rec, what)
}

// spamPlace reports whether a press comes from where the buttons of the group's records are: its
// current log channel, or the presser's own private chat (/history).
func spamPlace(ctx context.Context, query *gotgbot.CallbackQuery, chatID int64) bool {
	chat := query.Message.GetChat()
	if chat.Type == "private" {
		return chat.Id == query.From.Id
	}
	settings, err := logchannels.LoadContext(ctx, chatID)
	return err == nil && settings != nil && settings.LogChannelID == chat.Id
}

// spamProtected reports a target /ban refuses.
func spamProtected(b *gotgbot.Bot, rec *modrecords.Record) bool {
	return rec.TargetIsChat || rec.TargetID <= 0 || rec.TargetID == b.Id || staffServiceUserIDs[rec.TargetID] ||
		chat_status.IsUserAdmin(b, rec.ChatID, rec.TargetID)
}

// spamDoMark remembers the text as good (not spam) or bad (the practice verdict was right). A text
// deleted for real and called good can then be reposted.
func spamDoMark(b *gotgbot.Bot, press correctionPress, rec *modrecords.Record, what string) string {
	verdict, answer := spammarks.VerdictGood, "spam_marked"
	if what == spamRight {
		verdict, answer = spammarks.VerdictBad, "spam_confirmed"
	}
	evidence, err := modevidence.Get(press.ctx, rec.ID)
	if err == nil && evidence != nil && evidence.Fingerprint != "" {
		err = spammarks.Set(press.ctx, rec.ChatID, evidence.Fingerprint, verdict, press.query.From.Id)
	}
	if err != nil {
		log.Warnf("[AISpam] record %d of chat %d was corrected but not marked: %s", rec.ID, rec.ChatID, escalationErrClass(err))
	}
	// Past its 7 days there is no text left to remember, and the presser is told.
	if err != nil || evidence == nil {
		answer = "spam_mark_failed"
	}
	repost := false
	if what == spamNotSpam && !rec.Practice && evidence != nil && evidence.MediaID == "" {
		if repost, err = modevidence.OfferRepost(press.ctx, rec.ID); err != nil {
			log.Warnf("[AISpam] record %d of chat %d cannot be reposted: %s", rec.ID, rec.ChatID, escalationErrClass(err))
		}
	}
	spamEditButtons(b, press, rec, repost)
	return settingsText(press.tr, answer)
}

// spamDoBan is the permanent ban of /ban, recorded as the presser's.
func spamDoBan(b *gotgbot.Bot, press correctionPress, rec *modrecords.Record, anonymous bool) string {
	spamEditButtons(b, press, rec, false)
	if _, err := b.BanChatMemberWithContext(press.ctx, rec.ChatID, rec.TargetID, nil); err != nil {
		log.Warnf("[AISpam] the ban of user %d in chat %d failed: %s", rec.TargetID, rec.ChatID, escalationErrClass(err))
		return settingsText(press.tr, "spam_ban_failed")
	}
	_, name, _ := extraction.GetUserInfo(rec.TargetID)
	entry := modEntry{
		Chat: modRecordChat(rec.ChatID), TargetID: rec.TargetID, TargetName: name,
		ActorKind: modrecords.ActorAdmin, Actor: &press.query.From,
		Action: modrecords.ActionBan, Source: modrecords.SourceCommand,
	}
	if anonymous {
		entry.ActorKind, entry.Actor = modrecords.ActorAnonAdmin, nil
	}
	recordModeration(b, entry)
	return settingsText(press.tr, "spam_banned")
}

// spamDoRepost puts a text called not spam back into its topic, once.
func spamDoRepost(b *gotgbot.Bot, press correctionPress, rec *modrecords.Record) string {
	evidence, err := modevidence.Get(press.ctx, rec.ID)
	if err != nil || evidence == nil {
		return ""
	}
	// The claim is one conditional update: it wins only after "Not spam" offered the repost.
	claimed, err := modevidence.ClaimRepost(press.ctx, rec.ID)
	if err != nil {
		return ""
	}
	if !claimed {
		if evidence.Repost == modevidence.RepostDone {
			return settingsText(press.tr, "spam_already_reposted")
		}
		return ""
	}

	// The group reads this, so it is in the group's language; the member's name is read live.
	groupTr := modLogTranslator(press.ctx, rec.ChatID)
	name := ""
	if member, err := lockdownLiveMemberContext(press.ctx, b, rec.ChatID, rec.TargetID); err == nil {
		name = plainName(member.User.FirstName)
	}
	name = cmp.Or(name, settingsText(groupTr, "spam_a_member"))
	text := settingsText(groupTr, "spam_wrote", i18n.TranslationParams{"name": html.EscapeString(name)}) +
		"\n" + html.EscapeString(evidence.Text)
	_, err = b.SendMessageWithContext(press.ctx, rec.ChatID, text, &gotgbot.SendMessageOpts{
		ParseMode: formatting.HTML, MessageThreadId: evidence.ThreadID,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	})
	if err != nil {
		log.Warnf("[AISpam] record %d of chat %d was not reposted: %s", rec.ID, rec.ChatID, escalationErrClass(err))
		// Only an answer from Telegram says nothing was sent; after a timeout the claim stays.
		var tgErr *gotgbot.TelegramError
		if errors.As(err, &tgErr) {
			if err := modevidence.ReleaseRepost(press.ctx, rec.ID); err != nil {
				log.Warnf("[AISpam] the repost of record %d was not released: %s", rec.ID, escalationErrClass(err))
			}
		}
		return settingsText(press.tr, "spam_repost_failed")
	}
	spamEditButtons(b, press, rec, false)
	return settingsText(press.tr, "spam_reposted")
}

// spamEditButtons takes the record's buttons off the pressed message and, with repost, puts Repost
// where the first of them was. Other buttons (the /history pager, other records) stay.
func spamEditButtons(b *gotgbot.Bot, press correctionPress, rec *modrecords.Record, repost bool) {
	var markup *gotgbot.InlineKeyboardMarkup
	switch msg := press.query.Message.(type) {
	case gotgbot.Message:
		markup = msg.ReplyMarkup
	case *gotgbot.Message:
		markup = msg.ReplyMarkup
	}
	if markup == nil {
		return
	}
	chat := press.query.Message.GetChat()
	label := ""
	if repost {
		if chat.Type == "private" {
			label = settingsText(press.tr, "spam_btn_repost") + " · " + recordDate(rec.CreatedAt, chatClock(press.ctx, rec.ChatID))
		} else {
			label = settingsText(modLogTranslator(press.ctx, rec.ChatID), "spam_btn_repost")
		}
	}
	rows := [][]gotgbot.InlineKeyboardButton{}
	for _, row := range markup.InlineKeyboard {
		var kept []gotgbot.InlineKeyboardButton
		for _, button := range row {
			if _, id, ok := spamDecode(button.CallbackData); !ok || id != rec.ID {
				kept = append(kept, button)
			} else if label != "" {
				kept = append(kept, gotgbot.InlineKeyboardButton{Text: label, CallbackData: spamData(spamRepost, rec.ID)})
				label = ""
			}
		}
		if len(kept) > 0 {
			rows = append(rows, kept)
		}
	}
	_, _, err := b.EditMessageReplyMarkupWithContext(press.ctx, &gotgbot.EditMessageReplyMarkupOpts{
		ChatId: chat.Id, MessageId: press.query.Message.GetMessageId(),
		ReplyMarkup: gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows},
	})
	if err != nil {
		log.Debugf("[AISpam] the buttons of record %d were not edited: %s", rec.ID, escalationErrClass(err))
	}
}

// spamAnon is the re-entry of /spam after an anonymous admin's proof tap.
func spamAnon(b *gotgbot.Bot, ctx *ext.Context) error {
	c, err := helpers.BuildCommandContext(b, ctx)
	if err != nil {
		return ext.EndGroups
	}
	return aispamModule.spam(c)
}

// spam answers /spam in reply to a message the filter missed: the message (its whole album) is
// deleted, recorded as the admin's and, when long enough, marked bad. The group hears only a
// refusal.
func (moduleStruct) spam(c *helpers.CommandContext) error {
	reply := extraction.ReplyTarget(c.Msg)
	if reply == nil || reply.GetSender() == nil {
		spamReply(c, "spam_usage")
		return ext.EndGroups
	}
	sender := reply.GetSender()
	targetID, isChat, name := sender.Id(), sender.Chat != nil, sender.FirstName()
	switch {
	case targetID == c.Bot.Id:
		spamReply(c, "common_cannot_target_self")
		return ext.EndGroups
	case reply.IsAutomaticForward || targetID == c.Chat.Id:
		// The linked channel and an anonymous admin speak with the admins' authority.
		spamReply(c, "common_cannot_target_admin")
		return ext.EndGroups
	case !isChat && staffServiceUserIDs[targetID]:
		spamReply(c, "spam_cannot_target")
		return ext.EndGroups
	case !isChat:
		member, err := lockdownLiveMember(c.Bot, c.Chat.Id, targetID)
		if err != nil {
			log.Warnf("[AISpam] live check of user %d in chat %d failed: %s", targetID, c.Chat.Id, escalationErrClass(err))
			spamReply(c, "lockdown_check_failed")
			return ext.EndGroups
		}
		if member.Status == gotgbot.ChatMemberStatusCreator || member.Status == gotgbot.ChatMemberStatusAdministrator {
			spamReply(c, "common_cannot_target_admin")
			return ext.EndGroups
		}
	}

	removed := aispamRemove(aispamTask{
		bot: c.Bot, chatID: c.Chat.Id, messageID: reply.MessageId, userID: targetID, itemKey: raidAIItemKey(reply),
	})
	if !removed.confirmed {
		spamReply(c, "spam_delete_failed")
		return ext.EndGroups
	}
	if fingerprint := spamFingerprint(moderationViewOf(reply)); fingerprint != "" {
		ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
		defer cancel()
		if err := spammarks.Set(ctx, c.Chat.Id, fingerprint, spammarks.VerdictBad, c.User.Id); err != nil {
			log.Warnf("[AISpam] a text of chat %d was not marked: %s", c.Chat.Id, escalationErrClass(err))
		}
	}
	if removed.first {
		recordModeration(c.Bot, byAdmin(c.Ctx, c.User, modEntry{
			Chat: c.Chat, TargetID: targetID, TargetIsChat: isChat, TargetName: name,
			Action: modrecords.ActionDelete, Source: modrecords.SourceAISpam, MessageID: reply.MessageId,
		}))
	}
	return ext.EndGroups
}

func spamReply(c *helpers.CommandContext, key string) {
	if _, err := c.Msg.Reply(c.Bot, settingsText(c.Tr, key), formatting.Shtml()); err != nil {
		log.WithField("chat_id", c.Chat.Id).Debugf("[AISpam] the answer could not be sent: %s", escalationErrClass(err))
	}
}
