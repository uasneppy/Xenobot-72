package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatreply"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// The conversation pool (Phase 20): a buffered queue and a fixed set of workers, shaped like the
// raid AI pool. A job, in order: the per-user cooldown, the provider's breaker, the hourly budgets,
// the typing action, the transcript, the request, the provider call, the output filter, the reply,
// the record of the exchange and the counters. Every provider call and every send derives from
// the pool's root context, which StopChat cancels first.

const (
	// chatQueueCapacity is how many jobs wait at most; a full queue sheds.
	chatQueueCapacity = 64
	// chatWorkerCount is how many replies are prepared at once on a replica.
	chatWorkerCount = 3
	// chatJobTimeout bounds one job: the provider call (40 s with its retry) and the reply.
	chatJobTimeout = 60 * time.Second
	// chatAmbientContextLimit is how many recent same-thread room log entries are offered as
	// ambient context when double-gated Owner + Admin switches are on. It was 8 and is doubled;
	// /referendum reads the same constant for the stretch it quotes.
	chatAmbientContextLimit = 16
	// chatActiveFloorTTL is the 60s continuation window opened after a conversational reply.
	chatActiveFloorTTL = 60 * time.Second
)

var (
	// chatUserHourlyBudget, chatChatHourlyBudget and chatGlobalHourlyBudget are the replies one
	// member may get in one group, one group may get and the whole bot may give in one UTC hour.
	// Package variables only so a test can shrink them.
	chatUserHourlyBudget   int64 = 12
	chatChatHourlyBudget   int64 = 80
	chatGlobalHourlyBudget int64 = 800

	// chatActiveFloorBurstLimit caps consecutive unaddressed active-floor replies per floor epoch.
	chatActiveFloorBurstLimit int64 = 4

	// chatCooldown is the least time between two replies to one member in one group. A variable
	// only so a test can shorten it.
	chatCooldown = 5 * time.Second

	// chatStopWait is how long StopChat waits for the jobs in flight.
	chatStopWait = 2 * time.Second
)

// chatJob is one addressed message waiting for its reply. It holds the speaker's first name and
// text for the prompt, and IDs only for Telegram and the guards.
type chatJob struct {
	bot       *gotgbot.Bot
	chatID    int64
	chatTitle string
	userID    int64
	// messageID is the message the reply goes to, the last of a burst; joinedIDs are the burst's earlier ones.
	messageID int64
	joinedIDs []int64
	// sentAt is the addressed message's Telegram date (unix seconds, the first of a burst); the notes writer compares it with the member's forget marker.
	sentAt          int64
	quotedMessageID int64
	quotedFromBot   bool
	threadID        int64
	provider        string
	turn            chatprompt.Turn
	quoted          *chatprompt.Turn
	// quoteSearch is the quoted text the recall search adds to the member's own words (chatQuoteSearchText).
	quoteSearch string
	media       []chatMediaRef
	hasText     bool
	// audioSeen is how many voice messages or audio files the turn carries (the message and the one
	// it replies to), whether or not they can be sent: the request says so when the provider got fewer.
	audioSeen int
	// allowMissingReply sends the reply even when the message it answers is gone. The zero value
	// keeps a conversation reply silent for a deleted message; a brief sets it because the
	// command it answers is deleted right after the handler returns.
	allowMissingReply bool
	// activeFloor marks an unaddressed follow-up admitted under the 60s active-floor window.
	activeFloor bool
	// memoryNotes are the speaker's own notes of this group, read by chatProcessJob when the owner has
	// memories on; the request builder puts them in the user text.
	memoryNotes []string
	// recentBot is the text of the bot's last few turns of the topic transcript, read by chatPrepareJobRequest
	// for the repetition guard.
	recentBot []string
	// lore is the group's lore items, read by chatProcessJob when the group has lore switched on; the
	// request builder puts them first in the user text as untrusted background.
	lore []string
	// summary is the topic's rolling summary, read alongside lore for Background (Phase 49).
	summary string
	// lorebookAlways and lorebookHits are matched admin-written lorebook entries (Phase 49).
	lorebookAlways []chatprompt.LorebookItem
	lorebookHits   []chatprompt.LorebookItem
	// recallChunks and kbChunks are the meaning-matched old log chunks and knowledge
	// chunks for this reply (Phase 50), filled only by conversation-reply preparation.
	recallChunks []chatprompt.Recalled
	kbChunks     []string
	// staffMemo caches presenceIsStaffGroup(job.chatID) across steps of one reply job.
	staffMemo *bool
	// banterKind is "sticker" or "gif" for a bare sticker or GIF that replies to the bot (Phase 39, P39-11), else
	// empty: only then does the job try an answer in kind. banterEmoji is the incoming sticker's emoji for mood matching.
	banterKind  string
	banterEmoji string
	// pres is the job's one read of the group's presence settings, made by chatJobPresence; request building reuses
	// it, so the answer-in-kind branch adds no read.
	pres *presenceSettingsMemo
	// authority is what accepting the turn learned about its speaker, and speakerTrusted the directive
	// trust the worker computes from it, strictly in Go and for the current turn only.
	authority      chatTurnAuthority
	speakerTrusted bool
	// aside marks a message that replies to somebody else, which never joins the member's other messages.
	aside bool
	// albumID is the media group of the message; forwarded marks a turn that holds a forwarded text, which gets no
	// directive trust and writes no notes about the member.
	albumID   string
	forwarded bool
	// waited marks a job that stood in the intake (a burst, a cooldown, a busy topic), so the worker checks that
	// conversations are still on; cooldownTries counts the cooldowns it waited out.
	waited        bool
	cooldownTries int
	// stopTyping ends the refreshed "typing" of the running job; every send of the job calls it first.
	stopTyping func()
}

var (
	chatWorkersOnce sync.Once
	chatQueue       chan chatJob
	// chatJobs counts the jobs queued or running; a counter and not a sync.WaitGroup, for the
	// reason raidPostTracker gives.
	chatJobs raidPostTracker
	// chatDraining is set by StopChat, so a late message is shed instead of queued.
	chatDraining atomic.Bool
	// chatProcess runs one job (chatProcessJob, set in init because a job can go back to the intake); a variable
	// only so a test can install a gated one.
	chatProcess func(chatJob)
	// chatProviderOf returns a provider's adapter; a variable only so a test can swap it.
	chatProviderOf = chatProviderFor
)

func init() { chatProcess = chatProcessJob }

// chatPoolContext holds the context every call of the pool derives from.
var chatPoolContext struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
}

// chatContext returns the pool's root context, creating it on first use.
func chatContext() context.Context {
	chatPoolContext.mu.Lock()
	defer chatPoolContext.mu.Unlock()
	if chatPoolContext.ctx == nil {
		chatPoolContext.ctx, chatPoolContext.cancel = context.WithCancel(context.Background())
	}
	return chatPoolContext.ctx
}

// chatCancel cancels the root context, creating it first when no job ever ran.
func chatCancel() {
	chatContext()
	chatPoolContext.mu.Lock()
	defer chatPoolContext.mu.Unlock()
	chatPoolContext.cancel()
}

// The breakers, one per provider, each of its own state: five provider failures in a group pause
// that group's conversations on that provider for 5 minutes; a rejected key or account, a long
// rate limit or Gemini's daily quota pauses the provider for every group.
var chatBreakers = map[string]*memberReqAIBreaker{
	chatconv.ProviderAnthropic:   newMemberReqAIBreaker(),
	chatconv.ProviderGoogle:      newMemberReqAIBreaker(),
	chatconv.ProviderFeatherless: newMemberReqAIBreaker(),
}

// chatBreaker returns a provider's breaker.
func chatBreaker(provider string) *memberReqAIBreaker {
	if breaker, ok := chatBreakers[provider]; ok {
		return breaker
	}
	return chatBreakers[chatconv.ProviderAnthropic]
}

// The in-memory counters, per replica, for the developer /stats.
var (
	chatAnsweredCount atomic.Int64
	chatRefusedCount  atomic.Int64
	chatFailedCount   atomic.Int64
	chatShedCount     atomic.Int64
	chatCappedCount   atomic.Int64
)

// chatStatsSection is the conversation part of the developer /stats: numbers of this replica since
// its last restart, no text and no ID.
func chatStatsSection() string {
	return fmt.Sprintf(
		"\n    <b>Conversations:</b> answered %d, refused %d, failed %d, shed %d, capped %d",
		chatAnsweredCount.Load(), chatRefusedCount.Load(), chatFailedCount.Load(), chatShedCount.Load(), chatCappedCount.Load(),
	) + chatBriefStatsSection() + chatReactStatsSection() + chatChimeStatsSection() + chatToysStatsSection() + chatMemoryStatsSection() + chatLoreStatsSection() + followupStatsSection() + chatGuardStatsSection()
}

func chatEnsureWorkers() {
	chatWorkersOnce.Do(func() {
		chatQueue = make(chan chatJob, chatQueueCapacity)
		chatContext()
		for range chatWorkerCount {
			go chatWorker()
		}
		chatBriefEnsureWorkers()
		chatPresenceEnsureWorkers()
		chatChimeEnsureWorkers()
		chatToysEnsureWorkers()
		chatMemoryEnsureWorkers()
		chatLoreEnsureWorkers()
		chatSummaryEnsureWorkers()
		chatEmbedEnsureWorkers()
		chatCaptionEnsureWorkers()
		chatTranslateEnsureWorkers()
		chatRitualEnsureWorkers()
	})
}

func chatWorker() {
	defer error_handling.RecoverFromPanic("chatWorker", "Chat")
	for job := range chatQueue {
		for run := true; run; {
			chatRunJob(job)
			job, run = chatTopicNext(job.topic())
		}
	}
}

// chatRunJob runs one job of the queue.
func chatRunJob(job chatJob) {
	defer chatJobs.finish()
	defer error_handling.RecoverFromPanic("chatProcess", "Chat")
	if chatContext().Err() != nil || (job.waited && !chatStillOn(job.chatID)) {
		chatShedCount.Add(1)
		return
	}
	chatProcess(job)
}

// chatEnqueue hands a job to the pool, or keeps it waiting while its topic is being answered. It sheds the job
// when the queue is full, too many wait for the topic or the process is draining. A shed job gets no reply and
// no line.
func chatEnqueue(job chatJob) bool {
	chatEnsureWorkers()
	chatJobs.start()
	if chatTopicQueue(job) {
		return true
	}
	chatJobs.finish()
	chatShedCount.Add(1)
	log.WithFields(log.Fields{"chat_id": job.chatID, "user_id": job.userID}).Debug("[Chat] queue full, message shed")
	return false
}

// chatCooldownKey is one member's cooldown in one group.
func chatCooldownKey(chatID, userID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:cd:" + strconv.FormatInt(userID, 10)
}

// chatTakeCooldown claims the member's cooldown. A member inside it waits for it (chatWaitForCooldown); a
// Redis error is no claim.
func chatTakeCooldown(ctx context.Context, client *redis.Client, chatID, userID int64) bool {
	return chatClaimCooldown(ctx, client, chatCooldownKey(chatID, userID), chatCooldown)
}

// chatClaimCooldown claims one cooldown key for the span; a Redis error is no claim.
func chatClaimCooldown(ctx context.Context, client *redis.Client, key string, span time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	won, err := client.SetNX(ctx, key, "1", span).Result()
	return err == nil && won
}

// chatBudgetResult is what the hourly budgets said.
type chatBudgetResult int

const (
	chatBudgetReserved chatBudgetResult = iota
	chatBudgetCapped
	chatBudgetFault
)

// chatReserve takes the member's unit first, then the group's, then the fleet's, and stops at the
// first refusal or error, so a member over their own allowance spends neither shared unit.
func chatReserve(client *redis.Client, chatID, userID int64) chatBudgetResult {
	return chatReserveWith(client, chatID, userID, "b", chatUserHourlyBudget, chatChatHourlyBudget, chatGlobalHourlyBudget)
}

// chatReserveWith is chatReserve for one family of budgets (b for conversations, brief:b for
// briefs) with its own limits.
type chatBudgetStep struct {
	key   string
	limit int64
}

func chatReserveSteps(client *redis.Client, steps []chatBudgetStep) chatBudgetResult {
	for _, step := range steps {
		allowed, err := raidAIBudgetTake(client, step.key, step.limit)
		if err != nil {
			return chatBudgetFault
		}
		if !allowed {
			return chatBudgetCapped
		}
	}
	return chatBudgetReserved
}

func chatReserveWith(client *redis.Client, chatID, userID int64, family string, userLimit, chatLimit, globalLimit int64) chatBudgetResult {
	stamp := raidAIHourStamp(raidNow())
	chat := strconv.FormatInt(chatID, 10)
	return chatReserveSteps(client, []chatBudgetStep{
		{chatKeyPrefix + family + ":u:" + chat + ":" + strconv.FormatInt(userID, 10) + ":" + stamp, userLimit},
		{chatKeyPrefix + family + ":c:" + chat + ":" + stamp, chatLimit},
		{chatKeyPrefix + family + ":g:" + stamp, globalLimit},
	})
}

func chatReserveChat(client *redis.Client, chatID int64, family string, chatLimit, globalLimit int64) chatBudgetResult {
	stamp := raidAIHourStamp(raidNow())
	chat := strconv.FormatInt(chatID, 10)
	return chatReserveSteps(client, []chatBudgetStep{
		{chatKeyPrefix + family + ":c:" + chat + ":" + stamp, chatLimit},
		{chatKeyPrefix + family + ":g:" + stamp, globalLimit},
	})
}

// chatIsSilenceReply reports whether a model reply is chatprompt.SilenceToken and nothing else: spaces,
// quotes around it and end punctuation are not a message.
func chatIsSilenceReply(text string) bool {
	const quotes = " \t\r\n\"'`«»„“”‘’"
	core := strings.TrimLeft(strings.TrimSpace(text), quotes)
	return strings.TrimRight(core, quotes+".,!?;:…。") == chatprompt.SilenceToken
}

// chatArmActiveFloor opens or refreshes the 60s active-floor window for (chatID, threadID) using
// chatContext() so StopChat never writes floor state during shutdown. A turn that continues an open
// floor passes refreshOnly: it extends the window only while the floor key still exists (SET ... XX),
// so a human-to-human reply that closed the floor while this turn's provider call was in flight
// stays closed instead of being reopened by the older turn. An addressed turn opens the floor.
func chatArmActiveFloor(ctx context.Context, chatID, threadID int64, refreshOnly bool) {
	root := chatContext()
	if root.Err() != nil {
		return
	}
	client := chatRedisClient()
	if client == nil {
		return
	}
	rCtx, cancel := context.WithTimeout(root, chatRedisTimeout)
	defer cancel()
	key := presenceActiveFloorKey(chatID, threadID)
	var err error
	if refreshOnly {
		err = client.SetXX(rCtx, key, "1", chatActiveFloorTTL).Err()
		if errors.Is(err, redis.Nil) {
			// The floor was closed meanwhile: nothing to extend, and nothing to log.
			err = nil
		}
	} else {
		err = client.Set(rCtx, key, "1", chatActiveFloorTTL).Err()
	}
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "thread_id": threadID}).Debugf("[Chat] active floor arm failed: %s", chatRedisErrClass(err))
	}
}

// chatResetActiveFloorBurst clears the consecutive active-floor burst counter when an explicit
// addressed reply resets the floor epoch.
func chatResetActiveFloorBurst(ctx context.Context, chatID, threadID int64) {
	root := chatContext()
	if root.Err() != nil {
		return
	}
	client := chatRedisClient()
	if client == nil {
		return
	}
	rCtx, cancel := context.WithTimeout(root, chatRedisTimeout)
	defer cancel()
	_ = client.Del(rCtx, presenceActiveFloorBurstKey(chatID, threadID)).Err()
}

// chatClearActiveFloor closes the active-floor window and resets its burst counter in Redis.
func chatClearActiveFloor(ctx context.Context, client *redis.Client, chatID, threadID int64) {
	if client == nil {
		client = chatRedisClient()
	}
	if client == nil {
		return
	}
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	pipe := client.Pipeline()
	pipe.Del(rCtx, presenceActiveFloorKey(chatID, threadID))
	pipe.Del(rCtx, presenceActiveFloorBurstKey(chatID, threadID))
	_, _ = pipe.Exec(rCtx)
}

func chatMaybeSayGated(ctx context.Context, client *redis.Client, job chatJob, kind, key string, window time.Duration) {
	if job.activeFloor {
		return
	}
	chatSayGated(ctx, job.bot, client, job, kind, key, window)
}

func chatHandleRefusal(ctx context.Context, client *redis.Client, job chatJob) {
	chatRefusedCount.Add(1)
	if job.activeFloor {
		return
	}
	chatSayCanned(ctx, client, job, "chat_reply_refused")
}

// chatSayCanned answers job with a canned line of the bot's own and remembers it, so a reply to it is an
// address. It joins no transcript.
func chatSayCanned(ctx context.Context, client *redis.Client, job chatJob, key string) {
	fields := log.Fields{"chat_id": job.chatID, "user_id": job.userID}
	text := chatCannedText(job.chatID, key)
	if text == "" {
		return
	}
	sent, err := chatSendReply(ctx, job.bot, job, text)
	if err != nil {
		log.WithFields(fields).Debugf("[Chat] the canned line %s could not be sent: %s", key, chatSendErrClass(err))
		return
	}
	if err := chatRememberOwn(client, job.chatID, sent.MessageId); err != nil {
		log.WithFields(fields).Debugf("[Chat] the canned line %s could not be remembered", key)
	}
	chatRememberLine(client, job.chatID, sent, chatLine{UserID: job.userID})
}

func chatLoadMediaForJob(ctx, root context.Context, client *redis.Client, job chatJob) (chatDownloadedMedia, bool) {
	if len(job.media) == 0 {
		return chatDownloadedMedia{}, true
	}
	media := chatDownloadMedia(ctx, job.bot, job.chatID, job.userID, job.provider, job.media)
	if root.Err() != nil {
		chatShedCount.Add(1)
		return chatDownloadedMedia{}, false
	}
	if !job.hasText && len(media.Attachments) == 0 && len(media.Files) == 0 {
		chatFailedCount.Add(1)
		chatMaybeSayGated(ctx, client, job, chatSaidMalfunction, "chat_reply_malfunction", chatMalfunctionGate)
		return chatDownloadedMedia{}, false
	}
	return media, true
}

func chatAdmitAndReserve(ctx, root context.Context, job *chatJob) (*redis.Client, *memberReqAIBreaker, bool) {
	client := chatRedisClient()
	if client == nil || !chatProviderConfigured(job.provider) {
		chatShedCount.Add(1)
		return nil, nil, false
	}
	if !chatTakeCooldown(ctx, client, job.chatID, job.userID) {
		if !chatWaitForCooldown(ctx, client, *job) {
			chatShedCount.Add(1)
		}
		return nil, nil, false
	}
	// A bare sticker or GIF reply may be answered in kind (P39-11): before the breaker and the budgets, so it costs no
	// provider unit; the branch reports whether the job is over.
	if job.banterKind != "" && showsUpBanter(ctx, root, client, job) {
		return nil, nil, false
	}
	breaker := chatBreaker(job.provider)
	if breaker.isPaused(job.chatID, raidNow()) {
		chatShedCount.Add(1)
		chatMaybeSayGated(ctx, client, *job, chatSaidMalfunction, "chat_reply_malfunction", chatMalfunctionGate)
		return nil, nil, false
	}
	switch chatReserve(client, job.chatID, job.userID) {
	case chatBudgetCapped:
		chatCappedCount.Add(1)
		chatMaybeSayGated(ctx, client, *job, chatSaidAllowance, "chat_reply_allowance", chatAllowanceGate)
		return nil, nil, false
	case chatBudgetFault:
		chatShedCount.Add(1)
		return nil, nil, false
	}
	return client, breaker, true
}

// chatTurnShown reports whether messageID is one of the rendered history turns' IDs.
func chatTurnShown(turnIDs []int64, messageID int64) bool {
	for _, id := range turnIDs {
		if id == messageID {
			return true
		}
	}
	return false
}

func chatPrepareJobRequest(ctx, root context.Context, client *redis.Client, job *chatJob) (string, string, chatRequest, bool, bool) {
	// Directive trust is judged here, after the cooldown and the budgets, so where everyone may talk a
	// flood of messages never becomes a flood of lookups.
	job.speakerTrusted = !job.forwarded && chatSpeakerTrusted(ctx, job.bot, job.chatID, job.userID, job.authority)

	memories := chatMemoriesOn(ctx, job.chatID)
	if memories {
		job.memoryNotes = chatMemoryNotesFor(ctx, job.chatID, job.userID)
	}
	job.lore = chatLoreFor(ctx, job.chatID)
	job.summary = chatSummaryFor(ctx, job.chatID, job.threadID)
	job.stopTyping = chatKeepTyping(ctx, *job)
	languageCode, languageOwn := chatLanguageName(ctx, job.chatID)
	history, turnIDs, historyIDs, rebooted := chatReadHistoryDetailedThread(ctx, client, job.chatID, job.threadID)
	history, turnIDs = chatDropForeignBotTurnsWithIDs(history, turnIDs, languageCode)
	job.quoteSearch = chatQuoteSearchText(job.quoted)
	// The quote is dropped only when the same message is really rendered as a history turn: a turn the
	// readers left out (a leaked draft, a reply in the other script) must not take the quote with it.
	// The part the speaker points at stays, because the turn does not say which part that was.
	if job.quoted != nil && job.quotedFromBot && job.quotedMessageID > 0 && chatTurnShown(turnIDs, job.quotedMessageID) {
		if part := job.quoted.Part; part != "" {
			job.quoted = &chatprompt.Turn{Bot: true, Part: part}
		} else {
			job.quoted = nil
		}
	}
	quoteText := ""
	if job.quoted != nil {
		quoteText = job.quoted.Text
	}
	if !chatJobIsStaffGroup(job) {
		job.lorebookAlways, job.lorebookHits = lorebookForChat(ctx, client, job.chatID, job.threadID, lorebookScan{
			Message: job.turn.Text,
			Quote:   quoteText,
			Turns:   lorebookScanTurns(history),
		})
	}
	// The turns /reboot hid are never shown, but the guard still compares with them, so the loop cannot
	// come straight back.
	job.recentBot = chatRecentBotTexts(append(rebooted, history...))
	ambient, ambientIDs := chatAmbientContextTurns(ctx, client, *job, historyIDs)
	media, ok := chatLoadMediaForJob(ctx, root, client, *job)
	if !ok {
		return "", "", chatRequest{}, false, false
	}
	// Recall is read last, right before the request is built: the media download above takes seconds, and a chunk
	// that /aiforget deleted meanwhile must not be quoted in this reply.
	chatFillRecallForJob(ctx, client, job, historyIDs, ambientIDs)
	// The reply's voice reads the group's presence settings here, once per job (reused by request building), so the
	// rituals' note of a member's message below costs no read of its own.
	_, _ = chatJobPresence(ctx, job)
	request := chatBuildRequest(ctx, *job, job.bot.Username, ambient, history, media)
	return languageCode, languageOwn, request, memories, true
}

func chatHandleRunOutcome(ctx context.Context, client *redis.Client, job chatJob, outcome chatRunOutcome) bool {
	if job.activeFloor && chatIsQuiet(job.chatID) {
		// An admin asked for quiet while a line nobody addressed to the bot was on its way.
		outcome = chatRunSilence
	}
	switch outcome {
	case chatRunSend:
		return true
	case chatRunShed:
		chatShedCount.Add(1)
	case chatRunSilence:
		chatClearActiveFloor(ctx, client, job.chatID, job.threadID)
	case chatRunMalfunction:
		chatFailedCount.Add(1)
		chatMaybeSayGated(ctx, client, job, chatSaidMalfunction, "chat_reply_malfunction", chatMalfunctionGate)
	case chatRunDropped:
		// The members saw "typing", follow-on talk included: say one line instead of nothing.
		chatSayCanned(ctx, client, job, "chat_reply_held_back")
	}
	return false
}

// chatProcessJob prepares and sends one reply.
func chatProcessJob(job chatJob) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatJobTimeout)
	defer cancel()
	fields := log.Fields{"chat_id": job.chatID, "user_id": job.userID}

	client, breaker, ok := chatAdmitAndReserve(ctx, root, &job)
	if !ok {
		return
	}
	defer func() { job.endTyping() }()
	languageCode, languageOwn, request, memories, ok := chatPrepareJobRequest(ctx, root, client, &job)
	if !ok {
		return
	}
	answer, err := chatConverse(ctx, root, chatCall{Lane: aiusage.LaneConversation, ChatID: job.chatID}, job.provider, request)
	if err != nil {
		if root.Err() != nil || errors.Is(err, context.Canceled) {
			// Shutdown: neither a failure nor a success, and nothing is said.
			chatShedCount.Add(1)
			return
		}
		chatFailedCount.Add(1)
		chatRecordFailure(job, err)
		chatMaybeSayGated(ctx, client, job, chatSaidMalfunction, "chat_reply_malfunction", chatMalfunctionGate)
		return
	}
	breaker.clear(job.chatID)

	if answer.Outcome == chatRefused {
		chatHandleRefusal(ctx, client, job)
		return
	}
	if job.activeFloor && chatIsSilenceReply(answer.Text) {
		chatClearActiveFloor(ctx, client, job.chatID, job.threadID)
		return
	}

	if utf8.RuneCountInString(answer.Text) < chatContinueShortReplyRunes {
		answer = chatContinue(ctx, root, chatCall{Lane: aiusage.LaneConversation, ChatID: job.chatID}, job.provider, request, answer, func() bool {
			return chatReserve(client, job.chatID, job.userID) == chatBudgetReserved
		})
	}
	text, outcome := chatRunPrepareReply(ctx, root, job, fields, languageCode, languageOwn, request, &answer, job.recentBot)
	if !chatHandleRunOutcome(ctx, client, job, outcome) {
		return
	}
	chatFinishSendAndRecord(ctx, client, job, fields, text, answer, memories)
}

func chatFinishSendAndRecord(ctx context.Context, client *redis.Client, job chatJob, fields log.Fields, text string, answer chatAnswer, memories bool) {
	sent, err := chatSendReply(ctx, job.bot, job, text)
	if err != nil && chatReplyTargetGone(err) {
		chatShedCount.Add(1)
		log.WithFields(fields).Debug("[Chat] the addressed message was deleted before the reply, nothing sent")
		return
	}
	if err != nil {
		chatFailedCount.Add(1)
		log.WithFields(fields).Warnf("[Chat] the reply could not be sent: %s", chatSendErrClass(err))
		return
	}
	chatAnsweredCount.Add(1)
	now := time.Now().Unix()
	member := chatHistoryEntry{Name: job.turn.Name, Text: job.turn.Text, MessageID: job.messageID, Joined: job.joinedIDs, At: now}
	reply := chatHistoryEntry{Text: text, MessageID: sent.MessageId, At: now}
	if err := chatRecordExchangeThread(client, job.chatID, job.threadID, member, reply); err != nil {
		log.WithFields(fields).Debug("[Chat] the exchange could not be recorded")
	} else if job.pres != nil && job.pres.err == nil && job.pres.settings.ActiveFloor {
		chatArmActiveFloor(ctx, job.chatID, job.threadID, job.activeFloor)
		if !job.activeFloor {
			chatResetActiveFloorBurst(ctx, job.chatID, job.threadID)
		}
	}
	chatRememberLine(client, job.chatID, sent, chatLine{UserID: job.userID})
	log.WithFields(fields).Debugf("[Chat] answered (%d input, %d output tokens)", answer.InputTokens, answer.OutputTokens)
	if memories {
		chatMemoryOfferHook(job, text)
	}
}

type chatRunOutcome int

const (
	chatRunSend chatRunOutcome = iota
	chatRunMalfunction
	chatRunDropped
	chatRunShed
	chatRunSilence
)

// chatRunPrepareReply filters the initial answer, applies the optional language retry, and runs
// the post-generation lexical guard using activeReq so any lexical retry preserves the language cue.
func chatRunPrepareReply(ctx, root context.Context, job chatJob, fields log.Fields, languageCode, languageOwn string, request chatRequest, answer *chatAnswer, recentBot []string) (string, chatRunOutcome) {
	text := chatFilterReply(answer.Text)
	if job.activeFloor && chatIsSilenceReply(text) {
		return "", chatRunSilence
	}
	activeReq := request
	if text != "" && chatLanguageGuard && chatScriptMismatch(languageCode, text) && !chatExplicitLanguageRequest(job.turn.Text) {
		// The model answered in the wrong script for the group's language: one retry with a stronger
		// instruction, the only extra provider call the language guard ever makes. A failed or empty
		// retry leaves the first answer.
		canRetry, shutdown := chatGuardCanRetry(ctx, root)
		if shutdown {
			return "", chatRunShed
		}
		if canRetry {
			replyLanguage := chatprompt.ReplyLanguageName(languageCode, languageOwn)
			log.WithFields(fields).Debug("[Chat] the reply was in the wrong script for the group's language, retrying once")
			langReq := chatWithLanguageRetry(request, replyLanguage)
			callCtx, cancel := chatOptionalCallContext(ctx)
			retry, retryErr := chatConverse(callCtx, root, chatCall{Lane: aiusage.LaneConversation, ChatID: job.chatID}, job.provider, langReq)
			cancel()
			if chatGuardIsShutdown(ctx, root, retryErr) {
				return "", chatRunShed
			}
			if retryErr == nil && retry.Outcome != chatRefused {
				if retried := chatFilterReply(retry.Text); retried != "" {
					text = retried
					activeReq = langReq
					answer.InputTokens += retry.InputTokens
					answer.OutputTokens += retry.OutputTokens
				}
			}
		}
	}
	if job.activeFloor && chatIsSilenceReply(text) {
		return "", chatRunSilence
	}
	if text == "" {
		return "", chatRunMalfunction
	}
	guarded, retryAns, status := chatGuardEnforce(ctx, root, chatGuardSpec[string]{
		Lane:     aiusage.LaneConversation,
		ChatID:   job.chatID,
		Provider: job.provider,
		Req:      activeReq,
		Initial:  text,
		Texts:    []string{text},
		Parse:    chatGuardParsePlain(func(a chatAnswer) string { return chatFilterReply(a.Text) }),
		Salvage:  chatGuardSalvageReply,
	})
	switch status {
	case chatGuardShutdown:
		return "", chatRunShed
	case chatGuardDropped:
		return "", chatRunDropped
	}
	if job.activeFloor && chatIsSilenceReply(guarded) {
		return "", chatRunSilence
	}
	answer.InputTokens += retryAns.InputTokens
	answer.OutputTokens += retryAns.OutputTokens
	return chatRunStyleRetry(ctx, root, job, fields, languageCode, activeReq, answer, guarded, recentBot)
}

// chatRunStyleRetry makes the reply's one style retry (Phase 48) when the guarded text repeats a recent bot
// turn: one extra provider call with the repetition note, the language check and the lexical guard run again
// on its answer. Any failure, a wrong script, a block or a drop keeps the first guarded text. It spends no
// budget unit and is never a breaker failure.
func chatRunStyleRetry(ctx, root context.Context, job chatJob, fields log.Fields, languageCode string, req chatRequest, answer *chatAnswer, guarded string, recentBot []string) (string, chatRunOutcome) {
	avoided := chatJobAvoided(job)
	text, outcome := chatRunStyleRetryCall(ctx, root, job, fields, languageCode, req, answer, guarded, recentBot, avoided)
	if outcome != chatRunSend || len(avoided) == 0 {
		return text, outcome
	}
	// The retry is made or refused by now: silent phrases drop the reply, the rest are cut (Phase 48).
	text, silent := chatAvoidApply(text, avoided)
	if silent || strings.TrimSpace(text) == "" {
		return "", chatRunShed
	}
	return text, chatRunSend
}

func chatRunStyleRetryCall(ctx, root context.Context, job chatJob, fields log.Fields, languageCode string, req chatRequest, answer *chatAnswer, guarded string, recentBot []string, avoided []presence.AvoidPhrase) (string, chatRunOutcome) {
	retry, ok := chatStyleRetryOf(guarded, recentBot, avoided)
	if !ok {
		return guarded, chatRunSend
	}
	// Like the lexical guard's retry, only with enough of the job's deadline left; the ready reply is kept otherwise.
	canRetry, shutdown := chatGuardCanRetry(ctx, root)
	if shutdown {
		return "", chatRunShed
	}
	if !canRetry {
		return guarded, chatRunSend
	}
	log.WithFields(fields).WithField("reason", retry.Reason).Debug("[Chat] retrying the reply once for style")
	styleReq := req
	styleReq.User = chatContinueAppend(req.User, retry.Note)
	if req.UserNoMedia != "" {
		styleReq.UserNoMedia = chatContinueAppend(req.UserNoMedia, retry.Note)
	}
	callCtx, cancel := chatOptionalCallContext(ctx)
	defer cancel()
	second, err := chatConverse(callCtx, root, chatCall{Lane: aiusage.LaneConversation, ChatID: job.chatID}, job.provider, styleReq)
	if chatGuardIsShutdown(ctx, root, err) {
		return "", chatRunShed
	}
	// A cut-off or refused retry is worse than the complete first reply.
	if err != nil || second.Outcome == chatRefused || second.Outcome == chatTruncated {
		return guarded, chatRunSend
	}
	text := chatFilterReply(second.Text)
	if text == "" || (job.activeFloor && chatIsSilenceReply(text)) {
		return guarded, chatRunSend
	}
	if chatLanguageGuard && chatScriptMismatch(languageCode, text) && !chatExplicitLanguageRequest(job.turn.Text) {
		return guarded, chatRunSend
	}
	again, againAns, status := chatGuardEnforce(callCtx, root, chatGuardSpec[string]{
		Lane:     aiusage.LaneConversation,
		ChatID:   job.chatID,
		Provider: job.provider,
		Req:      styleReq,
		Initial:  text,
		Texts:    []string{text},
		Parse:    chatGuardParsePlain(func(a chatAnswer) string { return chatFilterReply(a.Text) }),
	})
	if status == chatGuardShutdown {
		return "", chatRunShed
	}
	if status == chatGuardDropped || again == "" {
		return guarded, chatRunSend
	}
	answer.InputTokens += second.InputTokens + againAns.InputTokens
	answer.OutputTokens += second.OutputTokens + againAns.OutputTokens
	return again, chatRunSend
}

func chatRecentBotTexts(history []chatprompt.Turn) []string {
	return chatreply.RecentBotTexts(history)
}

// chatJobPresence returns the group's presence settings for a job, read once and kept on the job (an error is kept
// too), so the answer-in-kind branch and request building share one read. On that read it also notes the member's
// addressed message for the rituals' silent-group check while a ritual is on (P39-16): the watcher stops before its
// own note for an addressed message.
func chatJobPresence(ctx context.Context, job *chatJob) (presence.Settings, error) {
	if job.pres == nil {
		readCtx, cancel := context.WithTimeout(ctx, chatWatchTimeout)
		settings, err := presenceSettingsGet(readCtx, job.chatID)
		cancel()
		job.pres = &presenceSettingsMemo{settings: settings, err: err}
		if err == nil && (settings.RitualMorning || settings.RitualNight) {
			showsUpNoteSeen(ctx, chatRedisClient(), job.chatID)
		}
	}
	return job.pres.settings, job.pres.err
}

func chatJobIsStaffGroup(job *chatJob) bool {
	if job.staffMemo == nil {
		v := presenceIsStaffGroup(job.chatID)
		job.staffMemo = &v
	}
	return *job.staffMemo
}

// chatAmbientContextTurns returns recent same-thread room chatter when both Owner
// (conv.Enabled && conv.LogEnabled) and Admin (pres.AmbientContext) settings consent and the
// chat is not a Staff Group. Entries matching the triggering message, its quoted target, or any
// turn already in conversation history are deduplicated out. Errors degrade silently to nil.
// The second result holds the kept entries' message IDs, so the recall query can exclude
// chunks already shown as ambient lines.
func chatAmbientContextTurns(ctx context.Context, client *redis.Client, job chatJob, historyIDs map[int64]bool) ([]chatprompt.Turn, map[int64]bool) {
	if client == nil || chatJobIsStaffGroup(&job) {
		return nil, nil
	}
	conv, err := chatSettingsLookup(ctx, job.chatID)
	if err != nil || !conv.Enabled || !conv.LogEnabled {
		return nil, nil
	}
	pres, err := presenceSettingsGet(ctx, job.chatID)
	if err != nil || !pres.AmbientContext {
		return nil, nil
	}
	entries, err := chatLogRecentThread(ctx, client, job.chatID, job.threadID, job.messageID, chatAmbientContextLimit)
	if err != nil {
		log.WithField("chat_id", job.chatID).Debugf("[Chat] ambient room context lookup skipped: %s", chatRedisErrClass(err))
		return nil, nil
	}
	if len(entries) == 0 {
		return nil, nil
	}
	turns := make([]chatprompt.Turn, 0, len(entries))
	ids := make(map[int64]bool, len(entries))
	for _, entry := range entries {
		if slices.Contains(job.messageIDs(), entry.MessageID) || (job.quotedMessageID > 0 && entry.MessageID == job.quotedMessageID) || historyIDs[entry.MessageID] {
			continue
		}
		var text string
		switch {
		case entry.Media != "" && entry.Text != "":
			text = entry.Media + " " + entry.Text
		case entry.Text != "":
			text = entry.Text
		default:
			text = entry.Media
		}
		if text == "" {
			continue
		}
		turns = append(turns, chatprompt.Turn{Name: entry.Name, Text: text})
		ids[entry.MessageID] = true
	}
	return turns, ids
}

// chatRecordFailure counts one provider failure toward the group on the provider's breaker (an
// empty answer is not one) and
// pauses the provider for every group when the error calls for it. Each pause logs one warning
// naming the status and the error type; nothing names text, a name or a key.
func chatRecordFailure(job chatJob, err error) {
	if chatEmptyAnswer(err) {
		// The provider answered, but with no visible text (thinking used the whole output budget, a
		// blank completion). That is a capacity signal, not a provider fault: the caller still shows
		// its malfunction line, but the answer is neither a failure nor a success for the breaker.
		log.WithFields(log.Fields{"chat_id": job.chatID, "user_id": job.userID}).
			Infof("[Chat] the %s provider returned an empty answer", job.provider)
		return
	}
	now := raidNow()
	breaker := chatBreaker(job.provider)
	class := chatErrorClass(err)
	log.WithFields(log.Fields{"chat_id": job.chatID, "user_id": job.userID}).Warnf("[Chat] the %s provider failed: %s", job.provider, class)
	if span := chatProviderSpan(err); span > 0 {
		if till, started := breaker.pauseProvider(now, span); started {
			log.Warnf("[Chat] conversations on %s paused for every group (%s) until %s", job.provider, class, till.UTC().Format(time.RFC3339))
		}
	}
	if outcome := breaker.countFailure(job.chatID, now); outcome.tripped {
		log.WithField("chat_id", job.chatID).Warnf("[Chat] conversations paused for this group after %d provider failures, until %s",
			memberReqAIFailures, outcome.till.UTC().Format(time.RFC3339))
	}
}

// StopChat is the conversation pool's shutdown stop: it sets the draining flag (a late message is
// shed), cancels the root context first (every provider call and send in flight ends at once), drops what
// still waits in the intake and waits at most chatStopWait for the jobs. A reply cut off is lost; nothing needs resuming.
func StopChat() bool {
	chatDraining.Store(true)
	chatCancel()
	chatIntakeDrop()
	select {
	case <-chatJobs.idleChan():
		return true
	case <-time.After(chatStopWait):
		log.Warn("[Chat] shutdown stop timed out with replies still in flight")
		return false
	}
}
