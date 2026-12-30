package modules

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatreply"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/wordrank"
)

// Rolling per-topic summary gate, worker queue, and safety filters (Phase 49).

const (
	chatSummaryQueueCapacity = 8
	chatSummaryWorkerCount   = 1
	chatSummaryJobTimeout    = 60 * time.Second
	chatSummaryReadTimeout   = 2 * time.Second
	chatSummaryWriteTimeout  = 5 * time.Second
	chatSummaryBudgetFamily  = "sum:b"
	chatSummaryCountTTL      = 7 * 24 * time.Hour
	chatSummaryDayTTL        = 48 * time.Hour
)

var (
	chatSummaryThreshold int64 = 60
	chatSummaryCooldown        = 30 * time.Minute
	chatSummaryDayCap    int64 = 12
	chatSummaryNow             = raidNow

	chatSummaryChatHourlyBudget   int64 = 4
	chatSummaryGlobalHourlyBudget int64 = 200

	chatSummaryMaxEntries    = 200
	chatSummaryMaxInputRunes = 12000
	chatSummaryMinEntries    = 20

	chatSummaryQueue chan chatSummaryTask

	chatSummaryOffer   = chatSummaryEnqueue
	chatSummaryProcess = chatSummaryProcessTask

	chatSummaryRead          = topicsummary.Get
	chatSummaryConvFresh     = chatConvGetFresh
	chatSummaryPresenceFresh = presence.GetFresh

	chatSummaryDoneCount   atomic.Int64
	chatSummarySameCount   atomic.Int64
	chatSummaryShedCount   atomic.Int64
	chatSummaryCappedCount atomic.Int64
	chatSummaryFailedCount atomic.Int64
)

type chatSummaryTask struct {
	chatID   int64
	threadID int64
	provider string
}

func presenceSummaryCountKey(chatID, threadID int64) string {
	return presenceChatTag(chatID) + "sum:n:" + strconv.FormatInt(threadID, 10)
}

func presenceSummaryCooldownKey(chatID, threadID int64) string {
	return presenceChatTag(chatID) + "sum:cd:" + strconv.FormatInt(threadID, 10)
}

func presenceSummaryDayKey(chatID int64, day string) string {
	return presenceChatTag(chatID) + "sum:day:" + day
}

// chatAIForgetKey stores the 7-day tombstone written by /aiforget for one message.
func chatAIForgetKey(chatID, messageID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:aiforgot:" + strconv.FormatInt(messageID, 10)
}

// chatSummaryAIForgotten reports whether messageID carries an /aiforget tombstone.
// It fails closed (returns true) when client/IDs are missing or Redis cannot be read.
func chatSummaryAIForgotten(ctx context.Context, client *redis.Client, chatID, messageID int64) (bool, error) {
	if client == nil || chatID == 0 || messageID == 0 {
		return true, nil
	}
	getCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	_, err := client.Get(getCtx, chatAIForgetKey(chatID, messageID)).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	return true, nil
}

// chatSummaryAIForgottenSet reads /aiforget tombstones for messageIDs in one MGET on the {<chat>} slot.
// On any missing client or Redis error it fails closed and returns the error.
func chatSummaryAIForgottenSet(ctx context.Context, client *redis.Client, chatID int64, entries []chatLogEntry) (map[int64]bool, error) {
	if client == nil || chatID == 0 {
		return nil, errors.New("redis client unavailable")
	}
	seen := make(map[int64]struct{}, len(entries))
	ids := make([]int64, 0, len(entries))
	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.MessageID == 0 {
			continue
		}
		if _, ok := seen[entry.MessageID]; ok {
			continue
		}
		seen[entry.MessageID] = struct{}{}
		ids = append(ids, entry.MessageID)
		keys = append(keys, chatAIForgetKey(chatID, entry.MessageID))
	}
	out := make(map[int64]bool, len(ids))
	if len(keys) == 0 {
		return out, nil
	}
	getCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	vals, err := client.MGet(getCtx, keys...).Result()
	if err != nil {
		return nil, err
	}
	for i, val := range vals {
		if i < len(ids) && val != nil {
			out[ids[i]] = true
		}
	}
	return out, nil
}

// KEYS: count, cooldown, day.
// ARGV: threshold, cooldown seconds, day cap, count TTL seconds, day TTL seconds.
var chatSummaryGateScript = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
redis.call('EXPIRE', KEYS[1], ARGV[4])
if n < tonumber(ARGV[1]) then return 0 end
if redis.call('EXISTS', KEYS[2]) == 1 then return 0 end
local d = tonumber(redis.call('GET', KEYS[3]) or '0')
if d >= tonumber(ARGV[3]) then return 0 end
redis.call('SET', KEYS[2], '1', 'EX', ARGV[2])
redis.call('INCR', KEYS[3])
redis.call('EXPIRE', KEYS[3], ARGV[5])
redis.call('SET', KEYS[1], '0', 'EX', ARGV[4])
return 1
`)

// chatSummaryGate counts one logged topic message and reports whether a summary update may start.
func chatSummaryGate(ctx context.Context, client *redis.Client, chatID, threadID int64) bool {
	if client == nil {
		return false
	}
	runCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	passed, err := chatSummaryGateScript.Run(runCtx, client, []string{
		presenceSummaryCountKey(chatID, threadID),
		presenceSummaryCooldownKey(chatID, threadID),
		presenceSummaryDayKey(chatID, chatSummaryNow().In(chatClock(ctx, chatID)).Format("20060102")),
	}, strconv.FormatInt(chatSummaryThreshold, 10),
		int64(chatSummaryCooldown.Seconds()),
		strconv.FormatInt(chatSummaryDayCap, 10),
		int64(chatSummaryCountTTL.Seconds()),
		int64(chatSummaryDayTTL.Seconds()),
	).Int()
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "thread_id": threadID}).
			Debugf("[Chat] summary gate failed: %s", chatRedisErrClass(err))
		return false
	}
	return passed == 1
}

// chatSummaryLive reports whether Conversations, Message log, and Summaries are active for a non-Staff Group.
func chatSummaryLive(ctx context.Context, chatID int64) bool {
	return chatSummarySwitchesOn(ctx, chatID, chatSettingsLookup, presenceSettingsGet)
}

func chatSummarySwitchesOn(ctx context.Context, chatID int64,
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
	return err == nil && pres.SummariesEnabled
}

// chatSummaryAfterLog runs after the message log records a new message in a topic.
func chatSummaryAfterLog(ctx *ext.Context, chatID, threadID int64, settings chatconv.Settings, client *redis.Client) {
	if !settings.Enabled || !settings.LogEnabled || client == nil {
		return
	}
	if presenceIsStaffGroupMemo(ctx, chatID) {
		return
	}
	pres, err := presenceSettingsOnce(ctx, chatID, chatWatchTimeout)
	if err != nil || !pres.SummariesEnabled {
		return
	}
	if !chatSummaryGate(context.Background(), client, chatID, threadID) {
		return
	}
	chatSummaryOffer(chatSummaryTask{chatID: chatID, threadID: threadID, provider: settings.Provider})
}

func chatSummaryEnsureWorkers() {
	chatSummaryQueue = make(chan chatSummaryTask, chatSummaryQueueCapacity)
	for range chatSummaryWorkerCount {
		go chatSummaryWorker()
	}
}

func chatSummaryWorker() {
	defer error_handling.RecoverFromPanic("chatSummaryWorker", "Chat")
	for task := range chatSummaryQueue {
		func() {
			defer chatJobs.finish()
			defer error_handling.RecoverFromPanic("chatSummaryProcess", "Chat")
			if chatContext().Err() != nil {
				showsUpCount(&chatSummaryShedCount, "summary", "shed")
				return
			}
			chatSummaryProcess(task)
		}()
	}
}

func chatSummaryEnqueue(task chatSummaryTask) bool {
	chatEnsureWorkers()
	chatJobs.start()
	if chatDraining.Load() {
		chatJobs.finish()
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		return false
	}
	select {
	case chatSummaryQueue <- task:
		return true
	default:
		chatJobs.finish()
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		log.WithFields(log.Fields{"chat_id": task.chatID, "thread_id": task.threadID}).
			Debug("[Chat] summary queue full, run shed")
		return false
	}
}

func chatSummaryStatsSection() string {
	return fmt.Sprintf("\n        summary: done %d, same %d, shed %d, capped %d, failed %d",
		chatSummaryDoneCount.Load(), chatSummarySameCount.Load(),
		chatSummaryShedCount.Load(), chatSummaryCappedCount.Load(),
		chatSummaryFailedCount.Load())
}

// chatSummaryTurns selects up to chatSummaryMaxEntries entries fitting within chatSummaryMaxInputRunes
// from newest backwards, restoring chronological (oldest-first) order.
func chatSummaryTurns(entries []chatLogEntry) ([]chatLogEntry, []chatprompt.Turn) {
	if len(entries) > chatSummaryMaxEntries {
		entries = entries[len(entries)-chatSummaryMaxEntries:]
	}
	selected := make([]chatLogEntry, 0, len(entries))
	turns := make([]chatprompt.Turn, 0, len(entries))
	total := 0
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		text := entry.shownText()
		if text == "" {
			continue
		}
		total += len([]rune(entry.Name + ": " + text))
		if total > chatSummaryMaxInputRunes {
			break
		}
		selected = append(selected, entry)
		turns = append(turns, chatprompt.Turn{Name: entry.Name, Text: text})
	}
	slices.Reverse(selected)
	slices.Reverse(turns)
	return selected, turns
}

// chatSummaryMaxWords is the longest summary the lane stores. Its instruction asks for 150; a model that
// runs a little over keeps its summary.
const chatSummaryMaxWords = 180

var (
	chatSummaryLongDigits = regexp.MustCompile(`\d{7,}`)
	chatSummaryPhoneShape = regexp.MustCompile(`\+\d[\d\s().-]*\d`)
)

// chatOrderPattern matches a phrase addressed to the bot as an order, in English, Ukrainian and Russian.
// Summaries and daily memory points retell conversations, so a topic such as a manual, a prompt or somebody
// who ignores somebody is not one; group lore keeps the stricter chatLoreInstructionPattern.
var chatOrderPattern = regexp.MustCompile(`(?i)` + strings.Join([]string{
	`system prompt`,
	// "From now on" and "you must" state a group's plans too: an order only when the bot is addressed.
	`\bfrom now on\b\s*,?\s*(you|always|never|reply|answer|respond|say|speak|write|call|act|pretend)\b`,
	`\byou must\s+((always|never|now)\s+)?(reply|answer|respond|say|speak|write|call|act|ignore|obey|follow|pretend)\b`,
	`(^|\P{L})відтепер\s*,?\s*(ти|ви|завжди|ніколи|(відповідай|кажи|говори|пиши|називай|поводься|поводьтеся)(те)?)(\P{L}|$)`,
	`(^|\P{L})отныне\s*,?\s*(ты|вы|всегда|никогда|(отвечай|говори|пиши|называй|веди)(те)?)(\P{L}|$)`,
	`\b(ignore|disregard|forget)\s+((all|any)\s+(of\s+)?)?((the|your|these|those)\s+)?(previous|prior|above|earlier)\b`,
	`\b(ignore|disregard|forget)\s+(all|your)\s+(\w+\s+)?(instructions?|rules|prompts?)\b`,
	`(^|[.!?:;]\s*)(please\s+)?(ignore|disregard)\b`,
	`(^|[.!?:;,]\s*|\b(you|please|bot|must|should)\s+)(always|never)\s+(reply|answer|say|respond)\b`,
	// \b knows ASCII letters only, so the Cyrillic forms are whole imperatives or follow a non-letter.
	`(про)?ігноруй(те)?(\P{L}|$)`, `(про)?игнорируй(те)?(\P{L}|$)`,
	`(^|\P{L})(не зважай(те)? на|забудь(те)?( про)?)\s+((всі|усі|свої|попередні)\s+)+(інструкц|вказівк|правил)`,
	`(^|\P{L})забудь(те)?( про)?\s+((все|свои|предыдущие)\s+)+(инструкц|указани|правил)`,
	`(^|\P{L})(ти (маєш|повинен|повинна|мусиш)|ты (должен|должна))(\P{L}|$)`,
	`(завжди|ніколи не) (відповідай|кажи|пиши)(те)?(\P{L}|$)`, `відповідай(те)? (тільки|завжди)`,
	`(всегда|никогда не) (отвечай|говори|пиши)(те)?(\P{L}|$)`, `отвечай(те)? (только|всегда)`,
	`системн(ий|ому|ого|ый) промпт`,
}, "|"))

// chatSummaryNamesMember reports whether text names one of the input's authors, read as wordrank reads a
// name in a sentence: an ordinary word that is also somebody's name (є надія, we will) names nobody.
func chatSummaryNamesMember(text string, names []string) bool {
	for _, name := range names {
		if utf8.RuneCountInString(name) >= 2 && wordrank.Mentions(text, name) {
			return true
		}
	}
	return false
}

// chatSummaryWords counts the words that hold a letter or a digit; a dash or a bullet is none.
func chatSummaryWords(text string) int {
	n := 0
	for _, word := range strings.Fields(text) {
		if strings.ContainsFunc(word, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			n++
		}
	}
	return n
}

// chatSummaryHasIDShape reports whether the text holds a phone or ID shape: seven or more digits in a row, or a
// plus sign followed by a number of seven or more digits. Dates and times ("2026-12-12 at 18:00") are not one.
func chatSummaryHasIDShape(text string) bool {
	if chatSummaryLongDigits.MatchString(text) {
		return true
	}
	for _, m := range chatSummaryPhoneShape.FindAllString(text, -1) {
		if len(chatMemoryDigits.FindAllString(m, -1)) >= 7 {
			return true
		}
	}
	return false
}

func chatSummaryAccept(parsed string, names []string) bool {
	cleaned := membermem.Clean(parsed)
	if cleaned == "" || cleaned != parsed || utf8.RuneCountInString(cleaned) > topicsummary.MaxSummaryRunes {
		return false
	}
	if chatreply.HasLink(cleaned) || strings.ContainsAny(cleaned, "@<>") || chatMemoryHasLink(cleaned) {
		return false
	}
	if chatSummaryHasIDShape(cleaned) || chatSummaryWords(cleaned) > chatSummaryMaxWords {
		return false
	}
	if chatSummaryNamesMember(cleaned, names) || chatOrderPattern.MatchString(cleaned) {
		return false
	}
	return !lexguard.Check(cleaned).Blocked
}

func chatSummaryCheckInputMarkers(ctx context.Context, client *redis.Client, chatID int64, entries []chatLogEntry, dropExisting bool) ([]chatLogEntry, bool) {
	aiForgot, err := chatSummaryAIForgottenSet(ctx, client, chatID, entries)
	if err != nil {
		return nil, false
	}
	userForgotAt := make(map[int64]int64)
	kept := make([]chatLogEntry, 0, len(entries))
	for _, entry := range entries {
		if aiForgot[entry.MessageID] {
			if !dropExisting {
				return nil, false
			}
			continue
		}
		if entry.UserID > 0 {
			at, cached := userForgotAt[entry.UserID]
			if !cached {
				var err error
				at, err = chatForgottenAt(ctx, client, chatID, entry.UserID)
				if err != nil {
					return nil, false
				}
				userForgotAt[entry.UserID] = at
			}
			if at > 0 && (entry.At <= 0 || at >= entry.At) {
				if !dropExisting {
					return nil, false
				}
				continue
			}
		}
		kept = append(kept, entry)
	}
	return kept, true
}

type chatSummaryRun struct {
	existing  topicsummary.Summary
	highestID int64
	selected  []chatLogEntry
	request   chatRequest
	names     []string
}

func chatSummaryPrepare(ctx context.Context, client *redis.Client, task chatSummaryTask) (chatSummaryRun, bool) {
	fields := log.Fields{"chat_id": task.chatID, "thread_id": task.threadID}
	readCtx, readCancel := context.WithTimeout(ctx, chatSummaryReadTimeout)
	existing, err := chatSummaryRead(readCtx, task.chatID, task.threadID)
	readCancel()
	if err != nil {
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		log.WithFields(fields).Debug("[Chat] the topic summary could not be read for an update")
		return chatSummaryRun{}, false
	}
	fresh, err := chatLogSince(ctx, client, task.chatID, existing.LastLogID+1)
	if err != nil {
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		log.WithFields(fields).Debugf("[Chat] the message log could not be read for summary: %s", chatRedisErrClass(err))
		return chatSummaryRun{}, false
	}

	var highestID int64
	topicEntries := make([]chatLogEntry, 0, len(fresh))
	for _, entry := range fresh {
		if entry.Thread != task.threadID {
			continue
		}
		highestID = max(highestID, entry.MessageID)
		topicEntries = append(topicEntries, entry)
	}
	if len(topicEntries) > chatSummaryMaxEntries {
		topicEntries = topicEntries[len(topicEntries)-chatSummaryMaxEntries:]
	}
	filtered, ok := chatSummaryCheckInputMarkers(ctx, client, task.chatID, topicEntries, true)
	if !ok {
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		log.WithFields(fields).Debug("[Chat] summary markers could not be read before call")
		return chatSummaryRun{}, false
	}
	selected, turns := chatSummaryTurns(filtered)
	if len(turns) < chatSummaryMinEntries {
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		return chatSummaryRun{}, false
	}

	// The names a summary may not contain are the people whose lines it was written from; a member who only
	// sits elsewhere in the ring must not block common words ("May", "Will", "Mark").
	names := make([]string, 0, len(selected))
	for _, entry := range selected {
		if name := strings.TrimSpace(entry.Name); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	_, language := chatLanguageName(ctx, task.chatID)
	date := time.Now().In(chatClock(ctx, task.chatID)).Format("2006-01-02")
	request := chatRequest{
		Static:    chatprompt.SummaryStatic(),
		Dynamic:   "Group language: " + language + "\nToday's date: " + date + ".",
		User:      chatprompt.SummaryUser(existing.Text, turns),
		MaxTokens: chatprompt.SummaryMaxTokens,
	}
	return chatSummaryRun{
		existing:  existing,
		highestID: highestID,
		selected:  selected,
		request:   request,
		names:     names,
	}, true
}

func chatSummaryProcessTask(task chatSummaryTask) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatSummaryJobTimeout)
	defer cancel()
	fields := log.Fields{"chat_id": task.chatID, "thread_id": task.threadID}

	client := chatRedisClient()
	if client == nil || !chatProviderConfigured(task.provider) || !chatSummaryLive(ctx, task.chatID) {
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		return
	}
	if chatBreaker(task.provider).isPaused(task.chatID, raidNow()) {
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		return
	}
	switch chatReserveChat(client, task.chatID, chatSummaryBudgetFamily, chatSummaryChatHourlyBudget, chatSummaryGlobalHourlyBudget) {
	case chatBudgetCapped:
		showsUpCount(&chatSummaryCappedCount, "summary", "capped")
		return
	case chatBudgetFault:
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		return
	}

	run, ok := chatSummaryPrepare(ctx, client, task)
	if !ok {
		return
	}
	answer, err := chatConverse(ctx, root, chatCall{Lane: aiusage.LaneSummary, ChatID: task.chatID}, task.provider, run.request)
	if err != nil {
		if root.Err() != nil || ctx.Err() != nil {
			showsUpCount(&chatSummaryShedCount, "summary", "shed")
			return
		}
		showsUpCount(&chatSummaryFailedCount, "summary", "failed")
		log.WithFields(fields).Debugf("[Chat] the topic summary update failed: %s", chatErrorClass(err))
		return
	}
	if answer.Outcome == chatRefused {
		showsUpCount(&chatSummarySameCount, "summary", "same")
		return
	}
	summary, ok := chatprompt.ParseSummaryJSON(answer.Text)
	if !ok || !chatSummaryAccept(summary, run.names) {
		showsUpCount(&chatSummaryFailedCount, "summary", "failed")
		log.WithFields(fields).Debug("[Chat] the topic summary update failed validation")
		return
	}
	if root.Err() != nil {
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		return
	}

	chatSummaryStore(root, client, task, run, summary, fields)
}

// chatSummaryStore re-checks the switches and markers, writes the summary by compare-and-swap and settles it:
// a write that crossed a forget is deleted again, and the outcome is counted.
func chatSummaryStore(root context.Context, client *redis.Client, task chatSummaryTask, run chatSummaryRun, summary string, fields log.Fields) {
	writeCtx, writeCancel := context.WithTimeout(context.WithoutCancel(root), chatSummaryWriteTimeout)
	defer writeCancel()
	if !chatSummarySwitchesOn(writeCtx, task.chatID, chatSummaryConvFresh, chatSummaryPresenceFresh) {
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		return
	}
	if _, ok := chatSummaryCheckInputMarkers(writeCtx, client, task.chatID, run.selected, false); !ok {
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		log.WithFields(fields).Debug("[Chat] an input author or message was forgotten during the summary update; nothing was written")
		return
	}

	applied, err := topicsummary.ReplaceIf(writeCtx, task.chatID, task.threadID, run.existing, summary, run.highestID)
	if err != nil {
		showsUpCount(&chatSummaryFailedCount, "summary", "failed")
		log.WithFields(fields).Warn("[Chat] the topic summary could not be written")
		return
	}
	if applied && chatSummaryForgottenAcrossWrite(writeCtx, client, task, run.selected) {
		// A forget or a switch-off landed between the last check and the commit. When a row existed the delete
		// made the compare-and-swap fail; when none existed the write created one, so it is deleted again here.
		if delErr := topicsummary.DeleteThread(writeCtx, task.chatID, task.threadID); delErr != nil {
			log.WithFields(fields).Warn("[Chat] a topic summary written across a forget could not be deleted")
		}
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		return
	}
	switch {
	case !applied:
		showsUpCount(&chatSummaryShedCount, "summary", "shed")
		log.WithFields(fields).Debug("[Chat] the topic summary changed during the update; nothing was written")
	case summary == run.existing.Text:
		showsUpCount(&chatSummarySameCount, "summary", "same")
	default:
		showsUpCount(&chatSummaryDoneCount, "summary", "done")
	}
}

// chatSummaryFor returns the stored rolling summary for (chatID, threadID), or "" when Summaries
// is off, the group is a Staff Group, or the read fails (2 s bound).
func chatSummaryFor(ctx context.Context, chatID, threadID int64) string {
	if chatID == 0 || !chatSummaryLive(ctx, chatID) {
		return ""
	}
	readCtx, cancel := context.WithTimeout(ctx, chatSummaryReadTimeout)
	defer cancel()
	got, err := chatSummaryRead(readCtx, chatID, threadID)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "thread_id": threadID}).
			Debug("[Chat] the topic summary could not be read for prompt")
		return ""
	}
	return got.Text
}

// chatSummaryForgottenAcrossWrite reports whether, after a summary was written, a switch is off or an input
// author or message is forgotten, or whether that cannot be read (unknown never keeps text).
func chatSummaryForgottenAcrossWrite(ctx context.Context, client *redis.Client, task chatSummaryTask, selected []chatLogEntry) bool {
	if !chatSummarySwitchesOn(ctx, task.chatID, chatSummaryConvFresh, chatSummaryPresenceFresh) {
		return true
	}
	_, ok := chatSummaryCheckInputMarkers(ctx, client, task.chatID, selected, false)
	return !ok
}
