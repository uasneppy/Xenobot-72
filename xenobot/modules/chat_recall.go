package modules

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/gemini"
)

// The embed lane (Phase 50): one worker turns filled log stacks into stored recall chunks
// and embeds knowledge-base chunks. It copies the summary lane's shape: a queue inside
// chatEnsureWorkers() under StopChat, marker reads around every provider call, and record
// writes on context.WithoutCancel. Embeddings always go to Gemini on the server's
// GEMINI_API_KEY, whatever provider the group talks on.

const (
	chatEmbedQueueCapacity = 32
	chatEmbedWorkerCount   = 1
	chatEmbedJobTimeout    = 60 * time.Second
	chatEmbedWriteTimeout  = 5 * time.Second
	chatEmbedBudgetFamily  = "emb:b"
)

var (
	// chatRecallChunkRunes is the stack size at which a recall chunk is offered.
	chatRecallChunkRunes  int64 = 400
	chatEmbedChatBudget   int64 = 300
	chatEmbedGlobalBudget int64 = 5000

	chatEmbedQueue chan chatEmbedTask

	chatEmbedOffer   = chatEmbedEnqueue
	chatEmbedProcess = chatEmbedProcessTask

	chatRecallConvFresh = chatConvGetFresh
	chatRecallInsert    = recall.Insert

	// The deletion seams (Phase 50): variables only so tests can fail a delete.
	chatRecallDeleteChat      = recall.DeleteChat
	chatRecallDeleteByUser    = recall.DeleteByUser
	chatRecallDeleteByMessage = recall.DeleteByMessage
	chatKBDeleteChat          = knowledgebase.DeleteChat

	// chatRecallRetentionDays is how long a recall chunk is kept (90 days, spec 50.2).
	// A variable only so tests can shrink it.
	chatRecallRetentionDays = 90

	chatEmbedStoredCount atomic.Int64
	chatEmbedDoneCount   atomic.Int64
	chatEmbedShedCount   atomic.Int64
	chatEmbedCappedCount atomic.Int64
	chatEmbedFailedCount atomic.Int64
)

// chatEmbedTask is one unit of embed work: a topic's filled recall stacks (entries is the
// oldest one, rest the later ones in order) or one knowledge-base chunk awaiting its
// embedding (kbChunkID and kbText set).
type chatEmbedTask struct {
	chatID    int64
	threadID  int64
	entries   []chatLogEntry
	rest      [][]chatLogEntry
	kbChunkID int64
	kbText    string
}

// chatRecallTopic names one topic of one chat in chatEmbedRecallInflight.
type chatRecallTopic struct {
	chatID   int64
	threadID int64
}

// chatRecallTaskStacks is the most stacks one recall task carries, so one topic's backlog
// never holds the single embed worker for long; the stacks past it are formed again from
// the log on the topic's next message.
const chatRecallTaskStacks = 8

// chatEmbedRecallInflight holds the topics whose filled stacks are queued or being stored
// on this replica (review B15), so a new message never queues the same stacks again. The
// embed worker clears a topic when its task ends, shed or not, so the map never holds more
// topics than the queue capacity plus the worker count.
var chatEmbedRecallInflight sync.Map

// chatEmbedText embeds one text of a chat through Gemini and counts the request. A variable only so
// tests can stub the provider; it fails closed with no call when no Gemini key is configured.
var chatEmbedText = func(ctx context.Context, chatID int64, text string) ([]float32, error) {
	cfg := config.AppConfig
	if cfg == nil || cfg.GeminiAPIKey == "" {
		return nil, gemini.ErrNotConfigured
	}
	client := &gemini.Client{
		Endpoint: chatGeminiEndpoint,
		APIKey:   cfg.GeminiAPIKey,
		Model:    cfg.ChatEmbedModel,
		HTTP:     chatProviderHTTP,
	}
	sent := ctx.Err() == nil
	vec, tokens, err := client.EmbedWithUsage(ctx, text, gemini.EmbedDim)
	aiCountCall(sent, chatID, aiusage.LaneEmbed, chatconv.ProviderGoogle, err, false, aiTokens{Input: int64(tokens)})
	return vec, err
}

func chatRecallKeySet() bool {
	cfg := config.AppConfig
	return cfg != nil && cfg.GeminiAPIKey != ""
}

// chatRecallLive reports whether recall is active for a chat: Conversations, Message log
// and the owner's recall switch on, an embedding key set, and not a Staff Group.
func chatRecallLive(ctx context.Context, chatID int64) bool {
	return chatRecallKeySet() && chatRecallSwitchesOn(ctx, chatID, chatSettingsLookup)
}

// chatRecallOn reports whether the owner's recall switch is on, read from the cached
// setting. A setting that cannot be read counts as on: it only ever widens a forget
// marker (the seen-leave path, like chatRemindOn).
func chatRecallOn(ctx context.Context, chatID int64) bool {
	settings, err := chatSettingsLookup(ctx, chatID)
	return err != nil || settings.RecallEnabled
}

// chatRecallExpiry is the time before which nothing is kept for recall.
func chatRecallExpiry() time.Time { return showsUpNow().AddDate(0, 0, -chatRecallRetentionDays) }

// runRecallSweepCycle deletes recall chunks older than the retention, inside the Shows Up
// tick (no new loop). It logs the count only.
func runRecallSweepCycle(ctx context.Context) {
	if ctx.Err() != nil || chatDraining.Load() {
		return
	}
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	removed, err := recall.DeleteExpiredBefore(record, chatRecallExpiry())
	if err != nil {
		log.Debug("[Chat] the expired recall sweep failed")
		return
	}
	if removed > 0 {
		log.WithField("removed", removed).Debug("[Chat] expired recall chunks swept")
	}
}

func chatRecallSwitchesOn(ctx context.Context, chatID int64,
	convGet func(context.Context, int64) (chatconv.Settings, error),
) bool {
	// ENABLE_CHAT=false is the server-wide kill switch of every AI feature, the embed lane included.
	if cfg := config.AppConfig; cfg == nil || !cfg.EnableChat {
		return false
	}
	conv, err := convGet(ctx, chatID)
	if err != nil || !conv.Enabled || !conv.LogEnabled || !conv.RecallEnabled {
		return false
	}
	return !presenceIsStaffGroup(chatID)
}

// chatRecallLine renders one log entry as its chunk line, like the summary lane renders a
// turn: what the entry shows, under the sender's first name.
func chatRecallLine(entry chatLogEntry) string {
	text := entry.shownText()
	if entry.Name != "" && text != "" {
		return entry.Name + ": " + text
	}
	return text
}

// chatRecallChunkText is the stored text of one chunk: its entries' lines joined.
func chatRecallChunkText(entries []chatLogEntry) string {
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		if line := chatRecallLine(entry); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// chatRecallSyncAttempts bounds the read-rebuild-write retries of one chunk against concurrent edits.
const chatRecallSyncAttempts = 3

// chatRecallAfterEdit runs after the message log took an edit: the chunks that carry the message are
// brought up to date, so an old text is not quoted for the rest of the retention. No provider is called.
func chatRecallAfterEdit(chatID int64, entry chatLogEntry, settings chatconv.Settings, client *redis.Client) {
	if !settings.Enabled || !settings.LogEnabled || !settings.RecallEnabled || client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatEmbedWriteTimeout)
	defer cancel()
	chunks, err := recall.Holding(ctx, chatID, entry.MessageID)
	if err != nil {
		log.WithField("chat_id", chatID).Warn("[Chat] the recall chunks of an edited message could not be read")
		return
	}
	for _, chunk := range chunks {
		chatRecallSync(ctx, client, chatID, chunk, &entry)
	}
}

// chatRecallSync rebuilds one stored chunk from the message log when a line of it no longer matches: the
// line of an entry still in the log, or of edited, the edit's own entry for a message that already left
// it. The chunk is deleted when not all its messages are in the log, when the new text does not fit, and
// when it cannot be settled (unknown never keeps text). It reports whether the chunk was left in place.
func chatRecallSync(ctx context.Context, client *redis.Client, chatID int64, chunk recall.Chunk, edited *chatLogEntry) bool {
	fields := log.Fields{"chat_id": chatID}
	for range chatRecallSyncAttempts {
		text, ok := chatRecallRebuilt(ctx, client, chatID, chunk, edited)
		if ok && text == chunk.Text {
			return true
		}
		if !ok || text == "" || utf8.RuneCountInString(text) > recall.MaxTextRunes {
			break
		}
		written, err := recall.ReplaceText(ctx, chatID, chunk.ID, chunk.Text, text)
		if err != nil {
			break
		}
		if written {
			return true
		}
		// Another edit rewrote the chunk between the read and the write: start again from what it holds now.
		current, err := recall.Holding(ctx, chatID, chunk.MsgIDs[0])
		if err != nil {
			break
		}
		at := slices.IndexFunc(current, func(c recall.Chunk) bool { return c.ID == chunk.ID })
		if at < 0 {
			return false
		}
		chunk = current[at]
	}
	if err := recall.DeleteByID(ctx, chatID, chunk.ID); err != nil {
		log.WithFields(fields).Warn("[Chat] a recall chunk with an outdated text could not be deleted")
	}
	return false
}

// chatRecallRebuilt is the text a chunk should hold now. The chunk's own text when no line of it changed;
// false when it changed and cannot be rebuilt.
func chatRecallRebuilt(ctx context.Context, client *redis.Client, chatID int64, chunk recall.Chunk, edited *chatLogEntry) (string, bool) {
	if len(chunk.MsgIDs) == 0 {
		return "", false
	}
	logged, err := chatLogSince(ctx, client, chatID, slices.Min(chunk.MsgIDs))
	if err != nil {
		return "", false
	}
	byID := make(map[int64]chatLogEntry, len(logged))
	for _, entry := range logged {
		byID[entry.MessageID] = entry
	}
	// A chunk holds one line per message, in the order of its IDs (a cleaned text has no line breaks).
	lines := strings.Split(chunk.Text, "\n")
	if len(lines) != len(chunk.MsgIDs) {
		return "", false
	}
	entries := make([]chatLogEntry, 0, len(chunk.MsgIDs))
	changed := false
	for i, id := range chunk.MsgIDs {
		entry, found := byID[id]
		if found {
			entries = append(entries, entry)
		} else if edited != nil && edited.MessageID == id {
			entry = *edited
		} else {
			continue
		}
		changed = changed || chatRecallLine(entry) != lines[i]
	}
	if !changed {
		return chunk.Text, true
	}
	if len(entries) != len(chunk.MsgIDs) {
		return "", false
	}
	return chatRecallChunkText(entries), true
}

// chatRecallStacks stacks one topic's entries (oldest first, as read) into filled chunks:
// a stack is offered whole once it reaches the chunk target, and a stack that would pass
// the storage cap is flushed first. A trailing partial stack waits for later messages.
func chatRecallStacks(entries []chatLogEntry, threadID int64) [][]chatLogEntry {
	var stacks [][]chatLogEntry
	var cur []chatLogEntry
	runes := 0
	flush := func() {
		if len(cur) > 0 {
			stacks = append(stacks, cur)
			cur = nil
			runes = 0
		}
	}
	for _, entry := range entries {
		if entry.Thread != threadID {
			continue
		}
		line := chatRecallLine(entry)
		if line == "" {
			continue
		}
		n := utf8.RuneCountInString(line)
		if len(cur) > 0 && int64(runes+n) > recall.MaxTextRunes {
			flush()
		}
		cur = append(cur, entry)
		runes += n
		if int64(runes) >= chatRecallChunkRunes {
			flush()
		}
	}
	return stacks
}

// chatRecallAfterLog runs after the message log records a new message: while recall is
// live it offers, as one task, the chunks the topic's entries after the newest stored
// chunk and within the retention have filled (oldest first, at most chatRecallTaskStacks). A topic whose task is
// still queued or running is left alone: its stacks are formed again on a later message.
func chatRecallAfterLog(ctx *ext.Context, chatID, threadID int64, settings chatconv.Settings, client *redis.Client) {
	if !settings.Enabled || !settings.LogEnabled || !settings.RecallEnabled || client == nil {
		return
	}
	if presenceIsStaffGroupMemo(ctx, chatID) {
		return
	}
	if !chatRecallKeySet() {
		return
	}
	topic := chatRecallTopic{chatID: chatID, threadID: threadID}
	if _, busy := chatEmbedRecallInflight.Load(topic); busy {
		return
	}
	readCtx, cancel := context.WithTimeout(context.Background(), chatLogReadTimeout)
	defer cancel()
	lastID, err := recall.NewestLastID(readCtx, chatID, threadID)
	if err != nil {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		log.WithFields(log.Fields{"chat_id": chatID, "thread_id": threadID}).
			Debugf("[Chat] the newest recall chunk could not be read: %s", chatRedisErrClass(err))
		return
	}
	entries, err := chatLogSince(readCtx, client, chatID, lastID+1)
	if err != nil {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		log.WithFields(log.Fields{"chat_id": chatID, "thread_id": threadID}).
			Debugf("[Chat] the message log could not be read for recall: %s", chatRedisErrClass(err))
		return
	}
	// A chunk of older lines would be swept right after it was stored, and embedded again at the next message.
	expiry := chatRecallExpiry().Unix()
	entries = slices.DeleteFunc(entries, func(e chatLogEntry) bool { return e.At > 0 && e.At < expiry })
	stacks := chatRecallStacks(entries, threadID)
	if len(stacks) == 0 {
		return
	}
	if len(stacks) > chatRecallTaskStacks {
		stacks = stacks[:chatRecallTaskStacks]
	}
	if _, busy := chatEmbedRecallInflight.LoadOrStore(topic, struct{}{}); busy {
		return
	}
	if !chatEmbedOffer(chatEmbedTask{chatID: chatID, threadID: threadID, entries: stacks[0], rest: stacks[1:]}) {
		chatEmbedRecallInflight.Delete(topic)
	}
}

func chatEmbedEnsureWorkers() {
	chatEmbedQueue = make(chan chatEmbedTask, chatEmbedQueueCapacity)
	for range chatEmbedWorkerCount {
		go chatEmbedWorker()
	}
}

func chatEmbedWorker() {
	defer error_handling.RecoverFromPanic("chatEmbedWorker", "Chat")
	for task := range chatEmbedQueue {
		func() {
			defer chatJobs.finish()
			if task.kbChunkID != 0 {
				defer chatEmbedKBInflight.Delete(task.kbChunkID)
			} else {
				defer chatEmbedRecallInflight.Delete(chatRecallTopic{chatID: task.chatID, threadID: task.threadID})
			}
			defer error_handling.RecoverFromPanic("chatEmbedProcess", "Chat")
			if chatContext().Err() != nil {
				showsUpCount(&chatEmbedShedCount, "embed", "shed")
				return
			}
			chatEmbedProcess(task)
		}()
	}
}

func chatEmbedEnqueue(task chatEmbedTask) bool {
	chatEnsureWorkers()
	chatJobs.start()
	if chatDraining.Load() {
		chatJobs.finish()
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return false
	}
	select {
	case chatEmbedQueue <- task:
		return true
	default:
		chatJobs.finish()
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		log.WithFields(log.Fields{"chat_id": task.chatID, "thread_id": task.threadID}).
			Debug("[Chat] embed queue full, chunk shed")
		return false
	}
}

// chatEmbedKBInflight holds the knowledge chunk IDs offered on this replica and not yet processed, so the
// re-offer sweep never queues a chunk twice.
var chatEmbedKBInflight sync.Map

// chatEmbedOfferKB offers one knowledge chunk to the embed queue once. It reports whether the chunk is now
// queued; a refused offer is left to the sweep, which offers again every tick until the chunk has its embedding.
func chatEmbedOfferKB(chatID, chunkID int64, text string) bool {
	if _, loaded := chatEmbedKBInflight.LoadOrStore(chunkID, struct{}{}); loaded {
		return true
	}
	if !chatEmbedOffer(chatEmbedTask{chatID: chatID, kbChunkID: chunkID, kbText: text}) {
		chatEmbedKBInflight.Delete(chunkID)
		return false
	}
	return true
}

const (
	// chatEmbedKBSweepOffers is the most chunks one sweep offers, well under the queue capacity.
	chatEmbedKBSweepOffers = 8
)

// runKnowledgeEmbedSweepCycle offers again the knowledge chunks that still wait for an embedding: the ones the
// embed queue shed at capacity, the ones a restart or a budget refusal cut off, and the ones stored while a
// switch was off. It runs inside the Shows Up tick (no new loop) and offers only for chats where recall is live.
func runKnowledgeEmbedSweepCycle(ctx context.Context) {
	if ctx.Err() != nil || chatDraining.Load() || !chatRecallKeySet() || len(chatEmbedQueue) > 0 {
		return
	}
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	chatEmbedKBCursorMu.Lock()
	after := chatEmbedKBCursor
	chatEmbedKBCursorMu.Unlock()
	pending, err := knowledgebase.Pending(record, after, chatEmbedKBSweepScan)
	if err != nil {
		log.Debug("[Chat] the pending knowledge chunk read failed")
		return
	}
	// The scan moves forward a page a tick and starts over after a short page, so chunks of chats that are not
	// live (recall off, no Message log) can never hide the chunks of chats that are.
	next := int64(0)
	if len(pending) == chatEmbedKBSweepScan {
		next = pending[len(pending)-1].ID
	}
	live := map[int64]bool{}
	offered := 0
	for _, chunk := range pending {
		if offered >= chatEmbedKBSweepOffers {
			next = chunk.ID - 1
			break
		}
		if strings.TrimSpace(chunk.Text) == "" {
			continue // never embeddable: no offer, no queue slot
		}
		ok, known := live[chunk.ChatID]
		if !known {
			ok = chatRecallSwitchesOn(record, chunk.ChatID, chatRecallConvFresh)
			live[chunk.ChatID] = ok
		}
		if !ok {
			continue
		}
		if !chatEmbedOfferKB(chunk.ChatID, chunk.ID, chunk.Text) {
			next = chunk.ID - 1
			break
		}
		offered++
	}
	chatEmbedKBCursorMu.Lock()
	chatEmbedKBCursor = next
	chatEmbedKBCursorMu.Unlock()
}

// chatEmbedKBSweepScan is how many pending knowledge chunks one sweep reads; a variable only for tests.
var chatEmbedKBSweepScan = 200

var (
	chatEmbedKBCursorMu sync.Mutex
	chatEmbedKBCursor   int64
)

func chatEmbedStatsSection() string {
	return fmt.Sprintf("\n        embed: stored %d, done %d, shed %d, capped %d, failed %d",
		chatEmbedStoredCount.Load(), chatEmbedDoneCount.Load(),
		chatEmbedShedCount.Load(), chatEmbedCappedCount.Load(), chatEmbedFailedCount.Load())
}

func chatEmbedProcessTask(task chatEmbedTask) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatEmbedJobTimeout)
	defer cancel()

	client := chatRedisClient()
	if client == nil || !chatRecallKeySet() || !chatRecallSwitchesOn(ctx, task.chatID, chatRecallConvFresh) {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return
	}
	if task.kbChunkID != 0 {
		chatEmbedProcessKnowledge(ctx, root, client, task)
		return
	}
	chatEmbedProcessRecall(ctx, root, client, task)
}

func chatEmbedReserve(client *redis.Client, chatID int64) bool {
	switch chatReserveChat(client, chatID, chatEmbedBudgetFamily, chatEmbedChatBudget, chatEmbedGlobalBudget) {
	case chatBudgetCapped:
		showsUpCount(&chatEmbedCappedCount, "embed", "capped")
		return false
	case chatBudgetFault:
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return false
	}
	return true
}

func chatEmbedCall(ctx, root context.Context, chatID, threadID int64, text string) (models.Vector, bool) {
	vec, err := chatEmbedText(ctx, chatID, chatWithoutForwardedMark(text))
	if err != nil {
		if root.Err() != nil || ctx.Err() != nil {
			showsUpCount(&chatEmbedShedCount, "embed", "shed")
			return nil, false
		}
		showsUpCount(&chatEmbedFailedCount, "embed", "failed")
		log.WithFields(log.Fields{"chat_id": chatID, "thread_id": threadID}).
			Debugf("[Chat] the embedding call failed: %s", chatErrorClass(err))
		return nil, false
	}
	if len(vec) != recall.Dim {
		showsUpCount(&chatEmbedFailedCount, "embed", "failed")
		log.WithFields(log.Fields{"chat_id": chatID, "thread_id": threadID}).
			Debug("[Chat] the embedding answer held the wrong number of values")
		return nil, false
	}
	return models.Vector(vec), true
}

// chatEmbedProcessRecall stores a task's stacks oldest first and stops at the first one it
// could not store (review B15): a later stack stored past a failed one would move the
// topic's newest chunk forward and the failed stack would never be formed again. The first
// stack runs on the task's context; each later one gets its own deadline and a fresh
// read of the switches.
func chatEmbedProcessRecall(ctx, root context.Context, client *redis.Client, task chatEmbedTask) {
	if !chatEmbedStoreStack(ctx, root, client, task.chatID, task.threadID, task.entries) {
		return
	}
	for _, stack := range task.rest {
		if !chatEmbedStoreNextStack(root, client, task.chatID, task.threadID, stack) {
			return
		}
	}
}

func chatEmbedStoreNextStack(root context.Context, client *redis.Client, chatID, threadID int64, stack []chatLogEntry) bool {
	if root.Err() != nil {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return false
	}
	ctx, cancel := context.WithTimeout(root, chatEmbedJobTimeout)
	defer cancel()
	if !chatRecallKeySet() || !chatRecallSwitchesOn(ctx, chatID, chatRecallConvFresh) {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return false
	}
	return chatEmbedStoreStack(ctx, root, client, chatID, threadID, stack)
}

// chatRecallChunkOf builds the chunk row of one stack's kept entries (never empty).
func chatRecallChunkOf(threadID int64, kept []chatLogEntry, vec models.Vector) recall.Chunk {
	msgIDs := make([]int64, 0, len(kept))
	seenUsers := make(map[int64]bool, len(kept))
	var userIDs []int64
	for _, entry := range kept {
		msgIDs = append(msgIDs, entry.MessageID)
		if entry.UserID > 0 && !seenUsers[entry.UserID] {
			seenUsers[entry.UserID] = true
			userIDs = append(userIDs, entry.UserID)
		}
	}
	last := kept[len(kept)-1]
	var written time.Time
	if last.At > 0 {
		written = time.Unix(last.At, 0)
	}
	return recall.Chunk{
		CreatedAt:  written,
		ThreadID:   threadID,
		FirstMsgID: kept[0].MessageID,
		LastMsgID:  last.MessageID,
		MsgIDs:     msgIDs,
		UserIDs:    userIDs,
		Text:       chatRecallChunkText(kept),
		Embedding:  vec,
	}
}

// chatEmbedStoreStack embeds and stores one stack. It reports whether the task may go on
// to its next stack: true when the stack was stored and kept, or when a forget marker left
// nothing of it to store; false on every failure and when the topic already holds a chunk
// reaching this stack.
func chatEmbedStoreStack(ctx, root context.Context, client *redis.Client, chatID, threadID int64, entries []chatLogEntry) bool {
	fields := log.Fields{"chat_id": chatID, "thread_id": threadID}

	kept, ok := chatSummaryCheckInputMarkers(ctx, client, chatID, entries, true)
	if !ok {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		log.WithFields(fields).Debug("[Chat] recall markers could not be read before the embed call")
		return false
	}
	if len(kept) == 0 {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return true
	}
	// A stack another task already stored (the same stack queued twice, or a stale one) is
	// noticed here, before a unit of the budget is reserved and the provider is called.
	lastID, err := recall.NewestLastID(ctx, chatID, threadID)
	if err != nil {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		log.WithFields(fields).Debugf("[Chat] the newest recall chunk could not be read before the embed call: %s", chatRedisErrClass(err))
		return false
	}
	if lastID >= kept[0].MessageID {
		showsUpCount(&chatEmbedDoneCount, "embed", "done")
		return false
	}
	if !chatEmbedReserve(client, chatID) {
		return false
	}
	vec, ok := chatEmbedCall(ctx, root, chatID, threadID, chatRecallChunkText(kept))
	if !ok {
		return false
	}
	keptAgain, ok := chatSummaryCheckInputMarkers(ctx, client, chatID, entries, true)
	if !ok {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		log.WithFields(fields).Debug("[Chat] recall markers could not be read before the store")
		return false
	}
	if len(keptAgain) == 0 {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return true
	}
	if len(keptAgain) != len(kept) {
		kept = keptAgain
		// The re-embed is a second provider call, so it reserves its own unit and sheds at the cap.
		if !chatEmbedReserve(client, chatID) {
			return false
		}
		vec, ok = chatEmbedCall(ctx, root, chatID, threadID, chatRecallChunkText(kept))
		if !ok {
			return false
		}
	}
	if root.Err() != nil {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return false
	}

	writeCtx, writeCancel := context.WithTimeout(context.WithoutCancel(root), chatEmbedWriteTimeout)
	defer writeCancel()
	// The owner may have switched recall, the log or conversations off while the provider was thinking.
	if !chatRecallSwitchesOn(writeCtx, chatID, chatRecallConvFresh) {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return false
	}
	chunk := chatRecallChunkOf(threadID, kept, vec)
	id, inserted, err := chatRecallInsert(writeCtx, chatID, chunk)
	if err != nil {
		showsUpCount(&chatEmbedFailedCount, "embed", "failed")
		log.WithFields(fields).Debug("[Chat] the recall chunk could not be stored")
		return false
	}
	if !inserted {
		showsUpCount(&chatEmbedDoneCount, "embed", "done")
		return false
	}
	showsUpCount(&chatEmbedStoredCount, "embed", "stored")
	showsUpCount(&chatEmbedDoneCount, "embed", "done")

	// Post-insert undo: a forget that landed while the provider was thinking must not
	// leave its lines stored. An unreadable marker deletes too (unknown never stores).
	undoCtx, undoCancel := context.WithTimeout(context.WithoutCancel(root), chatEmbedWriteTimeout)
	defer undoCancel()
	keptAfter, ok := chatSummaryCheckInputMarkers(undoCtx, client, chatID, kept, true)
	if !ok || len(keptAfter) != len(kept) || !chatRecallSwitchesOn(undoCtx, chatID, chatRecallConvFresh) {
		if delErr := recall.DeleteByID(undoCtx, chatID, id); delErr != nil {
			log.WithFields(fields).Debug("[Chat] a chunk written across a forget or a switch-off could not be deleted")
		} else {
			log.WithFields(fields).Debug("[Chat] a chunk written across a forget or a switch-off was deleted")
		}
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return false
	}
	// An edit that landed while the chunk was being stored found no row to rewrite: read the log once more.
	chunk.ID = id
	// A chunk the sync dropped stops the task here, so its stack is formed again (review B15).
	return chatRecallSync(undoCtx, client, chatID, chunk, nil)
}

func chatEmbedProcessKnowledge(ctx, root context.Context, client *redis.Client, task chatEmbedTask) {
	fields := log.Fields{"chat_id": task.chatID}

	if strings.TrimSpace(task.kbText) == "" {
		// The embedding call refuses blank text, so a blank chunk (stored before blank documents and
		// windows were refused) is dropped before it can spend a unit of the budget.
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return
	}
	if !chatEmbedReserve(client, task.chatID) {
		return
	}
	vec, ok := chatEmbedCall(ctx, root, task.chatID, task.threadID, task.kbText)
	if !ok {
		return
	}
	if root.Err() != nil {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return
	}
	writeCtx, writeCancel := context.WithTimeout(context.WithoutCancel(root), chatEmbedWriteTimeout)
	defer writeCancel()
	if !chatRecallSwitchesOn(writeCtx, task.chatID, chatRecallConvFresh) || !chatRecallKeySet() {
		showsUpCount(&chatEmbedShedCount, "embed", "shed")
		return
	}
	if err := knowledgebase.SetChunkEmbedding(writeCtx, task.chatID, task.kbChunkID, vec); err != nil {
		showsUpCount(&chatEmbedFailedCount, "embed", "failed")
		log.WithFields(fields).Debug("[Chat] the knowledge chunk embedding could not be stored")
		return
	}
	showsUpCount(&chatEmbedDoneCount, "embed", "done")
}
