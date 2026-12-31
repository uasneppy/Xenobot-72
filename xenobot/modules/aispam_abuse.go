package modules

import (
	"cmp"
	"context"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// Abuse alerts: with the switch of the AI spam page on, the filter's own request also asks whether a
// message threatens or harasses a person. A sure answer is told to the admins in the log channel. The
// bot deletes, punishes and answers nothing for it, and it is no spam verdict: no button marks a text,
// and no spam count, review list or raid counter holds it. A button acts as the admin who presses it.

const (
	// aispamAbuseBar is the lowest probability of harassment or a threat that the admins are told of.
	// Chosen by the author, not measured.
	aispamAbuseBar = 0.85
	// aispamAbusePerDay is how many alerts a group gets in a day of its own clock, and
	// aispamAbusePerMember how long one member is told of once. Chosen by the author, not measured.
	aispamAbusePerDay    = 10
	aispamAbusePerMember = 10 * time.Minute
	abuseMuteFor         = time.Hour

	abuseCallbackNamespace = "abuse"
	abuseDelete            = "delete"
	abuseMute              = "mute"
	abuseBoth              = "both" // mute, then delete
	abuseFine              = "fine"
)

// aispamAbuseOn reports whether the chat's messages are also asked about abuse: the switch is on, the
// filter is on or in practice, and a log channel takes the alert. What cannot be read is off.
func aispamAbuseOn(ctx context.Context, chatID int64) bool {
	ctx, cancel := context.WithTimeout(ctx, raidSettingsTimeout)
	defer cancel()
	settings, err := aispamSettingsRead(ctx, chatID)
	if err != nil {
		log.Warnf("[AISpam] settings of chat %d could not be read: %s", chatID, escalationErrClass(err))
		return false
	}
	return settings.AbuseAlerts && settings.Mode() != aispam.ModeOff && aispamPracticeLog(ctx, chatID)
}

// aispamAbuse tells the admins of a message the verdict took for abuse of a person, once for the
// message or album and within the group's and the member's limits.
func aispamAbuse(ctx context.Context, task aispamTask, verdict *aispamVerdict) {
	if !task.askAbuse || verdict.Abuse == "" || verdict.AbuseProbability < aispamAbuseBar || ctx.Err() != nil ||
		!aispamAbuseClaim(ctx, task) {
		return
	}
	if group, album := strings.CutPrefix(task.itemKey, "g:"); album {
		modAlbumKeepItem(task.chatID, task.messageID, group) // for Delete, which takes the whole album
	}
	entry := modEntry{
		Chat: &task.chat, TargetID: task.userID, TargetName: task.user.FirstName, ActorKind: modrecords.ActorAI,
		Action: modrecords.ActionDelete, Source: modrecords.SourceAbuseAlert, Practice: true,
		MessageID: task.messageID, Category: verdict.Abuse,
		Certainty: aispamCertainty(verdict.AbuseProbability, aispamAbuseBar),
	}
	if task.spokenUniqueID != "" {
		entry.Details = []logLine{{"log_l_text", "log_w_spoken"}}
	}
	if reply := task.replied; reply.messageID != 0 {
		entry.Details = append(entry.Details, logLine{"log_l_replies_to", messageLinkValue(&task.chat, reply.messageID)})
	}
	// A text its author took back, or had forgotten, since it was sent is not kept or shown.
	if !aispamForgotten(ctx, task) {
		entry.Evidence = &modevidence.Evidence{
			// A clip's words are labelled, and its ID keeps them from being reposted or learnt from.
			Text: spamCut(task.shownText(), modevidence.MaxTextRunes), MediaID: task.spokenUniqueID, ThreadID: task.threadID,
			Language: aispamTruncate(task.messageLanguage, 16),
		}
	}
	recordModeration(task.bot, entry)
}

// aispamForgotten reports a message taken back with /aiforget or its author's /forgetme. Marks that
// cannot be read count as set.
func aispamForgotten(ctx context.Context, task aispamTask) bool {
	client := chatRedisClient()
	if client == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	forgotten, err := chatLineForgotten(ctx, client, chatForgetMarks(task.chatID,
		chatHistoryEntry{UserID: task.userID, MessageID: task.messageID}), task.sentAt)
	return forgotten || err != nil
}

// aispamAbuseScript takes one alert for an item and a member: none when the item was told, the member
// was told of within ARGV[2] or the day's ARGV[3] are spent, and nothing is spent then.
var aispamAbuseScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 1 or redis.call('EXISTS', KEYS[2]) == 1 then return 0 end
if tonumber(redis.call('GET', KEYS[3]) or '0') >= tonumber(ARGV[3]) then return 0 end
redis.call('SET', KEYS[1], 1, 'EX', ARGV[1])
redis.call('SET', KEYS[2], 1, 'EX', ARGV[2])
redis.call('INCR', KEYS[3])
redis.call('EXPIRE', KEYS[3], ARGV[4])
return 1`)

// aispamAbuseClaim takes one alert. Without Redis nobody is told: nothing could keep count.
func aispamAbuseClaim(ctx context.Context, task aispamTask) bool {
	client := modRedisClient()
	if client == nil {
		return false
	}
	day := raidNow().In(chatClock(ctx, task.chatID)).Format("20060102")
	ctx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
	defer cancel()
	prefix := "xenobot:aispam:abuse:{" + strconv.FormatInt(task.chatID, 10) + "}:"
	took, err := aispamAbuseScript.Run(ctx, client, []string{
		prefix + "i:" + task.itemKey, prefix + "u:" + strconv.FormatInt(task.userID, 10), prefix + "d:" + day,
	}, int(modStateTTL/time.Second), int(aispamAbusePerMember/time.Second), aispamAbusePerDay,
		int(aispamDoubtDayLife/time.Second)).Int()
	return err == nil && took == 1
}

// messageLinkValue is the "View message" link as a value of a log line.
func messageLinkValue(chat *gotgbot.Chat, messageID int64) string {
	return `<a href="` + html.EscapeString(chat_status.GetMessageLinkFromMessageId(chat, messageID)) + `">#` +
		strconv.FormatInt(messageID, 10) + `</a>`
}

// abusePost is the log post of an alert.
func abusePost(v logView, e modEntry, id int64) logPost {
	post := logPost{
		Icon: "🚨", Tag: "log_t_abuse", Body: logWord(v.Tr, "modlog_abuse", nil),
		IDs: []int64{e.TargetID}, Tags: []string{"AUTO"},
		Link: chat_status.GetMessageLinkFromMessageId(e.Chat, e.MessageID),
	}
	add := func(key, value string) { post.Lines = append(post.Lines, logLine{key, value}) }
	add("log_l_from", logNamed(e.TargetID, e.TargetName, e.targetUsername))
	add("log_l_verdict", html.EscapeString(aispamVerdictWords(v.Tr, e.Category, e.Certainty)))
	for _, detail := range e.Details {
		if strings.HasPrefix(detail.Value, "log_") {
			detail.Value = html.EscapeString(v.word(detail.Value))
		}
		add(detail.Key, detail.Value)
	}
	if id > 0 {
		add("log_l_record", "#"+strconv.FormatInt(id, 10))
	}
	if e.Evidence != nil {
		post.Evidence = e.Evidence.Text
	}
	return post
}

func abuseData(what string, recordID int64) string {
	return encodeCallbackData(abuseCallbackNamespace, map[string]string{"a": what, "r": strconv.FormatInt(recordID, 10)})
}

// abuseDecode reads a button's data: exactly a (an action) and r (a record ID in its canonical form).
// The data is not authenticated, so this authorizes nothing.
func abuseDecode(data string) (what string, recordID int64, ok bool) {
	decoded, ok := decodeCallbackData(data, abuseCallbackNamespace)
	if !ok || len(decoded.Fields) != 2 {
		return "", 0, false
	}
	switch decoded.Fields["a"] {
	case abuseDelete, abuseMute, abuseBoth, abuseFine:
	default:
		return "", 0, false
	}
	recordID, err := strconv.ParseInt(decoded.Fields["r"], 10, 64)
	if err != nil || recordID <= 0 || strconv.FormatInt(recordID, 10) != decoded.Fields["r"] {
		return "", 0, false
	}
	return decoded.Fields["a"], recordID, true
}

func abuseButtons(tr *i18n.Translator, recordID int64) *gotgbot.InlineKeyboardMarkup {
	button := func(key, what string) gotgbot.InlineKeyboardButton {
		return gotgbot.InlineKeyboardButton{Text: settingsText(tr, key), CallbackData: abuseData(what, recordID)}
	}
	return &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
		{button("abuse_btn_delete", abuseDelete), button("abuse_btn_mute", abuseMute)},
		{button("abuse_btn_both", abuseBoth)},
		{button("spam_btn_fine", abuseFine)},
	}}
}

// abuseCallback answers one press of an abuse| button exactly once.
func (moduleStruct) abuseCallback(b *gotgbot.Bot, ctx *ext.Context) error {
	defer error_handling.RecoverFromPanic("abuseCallback", "AISpam")
	query := ctx.CallbackQuery
	if query == nil {
		return ext.EndGroups
	}
	what, recordID, ok := abuseDecode(query.Data)
	callCtx, cancel := context.WithTimeout(context.Background(), spamHandlerTimeout)
	defer cancel()
	press := correctionPress{ctx: callCtx, query: query, recordID: recordID}
	press.tr = i18n.MustNewTranslator(lang.GetUserLanguage(callCtx, query.From.Id))
	text := settingsText(press.tr, "spam_unavailable")
	if ok {
		if answer := abuseApply(b, &press, what); answer != "" {
			text = answer
		}
	}
	if _, err := b.AnswerCallbackQueryWithContext(callCtx, query.Id, &gotgbot.AnswerCallbackQueryOpts{Text: text, ShowAlert: true}); err != nil {
		log.WithField("user_id", query.From.Id).Debugf("[AISpam] a button was not answered: %s", escalationErrClass(err))
	}
	return ext.EndGroups
}

// abuseApply checks a press in order (the record, the log channel, the presser's live rights, the
// target for a mute), takes the record for the presser with one conditional update, does what was
// asked and gives the record back when that did not happen. "" is a refusal with no words of its own.
func abuseApply(b *gotgbot.Bot, press *correctionPress, what string) string {
	query := press.query
	if query.Message == nil || query.From.Id <= 0 || query.Message.GetChat().Type == "private" {
		return ""
	}
	rec, err := modrecords.Get(press.ctx, press.recordID)
	if err != nil || rec == nil || rec.Source != modrecords.SourceAbuseAlert || !spamPlace(press.ctx, query, rec.ChatID) {
		return ""
	}
	presser, err := lockdownLivePresserContext(press.ctx, b, rec.ChatID, query.From.Id)
	if err != nil {
		return ""
	}
	if refusal, ok := abuseRightRefusal(press, presser, what); !ok {
		return refusal
	}
	if what == abuseMute {
		if refusal := abuseMuteRefusal(b, press, rec); refusal != "" {
			return refusal
		}
	}

	at := time.Now().UTC().Truncate(time.Microsecond)
	won, current, err := modrecords.Correct(press.ctx, rec.ID, query.From.Id, at)
	if err != nil || current == nil {
		return ""
	}
	if !won {
		return spamDecided(b, press, current)
	}
	answer, done := abuseDo(b, press, rec, what, presser.IsAnonymous)
	if done == "" {
		ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
		defer cancel()
		if err := modrecords.Uncorrect(ctx, rec.ID, query.From.Id, at); err != nil {
			log.Warnf("[AISpam] the decision on record %d was not given back: %s", rec.ID, escalationErrClass(err))
		}
		return answer
	}
	abuseEditPost(b, press, rec, done, presser.IsAnonymous)
	return answer
}

// abuseRightRefusal reports whether the presser holds what the button needs: the right to delete
// messages, to restrict members, both of them, or either of them for Fine. Without it, refusal says why.
func abuseRightRefusal(press *correctionPress, presser gotgbot.MergedChatMember, what string) (refusal string, ok bool) {
	mayMute, mayDelete := staffIssuerSkipReason(presser) == "", memberMayDelete(presser)
	switch {
	case (what == abuseDelete || what == abuseBoth) && !mayDelete:
		return settingsText(press.tr, "chat_status_delete_button_error"), false
	case (what == abuseMute || what == abuseBoth) && !mayMute:
		return settingsText(press.tr, "chat_status_restrict_button_error"), false
	case what == abuseFine && !mayMute && !mayDelete:
		return "", false
	}
	return "", true
}

// abuseMuteRefusal reads the target live, since a post outlives a promotion: the bot, the Telegram
// service accounts and administrators are never muted, nor anyone who left. A member somebody muted
// for longer than the button would is left as they are, because a new restriction replaces the old.
func abuseMuteRefusal(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record) string {
	if rec.TargetID <= 0 || rec.TargetID == b.Id || staffServiceUserIDs[rec.TargetID] {
		return settingsText(press.tr, "common_cannot_target_admin")
	}
	member, err := lockdownLiveMemberContext(press.ctx, b, rec.ChatID, rec.TargetID)
	if err != nil {
		return settingsText(press.tr, "common_member_check_failed")
	}
	switch {
	case member.Status == gotgbot.ChatMemberStatusCreator || member.Status == gotgbot.ChatMemberStatusAdministrator:
		return settingsText(press.tr, "common_cannot_target_admin")
	case member.Status == gotgbot.ChatMemberStatusKicked || member.Status == gotgbot.ChatMemberStatusLeft ||
		member.Status == gotgbot.ChatMemberStatusRestricted && !member.IsMember:
		return settingsText(press.tr, "common_user_not_in_chat")
	case member.Status == gotgbot.ChatMemberStatusRestricted && !member.CanSendMessages &&
		(member.UntilDate == 0 || member.UntilDate > punishNow().Add(abuseMuteFor).Unix()):
		return settingsText(press.tr, "abuse_already_muted")
	}
	return ""
}

// abuseDo does what the button asks as the presser's action. done is the locale key of the line the post
// gets, "" when nothing happened.
func abuseDo(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, what string, anonymous bool) (answer, done string) {
	switch what {
	case abuseDelete:
		answer, ok := abuseDoDelete(b, press, rec, anonymous)
		if !ok {
			return answer, ""
		}
		return answer, "abuse_done_delete"
	case abuseMute:
		answer, ok := abuseDoMute(b, press, rec, anonymous)
		if !ok {
			return answer, ""
		}
		return answer, "abuse_done_mute"
	case abuseBoth:
		return abuseDoBoth(b, press, rec, anonymous)
	}
	return settingsText(press.tr, "abuse_dismissed"), "abuse_done_fine"
}

// abuseDoBoth mutes, then deletes. A target the mute refuses does not stop the deletion. Either success
// decides the alert, and the answer and the post say which of the two happened.
func abuseDoBoth(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, anonymous bool) (answer, done string) {
	mute, muted := abuseMuteRefusal(b, press, rec), false
	if mute == "" {
		mute, muted = abuseDoMute(b, press, rec, anonymous)
	}
	remove, removed := abuseDoDelete(b, press, rec, anonymous)
	switch {
	case muted && removed:
		return settingsText(press.tr, "abuse_answer_both"), "abuse_done_both"
	case muted:
		return settingsText(press.tr, "abuse_answer_mute_only"), "abuse_done_mute_only"
	case removed:
		return settingsText(press.tr, "abuse_answer_delete_only"), "abuse_done_delete_only"
	}
	// Neither: the mute's reason, which names what stands in the way of the member.
	return cmp.Or(mute, remove), ""
}

// abuseDoDelete deletes the message and records that as the presser's. ok is false when this press
// deleted nothing.
func abuseDoDelete(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, anonymous bool) (answer string, ok bool) {
	if rec.MessageID == 0 { // the group became a supergroup since (modrecords.Rekey)
		return settingsText(press.tr, "spam_doubt_not_deleted"), false
	}
	removed := reportRemove(b, rec.ChatID, rec.TargetID, rec.MessageID)
	switch {
	case removed.err != nil:
		log.Warnf("[AISpam] the message of record %d in chat %d was not deleted: %s", rec.ID, rec.ChatID, escalationErrClass(removed.err))
		return settingsText(press.tr, "spam_doubt_not_deleted"), false
	case !removed.confirmed:
		return settingsText(press.tr, "reports_not_deleted"), false
	}
	if removed.first {
		entry := spamPresserEntry(press, rec, modrecords.ActionDelete, anonymous)
		entry.MessageID = rec.MessageID
		recordModeration(b, entry)
	}
	return settingsText(press.tr, "spam_doubt_gone"), true
}

// abuseDoMute mutes the member for an hour and records that as the presser's.
func abuseDoMute(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, anonymous bool) (answer string, ok bool) {
	until, err := applyTimedPunishment(b, rec.ChatID, rec.TargetID, "tmute", int(abuseMuteFor/time.Second))
	if err != nil {
		log.Warnf("[AISpam] user %d was not muted in chat %d: %s", rec.TargetID, rec.ChatID, escalationErrClass(err))
		return settingsText(press.tr, "reports_action_failed"), false
	}
	entry := spamPresserEntry(press, rec, modrecords.ActionMute, anonymous)
	entry.Until = until
	recordModeration(b, entry)
	return settingsText(press.tr, "reports_success_mute"), true
}

// abuseEditPost adds who decided to the pressed post and takes its buttons off. An anonymous admin
// stays "an admin". The line goes at the end, so the post's formatting keeps its places.
func abuseEditPost(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, done string, anonymous bool) {
	var post *gotgbot.Message
	switch msg := press.query.Message.(type) {
	case gotgbot.Message:
		post = &msg
	case *gotgbot.Message:
		post = msg
	}
	if post == nil || post.Text == "" {
		return
	}
	tr := modLogTranslator(press.ctx, rec.ChatID)
	name := plainName(press.query.From.FirstName)
	if anonymous || name == "" {
		name = settingsText(tr, "eventmsg_admin_anon")
	}
	_, _, err := b.EditMessageTextWithContext(press.ctx, &gotgbot.EditMessageTextOpts{
		ChatId: post.Chat.Id, MessageId: post.MessageId,
		Text:               post.Text + "\n\n" + settingsText(tr, done, i18n.TranslationParams{"name": name}),
		Entities:           post.Entities,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		ReplyMarkup:        gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{}},
	})
	if err != nil && !isMessageNotModified(err) {
		log.Debugf("[AISpam] the post of record %d was not edited: %s", rec.ID, escalationErrClass(err))
	}
}
