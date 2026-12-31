package modules

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/rules"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/db/warns"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lookalike"
)

const (
	// aispamHandlerGroup sits after the users tracker (-1), so parent chat and
	// user rows exist, and before antiflood (4), so model calls are not spent
	// on floods that are about to be punished.
	aispamHandlerGroup = 3

	aispamQueueCapacity = 256
	aispamWorkerCount   = 4

	aispamBreakerFailures = 5

	aispamHistoryTexts         = 5
	aispamHistoryMaxTimestamps = 200
	aispamHistoryTextLen       = 400

	aispamMaxTitleLen   = jev.MaxTitleRunes
	aispamMaxMessageLen = jev.MaxMessageRunes
	// aispamMaxMirrorLen is how much of a text and of a quote the operator's copy holds, so both fit
	// one message.
	aispamMaxMirrorLen = 1000

	aispamDescriptionMaxChats = 5000
	aispamBreakerMaxChats     = 10000
)

// Test-tunable so a breaker cooldown does not have to be waited out.
var (
	aispamBreakerCooldown = 5 * time.Minute
	aispamDescriptionTTL  = 10 * time.Minute
	// aispamHistoryWindow bounds the counted window and the key lifetime alike.
	aispamHistoryWindow = time.Hour
)

var (
	aispamChecked atomic.Int64
	aispamDeleted atomic.Int64
	aispamKept    atomic.Int64
	aispamShed    atomic.Int64
	aispamFailed  atomic.Int64
)

// GetAISpamStats reports the AI spam filter's counters. checked counts the
// checks that produced a verdict; shed and failed count the ones that did not.
func GetAISpamStats() (checked, deleted, kept, shed, failed int64) {
	return aispamChecked.Load(), aispamDeleted.Load(), aispamKept.Load(), aispamShed.Load(), aispamFailed.Load()
}

var aispamModule = moduleStruct{
	moduleName:   "AISpam",
	handlerGroup: aispamHandlerGroup,
}

// spamDesc is /spam: administrators who may restrict members, by a live check that sends an
// anonymous admin the proof prompt.
var spamDesc = helpers.CommandDescriptor{
	Name:        "spam",
	Disableable: true,
	RequiredChecks: []helpers.CheckFunc{
		helpers.CheckDisabled("spam"), helpers.RequireGroup(), requireLockdownAuthority(true),
	},
}

var aispamDesc = helpers.CommandDescriptor{
	Name:        "aispam",
	Group:       aispamModule.handlerGroup,
	Disableable: true,
	RequiredChecks: []helpers.CheckFunc{
		helpers.CheckDisabled("aispam"),
		helpers.RequireGroup(),
		helpers.RequireUserAdmin(),
	},
}

// aispamTask carries the cheap facts gathered on the update path. Everything
// that costs a database or network read is resolved by the worker instead.
type aispamTask struct {
	bot       *gotgbot.Bot
	chat      gotgbot.Chat
	itemKey   string
	chatID    int64
	messageID int64
	userID    int64
	userName  string
	user      gotgbot.User
	threadID  int64
	text      string
	// replied is the message this one replies to, sent along as context (aispamRepliedTo).
	replied aispamReplied
	// quotedExternal is moderationView.QuotedExternal, "" for no quote from another chat.
	quotedExternal string
	linkDomains    []string
	isForward      bool
	isReply        bool
	title          string
	language       string
	// hold is the hand-off to the ambient room capture of the same message (Phase 46 review WR-01): released
	// when the check keeps the message or fails, dropped otherwise. Nil for a task nothing waits on.
	hold *moderationHold
	// edited marks an edit, which does not count as another message of its sender.
	edited bool
	// sentAt is the message's date, for the forget marks.
	sentAt int64
	// askAbuse has the request also ask about abuse of a person (aispam_abuse.go).
	askAbuse bool
	// fingerprint is spamFingerprint of the message, "" for one too short to be marked.
	fingerprint string
	// repeatOn says the repeat rule was on: it may delete and report this message first.
	repeatOn bool
	// pictureID is set for a deletion of the picture check: the picture's unique ID.
	pictureID string
	// spoken marks a check of a clip (aispam_voice.go): caption is what the member typed, text holds
	// what was said too, and spokenUniqueID is the clip's once it was written down.
	spoken                  bool
	caption, spokenUniqueID string
	// view is everything the message was judged by, the link targets its text does not show included.
	view moderationView
	// noCall marks a check that only a mark can decide: the provider's breaker was open, or the group
	// asks to leave the message unchecked.
	noCall bool
	// markOnly marks a check of the group's mark where the filter itself is not on (markedTextTask): it
	// leaves nothing behind but the deletion, neither in the sender's history nor in the raid counter.
	markOnly bool
	// marked says the group's mark decided and not the provider.
	marked bool
	// isChat marks a sender that is a channel posting as itself.
	isChat bool
	// messageLanguage is the language the verdict gave the text, "" without a verdict; category and
	// certainty are its kind of spam and how sure it was, as the record keeps them.
	messageLanguage     string
	category, certainty string
	// practice marks a check queued in practice mode: it records and posts, and changes nothing.
	practice bool
	// risky is aispamRisky of the message.
	risky bool
	// taken is set once another rule acts on the message in its own update (updateTakenFlag).
	taken *atomic.Bool
	// raid is the raid check's candidate that this check's one request serves, nil for none.
	raid *raidAIJob
}

// state is what the provider is sent of the message (jev.StateOf, which scripts/aieval shares).
func (t aispamTask) state(recent []string, lastHour int) aispamState {
	return jev.StateOf(jev.Facts{
		Title:       t.title,
		Description: aispamChatDescription(t.bot, t.chatID),
		Rules:       rules.GetChatRulesInfo(t.chatID).Rules,
		Language:    t.language,

		FirstSeenDaysAgo: aispamFirstSeenDaysAgo(t.userID),
		MessagesLastHour: lastHour,
		WarnCount:        aispamWarnCount(t.userID, t.chatID),

		Text:                t.text,
		RepliedTo:           t.repliedText(),
		Examples:            t.examples(),
		QuotedExternal:      t.quotedExternal,
		LinkDomains:         t.linkDomains,
		IsForward:           t.isForward,
		IsReply:             t.isReply,
		HasDisguisedLetters: aispamDisguised(t.view),
		RecentFromSender:    recent,
		AskAbuse:            t.askAbuse,
	})
}

// checkAISpam is the group 3 watcher. Every message is either carved out here,
// before anything is enqueued, or handed to the worker pool. It always returns
// ContinueGroups: AI moderation is never allowed to consume an update.
func (m moduleStruct) checkAISpam(b *gotgbot.Bot, ctx *ext.Context) error {
	if queueAISpamClip(b, ctx) {
		return ext.ContinueGroups
	}
	// A practice candidate of the raid check that is not queued here is judged by the raid path,
	// as with the filter off.
	candidate := takeRaidCandidate(ctx)
	if !queueAISpam(b, ctx, candidate) && candidate != nil {
		raidAIEnqueue(*candidate)
	}
	return ext.ContinueGroups
}

// queueAISpam hands the message of the update to the worker pool and reports whether it did.
func queueAISpam(b *gotgbot.Bot, ctx *ext.Context, candidate *raidAIJob) bool {
	chat := ctx.EffectiveChat
	msg := ctx.EffectiveMessage
	user := ctx.EffectiveUser
	if modStaleEdit(ctx) {
		return false
	}
	text := aispamMessageText(msg)
	view := moderationViewOf(msg)
	quoted := view.QuotedExternal
	mode := aispam.ModeOff
	if aispamConfigured() && aispamEligible(b.Username, chat, msg, ctx.EffectiveSender, user, joinNonEmpty(text, quoted)) {
		mode = aispamModeNow(context.Background(), chat.Id)
	}
	if mode == aispam.ModeOff {
		// /spam works without the filter: what an admin marked still goes.
		if task, ok := markedTextTask(b, ctx, text, view); ok {
			aispamEnqueueHeld(ctx, task)
		}
		return false
	}
	// Without the right to delete, a check would cost money and change nothing.
	if mode == aispam.ModeOn && aispamRightMissing(b, chat.Id) {
		return false
	}
	// A paused provider leaves only the group's own marks, which need no call.
	paused, fingerprint := aispamBreakerPaused(chat.Id), spamFingerprint(view)
	if paused && fingerprint == "" {
		return false
	}
	if aispamCarvedOut(b, ctx, chat.Id, user.Id) {
		return false
	}
	// A message the newcomer rules are about to delete is not judged and not counted as sent.
	if newcomerWillRemove(b, ctx) {
		return false
	}
	// A message the group asks to leave unchecked still meets the group's marks, which cost nothing.
	// Only one marked as spam is queued, to be deleted with no provider call and recorded like any
	// other deletion. Any other leaves nothing behind: it is not counted, not remembered for the
	// sender's history, and the room memory has no verdict to wait for.
	skipped := aispamSkips(ctx, user.Id)
	if skipped && aispamMark(context.Background(), chat.Id, fingerprint) != spammarks.VerdictBad {
		return false
	}

	// The hash covers the parts the lists judge and the exact text sent, so an edit that changes
	// neither (a link preview) costs no provider call.
	seen := modViewSeen(chat.Id, msg.MessageId, view.Hash(text))
	if seen && modIsEdit(ctx) {
		return false
	}

	task := aispamTaskOf(b, ctx, *user, text, view, fingerprint)
	task.noCall = paused || skipped
	task.practice = mode == aispam.ModePractice
	task.raid = candidate
	if aispamEnqueueHeld(ctx, task) {
		return true
	}
	modViewForget(chat.Id, msg.MessageId)
	return false
}

// aispamTaskOf is the check of the update's message, sent by user.
func aispamTaskOf(b *gotgbot.Bot, ctx *ext.Context, user gotgbot.User, text string, view moderationView, fingerprint string) aispamTask {
	chat, msg := ctx.EffectiveChat, ctx.EffectiveMessage
	domains := aispamViewDomains(msg, text, view.QuotedExternal)
	var threadID int64
	if msg.IsTopicMessage {
		threadID = msg.MessageThreadId
	}
	return aispamTask{
		bot:            b,
		chat:           *chat,
		itemKey:        raidAIItemKey(msg),
		chatID:         chat.Id,
		messageID:      msg.MessageId,
		sentAt:         msg.Date,
		userID:         user.Id,
		userName:       formatting.GetFullName(user.FirstName, user.LastName),
		user:           user,
		threadID:       threadID,
		text:           text,
		quotedExternal: view.QuotedExternal,
		replied:        aispamRepliedTo(b, msg),
		linkDomains:    domains,
		isForward:      msg.ForwardOrigin != nil,
		isReply:        extraction.ReplyTarget(msg) != nil,
		title:          chat.Title,
		language:       lang.GetLanguage(ctx),
		edited:         modIsEdit(ctx),
		fingerprint:    fingerprint,
		view:           view,
		risky:          aispamRisky(msg),
		taken:          updateTakenFlag(ctx),
		repeatOn:       newcomerSettingsOf(ctx, chat.Id).RepeatAction != newcomers.RepeatOff,
	}
}

// aispamEnqueueHeld queues a check and reports whether it did.
//
// The check runs long after this update: the ambient room capture of the same message waits on the hold for
// the verdict, so a message the verdict deletes never reaches the memory provider (Phase 46 review WR-01).
// A practice deletes nothing, so nothing waits on it.
func aispamEnqueueHeld(ctx *ext.Context, task aispamTask) bool {
	if !task.practice {
		task.hold = newModerationHold()
	}
	if !aispamEnqueue(task) {
		return false
	}
	setUpdateModerationHold(ctx, task.hold)
	return true
}

// typedText is the text the member typed: for a clip its caption, never what was said in it.
func (t aispamTask) typedText() string {
	if t.spoken {
		return t.caption
	}
	return t.text
}

// aispamEligible reports whether the update is even a candidate: a group message
// from a real user with something to read, its own text or a quote from another
// chat. Channel posts, anonymous admins, bots, media with neither and this bot's
// own commands are not conversation the model can judge.
func aispamEligible(botUsername string, chat *gotgbot.Chat, msg *gotgbot.Message, sender *gotgbot.Sender, user *gotgbot.User, content string) bool {
	if chat == nil || msg == nil || sender == nil {
		return false
	}
	if chat.Type != "group" && chat.Type != "supergroup" {
		return false
	}
	if !sender.IsUser() || sender.IsAnonymousAdmin() || sender.IsAnonymousChannel() || sender.IsLinkedChannel() {
		return false
	}
	if user == nil || user.IsBot {
		return false
	}
	return content != "" && !aispamIsOwnCommand(botUsername, msg)
}

// aispamIsOwnCommand reports a message that is one of this bot's own commands and nothing else: what
// follows a command is judged. Only a text can be one; a poll or a checklist that looks like one is
// judged.
func aispamIsOwnCommand(botUsername string, msg *gotgbot.Message) bool {
	return msg.Poll == nil && msg.Checklist == nil && aispamIsCommandForBot(aispamMessageText(msg), botUsername) &&
		commandIsBare(msg)
}

// aispamIsCommandForBot reports whether the message is one of this bot's own
// commands: a bare /command, or /command@thisbot, whose name this bot registers. A
// slash-prefixed message aimed at another bot, or naming no command of this bot
// (`/x scam link`), is not ours, and is still judged (LKR-03).
func aispamIsCommandForBot(text, botUsername string) bool {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false
	}

	name, addressedTo, addressed := strings.Cut(fields[0], "@")
	if len(name) < 2 || name[0] != '/' {
		return false
	}
	if !helpers.IsBotCommand(name[1:]) {
		return false
	}
	if !addressed {
		return true
	}
	return botUsername != "" && strings.EqualFold(addressedTo, botUsername)
}

// aispamSkipMemoKey keeps one update's answer of aispamSkips, which the raid text check and the
// filter share.
const aispamSkipMemoKey = "aispam.skips"

// aispamSkips reports whether the group has the filter check only newcomers and risky messages, and
// this is neither. Whatever cannot be read is judged: the safe side here is asking the provider. A
// Staff Group's messages are all judged.
func aispamSkips(ctx *ext.Context, userID int64) bool {
	if skip, ok := ctx.Data[aispamSkipMemoKey].(bool); ok {
		return skip
	}
	msg := ctx.EffectiveMessage
	skip := newcomerSettingsOf(ctx, msg.Chat.Id).AIOnlyRisky && !aispamRisky(msg) &&
		!presenceIsStaffGroupMemo(ctx, msg.Chat.Id) && aispamTrusted(ctx, msg.Chat.Id, userID)
	newcomerMemo(ctx, aispamSkipMemoKey, skip)
	return skip
}

// aispamRisky reports a link, a forward, a story, a quote from another chat or a shared contact,
// judged as the newcomer rules judge them, and a text with disguised letters.
func aispamRisky(msg *gotgbot.Message) bool {
	view := moderationViewOf(msg)
	return newcomerHasLink(msg, view) || newcomerIsForward(msg) || msg.Contact != nil || aispamDisguised(view)
}

// aispamDisguised reports a message with look-alike letters or hidden characters inside a word.
func aispamDisguised(view moderationView) bool {
	return lookalike.LooksDisguised(view.MatchText())
}

// aispamTrusted reports a member who is no newcomer; false when that cannot be read.
func aispamTrusted(ctx *ext.Context, chatID, userID int64) bool {
	row := newcomerRowOf(ctx, chatID, userID)
	return row.err == nil && !row.isNew
}

// aispamCarvedOut reports the carve-outs that need a lookup: members still
// solving captcha belong to the captcha module, and admins and approved users
// are trusted by definition.
func aispamCarvedOut(b *gotgbot.Bot, ctx *ext.Context, chatID, userID int64) bool {
	// Only query the user's attempt when the chat has one pending (or the
	// cached flag is unavailable).
	pending, err := captcha.HasPendingCaptchaAttemptsContext(context.Background(), chatID)
	if err != nil || pending {
		if attempt, err := captcha.GetCaptchaAttempt(userID, chatID); err == nil && attempt != nil {
			return true
		}
	}
	return chat_status.IsUserAdminForUpdate(b, ctx, chatID, userID) || chat_status.IsApprovedForUpdate(b, ctx, chatID, userID)
}

// aispamMessageText is the member's own text as the provider is sent it. Button labels, contacts and
// the like are judged by the lists only (moderationView).
func aispamMessageText(msg *gotgbot.Message) string {
	switch {
	case msg == nil:
		return ""
	case msg.Text != "":
		return msg.Text
	case msg.Poll != nil:
		return moderationPollText(msg.Poll)
	case msg.RichMessage != nil:
		return moderationRichText(msg.RichMessage)
	case msg.Checklist != nil:
		return moderationChecklistText(msg.Checklist)
	}
	return msg.Caption
}

// processAISpam runs one check to completion. Failures fail open: a timeout,
// rate limit, server error or unparseable answer produces no verdict and no
// action, and counts towards the chat's breaker.
func processAISpam(task aispamTask) {
	// The window is read and written here rather than on the update path, so a
	// Redis round trip never sits between a message arriving and the bot
	// answering it. A message is recorded even when the check that follows
	// fails: the next check still sees it.
	//
	// Every provider call derives from the pool's context, which the shutdown drain cancels
	// first: a queued check is then dropped and a check in flight aborts, both as "not
	// checked" (shed), never as a provider failure that would count toward the breaker.
	ctx := aispamContext()
	// Whatever happens below, a hold nobody released (a verdict that deletes, a cut-off check, a panic) is
	// dropped, so the ambient capture parked on it is discarded and fails closed.
	defer task.hold.Drop()
	if ctx.Err() != nil {
		aispamShed.Add(1)
		modViewForget(task.chatID, task.messageID)
		return
	}
	var (
		recent   []string
		lastHour int
	)
	switch {
	case task.markOnly:
		// The filter is not on: nothing of the sender is read or kept.
	case task.edited:
		// No earlier texts: the message's own earlier version would read as repetition.
		lastHour = peekAISpamSender(task.chatID, task.userID, time.Now())
	default:
		recent, lastHour = observeAISpamSender(task.chatID, task.userID, task.messageID, aispamTruncate(task.typedText(), aispamHistoryTextLen), time.Now())
	}

	// The group's mark on this text decides it without the provider (Phase 53). It speaks for the
	// text alone, never for its sender.
	switch aispamMark(ctx, task.chatID, task.fingerprint) {
	case spammarks.VerdictGood:
		aispamKept.Add(1)
		task.hold.Release()
		task.askRaid()
		return
	case spammarks.VerdictBad:
		log.WithFields(log.Fields{
			"chat_id": task.chatID, "user_id": task.userID, "message_id": task.messageID,
		}).Info("[AISpam] a text marked as spam")
		task.marked = true
		if task.practice {
			aispamPractice(task)
		} else {
			aispamDelete(task, nil)
		}
		task.askRaid()
		return
	}
	if task.noCall {
		modViewForget(task.chatID, task.messageID)
		task.hold.Release()
		task.askRaid()
		// The pause may have begun with another group's check, or with the raid check, which says nothing.
		if !task.markOnly && aispamBreakerPaused(task.chatID) {
			aispamOutageStarted(ctx, task)
		}
		return
	}
	// Over the hourly budget the message stays unchecked, as with a full queue.
	if !aispamMayCheck(ctx, task) {
		aispamShed.Add(1)
		modViewForget(task.chatID, task.messageID)
		task.hold.Release()
		task.askRaid()
		return
	}
	// The candidate spends the raid check's own hourly budgets, as with the filter off: over them
	// its verdict counts toward no lockdown.
	counts := task.raid != nil && raidAIReserveTextBudget(raidRedis(), task.chatID, task.userID)

	task.askAbuse = task.text != "" && aispamAbuseOn(ctx, task.chatID)
	sent := ctx.Err() == nil
	verdict, err := aispamJevDecide(ctx, config.AppConfig.TypeSafeAPIKey, task.state(recent, lastHour))
	aiCountJev(sent, task.chatID, aiusage.LaneAISpam, verdict, err)
	if err != nil && ctx.Err() != nil {
		aispamShed.Add(1)
		modViewForget(task.chatID, task.messageID)
		log.WithFields(log.Fields{"chat_id": task.chatID}).Debug("[AISpam] check cut off by the shutdown, no action taken")
		return
	}
	if err != nil {
		aispamFailed.Add(1)
		modViewForget(task.chatID, task.messageID)
		// A failed check acts on nothing: the message stays, so its ambient capture may go ahead.
		task.hold.Release()
		log.WithFields(log.Fields{
			"chat_id":    task.chatID,
			"user_id":    task.userID,
			"message_id": task.messageID,
			"error":      err,
		}).Warn("[AISpam] check failed, no action taken")

		if aispamNoteFailure(ctx, task.bot, task.chatID, err) {
			aispamOutageStarted(ctx, task)
		}
		return
	}
	if aispamCheckWorked(ctx, task.chatID) {
		aispamOutageEnded(ctx, task)
	}
	aispamChecked.Add(1)

	threshold := aispamBar(verdict)
	deleting := aispamIsDelete(verdict)

	log.WithFields(log.Fields{
		"chat_id":            task.chatID,
		"user_id":            task.userID,
		"message_id":         task.messageID,
		"decision":           aispamDecisionName(deleting),
		"practice":           task.practice,
		"probability":        verdict.DeleteProbability,
		"threshold":          threshold,
		"category":           verdict.Category,
		"message_language":   verdict.Language,
		"model":              verdict.Model,
		"input_tokens":       verdict.InputTokens,
		"output_tokens":      verdict.OutputTokens,
		"messages_last_hour": lastHour,
	}).Info("[AISpam] verdict")

	task.messageLanguage = verdict.Language
	task.category, task.certainty = aispamCategoryOf(verdict.Category), aispamCertainty(verdict.DeleteProbability, threshold)
	// A deletion wins; in practice nothing is deleted, so both may be told.
	if !deleting || task.practice {
		aispamAbuse(ctx, task, verdict)
	}
	if !deleting {
		aispamKept.Add(1)
		// A kept message is not removed: its ambient capture may go ahead.
		task.hold.Release()
		aispamDoubt(ctx, task, verdict.DeleteProbability)
		return
	}

	if task.practice {
		aispamPractice(task)
		if counts {
			raidAIRecordVerdict(task.bot, task.chat, task.userID, task.itemKey)
		}
		return
	}
	aispamDelete(task, verdict)
}

// askRaid gives the raid check's candidate its own request when this check made none.
func (t aispamTask) askRaid() {
	if t.raid != nil {
		raidAIEnqueue(*t.raid)
	}
}

// aispamDelete is a deletion of the text filter. verdict is nil for a text marked as spam.
func aispamDelete(task aispamTask, verdict *aispamVerdict) {
	if task.spoken && !aispamSpokenStillDue(task) {
		aispamKept.Add(1)
		task.hold.Release()
		return
	}
	aispamDeleted.Add(1)
	aispamRemoveRetrying(aispamContext(), &aispamInFlight, task, func(removed modRemoval) {
		if verdict != nil && removed.confirmed {
			aispamMirrorDeletion(task, verdict)
		}
		if !task.markOnly {
			aispamDeleteRefused(aispamContext(), task, removed.err)
		}
		aispamReportRemoval(aispamContext(), task, removed)
	})

	// D-03, D-19: every delete verdict, from any account, is also one item of the AI burst
	// counter; a keep verdict never is. This only counts: the deletion above is the only
	// action a verdict takes, and the rule alone may start a lockdown. Where the filter is not on
	// there was no verdict.
	if !task.markOnly {
		raidAIRecordVerdict(task.bot, task.chat, task.userID, task.itemKey)
	}
}

// aispamDeleteAttempts is how often the filter asks for one removal, and aispamDeleteBudget how long
// its pauses between the attempts may last in all.
const (
	aispamDeleteAttempts = 3
	aispamDeleteMaxLimit = 30 * time.Second
	aispamDeleteBudget   = 35 * time.Second
)

// aispamRetryLimit is how many removals may wait for another attempt at once, and aispamRetryChatLimit
// how many of them of one group, so that one group cannot take them all. Variables only so a test can
// make them small.
var (
	aispamRetryLimit     = 64
	aispamRetryChatLimit = 16
)

// aispamRetrying counts the removals waiting for another attempt.
var aispamRetrying = struct {
	mu    sync.Mutex
	total int
	chats map[int64]int
}{chats: map[int64]int{}}

func aispamRetryTake(chatID int64) bool {
	aispamRetrying.mu.Lock()
	defer aispamRetrying.mu.Unlock()
	if aispamRetrying.total >= aispamRetryLimit || aispamRetrying.chats[chatID] >= aispamRetryChatLimit {
		return false
	}
	aispamRetrying.total++
	aispamRetrying.chats[chatID]++
	return true
}

func aispamRetryGiveBack(chatID int64) {
	aispamRetrying.mu.Lock()
	defer aispamRetrying.mu.Unlock()
	aispamRetrying.total--
	if aispamRetrying.chats[chatID]--; aispamRetrying.chats[chatID] == 0 {
		delete(aispamRetrying.chats, chatID)
	}
}

// aispamRetryWait pauses between two attempts and reports false when ctx ended first. A variable only
// so a test can record the pauses.
var aispamRetryWait = func(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// aispamDeletion is the deletion calls of one removal, which share their attempts and their time.
type aispamDeletion struct {
	// ctx ends the pauses at shutdown; without one every call is made once.
	ctx      context.Context
	chatID   int64
	started  time.Time
	waited   time.Duration
	attempts int
	// lost says an attempt got no usable answer, so Telegram may have deleted the message all the same.
	lost bool
	// pending is the pause before the next pass when a call failed in a way that may pass, else 0.
	// slot says this removal holds one of the places of aispamRetrying, and err is that failure.
	pending time.Duration
	slot    bool
	err     error
}

// try makes the call once. After a rate limit, a server error or a lost answer it sets the pause
// before another pass: Telegram's retry_after for a limit of at most 30 seconds, 1 and then 3 seconds
// otherwise. A refusal is final. It never waits itself.
func (d *aispamDeletion) try(call func() error) error {
	if d.started.IsZero() {
		d.started = time.Now()
	}
	err := call()
	d.attempts++
	if err == nil || isTelegramClientError(err) {
		return err
	}
	if !followupIsTooManyRequests(err) {
		d.lost = true
	}
	if d.ctx == nil || d.attempts >= aispamDeleteAttempts || d.ctx.Err() != nil {
		return err
	}
	wait := time.Second
	if d.attempts > 1 {
		wait = 3 * time.Second
	}
	var tgErr *gotgbot.TelegramError
	if errors.As(err, &tgErr) && tgErr.ResponseParams != nil && tgErr.ResponseParams.RetryAfter > 0 {
		wait = time.Duration(tgErr.ResponseParams.RetryAfter) * time.Second
	}
	if wait > aispamDeleteMaxLimit || max(time.Since(d.started), d.waited)+wait > aispamDeleteBudget {
		return err
	}
	if !d.slot {
		if d.slot = aispamRetryTake(d.chatID); !d.slot {
			return err
		}
	}
	d.pending, d.err = wait, err
	return err
}

// aispamRemove deletes a message an AI verdict judged as spam, with its album, and keeps it out of
// the conversation's stores. It is the one removal of the text check and the picture check, and it
// reads task's bot, chatID, messageID, userID and itemKey. It asks once: an admin is waiting for the
// answer. A worker uses aispamRemoveRetrying.
func aispamRemove(task aispamTask) modRemoval {
	removed := aispamRemovePass(task, &aispamDeletion{})
	aispamRemoveEnd(task, removed)
	return removed
}

// aispamRemoveRetrying is aispamRemove for the filter's own deletions, which are tried again after a
// failure that may pass. ctx is the worker's pool context and tracker what its drain waits for. done
// gets the final result: on this goroutine when the first attempt settles it, else on one of its own,
// so that one group's rate limit does not keep a worker from the other groups' messages.
func aispamRemoveRetrying(
	ctx context.Context, tracker *raidPostTracker, task aispamTask, done func(modRemoval),
) {
	deletion := &aispamDeletion{ctx: ctx, chatID: task.chatID}
	removed := aispamRemovePass(task, deletion)
	if deletion.pending == 0 {
		aispamRemoveEnd(task, removed)
		done(removed)
		return
	}
	tracker.start()
	go aispamRetryProcess(tracker, task, deletion, removed, done)
}

// aispamRetryProcess is what the goroutine of a pending removal runs. It is a variable, as the pools'
// jobs are, so that a reply behind it is not one a command handler's goroutine could send.
var aispamRetryProcess = aispamRetryRemoval

// aispamRetryRemoval makes the remaining attempts of a removal and then does what depends on it. A
// shutdown ends the pause, and the removal with it.
func aispamRetryRemoval(
	tracker *raidPostTracker, task aispamTask, deletion *aispamDeletion, removed modRemoval, done func(modRemoval),
) {
	defer tracker.finish()
	defer error_handling.RecoverFromPanic("aispamRetryRemoval", "aispam")
	defer aispamRetryGiveBack(task.chatID)

	for deletion.pending > 0 && aispamRetryWait(deletion.ctx, deletion.pending) {
		deletion.waited += deletion.pending
		removed = aispamRemovePass(task, deletion)
	}
	aispamRemoveEnd(task, removed)
	done(removed)
}

// aispamRemoveEnd says that a removal failed for good, and has the next edit judged again.
func aispamRemoveEnd(task aispamTask, removed modRemoval) {
	if removed.gone {
		return
	}
	log.WithFields(log.Fields{
		"chat_id":    task.chatID,
		"user_id":    task.userID,
		"message_id": task.messageID,
	}).Warnf("[AISpam] failed to delete a message flagged as spam: %s", forwardBlockErrClass(removed.err))
	modViewForget(task.chatID, task.messageID)
}

// aispamRemovePass is one attempt at the removal.
func aispamRemovePass(task aispamTask, deletion *aispamDeletion) modRemoval {
	deletion.pending = 0
	// Tolerates an already-deleted message, so racing another watcher is fine.
	group, album := strings.CutPrefix(task.itemKey, "g:")
	if !album {
		group = ""
	}
	removed := modRemoveModerated(task.bot,
		modItem{chatID: task.chatID, msgID: task.messageID, senderID: task.userID, group: group, try: deletion.try},
		func() (bool, bool, error) {
			// The album's call is to be made again: the one message waits for it.
			if deletion.pending > 0 {
				return false, false, deletion.err
			}
			// The error stays: it may say that the right to delete is missing (aispamDeleteRefused).
			err := deletion.try(func() error {
				_, err := task.bot.DeleteMessage(task.chatID, task.messageID, nil)
				return err
			})
			// Not there any more after an attempt whose answer was lost: that attempt deleted it.
			if deletion.lost && helpers.IsMessageGone(err) {
				err = nil
			}
			return err == nil, err == nil || helpers.IsMessageGone(err), err
		})
	// Gone because the repeat rule took it first: the verdict still gets its record.
	if removed.gone && !removed.confirmed && task.repeatOn && modReportedBy(task.chatID, task.itemKey) == modClaimRepeat {
		removed.confirmed, removed.first = true, true
	}
	// The Message log, the topic summary and recall must not keep what this verdict removed (review B14).
	if removed.gone {
		chatForgetModerated(task.chatID, task.messageID)
	}
	return removed
}

// aispamReportRemoval posts the AI spam notice and records the deletion, only when this verdict deleted
// the message. An album somebody else took first is theirs to tell: Telegram skips what is gone without a
// word, so only the album's record claim knows. ctx bounds the notice's wait.
func aispamReportRemoval(ctx context.Context, task aispamTask, removed modRemoval) {
	if !removed.confirmed || !removed.first {
		return
	}
	// Where the repeat rule is on it may have told the group of this message already. The record is
	// made either way: it alone holds the text and Not spam.
	if !task.repeatOn || modReportClaim(task.chatID, task.itemKey, modClaimAI) {
		postAISpamNotice(ctx, task)
	}
	// Where the repeat rule is on, two checks of one message it removed both get here, so the filter's
	// record is claimed too.
	if !task.repeatOn || modReportClaim(task.chatID, task.itemKey+":ai", modClaimAI) {
		recordModeration(task.bot, aispamEntry(task))
	}
}

// aispamEntry is the record of a deletion: the filter's own, with the kind of spam and how sure it was in
// words, or one an admin's mark on the text decided, which no model judged. Never a probability or a model.
func aispamEntry(task aispamTask) modEntry {
	entry := modEntry{
		Chat: &task.chat, TargetID: task.userID, TargetIsChat: task.isChat, TargetName: task.user.FirstName,
		ActorKind: modrecords.ActorAI, Action: modrecords.ActionDelete, Source: modrecords.SourceAISpam,
		MessageID: task.messageID, Evidence: aispamEvidence(task), Category: task.category, Certainty: task.certainty,
	}
	if task.marked {
		entry.ActorKind, entry.Source = modrecords.ActorRule, modrecords.SourceSpamMark
	}
	if task.spokenUniqueID != "" {
		entry.Details = []logLine{{"log_l_text", "log_w_spoken"}}
	}
	return entry
}

// aispamBar is the delete probability a verdict must reach (jev.DeleteBar).
func aispamBar(verdict *aispamVerdict) float64 { return jev.DeleteBar(verdict.Language) }

// aispamIsDelete reports whether the verdict is a delete verdict at its bar.
func aispamIsDelete(verdict *aispamVerdict) bool {
	return verdict.DeleteProbability >= aispamBar(verdict)
}

func aispamDecisionName(deleting bool) string {
	if deleting {
		return "delete"
	}
	return "keep"
}

// aispamNotifyGroup tells a group with no log channel, in the words of key, that checks have paused, so a
// broken provider is visible without reading logs (aispamOutageStarted decides when). A DM per admin
// would be N calls that silently fail for admins who block the bot.
func aispamNotifyGroup(b *gotgbot.Bot, chatID int64, language, key string) {
	text, _ := i18n.MustNewTranslator(language).GetString(key)
	if text == "" {
		return
	}
	sent, err := helpers.SendMessageWithErrorHandling(b, chatID, text, formatting.Shtml())
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "error": err}).Debug("[AISpam] breaker notice failed")
		return
	}
	// The pause notice is aispam's only group message and counts as an automatic punishment
	// message (D-27); the owner-log dump post of a delete verdict is never scheduled.
	scheduleBotMessage(sent, deletion.KindBotAuto)
}

// aispamMirrorChatMax and aispamMirrorMax are how many deletions of one group, and of all groups together,
// each replica copies to the operator's log in a minute. That chat is the operator's: a stranger's group
// must not bury what else is posted there or use up Telegram's limit for it.
const (
	aispamMirrorChatMax = 5
	aispamMirrorMax     = 15
)

var aispamMirrored struct {
	mu      sync.Mutex
	minute  int64
	total   int
	chats   map[int64]int
	skipped int
}

// aispamMirrorTake reports whether one more deletion of the chat may be copied now, and with it how many
// were left out since the last copy.
func aispamMirrorTake(chatID int64, now time.Time) (skipped int, ok bool) {
	m := &aispamMirrored
	m.mu.Lock()
	defer m.mu.Unlock()
	if minute := now.Unix() / 60; m.minute != minute || m.chats == nil {
		m.minute, m.total, m.chats = minute, 0, map[int64]int{}
	}
	if m.total >= aispamMirrorMax || m.chats[chatID] >= aispamMirrorChatMax {
		m.skipped++
		return 0, false
	}
	m.total++
	m.chats[chatID]++
	skipped, m.skipped = m.skipped, 0
	return skipped, true
}

func aispamMirrorDeletion(task aispamTask, verdict *aispamVerdict) {
	dump := config.AppConfig.MessageDump
	if dump == 0 {
		return
	}
	skipped, ok := aispamMirrorTake(task.chatID, raidNow())
	if !ok {
		return
	}

	text := fmt.Sprintf(
		"<b>AI spam filter: message deleted</b>\n"+
			"<b>Chat:</b> %s (<code>%d</code>)\n"+
			"<b>Sender:</b> %s (<code>%d</code>)\n"+
			"<b>Probability:</b> %.2f · category: %s\n"+
			"<b>Model:</b> %s · tokens %d/%d\n"+
			"<b>Message:</b>\n%s",
		formatting.HtmlEscape(task.title), task.chatID,
		formatting.HtmlEscape(task.userName), task.userID,
		verdict.DeleteProbability, formatting.HtmlEscape(verdict.Category),
		formatting.HtmlEscape(verdict.Model), verdict.InputTokens, verdict.OutputTokens,
		// What was said is not copied: it is kept nowhere but with the record.
		formatting.HtmlEscape(aispamTruncate(task.typedText(), aispamMaxMirrorLen)),
	)
	if task.quotedExternal != "" {
		text += "\n<b>Quoted from another chat:</b>\n" +
			formatting.HtmlEscape(aispamTruncate(task.quotedExternal, aispamMaxMirrorLen))
	}

	if skipped > 0 {
		text += fmt.Sprintf("\n<i>%d more deletions before this one were not copied here.</i>", skipped)
	}

	if _, err := helpers.SendMessageWithErrorHandling(task.bot, dump, text, &gotgbot.SendMessageOpts{
		ParseMode: formatting.HTML,
	}); err != nil {
		log.WithFields(log.Fields{"chat_id": task.chatID, "error": err}).Debug("[AISpam] audit mirror failed")
	}
}

//
// Queue and workers
//

var (
	aispamWorkersOnce sync.Once
	aispamQueue       chan aispamTask
	// aispamInFlight counts the checks queued or running. It is a raidPostTracker, not a
	// sync.WaitGroup, because a late update can start a count while the shutdown drain is
	// already waiting: a WaitGroup forbids an Add from zero concurrent with Wait and can
	// panic in Done (LKR-06), while the tracker allows it.
	aispamInFlight raidPostTracker
	// aispamDraining is set before the shutdown drain so a late update is shed instead of
	// started once the drain is waiting.
	aispamDraining atomic.Bool
)

// aispamPoolContext holds the context every /aispam provider call derives from. The
// shutdown drain cancels it first, so every check in flight aborts at once.
var aispamPoolContext struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
}

// aispamContext returns the pool's context, creating it on first use.
func aispamContext() context.Context {
	aispamPoolContext.mu.Lock()
	defer aispamPoolContext.mu.Unlock()
	if aispamPoolContext.ctx == nil {
		aispamPoolContext.ctx, aispamPoolContext.cancel = context.WithCancel(context.Background())
	}
	return aispamPoolContext.ctx
}

// aispamCancel cancels the pool's context, creating it first when no check ever ran, so a
// later check finds it already cancelled.
func aispamCancel() {
	aispamContext()
	aispamPoolContext.mu.Lock()
	defer aispamPoolContext.mu.Unlock()
	aispamPoolContext.cancel()
}

func aispamEnsureWorkers() {
	aispamWorkersOnce.Do(func() {
		// ponytail: fixed pool. A provider brownout sheds checks instead of
		// growing goroutines; size it only if shedding shows up in production.
		aispamQueue = make(chan aispamTask, aispamQueueCapacity)
		for range aispamWorkerCount {
			go aispamWorker()
		}
	})
}

func aispamWorker() {
	defer error_handling.RecoverFromPanic("aispamWorker", "aispam")

	for task := range aispamQueue {
		func() {
			defer aispamInFlight.finish()
			defer error_handling.RecoverFromPanic("processAISpam", "aispam")
			aispamQueueTook(task.chatID)
			processAISpam(task)
		}()
	}
}

// enqueue hands a check to the pool, shedding it when the queue is full, the group has
// its share of it (aispamQueuePut) or the process is draining. A shed check means "not checked", which is acceptable
// because antiflood still owns floods and a raid must not push past the
// provider's request rate.
func aispamEnqueue(task aispamTask) bool {
	aispamEnsureWorkers()

	// The counter is bumped before the drain flag is read. A check counted here
	// is therefore either waited for by DrainAISpamChecks, or observes the flag
	// and is shed without any work: nothing can start after the drain returns.
	aispamInFlight.start()
	if aispamDraining.Load() {
		aispamInFlight.finish()
		aispamShed.Add(1)
		return false
	}

	if aispamQueuePut(task) {
		return true
	}
	aispamInFlight.finish()
	aispamShed.Add(1)
	log.WithFields(log.Fields{
		"chat_id": task.chatID,
		"user_id": task.userID,
	}).Debug("[AISpam] queue full, or the group's share of it, check shed")
	return false
}

// aispamDrainTimeout bounds the shutdown drain's wait. It stays under the 10 s a plain
// shutdown handler is given (defaultHandlerTimeout), so the drain's own timer ends it and
// never the manager's. The checks are cancelled before the wait, so it is normally short.
const aispamDrainTimeout = 9 * time.Second

// DrainAISpamChecks is the shutdown drain of the /aispam pool. It closes the queue for
// good (aispamDraining is never reset: a late update is shed, not started), cancels the
// pool's context first, so every provider call in flight aborts at once and every queued
// check is dropped as not checked, then waits at most aispamDrainTimeout for the workers.
// A check that already had its verdict may still delete its message and report it to the
// AI burst counter while the wait runs.
func DrainAISpamChecks() {
	aispamDraining.Store(true)
	aispamCancel()

	select {
	case <-aispamInFlight.idleChan():
	case <-time.After(aispamDrainTimeout):
		log.Warn("[AISpam] shutdown drain timed out with checks still in flight")
	}
}

//
// Per-chat circuit breaker
//

type aispamBreaker struct {
	failures   int
	pausedTill time.Time
	notified   bool
	// lastFailure is when the chat's last failure was counted; a breaker that is not paused
	// and whose last failure is older than aispamBreakerCooldown is stale.
	lastFailure time.Time
}

// aispamBreakerPruneLocked drops the stale breakers (not paused, last failure older than
// aispamBreakerCooldown), so a full map makes room for a chat that is failing now. The
// caller holds aispamBreakers.mu.
func aispamBreakerPruneLocked(now time.Time) {
	for chatID, breaker := range aispamBreakers.m {
		if !breaker.pausedTill.IsZero() && now.Before(breaker.pausedTill) {
			continue
		}
		if now.Sub(breaker.lastFailure) >= aispamBreakerCooldown {
			delete(aispamBreakers.m, chatID)
		}
	}
}

var aispamBreakers = struct {
	mu sync.Mutex
	m  map[int64]*aispamBreaker
}{m: make(map[int64]*aispamBreaker)}

// aispamBreakerPaused reports whether the chat's text checks are paused, by its own failures or
// because the provider refused the key.
func aispamBreakerPaused(chatID int64) bool {
	if aispamKeyPaused() {
		return true
	}
	aispamBreakers.mu.Lock()
	defer aispamBreakers.mu.Unlock()

	breaker, ok := aispamBreakers.m[chatID]
	if !ok {
		return false
	}
	return !breaker.pausedTill.IsZero() && raidNow().Before(breaker.pausedTill)
}

// aispamBreakerRecordFailure counts one failed check and reports whether this
// failure tripped the breaker. It returns true exactly once per trip, so the
// chat gets one notice. The stored enabled flag is never touched: a provider
// outage must not silently disable a chat's protection.
func aispamBreakerRecordFailure(chatID int64) bool {
	// The breaker reads raidNow, the clock the raid breakers use (time.Now in production),
	// so a test moves a cooldown instead of waiting it out.
	now := raidNow()

	aispamBreakers.mu.Lock()
	defer aispamBreakers.mu.Unlock()

	breaker, ok := aispamBreakers.m[chatID]
	if !ok {
		if len(aispamBreakers.m) >= aispamBreakerMaxChats {
			aispamBreakerPruneLocked(now)
		}
		if len(aispamBreakers.m) >= aispamBreakerMaxChats {
			return false
		}
		breaker = &aispamBreaker{}
		aispamBreakers.m[chatID] = breaker
	}
	if !breaker.pausedTill.IsZero() && !now.Before(breaker.pausedTill) {
		breaker.failures = 0
		breaker.pausedTill = time.Time{}
		breaker.notified = false
	}

	breaker.failures++
	breaker.lastFailure = now
	if breaker.failures < aispamBreakerFailures || breaker.notified {
		return false
	}

	breaker.failures = 0
	breaker.pausedTill = now.Add(aispamBreakerCooldown)
	breaker.notified = true
	return true
}

func aispamBreakerRecordSuccess(chatID int64) {
	aispamBreakers.mu.Lock()
	defer aispamBreakers.mu.Unlock()

	delete(aispamBreakers.m, chatID)
}

//
// Sender history: a bounded rolling window per sender, kept in Redis so every
// replica sees the same one. Both keys expire on their own, and nothing else
// about a message is stored anywhere.
//

// aispamHistoryScript reads a sender's window and records this message in one
// atomic round trip, so two replicas cannot interleave a read with a write. It
// answers with the number of messages already inside the window, followed by
// the recorded texts oldest first.
//
// ponytail: the count saturates at aispamHistoryMaxTimestamps, so a 200+/hour
// poster reads as 200. It is a profile hint, and antiflood is what punishes
// volume.
var aispamHistoryScript = redis.NewScript(`
local texts = redis.call('LRANGE', KEYS[2], 0, -1)
redis.call('ZREMRANGEBYSCORE', KEYS[1], 0, ARGV[3])
local prior = redis.call('ZCARD', KEYS[1])
redis.call('ZADD', KEYS[1], ARGV[1], ARGV[2])
redis.call('ZREMRANGEBYRANK', KEYS[1], 0, -tonumber(ARGV[6]) - 1)
redis.call('EXPIRE', KEYS[1], ARGV[4])
if ARGV[5] ~= '' then
	redis.call('RPUSH', KEYS[2], ARGV[5])
	redis.call('LTRIM', KEYS[2], -tonumber(ARGV[7]), -1)
end
redis.call('EXPIRE', KEYS[2], ARGV[4])
local out = {prior}
for i = 1, #texts do out[#out + 1] = texts[i] end
return out
`)

// aispamMessagesKey holds the window's timestamps. Its members are message ids,
// so a redelivered update is counted once rather than twice.
func aispamMessagesKey(chatID, userID int64) string {
	return fmt.Sprintf("xenobot:aispam:msgs:%d:%d", chatID, userID)
}

func aispamTextsKey(chatID, userID int64) string {
	return fmt.Sprintf("xenobot:aispam:texts:%d:%d", chatID, userID)
}

// observeAISpamSender returns the sender's prior texts and how many messages
// they posted in the last hour, this one included, then records this message.
// Losing Redis costs the window and not the check: the message is still judged,
// with no history and a count of one.
func observeAISpamSender(chatID, userID, messageID int64, text string, now time.Time) ([]string, int) {
	rdb := cache.GetRedisClient()
	if rdb == nil {
		return nil, 1
	}

	millis := now.UnixMilli()
	recorded, err := aispamHistoryScript.Run(
		cache.Context,
		rdb,
		[]string{aispamMessagesKey(chatID, userID), aispamTextsKey(chatID, userID)},
		millis,
		strconv.FormatInt(messageID, 10),
		millis-aispamHistoryWindow.Milliseconds(),
		int(aispamHistoryWindow.Seconds()),
		text,
		aispamHistoryMaxTimestamps,
		aispamHistoryTexts,
	).Result()
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "error": err}).Debug("[AISpam] sender history unavailable")
		return nil, 1
	}

	values, ok := recorded.([]any)
	if !ok || len(values) == 0 {
		return nil, 1
	}
	prior, _ := values[0].(int64)

	recent := make([]string, 0, len(values)-1)
	for _, value := range values[1:] {
		if priorText, ok := value.(string); ok {
			recent = append(recent, priorText)
		}
	}
	return recent, int(prior) + 1
}

// peekAISpamSender counts the sender's window for an edit, with nothing recorded. Without Redis
// the count is one.
func peekAISpamSender(chatID, userID int64, now time.Time) int {
	rdb := cache.GetRedisClient()
	if rdb == nil {
		return 1
	}
	since := strconv.FormatInt(now.UnixMilli()-aispamHistoryWindow.Milliseconds(), 10)
	count, err := rdb.ZCount(cache.Context, aispamMessagesKey(chatID, userID), "("+since, "+inf").Result()
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "error": err}).Debug("[AISpam] sender history unavailable")
		return 1
	}
	return max(int(count), 1)
}

//
// Chat description cache: the only reason a check calls the Telegram API, and
// only once per chat per TTL.
//

type aispamChatDescriptionEntry struct {
	description string
	expires     time.Time
}

var aispamDescriptions = struct {
	mu      sync.Mutex
	entries map[int64]aispamChatDescriptionEntry
}{entries: make(map[int64]aispamChatDescriptionEntry)}

// aispamDescriptionTimeout bounds the getChat that reads a chat's description.
const aispamDescriptionTimeout = 5 * time.Second

func aispamChatDescription(b *gotgbot.Bot, chatID int64) string {
	now := time.Now()

	aispamDescriptions.mu.Lock()
	entry, ok := aispamDescriptions.entries[chatID]
	aispamDescriptions.mu.Unlock()
	if ok && now.Before(entry.expires) {
		return entry.description
	}

	// The lookup derives from the pool's context, so the shutdown drain cuts it short like
	// every provider call of a check (LKR-08), and is bounded on its own.
	root := aispamContext()
	callCtx, cancel := context.WithTimeout(root, aispamDescriptionTimeout)
	defer cancel()
	description := ""
	if chat, err := b.GetChatWithContext(callCtx, chatID, nil); err == nil && chat != nil {
		description = chat.Description
	} else if err != nil {
		if root.Err() != nil {
			// Cut off by the shutdown: nothing is known, so nothing is cached.
			return ""
		}
		log.WithFields(log.Fields{"chat_id": chatID, "error": err}).Debug("[AISpam] chat description unavailable")
	}

	aispamDescriptions.mu.Lock()
	// A failed lookup is cached too: an empty description for one TTL beats
	// re-asking on every message.
	if _, present := aispamDescriptions.entries[chatID]; present || len(aispamDescriptions.entries) < aispamDescriptionMaxChats {
		aispamDescriptions.entries[chatID] = aispamChatDescriptionEntry{
			description: description,
			expires:     now.Add(aispamDescriptionTTL),
		}
	}
	aispamDescriptions.mu.Unlock()

	return description
}

func aispamPruneDescriptions(now time.Time) {
	aispamDescriptions.mu.Lock()
	defer aispamDescriptions.mu.Unlock()

	for chatID, entry := range aispamDescriptions.entries {
		if now.After(entry.expires) {
			delete(aispamDescriptions.entries, chatID)
		}
	}
}

//
// Helpers
//

func aispamFirstSeenDaysAgo(userID int64) int {
	record, err := user.GetUserBasicInfoCached(userID)
	if err != nil || record == nil || record.CreatedAt.IsZero() {
		return 0
	}
	// first-seen-by-the-bot is the honest proxy: the Bot API exposes neither
	// account creation nor the member's join date.
	days := int(time.Since(record.CreatedAt).Hours() / 24)
	if days < 0 {
		return 0
	}
	return days
}

func aispamWarnCount(userID, chatID int64) int {
	count, _ := warns.GetWarnsContext(context.Background(), userID, chatID)
	return count
}

var aispamURLPattern = jev.URLPattern

// aispamLinkDomains collects the domains a message points at, from both the
// text and the link entities Telegram attached to it.
func aispamLinkDomains(msg *gotgbot.Message, text string) []string {
	entities := msg.Entities
	if msg.Text == "" {
		entities = msg.CaptionEntities
	}

	raw := aispamURLPattern.FindAllString(text, -1)
	raw = append(raw, extractEntityURLs(text, entities)...)
	return jev.LinkDomains(raw)
}

// aispamViewDomains is aispamLinkDomains followed by the targets of a poll's links, the domains of the
// part quoted from another chat (the links written in it and the targets of the quote's entities) and
// the links of every other form (moderationMoreLinks), buttons included.
func aispamViewDomains(msg *gotgbot.Message, text, quoted string) []string {
	domains := aispamLinkDomains(msg, text)
	extra := moderationPollLinks(msg.Poll)
	if quoted != "" {
		extra = append(extra, aispamURLPattern.FindAllString(quoted, -1)...)
		if msg.Quote != nil {
			extra = append(extra, extractEntityURLs(msg.Quote.Text, msg.Quote.Entities)...)
		}
	}
	extra = append(extra, moderationMoreLinks(msg)...)
	if len(extra) == 0 {
		return domains
	}
	return jev.LinkDomains(append(domains, extra...))
}

func aispamTruncate(s string, limit int) string {
	return jev.Truncate(s, limit)
}

// aispamDropLabelled deletes a chat's kept texts. A variable only so a test can make it fail.
var aispamDropLabelled = modevidence.DropLabelled

// aispamWrites holds the AI spam repository write the apply function calls. It is a variable
// only so a test can make the write fail.
var aispamWrites = struct {
	SetEnabled  func(chatID int64, enabled bool) error
	SetPictures func(ctx context.Context, chatID int64, on bool) error
	SetVoice    func(ctx context.Context, chatID int64, on bool) error
	SetMode     func(ctx context.Context, chatID int64, mode aispam.Mode) error
	SetImprove  func(ctx context.Context, chatID int64, on bool) error
	SetLearn    func(ctx context.Context, chatID int64, on bool) error
	SetAbuse    func(ctx context.Context, chatID int64, on bool) error
}{
	SetEnabled: aispam.SetAISpamEnabled, SetPictures: aispam.SetDeleteImages, SetMode: aispam.SetMode,
	SetImprove: aispam.SetImprove, SetLearn: aispam.SetLearnCorrections, SetAbuse: aispam.SetAbuseAlerts,
	SetVoice: aispam.SetVoiceChecks,
}

// aispamSettingsRead reads a chat's two AI spam switches. A variable only so a test can make it fail.
var aispamSettingsRead = aispam.LoadSettings

// aispamPictureBar is the lowest verdict that deletes a new member's picture; the group's image bar
// raises it (P52-03).
const aispamPictureBar = 0.90

// aispamPicturesOn reports whether the chat has new members' pictures judged for spam: the filter is on
// or in practice, the picture switch is on and an image provider is configured. A setting that cannot
// be read is off.
func aispamPicturesOn(ctx context.Context, chatID int64) bool {
	if !raidAIImageConfigured() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, raidSettingsTimeout)
	defer cancel()
	settings, err := aispamSettingsRead(ctx, chatID)
	if err != nil {
		log.Debugf("[AISpam] settings of chat %d could not be read, no picture is checked: %v", chatID, err)
		return false
	}
	if !settings.DeleteImages {
		return false
	}
	return settings.Enabled || settings.Practice && aispamPracticeLog(ctx, chatID)
}

// aispamApplyOutcome is the result of applyAISpamEnabled. The zero value is a stored write.
type aispamApplyOutcome int

const (
	aispamApplied aispamApplyOutcome = iota
	aispamNoKey
	aispamGloballyDisabled
	aispamSaveFailed
	aispamNoImageProvider
	aispamNoLogChannel
	aispamNoAbuseAlerts
	aispamNoVoiceKey
)

// aispamApplyResult is what applyAISpamEnabled returns: the outcome, the locale key the command
// replies with, the stored switch read back (the requested value when the read-back failed,
// because the write succeeded) and the repository error.
type aispamApplyResult struct {
	Outcome aispamApplyOutcome
	Key     string
	Enabled bool
	Err     error
}

// aispamRefusalKey is the one definition of whether the AI spam filter can run on this bot: the
// locale key of the reason it cannot (no provider value, then the global switch off, in that
// order), or "" when it can. It reads config.AppConfig only and makes no network call. The
// Anthropic key of the member-requirement AI rule is not part of it.
func aispamRefusalKey() string {
	if config.AppConfig.TypeSafeAPIKey == "" {
		return "aispam_no_key"
	}
	if !config.AppConfig.EnableAISpam {
		return "aispam_globally_disabled"
	}
	return ""
}

// aispamConfigured reports whether the AI spam filter can run on this bot: the provider value is
// set and the global switch is on. It is the test /aispam on refuses on, shared with the menu.
func aispamConfigured() bool {
	return aispamRefusalKey() == ""
}

// applyAISpamEnabled turns the AI spam filter on or off for a chat. Turning it on is refused
// before any write while the bot has no provider value or the global switch is off, exactly as
// /aispam on refuses; turning it off is never refused. The write stores the value and drops the
// ai_spam_settings key (the repository does), and the value is absolute, so a repeated call
// stores the same row. It is the one write path of /aispam on|off and the menu.
func applyAISpamEnabled(ctx context.Context, chatID int64, on bool) aispamApplyResult {
	if on {
		switch aispamRefusalKey() {
		case "aispam_no_key":
			return aispamApplyResult{Outcome: aispamNoKey, Key: "aispam_no_key"}
		case "aispam_globally_disabled":
			return aispamApplyResult{Outcome: aispamGloballyDisabled, Key: "aispam_globally_disabled"}
		}
	}
	if err := aispamWrites.SetEnabled(chatID, on); err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "error": err}).Error("[AISpam] failed to save the setting")
		return aispamApplyResult{Outcome: aispamSaveFailed, Key: "common_settings_save_failed", Err: err}
	}
	key := "aispam_disabled_success"
	if on {
		key = "aispam_enabled_success"
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), greetingApplyTimeout)
	defer cancel()
	enabled, err := aispam.LoadEnabledContext(readCtx, chatID)
	if err != nil {
		log.Warnf("[AISpam] read back the switch of chat %d: %v", chatID, err)
		enabled = on
	}
	return aispamApplyResult{Outcome: aispamApplied, Key: key, Enabled: enabled}
}

// applyAISpamPractice puts the filter in practice mode. It is refused before any write where On is,
// and while there is no log channel for the verdicts. It is the one write path of /aispam practice
// and the menu.
func applyAISpamPractice(ctx context.Context, chatID int64) aispamApplyResult {
	switch aispamRefusalKey() {
	case "aispam_no_key":
		return aispamApplyResult{Outcome: aispamNoKey, Key: "aispam_no_key"}
	case "aispam_globally_disabled":
		return aispamApplyResult{Outcome: aispamGloballyDisabled, Key: "aispam_globally_disabled"}
	}
	if !aispamPracticeLog(ctx, chatID) {
		return aispamApplyResult{Outcome: aispamNoLogChannel, Key: "aispam_practice_needs_log"}
	}
	if err := aispamWrites.SetMode(ctx, chatID, aispam.ModePractice); err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "error": err}).Error("[AISpam] failed to save the setting")
		return aispamApplyResult{Outcome: aispamSaveFailed, Key: "common_settings_save_failed", Err: err}
	}
	return aispamApplyResult{Outcome: aispamApplied, Key: "aispam_practice_success"}
}

// applyAISpamImprove turns the longer keeping of marked texts on or off. Off deletes the kept texts
// before it answers, and a delete that fails is a failed save: the switch is put back, so the press
// can be made again. It judges no person's rights.
func applyAISpamImprove(ctx context.Context, chatID int64, on bool) aispamApplyResult {
	err := aispamWrites.SetImprove(ctx, chatID, on)
	if err == nil && !on {
		if err = aispamDropLabelled(ctx, chatID); err != nil {
			if restore := aispamWrites.SetImprove(ctx, chatID, true); restore != nil {
				log.Warnf("[AISpam] the switch of chat %d was not put back: %s", chatID, escalationErrClass(restore))
			}
		}
	}
	if err != nil {
		log.Errorf("[AISpam] failed to save the switch of chat %d: %s", chatID, escalationErrClass(err))
		return aispamApplyResult{Outcome: aispamSaveFailed, Key: "common_settings_save_failed", Err: err}
	}
	return aispamApplyResult{Outcome: aispamApplied, Enabled: on}
}

// applyAISpamLearn turns the sending of the admins' earlier decisions on or off. It has no command
// and judges no person's rights.
func applyAISpamLearn(ctx context.Context, chatID int64, on bool) aispamApplyResult {
	if err := aispamWrites.SetLearn(ctx, chatID, on); err != nil {
		log.Errorf("[AISpam] failed to save the learning switch of chat %d: %s", chatID, escalationErrClass(err))
		return aispamApplyResult{Outcome: aispamSaveFailed, Key: "common_settings_save_failed", Err: err}
	}
	return aispamApplyResult{Outcome: aispamApplied, Enabled: on}
}

// applyAISpamAbuse turns the abuse alerts on or off. Turning them on is refused before any write unless
// the filter can run, is on or in practice and a log channel takes the alert; off is never refused.
// Enabled in the result is the switch. It has no command and judges no person's rights.
func applyAISpamAbuse(ctx context.Context, chatID int64, on bool) aispamApplyResult {
	if on {
		switch {
		case !aispamConfigured():
			return aispamApplyResult{Outcome: aispamNoKey, Key: "settings_sw_ai_unavailable"}
		case aispamModeNow(ctx, chatID) == aispam.ModeOff || !aispamPracticeLog(ctx, chatID):
			return aispamApplyResult{Outcome: aispamNoAbuseAlerts, Key: "settings_as_abuse_needs"}
		}
	}
	if err := aispamWrites.SetAbuse(ctx, chatID, on); err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "error": err}).Error("[AISpam] failed to save the abuse alerts switch")
		return aispamApplyResult{Outcome: aispamSaveFailed, Key: "common_settings_save_failed", Err: err}
	}
	return aispamApplyResult{Outcome: aispamApplied, Enabled: on}
}

// applyAISpamPictures turns the deletion of new members' spam pictures on or off. Turning it on is
// refused before any write while no image provider is configured; turning it off is never refused.
// Enabled in the result is the picture switch. It has no command and judges no person's rights.
func applyAISpamPictures(ctx context.Context, chatID int64, on bool) aispamApplyResult {
	if on && !raidAIImageConfigured() {
		return aispamApplyResult{Outcome: aispamNoImageProvider, Key: "settings_as_no_provider"}
	}
	if err := aispamWrites.SetPictures(ctx, chatID, on); err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "error": err}).Error("[AISpam] failed to save the picture switch")
		return aispamApplyResult{Outcome: aispamSaveFailed, Key: "common_settings_save_failed", Err: err}
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), greetingApplyTimeout)
	defer cancel()
	settings, err := aispamSettingsRead(readCtx, chatID)
	if err != nil {
		log.Warnf("[AISpam] read back the picture switch of chat %d: %v", chatID, err)
		return aispamApplyResult{Outcome: aispamApplied, Enabled: on}
	}
	return aispamApplyResult{Outcome: aispamApplied, Enabled: settings.DeleteImages}
}

// applyAISpamVoice turns the checking of new members' clips on or off. Turning it on is refused before
// any write while no Gemini key is set; turning it off is never refused. Enabled in the result is the
// switch. It has no command and judges no person's rights.
func applyAISpamVoice(ctx context.Context, chatID int64, on bool) aispamApplyResult {
	if on && !aispamVoiceConfigured() {
		return aispamApplyResult{Outcome: aispamNoVoiceKey, Key: "settings_as_no_voice_key"}
	}
	if err := aispamWrites.SetVoice(ctx, chatID, on); err != nil {
		log.Errorf("[AISpam] failed to save the voice switch of chat %d: %s", chatID, escalationErrClass(err))
		return aispamApplyResult{Outcome: aispamSaveFailed, Key: "common_settings_save_failed", Err: err}
	}
	return aispamApplyResult{Outcome: aispamApplied, Enabled: on}
}

// aispamAnon is /aispam re-entered after an anonymous admin's proof tap.
func aispamAnon(b *gotgbot.Bot, ctx *ext.Context) error {
	c, err := helpers.BuildCommandContext(b, ctx)
	if err != nil {
		return ext.EndGroups
	}
	return aispamModule.aispam(c)
}

// aispam is the /aispam command: a bare call reports status and what the model
// is sent, an argument turns the filter on or off or into practice mode. Enabling refuses when the
// operator has not configured a key or has pulled the global kill switch,
// rather than leaving an admin believing their chat is protected.
func (m moduleStruct) aispam(c *helpers.CommandContext) error {
	args := c.Ctx.Args()[1:]
	if len(args) == 0 {
		settings, err := aispamSettingsRead(context.Background(), c.Chat.Id)
		if err != nil {
			log.Errorf("[AISpam] settings of chat %d could not be read: %s", c.Chat.Id, escalationErrClass(err))
		}
		status := aispamStatusText(c.Tr, settings.Mode(), aispamPicturesOn(context.Background(), c.Chat.Id),
			aispamPracticeLog(context.Background(), c.Chat.Id), aispamOnlyRiskyOn(c.Chat.Id))
		if aispamVoiceOn(context.Background(), c.Chat.Id) {
			line, _ := c.Tr.GetString("aispam_voice_notice")
			status += "\n\n" + line
		}
		if settings.Mode() == aispam.ModeOn && aispamConfigured() {
			status += aispamRightLine(c)
		}
		return aispamReply(c, status)
	}

	practice := strings.EqualFold(args[0], "practice")
	want, ok := parseToggleArg(args[0])
	if !ok && !practice {
		text, _ := c.Tr.GetString("aispam_invalid_option")
		return aispamReply(c, text)
	}

	if !requireRestrictRight(c.Bot, c.Ctx, c.Chat, c.User.Id) {
		return ext.EndGroups
	}

	applyCtx, cancel := greetingApplyContext()
	defer cancel()
	defer commandAudit(c.Bot, c.Ctx, c.Chat, settingsPageAISpam).done()
	var result aispamApplyResult
	if practice {
		result = applyAISpamPractice(applyCtx, c.Chat.Id)
	} else {
		result = applyAISpamEnabled(applyCtx, c.Chat.Id, want)
	}
	text, _ := c.Tr.GetString(result.Key)
	if want && !practice && result.Outcome == aispamApplied {
		text += aispamRightLine(c)
	}
	if replyErr := aispamReply(c, text); replyErr != nil {
		return replyErr
	}
	return result.Err
}

// aispamModeSentences are the locale keys of the sentence that names each mode.
var aispamModeSentences = map[aispam.Mode]string{
	aispam.ModeOff:      "aispam_status_disabled",
	aispam.ModePractice: "aispam_status_practice",
	aispam.ModeOn:       "aispam_status_enabled",
}

// aispamOnlyRiskyOn reports the group's "AI only when risky"; unreadable settings read as off, as the
// filter takes them.
func aispamOnlyRiskyOn(chatID int64) bool {
	ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	settings, err := newcomers.Get(ctx, chatID)
	if err != nil {
		newcomerWarnf(chatID, "the settings could not be read", err)
	}
	return settings.AIOnlyRisky
}

func aispamStatusText(tr *i18n.Translator, mode aispam.Mode, pictures, practiceLog, onlyRisky bool) string {
	line, _ := tr.GetString(aispamModeSentences[mode])

	parts := []string{line}
	if onlyRisky && mode != aispam.ModeOff {
		only, _ := tr.GetString("aispam_only_risky_notice")
		parts = append(parts, only)
	}
	if mode == aispam.ModePractice && !practiceLog {
		warning, _ := tr.GetString("aispam_status_practice_no_log")
		parts = append(parts, warning)
	}
	if config.AppConfig.TypeSafeAPIKey == "" {
		warning, _ := tr.GetString("aispam_status_key_missing")
		parts = append(parts, warning)
	} else if !config.AppConfig.EnableAISpam {
		warning, _ := tr.GetString("aispam_status_globally_disabled")
		parts = append(parts, warning)
	}
	notice, _ := tr.GetString("aispam_data_notice")
	parts = append(parts, notice)
	// Its own line, so the reply of a chat that sends no pictures stays as it was.
	if pictures {
		line, _ := tr.GetString("aispam_pictures_notice")
		parts = append(parts, line)
	}
	if mode != aispam.ModeOff && practiceLog {
		line, _ := tr.GetString("aispam_doubt_notice")
		parts = append(parts, line)
	}

	return strings.Join(parts, "\n\n")
}

func aispamReply(c *helpers.CommandContext, text string) error {
	_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
	return err
}

//
// Setup
//

func aispamCleanupLoop() {
	defer error_handling.RecoverFromPanic("aispamCleanupLoop", "aispam")

	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for now := range ticker.C {
		func() {
			defer error_handling.RecoverFromPanic("aispamCleanupTick", "aispam")
			aispamCleanupOnce(now)
		}()
	}
}

func aispamCleanupOnce(now time.Time) {
	aispamPruneDescriptions(now)
}

func LoadAISpam(dispatcher *ext.Dispatcher) {
	SetModuleEnabled(aispamModule.moduleName, true)
	aispamEnsureWorkers()

	helpers.WrapCommand(dispatcher, aispamDesc, aispamModule.aispam)
	helpers.WrapCommand(dispatcher, spamDesc, aispamModule.spam)
	// A log channel's post is pressed too, which gotgbot drops unless the handler allows it.
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix(spamCallbackNamespace+"|"), aispamModule.spamCallback).
		SetAllowChannel(true))

	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix(abuseCallbackNamespace+"|"), aispamModule.abuseCallback).
		SetAllowChannel(true))

	dispatcher.AddHandlerToGroup(
		handlers.NewMessage(message.All, unlessCommandJudged(aispamModule.checkAISpam)).SetAllowEdited(true),
		aispamModule.handlerGroup,
	)
}

func init() {
	RegisterAnonymousAdminHandler("spam", anonPipelineHandler(spamDesc, spamAnon))
	RegisterAnonymousAdminHandler("aispam", anonPipelineHandler(aispamDesc, aispamAnon))
	RegisterLegacyModule("AISpam", 12, LoadAISpam)
	go aispamCleanupLoop()
}
