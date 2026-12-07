package modules

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// Timezone rituals (Phase 39, SHOW-03, P39-13 to P39-17). With a ritual switched on, the group gets at most one short
// morning line (from 09:00) and one night line (from 22:00) in its own zone, each written by one call to the group's
// own provider in the persona and the group's language and sent with no notification. The Shows Up loop looks at the
// groups with a ritual on once a minute and hands a group to the ritual lane only inside its 15 minute window, only
// when the day's claim is free, the group is not already queued, a member spoke in the last 24 hours and after the last
// ritual line, and it is no Staff Group and not locked down: a quiet group takes no claim and is looked at again next
// minute. The lane claims the day before the provider call, so a ritual is sent at most once a day across replicas; a
// failure that sent nothing gives the claim back (at most three tries a day), an unknown send outcome keeps it, and a
// window that passed is never caught up. No member text goes into the request, and nothing here is a provider failure
// of the group.

const (
	// chatRitualQueueCapacity is how many ritual jobs wait at most; a full queue skips the group until the next tick.
	chatRitualQueueCapacity = 64
	// chatRitualWorkerCount is how many ritual lines are prepared at once on a replica.
	chatRitualWorkerCount = 2
	// chatRitualBudgetFamily is the budget family of the lane (xenobot:chat:rit:b:...).
	chatRitualBudgetFamily = "rit:b"
	// chatRitualLane names the lane in the provider call's log line.
	chatRitualLane = "ritual"
)

var (
	// showsUpRitualMorningHour and showsUpRitualNightHour are the local hours the two rituals start at, and
	// showsUpRitualWindow how long after the slot a ritual may still be sent.
	showsUpRitualMorningHour = 9
	showsUpRitualNightHour   = 22
	showsUpRitualWindow      = 15 * time.Minute
	// showsUpRitualClaimTTL is how long a day's claim and try count live (longer than any local day), and
	// showsUpRitualMaxTries how many times a day a ritual is tried before the day is given up.
	showsUpRitualClaimTTL = 36 * time.Hour
	showsUpRitualMaxTries = 3
	// showsUpRitualSeenWithin is how recent a member's message must be, showsUpRitualSeenTTL how long the note of the
	// newest one lives and showsUpRitualLastTTL how long the time of the last ritual line is kept.
	showsUpRitualSeenWithin = 24 * time.Hour
	showsUpRitualSeenTTL    = 36 * time.Hour
	showsUpRitualLastTTL    = 72 * time.Hour
	// showsUpRitualPage is how many groups one tick lists.
	showsUpRitualPage = 500
	// chatRitualChatHourlyBudget is the ritual calls one group may cost in one UTC hour
	// and chatRitualGlobalHourlyBudget those of the whole bot.
	chatRitualChatHourlyBudget   int64 = 2
	chatRitualGlobalHourlyBudget int64 = 300
	// showsUpRitualOwner and showsUpRitualSwitch read the owner's Conversations setting and the admins' switches fresh;
	// variables so a test can make them fail.
	showsUpRitualOwner  = chatconv.GetFresh
	showsUpRitualSwitch = presence.GetFresh

	chatRitualQueue chan chatRitualTask
	// chatRitualProcess runs one ritual job; a variable so the goroutine reaches the send only through it.
	chatRitualProcess = chatRitualProcessTask

	// showsUpRitualMu guards the listing cursor and the set of rituals queued on this replica.
	showsUpRitualMu     sync.Mutex
	showsUpRitualCursor = presence.RitualCursorStart
	showsUpRitualQueued = map[string]struct{}{}

	// The ritual counters (P39-23), in memory per replica: a line sent; a look at a due group that was silent; a ritual
	// not handed or not tried (a Staff Group, a lockdown, a switch off, a full queue, a shutdown, the day's tries used
	// up); and a try that failed (a paused breaker, a budget, a provider error or refusal, an empty line, a send).
	showsUpRitualSentCount    atomic.Int64
	showsUpRitualSilentCount  atomic.Int64
	showsUpRitualSkippedCount atomic.Int64
	showsUpRitualFailedCount  atomic.Int64
)

// chatRitualTask is one ritual the loop handed to the lane: the group, the kind and the group's day.
type chatRitualTask struct {
	bot    *gotgbot.Bot
	chatID int64
	kind   string
	day    string
}

func (t chatRitualTask) key() string {
	return strconv.FormatInt(t.chatID, 10) + ":" + t.kind + ":" + t.day
}

func showsUpSeenKey(chatID int64) string { return presenceChatTag(chatID) + "seen" }

func showsUpRitualLastKey(chatID int64) string { return presenceChatTag(chatID) + "rit:last" }

func showsUpRitualClaimKey(chatID int64, kind, day string) string {
	return presenceChatTag(chatID) + "rit:" + kind + ":" + day
}

func showsUpRitualTryKey(chatID int64, kind, day string) string {
	return presenceChatTag(chatID) + "rit:try:" + kind + ":" + day
}

// showsUpRitualOffset is the group's stable minute offset in 0..29 (the chat ID modulo 30), which spreads the groups
// over the first half hour of a slot.
func showsUpRitualOffset(chatID int64) int {
	return int(((chatID % 30) + 30) % 30)
}

// showsUpRitualSlot is the start of the kind's ritual on the local day of local, and false when that wall-clock time
// does not exist in the zone that day: time.Date moves a time in a spring-forward gap out of it, and such a ritual is
// skipped that day instead of being sent at the moved time.
func showsUpRitualSlot(local time.Time, kind string, chatID int64) (time.Time, bool) {
	hour := showsUpRitualMorningHour
	if kind == chatprompt.RitualNight {
		hour = showsUpRitualNightHour
	}
	minute := showsUpRitualOffset(chatID)
	slot := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, local.Location())
	return slot, slot.Hour() == hour && slot.Minute() == minute
}

// showsUpRitualDue reports whether now is inside the kind's window in loc (from the slot to the slot plus
// showsUpRitualWindow), and the group's day (yyyymmdd) when it is.
func showsUpRitualDue(now time.Time, loc *time.Location, kind string, chatID int64) (string, bool) {
	local := now.In(loc)
	slot, exists := showsUpRitualSlot(local, kind, chatID)
	if !exists || local.Before(slot) || !local.Before(slot.Add(showsUpRitualWindow)) {
		return "", false
	}
	return local.Format("20060102"), true
}

// showsUpNoteSeen notes the newest member message of the group for the silent-group check: one SET of the unix time,
// kept showsUpRitualSeenTTL. Best effort.
func showsUpNoteSeen(ctx context.Context, client *redis.Client, chatID int64) {
	if client == nil {
		return
	}
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	if err := client.Set(rCtx, showsUpSeenKey(chatID), showsUpNow().Unix(), showsUpRitualSeenTTL).Err(); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Presence] a member's message could not be noted for the rituals: %s", chatRedisErrClass(err))
	}
}

// showsUpSeenWatch is the last step of the conversation watcher (P39-16): it reads the group's presence settings only
// through the update's memo (presenceSettingsPeek, never a read of its own) and writes one SET only when a ritual is
// on, so a group with rituals off costs no read and no Redis call.
func showsUpSeenWatch(ctx *ext.Context, chatID int64) {
	settings, ok := presenceSettingsPeek(ctx)
	if !ok || (!settings.RitualMorning && !settings.RitualNight) {
		return
	}
	showsUpNoteSeen(context.Background(), chatRedisClient(), chatID)
}

// showsUpRitualHeard reports whether a member's message was seen in the last showsUpRitualSeenWithin and after the last
// ritual line (P39-16). A read that fails counts as silent.
func showsUpRitualHeard(ctx context.Context, client *redis.Client, chatID int64, now time.Time) bool {
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	values, err := client.MGet(rCtx, showsUpSeenKey(chatID), showsUpRitualLastKey(chatID)).Result()
	if err != nil || len(values) != 2 {
		return false
	}
	unix := func(v any) int64 {
		text, _ := v.(string)
		n, _ := strconv.ParseInt(text, 10, 64)
		return n
	}
	seen, last := unix(values[0]), unix(values[1])
	return seen > 0 && now.Unix()-seen <= int64(showsUpRitualSeenWithin.Seconds()) && seen > last
}

// runShowsUpRitualCycle is the ritual part of a tick (P39-17): it lists the next page of groups with a ritual on and
// hands each ritual that is due and may be sent to the lane. It returns how many it handed. Without a provider on this
// server or without Redis it does nothing.
func runShowsUpRitualCycle(ctx context.Context, b *gotgbot.Bot) int {
	if ctx.Err() != nil || chatDraining.Load() || !chatAnyProviderConfigured() {
		return 0
	}
	client := chatRedisClient()
	if client == nil {
		return 0
	}
	now, handed := showsUpNow(), 0
	for _, group := range showsUpRitualNextPage(ctx) {
		if ctx.Err() != nil {
			break
		}
		for _, kind := range showsUpRitualKinds(group) {
			if showsUpRitualOffer(ctx, b, client, group.ChatID, kind, now) {
				handed++
			}
		}
	}
	return handed
}

// showsUpRitualKinds is the rituals a listed group has on.
func showsUpRitualKinds(group presence.RitualChat) []string {
	kinds := make([]string, 0, 2)
	if group.Morning {
		kinds = append(kinds, chatprompt.RitualMorning)
	}
	if group.Night {
		kinds = append(kinds, chatprompt.RitualNight)
	}
	return kinds
}

// showsUpRitualNextPage reads the groups with a ritual on after the cursor and moves it; a short page starts the next
// tick from the beginning again, and an empty tail page after a full page wraps in the same tick. A read that fails lists nothing.
func showsUpRitualNextPage(ctx context.Context) []presence.RitualChat {
	showsUpRitualMu.Lock()
	after := showsUpRitualCursor
	showsUpRitualMu.Unlock()
	readCtx, cancel := context.WithTimeout(ctx, showsUpRecordTimeout)
	defer cancel()
	groups, err := presence.ListRitualChats(readCtx, after, showsUpRitualPage)
	if err != nil {
		log.Debug("[Presence] the groups with a ritual on could not be listed")
		return nil
	}
	if len(groups) == 0 && after != presence.RitualCursorStart {
		groups, err = presence.ListRitualChats(readCtx, presence.RitualCursorStart, showsUpRitualPage)
		if err != nil {
			showsUpRitualMu.Lock()
			showsUpRitualCursor = presence.RitualCursorStart
			showsUpRitualMu.Unlock()
			log.Debug("[Presence] the groups with a ritual on could not be listed")
			return nil
		}
	}
	showsUpRitualMu.Lock()
	if len(groups) < showsUpRitualPage {
		showsUpRitualCursor = presence.RitualCursorStart
	} else {
		showsUpRitualCursor = groups[len(groups)-1].ChatID
	}
	showsUpRitualMu.Unlock()
	return groups
}

// showsUpRitualOffer hands one ritual of a group to the lane, checked in the design's order before any claim (P39-17):
// the local time inside the window, the day's claim not taken, the ritual not already queued on this replica, the group
// heard from, no Staff Group and no lockdown. A ritual skipped here takes no claim and counts no try.
func showsUpRitualOffer(ctx context.Context, b *gotgbot.Bot, client *redis.Client, chatID int64, kind string, now time.Time) bool {
	day, due := showsUpRitualDue(now, chatClock(ctx, chatID), kind, chatID)
	if !due || showsUpRitualClaimed(ctx, client, chatID, kind, day) {
		return false
	}
	task := chatRitualTask{bot: b, chatID: chatID, kind: kind, day: day}
	if !showsUpRitualQueue(task.key()) {
		return false
	}
	switch {
	case !showsUpRitualHeard(ctx, client, chatID, now):
		showsUpCount(&showsUpRitualSilentCount, "ritual", "silent")
	case presenceIsStaffGroup(chatID) || presenceIsLockedDown(chatID):
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
	case chatRitualEnqueue(task):
		return true
	}
	showsUpRitualUnqueue(task.key())
	return false
}

// showsUpRitualClaimed reports whether the day's claim of the ritual is taken; a read that fails counts as taken.
func showsUpRitualClaimed(ctx context.Context, client *redis.Client, chatID int64, kind, day string) bool {
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	n, err := client.Exists(rCtx, showsUpRitualClaimKey(chatID, kind, day)).Result()
	return err != nil || n > 0
}

// showsUpRitualQueue marks a ritual as queued on this replica and reports whether it was not already.
func showsUpRitualQueue(key string) bool {
	showsUpRitualMu.Lock()
	defer showsUpRitualMu.Unlock()
	if _, ok := showsUpRitualQueued[key]; ok {
		return false
	}
	showsUpRitualQueued[key] = struct{}{}
	return true
}

// showsUpRitualUnqueue forgets a queued ritual: the job ended, or it was never queued.
func showsUpRitualUnqueue(key string) {
	showsUpRitualMu.Lock()
	defer showsUpRitualMu.Unlock()
	delete(showsUpRitualQueued, key)
}

func chatRitualEnsureWorkers() {
	chatRitualQueue = make(chan chatRitualTask, chatRitualQueueCapacity)
	for range chatRitualWorkerCount {
		go chatRitualWorker()
	}
}

func chatRitualWorker() {
	defer error_handling.RecoverFromPanic("chatRitualWorker", "Chat")
	for task := range chatRitualQueue {
		func() {
			defer chatJobs.finish()
			defer showsUpRitualUnqueue(task.key())
			defer error_handling.RecoverFromPanic("chatRitualProcess", "Chat")
			if chatContext().Err() != nil {
				showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
				return
			}
			chatRitualProcess(task)
		}()
	}
}

// chatRitualEnqueue hands a ritual job to the lane, skipping it when the process is draining or the queue is full.
func chatRitualEnqueue(task chatRitualTask) bool {
	chatEnsureWorkers()
	chatJobs.start()
	if chatDraining.Load() {
		chatJobs.finish()
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return false
	}
	select {
	case chatRitualQueue <- task:
		return true
	default:
		chatJobs.finish()
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		log.WithField("chat_id", task.chatID).Debug("[Chat] ritual queue full, the group waits for the next tick")
		return false
	}
}

// showsUpRitualEnd is how a ritual job ended.
type showsUpRitualEnd int

const (
	// showsUpRitualLost: the claim was taken by another replica or an earlier job; nothing is written.
	showsUpRitualLost showsUpRitualEnd = iota
	// showsUpRitualGiveBack: nothing was sent and the ritual may be tried again inside the window.
	showsUpRitualGiveBack
	// showsUpRitualKeep: the claim stays (a line sent, an unknown send outcome, the day's tries used up).
	showsUpRitualKeep
)

// chatRitualProcessTask runs one ritual (P39-17): the claim, the Staff Group and lockdown checks, the fresh owner and
// switch reads, the silent-group check, the try count, the breaker (read only), the budgets, one provider call and a
// quiet send in the main chat. Every failure that sent nothing gives the claim back; nothing here is a provider failure
// of the group.
func chatRitualProcessTask(task chatRitualTask) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatJobTimeout)
	defer cancel()
	client := chatRedisClient()
	if client == nil {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return
	}
	end, why := chatRitualRun(ctx, root, client, task)
	fields := log.Fields{"chat_id": task.chatID}
	if end == showsUpRitualGiveBack {
		record, cancelRecord := showsUpRecordContext(ctx)
		defer cancelRecord()
		if err := client.Del(record, showsUpRitualClaimKey(task.chatID, task.kind, task.day)).Err(); err != nil {
			log.WithFields(fields).Debugf("[Chat] the ritual claim could not be given back: %s", chatRedisErrClass(err))
		}
	}
	log.WithFields(fields).Debugf("[Chat] %s ritual: %s", task.kind, why)
}

// chatRitualRun is the ritual job's steps; it reports how the claim ends and why, and counts the outcome.
func chatRitualRun(ctx, root context.Context, client *redis.Client, task chatRitualTask) (showsUpRitualEnd, string) {
	day, due := showsUpRitualDue(showsUpNow(), chatClock(ctx, task.chatID), task.kind, task.chatID)
	if !due || day != task.day {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualLost, "outside window"
	}
	if !showsUpTake(ctx, client, showsUpRitualClaimKey(task.chatID, task.kind, task.day), showsUpRitualClaimTTL) {
		return showsUpRitualLost, "claimed elsewhere"
	}
	provider, why := chatRitualAllowed(ctx, client, task)
	if why == "silent" {
		showsUpCount(&showsUpRitualSilentCount, "ritual", "silent")
		return showsUpRitualGiveBack, why
	}
	if why != "" {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualGiveBack, why
	}
	if tries, err := showsUpRitualCountTry(ctx, client, task); err != nil {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "try count failed"
	} else if tries > int64(showsUpRitualMaxTries) {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualKeep, "the day's tries are used up"
	}
	if chatBreaker(provider).isPaused(task.chatID, raidNow()) {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "provider paused"
	}
	if chatReserveChat(client, task.chatID, chatRitualBudgetFamily,
		chatRitualChatHourlyBudget, chatRitualGlobalHourlyBudget) != chatBudgetReserved {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "budget"
	}
	req := chatRitualRequest(ctx, task)
	answer, err := chatConverse(ctx, root, chatCall{Lane: chatRitualLane, ChatID: task.chatID}, provider, req)
	if err != nil {
		if root.Err() != nil || errors.Is(err, context.Canceled) {
			showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
			return showsUpRitualGiveBack, "shutdown"
		}
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "provider error " + chatErrorClass(err)
	}
	text := ""
	if answer.Outcome != chatRefused {
		text = chatFilterReplyMax(answer.Text, chatprompt.RitualMaxRunes)
	}
	if text == "" {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "no line"
	}
	guarded, end, why := chatRitualGuardLine(ctx, root, task, provider, req, text)
	if why != "" {
		return end, why
	}
	return chatRitualSend(ctx, root, client, task, guarded)
}

func chatRitualGuardLine(ctx, root context.Context, task chatRitualTask, provider string, req chatRequest, text string) (string, showsUpRitualEnd, string) {
	guarded, _, status := chatGuardEnforce(ctx, root, chatGuardSpec[string]{
		Lane:     chatRitualLane,
		ChatID:   task.chatID,
		Provider: provider,
		Req:      req,
		Initial:  text,
		Texts:    []string{text},
		Parse: chatGuardParsePlain(func(a chatAnswer) string {
			return chatFilterReplyMax(a.Text, chatprompt.RitualMaxRunes)
		}),
	})
	switch status {
	case chatGuardShutdown:
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return "", showsUpRitualGiveBack, "shutdown"
	case chatGuardDropped:
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return "", showsUpRitualKeep, "lexical guard"
	}
	return guarded, showsUpRitualKeep, ""
}

// chatRitualAllowed runs the job's own checks after the claim: no Staff Group and no lockdown (both fail closed), the
// owner's Conversations on with a configured provider and the admins' switch of the kind on (both read fresh), and the
// group heard from. It returns the provider and "" when the ritual may be tried, else the reason ("silent" for a quiet
// group).
func chatRitualAllowed(ctx context.Context, client *redis.Client, task chatRitualTask) (string, string) {
	if presenceIsStaffGroup(task.chatID) {
		return "", "staff group"
	}
	if presenceIsLockedDown(task.chatID) {
		return "", "lockdown"
	}
	conv, err := showsUpRitualOwner(ctx, task.chatID)
	if err != nil || !conv.Enabled || !chatProviderConfigured(conv.Provider) {
		return "", "conversations off or unreadable"
	}
	settings, err := showsUpRitualSwitch(ctx, task.chatID)
	on := settings.RitualMorning
	if task.kind == chatprompt.RitualNight {
		on = settings.RitualNight
	}
	if err != nil || !on {
		return "", "switch off or unreadable"
	}
	if !showsUpRitualHeard(ctx, client, task.chatID, showsUpNow()) {
		return "", "silent"
	}
	return conv.Provider, ""
}

// showsUpRitualCountTry counts one try of the day's ritual and returns the count.
func showsUpRitualCountTry(ctx context.Context, client *redis.Client, task chatRitualTask) (int64, error) {
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	key := showsUpRitualTryKey(task.chatID, task.kind, task.day)
	pipe := client.TxPipeline()
	count := pipe.Incr(rCtx, key)
	pipe.Expire(rCtx, key, showsUpRitualClaimTTL)
	if _, err := pipe.Exec(rCtx); err != nil {
		return 0, err
	}
	return count.Val(), nil
}

// chatRitualRequest builds the ritual's request (P39-13): the persona as the static text (so the prompt cache is
// shared), the group's dynamic block with today's date and weekday and the admins' tone and card, and the code-owned
// ritual instruction with the reply-language reminder as the user text. No member text is in it.
func chatRitualRequest(ctx context.Context, task chatRitualTask) chatRequest {
	code, language := chatLanguageName(ctx, task.chatID)
	replyLanguage := chatprompt.ReplyLanguageName(code, language)
	local := showsUpNow().In(chatClock(ctx, task.chatID))
	title := ""
	if chat, err := chats.GetChatBasicInfoCachedContext(ctx, task.chatID); err == nil && chat != nil {
		title = chat.ChatName
	}
	voice := chatVoiceOf(ctx, task.chatID, 0)
	user := chatprompt.RitualUser(task.kind)
	if reminder := chatprompt.ReplyLanguageReminder(replyLanguage); reminder != "" {
		user += "\n\n" + reminder
	}
	return chatRequest{
		Static: chatprompt.StaticFor(code),
		Dynamic: chatprompt.Dynamic(chatprompt.Chat{
			Title: title, Language: language, Date: local.Format("2006-01-02") + " (" + local.Weekday().String() + ")",
			BotUsername: task.bot.Username, Tone: voice.Tone, Card: voice.Card, ReplyLanguage: replyLanguage,
		}),
		User:      user,
		MaxTokens: chatprompt.RitualMaxTokens,
	}
}

// chatRitualSend posts the line as a plain message in the group's main chat with no notification. A sent line records
// the time of the last ritual and joins the feature's own messages; a rate limit, which sent nothing, gives the claim
// back; any other failure, a shutdown cut included, keeps it, because the line may have been sent.
func chatRitualSend(ctx, root context.Context, client *redis.Client, task chatRitualTask, text string) (showsUpRitualEnd, string) {
	var sent *gotgbot.Message
	err, issued := showsUpPaced(ctx, func(callCtx context.Context) error {
		var sendErr error
		sent, sendErr = task.bot.SendMessageWithContext(callCtx, task.chatID, text, &gotgbot.SendMessageOpts{
			DisableNotification: true,
			LinkPreviewOptions:  &gotgbot.LinkPreviewOptions{IsDisabled: true},
		})
		return sendErr
	})
	switch {
	case err == nil:
	case !issued && root.Err() != nil:
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualGiveBack, "shutdown"
	case !issued || (root.Err() == nil && showsUpRateLimited(err)):
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "rate limited"
	default:
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		log.WithField("chat_id", task.chatID).Warnf("[Chat] the ritual line could not be sent: %s", chatSendErrClass(err))
		return showsUpRitualKeep, "send outcome unknown"
	}
	showsUpCount(&showsUpRitualSentCount, "ritual", "sent")
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	if err := client.Set(record, showsUpRitualLastKey(task.chatID), showsUpNow().Unix(), showsUpRitualLastTTL).Err(); err != nil {
		log.WithField("chat_id", task.chatID).Debugf("[Chat] the time of the ritual line could not be stored: %s", chatRedisErrClass(err))
	}
	if sent != nil {
		if err := chatRecordBotTurn(client, task.chatID, 0, chatHistoryEntry{
			Text:      text,
			MessageID: sent.MessageId,
			At:        showsUpNow().Unix(),
		}); err != nil {
			log.WithField("chat_id", task.chatID).Debugf("[Chat] the ritual line could not be remembered: %s", chatRedisErrClass(err))
		}
	}
	return showsUpRitualKeep, "sent"
}
