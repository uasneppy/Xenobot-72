package modules

import (
	"context"
	"strconv"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// The translate reaction command (Phase 39, SHOW-01a, P39-04, P39-05). A member's newly added 🤓 on a logged message
// asks for a translation into the group's language: the gate runs in the reaction handler on its own step context,
// and the job runs on its own lane (chatTranslateQueue) under StopChat, with one call to the group's own provider
// through chatConverse. The translation is posted as a plain reply framed by a header, links filtered. No answer of the
// provider is a breaker failure (chatRecordFailure is never called here) and no canned error is ever posted.

const (
	// chatTranslateQueueCapacity is how many translate jobs wait at most; a full queue sheds.
	chatTranslateQueueCapacity = 16
	// chatTranslateWorkerCount is how many translations run at once on a replica.
	chatTranslateWorkerCount = 1
	// chatTranslateBudgetFamily is the budget family of the lane (xenobot:chat:tl:b:...).
	chatTranslateBudgetFamily = "tl:b"
	// chatTranslateLane names the lane in the provider call's log line.
	chatTranslateLane = aiusage.LaneTranslate
	// showsUpTranslateMinLetters is the fewest letters a logged text needs to be worth a translation.
	showsUpTranslateMinLetters = 2
)

var (
	// showsUpTranslateCooldown is how long a member waits between two translations in a group, and
	// showsUpTranslateLatchTTL how long a message stays translated (one translation per message). Package variables
	// only so a test can shrink them.
	showsUpTranslateCooldown = 30 * time.Second
	showsUpTranslateLatchTTL = 24 * time.Hour
	// chatTranslateUserHourlyBudget, chatTranslateChatHourlyBudget and chatTranslateGlobalHourlyBudget are the
	// translations one member, one group and the whole bot may cost in one UTC hour.
	chatTranslateUserHourlyBudget   int64 = 3
	chatTranslateChatHourlyBudget   int64 = 15
	chatTranslateGlobalHourlyBudget int64 = 200

	chatTranslateQueue chan chatTranslateTask
	// chatTranslateProcess runs one translate job; a variable only so a goroutine reaches the job through a variable
	// and not a function that replies.
	chatTranslateProcess = chatTranslateProcessTask

	// The translate counters (P39-23), in memory per replica.
	chatTranslateDoneCount   atomic.Int64
	chatTranslateSameCount   atomic.Int64
	chatTranslateShedCount   atomic.Int64
	chatTranslateCappedCount atomic.Int64
	chatTranslateFailedCount atomic.Int64
)

// chatTranslateTask is one translation a member asked for: the logged message and its thread, the reactor and the
// group's provider.
type chatTranslateTask struct {
	bot       *gotgbot.Bot
	chatID    int64
	userID    int64
	messageID int64
	threadID  int64
	provider  string
	text      string
}

// showsUpTranslateLatchKey is the per-message latch: a message is translated at most once in 24 hours.
func showsUpTranslateLatchKey(chatID, msgID int64) string {
	return presenceChatTag(chatID) + "tl:" + strconv.FormatInt(msgID, 10)
}

// showsUpTranslateCooldownKey is a member's cooldown between two translations in a group.
func showsUpTranslateCooldownKey(chatID, userID int64) string {
	return presenceChatTag(chatID) + "tl:u:" + strconv.FormatInt(userID, 10)
}

// showsUpTranslatable reports whether a logged text has enough letters to be worth a translation.
func showsUpTranslatable(text string) bool {
	letters := 0
	for _, r := range text {
		if unicode.IsLetter(r) {
			letters++
			if letters >= showsUpTranslateMinLetters {
				return true
			}
		}
	}
	return false
}

// showsUpHandleTranslate is the translate gate (P39-04), cheapest first, for a member's newly added 🤓 while the
// admins' Translate switch is on: the owner's Conversations with a configured provider and the Message log, Redis, no
// lockdown (fail closed), the audience, a logged message with text, then the member's cooldown and the message's
// latch. The log is read before the cooldown (CHT-07), so a miss costs the member nothing. A job that cannot be queued
// gives the latch back.
func showsUpHandleTranslate(ctx context.Context, b *gotgbot.Bot, mru *gotgbot.MessageReactionUpdated) {
	if b == nil || mru == nil || mru.MessageId <= 0 {
		return
	}
	userID, ok := chatReactionSenderAllowed(mru)
	if !ok {
		return
	}
	chatID := mru.Chat.Id
	conv, err := chatSettingsLookup(ctx, chatID)
	if err != nil || !conv.Enabled || !chatProviderConfigured(conv.Provider) || !conv.LogEnabled {
		return
	}
	client := presenceRedisClient()
	if client == nil || presenceIsLockedDown(chatID) {
		return
	}
	entry, found, err := chatLogEntryAt(ctx, client, chatID, mru.MessageId)
	if err != nil || !found || !showsUpTranslatable(entry.Text) {
		return
	}
	if !chatAudienceAllows(ctx, b, conv.Audience, chatID, userID) {
		return
	}
	if !showsUpTake(ctx, client, showsUpTranslateCooldownKey(chatID, userID), showsUpTranslateCooldown) ||
		!showsUpTake(ctx, client, showsUpTranslateLatchKey(chatID, mru.MessageId), showsUpTranslateLatchTTL) {
		return
	}
	task := chatTranslateTask{
		bot: b, chatID: chatID, userID: userID, messageID: mru.MessageId,
		threadID: entry.Thread, provider: conv.Provider, text: entry.Text,
	}
	if !chatTranslateEnqueue(task) {
		chatTranslateReleaseLatch(client, task)
	}
}

// showsUpTake takes a key with SET NX for ttl; a Redis error or a key already held is not taken.
func showsUpTake(ctx context.Context, client *redis.Client, key string, ttl time.Duration) bool {
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	taken, err := client.SetNX(rCtx, key, "1", ttl).Result()
	return err == nil && taken
}

// chatTranslateReleaseLatch gives a message's latch back after a translation that posted nothing for a reason that
// may pass (a provider error, a paused breaker, a budget, a full queue, a shutdown), so another tap can try again. It
// runs on a context of its own, because the job's may be cancelled.
func chatTranslateReleaseLatch(client *redis.Client, task chatTranslateTask) {
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	if err := client.Del(ctx, showsUpTranslateLatchKey(task.chatID, task.messageID)).Err(); err != nil {
		log.WithField("chat_id", task.chatID).Debugf("[Chat] translate latch release failed: %s", chatRedisErrClass(err))
	}
}

func chatTranslateEnsureWorkers() {
	chatTranslateQueue = make(chan chatTranslateTask, chatTranslateQueueCapacity)
	for range chatTranslateWorkerCount {
		go chatTranslateWorker()
	}
}

func chatTranslateWorker() {
	defer error_handling.RecoverFromPanic("chatTranslateWorker", "Chat")
	for task := range chatTranslateQueue {
		func() {
			defer chatJobs.finish()
			defer error_handling.RecoverFromPanic("chatTranslateProcess", "Chat")
			if chatContext().Err() != nil {
				showsUpCount(&chatTranslateShedCount, "translate", "shed")
				chatTranslateReleaseLatch(chatRedisClient(), task)
				return
			}
			chatTranslateProcess(task)
		}()
	}
}

// chatTranslateEnqueue hands a translate job to the lane, shedding it when the process is draining or the queue is
// full.
func chatTranslateEnqueue(task chatTranslateTask) bool {
	chatEnsureWorkers()
	chatJobs.start()
	if chatDraining.Load() {
		chatJobs.finish()
		showsUpCount(&chatTranslateShedCount, "translate", "shed")
		return false
	}
	select {
	case chatTranslateQueue <- task:
		return true
	default:
		chatJobs.finish()
		showsUpCount(&chatTranslateShedCount, "translate", "shed")
		log.WithField("chat_id", task.chatID).Debug("[Chat] translate queue full, job shed")
		return false
	}
}

// chatTranslateProcessTask runs one translation: the breaker (read only), the hourly budgets, one provider call, the
// output filter and the framed reply. A provider error, a paused breaker, a budget refusal and a shutdown post nothing
// and give the latch back; SAME, a refusal and a blank answer post nothing and keep it. Nothing here is a provider
// failure of the group.
func chatTranslateProcessTask(task chatTranslateTask) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatJobTimeout)
	defer cancel()
	fields := log.Fields{"chat_id": task.chatID, "user_id": task.userID}

	client := chatRedisClient()
	if client == nil || !chatProviderConfigured(task.provider) || chatBreaker(task.provider).isPaused(task.chatID, raidNow()) {
		showsUpCount(&chatTranslateShedCount, "translate", "shed")
		chatTranslateReleaseLatch(client, task)
		return
	}
	switch chatReserveWith(client, task.chatID, task.userID, chatTranslateBudgetFamily,
		chatTranslateUserHourlyBudget, chatTranslateChatHourlyBudget, chatTranslateGlobalHourlyBudget) {
	case chatBudgetCapped:
		showsUpCount(&chatTranslateCappedCount, "translate", "capped")
		chatTranslateReleaseLatch(client, task)
		return
	case chatBudgetFault:
		showsUpCount(&chatTranslateShedCount, "translate", "shed")
		chatTranslateReleaseLatch(client, task)
		return
	}
	_, language := chatLanguageName(ctx, task.chatID)
	req := chatRequest{
		Static:    chatprompt.TranslateStatic(),
		Dynamic:   chatprompt.TranslateDynamic(language),
		User:      chatprompt.TranslateUser(task.text),
		MaxTokens: chatprompt.TranslateMaxTokens,
	}
	answer, err := chatConverse(ctx, root, chatCall{Lane: chatTranslateLane, ChatID: task.chatID}, task.provider, req)
	if err != nil {
		if root.Err() != nil || ctx.Err() != nil {
			showsUpCount(&chatTranslateShedCount, "translate", "shed")
		} else {
			showsUpCount(&chatTranslateFailedCount, "translate", "failed")
			log.WithFields(fields).Debugf("[Chat] the translation failed: %s", chatErrorClass(err))
		}
		chatTranslateReleaseLatch(client, task)
		return
	}
	if answer.Outcome == chatRefused {
		showsUpCount(&chatTranslateFailedCount, "translate", "failed")
		return
	}
	translated, same := chatprompt.ParseTranslate(answer.Text)
	if same {
		showsUpCount(&chatTranslateSameCount, "translate", "same")
		return
	}
	if translated = chatFilterReplyMax(translated, chatprompt.TranslateMaxRunes); translated == "" {
		showsUpCount(&chatTranslateFailedCount, "translate", "failed")
		return
	}
	guarded, guardStatus := chatTranslateGuardText(ctx, root, task, req, translated)
	switch guardStatus {
	case chatGuardShutdown:
		showsUpCount(&chatTranslateShedCount, "translate", "shed")
		chatTranslateReleaseLatch(client, task)
		return
	case chatGuardSilent:
		showsUpCount(&chatTranslateSameCount, "translate", "same")
		return
	case chatGuardDropped:
		showsUpCount(&chatTranslateFailedCount, "translate", "failed")
		return
	}
	chatTranslateSend(ctx, client, task, language, guarded)
}

func chatTranslateGuardText(ctx, root context.Context, task chatTranslateTask, req chatRequest, translated string) (string, chatGuardStatus) {
	guarded, _, status := chatGuardEnforce(ctx, root, chatGuardSpec[string]{
		Lane:     chatTranslateLane,
		ChatID:   task.chatID,
		Provider: task.provider,
		Req:      req,
		Initial:  translated,
		Texts:    []string{translated},
		Parse: func(retryAns chatAnswer) (string, []string, chatGuardParseOutcome) {
			t, isSame := chatprompt.ParseTranslate(retryAns.Text)
			if isSame {
				return "", nil, chatGuardParseSilent
			}
			t = chatFilterReplyMax(t, chatprompt.TranslateMaxRunes)
			if t == "" {
				return "", nil, chatGuardParseFailed
			}
			return t, []string{t}, chatGuardParsed
		},
	})
	return guarded, status
}

// showsUpTranslateReplyText formats a translation under its header line. Shared with TestShowsUpTextsFitEveryLocale.
func showsUpTranslateReplyText(header, translated string) string {
	return header + "\n" + translated
}

// chatTranslateSend posts the translation as a plain reply to the logged message, never without its target (a deleted
// message sends nothing), under the header that frames it as a translation; a text the log cut at 400 runes gets the
// header that says so. The sent message joins the feature's own messages, so a reply to it is a conversation.
func chatTranslateSend(ctx context.Context, client *redis.Client, task chatTranslateTask, language, translated string) {
	key := "showsup_translate_header"
	if utf8.RuneCountInString(task.text) >= chatprompt.TranslateMaxInputRunes {
		key = "showsup_translate_header_cut"
	}
	header := chatCannedTextWith(task.chatID, key, i18n.TranslationParams{"language": language})
	if header == "" {
		showsUpCount(&chatTranslateFailedCount, "translate", "failed")
		return
	}
	job := chatJob{bot: task.bot, chatID: task.chatID, userID: task.userID, messageID: task.messageID, threadID: task.threadID}
	sent, issued, err := chatSendReplyIssued(ctx, task.bot, job, showsUpTranslateReplyText(header, translated))
	if err != nil {
		showsUpCount(&chatTranslateFailedCount, "translate", "failed")
		log.WithFields(log.Fields{"chat_id": task.chatID, "user_id": task.userID}).Debugf("[Chat] the translation was not sent: %s", chatSendErrClass(err))
		if !issued || showsUpRateLimited(err) {
			chatTranslateReleaseLatch(client, task)
		}
		return
	}
	showsUpCount(&chatTranslateDoneCount, "translate", "done")
	if sent != nil {
		// A translation relays a member's text: it is remembered as such, so a quote of it never carries the bot's voice.
		if err := chatRememberRelay(client, task.chatID, sent.MessageId); err != nil {
			log.WithField("chat_id", task.chatID).Debugf("[Chat] translate reply not remembered: %s", chatRedisErrClass(err))
		}
	}
}
