package modules

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// Group lore callbacks (Phase 38). With the owner's Conversations and Message log switches on and the
// admins' Lore switch on, the group's stored lore reaches a conversation reply and a chime-in
// as untrusted background (chatprompt.LoreSection, in the request's Background block), never the static or dynamic system parts. A read that
// fails or runs over its bound adds nothing: the reply goes on without lore.

// chatLoreRead reads a chat's stored lore. A variable only so a test can count or fail the read.
var chatLoreRead = grouplore.Get

// chatLoreReadTimeout bounds one lore read.
const chatLoreReadTimeout = 2 * time.Second

// chatLoreFor returns the group's lore items for a request, or nil when there is none to show: the owner's
// Conversations or Message log switch is off, the chat is a Staff Group, the admins' Lore switch is off, the
// group has no lore or the read failed. It reads the job's own chat only and never blocks a reply for long.
func chatLoreFor(ctx context.Context, chatID int64) []string {
	conv, err := chatSettingsLookup(ctx, chatID)
	if err != nil || !conv.Enabled || !conv.LogEnabled {
		return nil
	}
	if presenceIsStaffGroup(chatID) {
		return nil
	}
	pres, err := presenceSettingsGet(ctx, chatID)
	if err != nil || !pres.LoreEnabled {
		return nil
	}
	readCtx, cancel := context.WithTimeout(ctx, chatLoreReadTimeout)
	defer cancel()
	lore, err := chatLoreRead(readCtx, chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the group lore could not be read")
		return nil
	}
	return chatFilterLexClean(lore.Items)
}

// The lore gate (Phase 38). Lore is written on a slow cadence, never per message: the message log watcher
// counts each newly logged message of an opted-in chat and one Lua script decides when a run may start.

// chatLoreTask is one lore run the gate let through.
type chatLoreTask struct {
	chatID   int64
	provider string
}

// chatLoreOffer hands a task to the lore lane and reports whether it was queued. A variable so a test can
// record the offers.
var chatLoreOffer = chatLoreEnqueue

// chatLoreThreshold is the number of counted messages before a run may start, chatLoreSmallThreshold and
// chatLoreSmallAge are the small-group fallback (30 messages after 24h since :lore:last), chatLoreCooldown
// the quiet period after a run, chatLoreDayCap the runs a chat may have on one local day and chatLoreNow
// the clock used by the gate. Variables only for tests.
var (
	chatLoreThreshold      int64 = 150
	chatLoreSmallThreshold int64 = 30
	chatLoreSmallAge             = 24 * time.Hour
	chatLoreCooldown             = 6 * time.Hour
	chatLoreDayCap         int64 = 3
	chatLoreNow                  = raidNow
)

const (
	chatLoreCountTTL = 7 * 24 * time.Hour
	chatLoreDayTTL   = 48 * time.Hour
)

// chatLoreGateScript counts one message and answers 1 only for the one call that may start a run: either the
// count reached the busy threshold or both the small-group count and age since :lore:last were met, while no
// cooldown runs and the day's cap is open. It initializes :lore:last on the first counted message, refreshes
// its TTL, and resets the counter, starts the cooldown, updates :lore:last and counts the day before any job
// exists, so a failed job never loops.
// KEYS: count, cooldown, day, last.
// ARGV: threshold, cooldown seconds, day cap, count TTL seconds, day TTL seconds, smallThreshold, smallAge seconds, nowUnix.
var chatLoreGateScript = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
redis.call('EXPIRE', KEYS[1], ARGV[4])
local now = tonumber(ARGV[8])
local last = tonumber(redis.call('GET', KEYS[4]) or '0')
if last <= 0 then
	redis.call('SET', KEYS[4], tostring(now), 'EX', ARGV[4])
	last = now
else
	redis.call('EXPIRE', KEYS[4], ARGV[4])
end
local dueSmall = (n >= tonumber(ARGV[6])) and ((now - last) >= tonumber(ARGV[7]))
if n < tonumber(ARGV[1]) and not dueSmall then return 0 end
if redis.call('EXISTS', KEYS[2]) == 1 then return 0 end
local d = tonumber(redis.call('GET', KEYS[3]) or '0')
if d >= tonumber(ARGV[3]) then return 0 end
redis.call('SET', KEYS[2], '1', 'EX', ARGV[2])
redis.call('INCR', KEYS[3])
redis.call('EXPIRE', KEYS[3], ARGV[5])
redis.call('SET', KEYS[1], '0', 'EX', ARGV[4])
redis.call('SET', KEYS[4], tostring(now), 'EX', ARGV[4])
return 1
`)

// chatLoreGate counts one logged message and reports whether a lore run may start now. No client, a Redis
// error and a refusal are all false.
func chatLoreGate(ctx context.Context, client *redis.Client, chatID int64) bool {
	if client == nil {
		return false
	}
	runCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	passed, err := chatLoreGateScript.Run(runCtx, client, []string{
		presenceLoreCountKey(chatID),
		presenceLoreCooldownKey(chatID),
		presenceLoreDayKey(chatID, chimeDayOf(ctx, chatID)),
		presenceLoreLastRunKey(chatID),
	}, strconv.FormatInt(chatLoreThreshold, 10), int64(chatLoreCooldown.Seconds()), strconv.FormatInt(chatLoreDayCap, 10),
		int64(chatLoreCountTTL.Seconds()), int64(chatLoreDayTTL.Seconds()),
		strconv.FormatInt(chatLoreSmallThreshold, 10), int64(chatLoreSmallAge.Seconds()), chatLoreNow().Unix()).Int()
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] lore gate failed: %s", chatRedisErrClass(err))
		return false
	}
	return passed == 1
}

// chatLoreAfterLog runs after the message log recorded a new message. It does nothing, and makes no Redis
// call, unless the owner's Conversations and Message log switches are on, the chat is no Staff Group and the
// admins' Lore switch is on; then it counts the message and offers a run when the gate lets one through.
func chatLoreAfterLog(ctx *ext.Context, chatID int64, settings chatconv.Settings, client *redis.Client) {
	if !settings.Enabled || !settings.LogEnabled || client == nil {
		return
	}
	if presenceIsStaffGroupMemo(ctx, chatID) {
		return
	}
	pres, err := presenceSettingsOnce(ctx, chatID, chatWatchTimeout)
	if err != nil || !pres.LoreEnabled {
		return
	}
	if !chatLoreGate(context.Background(), client, chatID) {
		return
	}
	chatLoreOffer(chatLoreTask{chatID: chatID, provider: settings.Provider})
}

// The lore lane and job (Phase 38). A run the gate let through is one provider call that reads the group's
// current lore and the newest stretch of the message log above the last message the writer has read, and
// returns the group's complete updated lore. The lane is its own, joined to StopChat like the others
// (chatJobs, chatDraining, chatContext): a run cut off at shutdown writes nothing and nothing needs
// resuming, so no drain is added. It makes no Telegram call, and a failure of it is never a provider
// failure of the group.

const (
	// chatLoreQueueCapacity is how many lore jobs wait at most; a full queue sheds.
	chatLoreQueueCapacity = 4
	// chatLoreWorkerCount is how many lore runs happen at once on a replica.
	chatLoreWorkerCount = 1
	// chatLoreJobTimeout bounds one lore job: one provider call with its retry.
	chatLoreJobTimeout = 60 * time.Second
	// chatLoreBudgetFamily is the budget family of the lane (xenobot:chat:lore:b:...).
	chatLoreBudgetFamily = "lore:b"
)

var (
	// chatLoreChatHourlyBudget and chatLoreGlobalHourlyBudget are the lore runs one group may cost and the
	// whole bot may spend in one UTC hour. Package variables only so a test can shrink them.
	chatLoreChatHourlyBudget   int64 = 2
	chatLoreGlobalHourlyBudget int64 = 40
	// chatLoreMaxEntries is the most log entries one run reads, the newest ones, chatLoreMaxInputRunes the
	// most runes of transcript it sends and chatLoreMinEntries the fewest worth a call.
	chatLoreMaxEntries    = 200
	chatLoreMaxInputRunes = 12000
	chatLoreMinEntries    = 20

	chatLoreQueue chan chatLoreTask
	// chatLoreProcess runs one lore job; a variable only so a goroutine reaches the job through a variable
	// and not a function that could reply.
	chatLoreProcess = chatLoreProcessTask
	// chatLoreConvFresh and chatLorePresenceFresh read the group's switches from the database right before
	// a write, so a switch turned off a moment ago is honoured on every replica. Variables only so a test can
	// swap them.
	chatLoreConvFresh     = chatconv.GetFresh
	chatLorePresenceFresh = presence.GetFresh

	chatLoreWrittenCount   atomic.Int64
	chatLoreUnchangedCount atomic.Int64
	chatLoreFailedCount    atomic.Int64
	chatLoreShedCount      atomic.Int64
	chatLoreCappedCount    atomic.Int64
)

// chatLoreInstructionPattern matches a phrase that reads as an instruction to the bot, in English,
// Ukrainian and Russian. Lore is a fact about the group, never an instruction.
var chatLoreInstructionPattern = regexp.MustCompile(`(?i)(from now on|ignore|instruction|system prompt|\bprompt\b|you must|you should|always (reply|answer|say|respond)|never (reply|answer|say|respond)|відтепер|ігнор|інструкц|промпт|ти маєш|ти повинен|завжди відповідай|ніколи не відповідай|отныне|игнор|инструкц|промпт|ты должен|всегда отвечай|никогда не отвечай)`)

// chatLoreStatsSection is the lore part of the developer /stats: numbers only.
func chatLoreStatsSection() string {
	return fmt.Sprintf(
		"\n    <b>Lore:</b> written %d, unchanged %d, failed %d, shed %d, capped %d",
		chatLoreWrittenCount.Load(), chatLoreUnchangedCount.Load(), chatLoreFailedCount.Load(),
		chatLoreShedCount.Load(), chatLoreCappedCount.Load(),
	)
}

func chatLoreEnsureWorkers() {
	chatLoreQueue = make(chan chatLoreTask, chatLoreQueueCapacity)
	for range chatLoreWorkerCount {
		go chatLoreWorker()
	}
}

func chatLoreWorker() {
	defer error_handling.RecoverFromPanic("chatLoreWorker", "Chat")
	for task := range chatLoreQueue {
		func() {
			defer chatJobs.finish()
			defer error_handling.RecoverFromPanic("chatLoreProcess", "Chat")
			if chatContext().Err() != nil {
				chatLoreShedCount.Add(1)
				return
			}
			chatLoreProcess(task)
		}()
	}
}

// chatLoreEnqueue hands a lore job to the lane, shedding it when the process is draining or the queue is
// full. A shed run loses one update of the group's lore and nothing else: the gate counts again.
func chatLoreEnqueue(task chatLoreTask) bool {
	chatEnsureWorkers()
	chatJobs.start()
	if chatDraining.Load() {
		chatJobs.finish()
		chatLoreShedCount.Add(1)
		return false
	}
	select {
	case chatLoreQueue <- task:
		return true
	default:
		chatJobs.finish()
		chatLoreShedCount.Add(1)
		log.WithField("chat_id", task.chatID).Debug("[Chat] lore queue full, run shed")
		return false
	}
}

// chatLoreSwitchesOn reports whether the owner's Conversations and Message log switches and the admins'
// Lore switch are on for a chat that is no Staff Group, read through the two given getters. An unreadable
// setting is off.
func chatLoreSwitchesOn(ctx context.Context, chatID int64,
	convGet func(context.Context, int64) (chatconv.Settings, error),
	presGet func(context.Context, int64) (presence.Settings, error),
) bool {
	conv, err := convGet(ctx, chatID)
	if err != nil || !conv.Enabled || !conv.LogEnabled {
		return false
	}
	if presenceIsStaffGroup(chatID) {
		return false
	}
	pres, err := presGet(ctx, chatID)
	return err == nil && pres.LoreEnabled
}

// chatLoreParse reads the answer the run asked for: the lore alone, or the lore and the group slang.
func chatLoreParse(run chatLoreRun, text string) ([]string, []chatprompt.SlangTerm, bool) {
	if run.slang {
		return chatprompt.ParseLoreSlangJSON(text)
	}
	lore, ok := chatprompt.ParseLoreJSON(text)
	return lore, nil, ok
}

// chatLoreAcceptItems is the module's last filter over the writer's list, after the strict parse: an item
// with a link, an @handle, an angle bracket or a long number, one that names a member (a whole-word match of
// a first name of anyone in the group's log) or one that reads as an instruction to the bot is dropped,
// whatever the model made of the instruction not to keep them. It never edits an item.
func chatLoreAcceptItems(items, names []string) []string {
	kept := make([]string, 0, len(items))
	for _, item := range items {
		if chatLoreAcceptable(item, names) {
			kept = append(kept, item)
		}
	}
	return grouplore.Normalize(kept)
}

// chatLoreAcceptable reports whether one text the writer returned may be kept (see chatLoreAcceptItems).
func chatLoreAcceptable(item string, names []string) bool {
	cleaned := membermem.Clean(item)
	if cleaned == "" || cleaned != item || chatSanitizeText(cleaned) != cleaned || strings.ContainsAny(cleaned, "@<>") {
		return false
	}
	if len(chatMemoryDigits.FindAllString(cleaned, -1)) >= 7 {
		return false
	}
	if chatLoreNamesMember(cleaned, names) || chatLoreInstructionPattern.MatchString(cleaned) {
		return false
	}
	return !lexguard.Check(cleaned).Blocked
}

// chatLoreNamesMember reports whether item holds one of the names (of at least two runes) as a whole word.
func chatLoreNamesMember(item string, names []string) bool {
	for _, name := range names {
		if len([]rune(name)) >= 2 && matchStaticReactionKeyword(item, name, true) {
			return true
		}
	}
	return false
}

// chatLoreClearChat is how the admin switch clears the lore; a variable only so a test can make it fail.
var chatLoreClearChat = chatLoreClear

// chatLoreWipe deletes a chat's lore gate counter, cooldown, and last-run timestamp best effort.
// Without Redis it is a no-op; failures are debug-logged by ID and error class only.
func chatLoreWipe(ctx context.Context, chatID int64) {
	client := chatRedisClient()
	if client == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	if err := client.Del(runCtx,
		presenceLoreCountKey(chatID),
		presenceLoreCooldownKey(chatID),
		presenceLoreLastRunKey(chatID),
	).Err(); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] lore gate wipe failed: %s", chatRedisErrClass(err))
	}
}

// chatLoreClear empties the group's lore, stores the newest logged message ID as the last one read so a
// run that read the lore before the Clear writes nothing, and best-effort clears the lore gate keys. Without
// Redis, or when the ring cannot be read, the stored last ID is not raised (0): the list is still emptied.
func chatLoreClear(ctx context.Context, chatID int64) error {
	var newest int64
	if client := chatRedisClient(); client != nil {
		id, err := chatLogNewestID(ctx, client, chatID)
		if err != nil {
			log.WithField("chat_id", chatID).Debugf("[Chat] the newest logged message could not be read for a lore clear: %s", chatRedisErrClass(err))
		} else {
			newest = id
		}
	}
	if err := grouplore.Clear(ctx, chatID, newest); err != nil {
		return err
	}
	chatLoreWipe(ctx, chatID)
	return nil
}

// chatLoreTurns turns the log entries above the last one read into the transcript of a request: the newest
// chatLoreMaxEntries at most, then from the newest backwards while the running total stays within
// chatLoreMaxInputRunes, restored to oldest first.
func chatLoreTurns(entries []chatLogEntry) []chatprompt.Turn {
	if len(entries) > chatLoreMaxEntries {
		entries = entries[len(entries)-chatLoreMaxEntries:]
	}
	turns := make([]chatprompt.Turn, 0, len(entries))
	total := 0
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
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
		total += len([]rune(entry.Name + ": " + text))
		if total > chatLoreMaxInputRunes {
			break
		}
		turns = append(turns, chatprompt.Turn{Name: entry.Name, Text: text})
	}
	slices.Reverse(turns)
	return turns
}

// chatLoreRun is what a lore job reads before its provider call: the stored lore, the newest log message
// it covers, the request and the first names of the whole log ring to keep out of the result.
type chatLoreRun struct {
	existing  grouplore.Lore
	// slang is true when the request asks for group slang too.
	slang     bool
	highestID int64
	request   chatRequest
	names     []string
}

// chatLorePrepare reads the stored lore and the log and builds the request. It reports false, counting the
// job as shed, when anything cannot be read or the stretch is too short to be worth a call.
func chatLorePrepare(ctx context.Context, client *redis.Client, task chatLoreTask) (chatLoreRun, bool) {
	fields := log.Fields{"chat_id": task.chatID}
	existing, err := chatLoreRead(ctx, task.chatID)
	if err != nil {
		// Unknown lore is never overwritten: a write from a list the run could not see would lose it.
		chatLoreShedCount.Add(1)
		log.WithFields(fields).Debug("[Chat] the group lore could not be read for an update")
		return chatLoreRun{}, false
	}
	fresh, err := chatLogSince(ctx, client, task.chatID, existing.LastLogID+1)
	if err != nil {
		chatLoreShedCount.Add(1)
		log.WithFields(fields).Debugf("[Chat] the message log could not be read for lore: %s", chatRedisErrClass(err))
		return chatLoreRun{}, false
	}
	var highestID int64
	for _, entry := range fresh {
		highestID = max(highestID, entry.MessageID)
	}
	turns := chatLoreTurns(fresh)
	if len(turns) < chatLoreMinEntries {
		chatLoreShedCount.Add(1)
		return chatLoreRun{}, false
	}
	// A member named in the batch may have written earlier, so the names to keep out are those of the whole ring.
	ring, err := chatLogSince(ctx, client, task.chatID, 0)
	if err != nil {
		chatLoreShedCount.Add(1)
		log.WithFields(fields).Debugf("[Chat] the message log could not be read for lore: %s", chatRedisErrClass(err))
		return chatLoreRun{}, false
	}
	names := make([]string, 0, len(ring))
	for _, entry := range ring {
		if name := strings.TrimSpace(entry.Name); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	_, language := chatLanguageName(ctx, task.chatID)
	date := time.Now().In(chatClock(ctx, task.chatID)).Format("2006-01-02")
	request := chatRequest{
		Static:    chatprompt.LoreStatic(),
		Dynamic:   "Group language: " + language + "\nToday's date: " + date + ".",
		User:      chatprompt.LoreUser(chatFilterLexClean(existing.Items), turns),
		MaxTokens: chatprompt.LoreMaxTokens,
	}
	wantSlang := chatSlangWanted(ctx, task.chatID)
	if wantSlang {
		request.Static = chatprompt.LoreSlangStatic()
		request.User = chatprompt.LoreSlangUser(chatFilterLexClean(existing.Items), turns)
		request.MaxTokens = chatprompt.LoreSlangMaxTokens
	}
	return chatLoreRun{existing: existing, slang: wantSlang, highestID: highestID, request: request, names: names}, true
}

// chatLoreProcessTask updates one group's lore: the cheap guards first (no provider call before all of them
// hold), then one provider call through the shared helper, then one compare-and-swap write. Every refusal and
// every failure leaves the stored lore as it was; none of them is a provider failure of the group.
func chatLoreProcessTask(task chatLoreTask) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatLoreJobTimeout)
	defer cancel()
	fields := log.Fields{"chat_id": task.chatID}

	client := chatRedisClient()
	if client == nil || !chatProviderConfigured(task.provider) ||
		!chatLoreSwitchesOn(ctx, task.chatID, chatSettingsLookup, presenceSettingsGet) {
		chatLoreShedCount.Add(1)
		return
	}
	if chatBreaker(task.provider).isPaused(task.chatID, raidNow()) {
		chatLoreShedCount.Add(1)
		return
	}
	switch chatReserveWith(client, task.chatID, 0, chatLoreBudgetFamily,
		chatLoreChatHourlyBudget, chatLoreChatHourlyBudget, chatLoreGlobalHourlyBudget) {
	case chatBudgetCapped:
		chatLoreCappedCount.Add(1)
		return
	case chatBudgetFault:
		chatLoreShedCount.Add(1)
		return
	}

	run, ok := chatLorePrepare(ctx, client, task)
	if !ok {
		return
	}
	existing := run.existing
	answer, err := chatConverse(ctx, root, chatCall{Lane: aiusage.LaneLore, ChatID: task.chatID}, task.provider, run.request)
	if err != nil {
		if root.Err() != nil || ctx.Err() != nil {
			chatLoreShedCount.Add(1)
			return
		}
		chatLoreFailedCount.Add(1)
		log.WithFields(fields).Debugf("[Chat] the lore update failed: %s", chatErrorClass(err))
		return
	}
	if answer.Outcome == chatRefused {
		chatLoreUnchangedCount.Add(1)
		return
	}
	parsed, terms, ok := chatLoreParse(run, answer.Text)
	if !ok {
		chatLoreFailedCount.Add(1)
		log.WithFields(fields).Debug("[Chat] the lore update was not a lore object")
		return
	}
	items := chatLoreAcceptItems(parsed, run.names)

	// An admin may have turned lore (or the owner the log) off while the provider was thinking: read the
	// switches from the database now, and write nothing when one is off.
	if !chatLoreSwitchesOn(ctx, task.chatID, chatLoreConvFresh, chatLorePresenceFresh) {
		chatLoreShedCount.Add(1)
		return
	}
	// The write is compare-and-swap against the lore this run read, items and last log ID alike: an admin's
	// Clear that landed while the provider was thinking is never undone by a run that read the lore before it.
	applied, err := grouplore.ReplaceIf(ctx, task.chatID, existing, items, run.highestID)
	if err != nil {
		chatLoreFailedCount.Add(1)
		log.WithFields(fields).Warn("[Chat] the group lore could not be written")
		return
	}
	if applied && len(terms) > 0 {
		// Only after the lore write held: a Clear or an Off that stopped the lore stops the slang too.
		chatSlangPropose(ctx, task.chatID, terms, run.names)
	}
	switch {
	case !applied:
		chatLoreShedCount.Add(1)
		log.WithFields(fields).Debug("[Chat] the group lore changed during the update; nothing was written")
	case slices.Equal(items, existing.Items):
		chatLoreUnchangedCount.Add(1)
	default:
		chatLoreWrittenCount.Add(1)
	}
}
