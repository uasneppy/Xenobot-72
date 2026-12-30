package modules

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
)

// Chime-ins (Phase 37): the bot speaking up unprompted in one short line. The watcher below is called
// from the conversation watcher (group 13) next to the reaction watcher and ends no update; it hands one
// job to a lane of its own (chatChimeQueue, one worker) that shares StopChat with every other chat lane
// (chatJobs, chatDraining, chatContext()). A chime-in is optional, so every doubt means silence: the lane
// never records a provider failure, never posts a canned line and never touches member notes.

const (
	// chatChimeQueueCapacity bounds the jobs waiting for the one worker; a full queue sheds.
	chatChimeQueueCapacity = 8
	// chatChimeMinRunes is the least text a message needs of its own to start a chime-in.
	chatChimeMinRunes = 8
	// chatChimeContextEntries is how many recent thread messages the model sees.
	chatChimeContextEntries = 40
	// chatChimeMaxRunes bounds the characters of the conversation it sees, the bot's own lines included.
	chatChimeMaxRunes = 12000
	// chimeExchangeEntries and chimeExchangeWindow define two people talking to each other: the last four
	// messages of the thread, from exactly two members with at least two each, all within three minutes.
	chimeExchangeEntries = 4
	chimeExchangeWindow  = 3 * time.Minute
	// chimeTypingMax caps the pause before a chime-in is sent.
	chimeTypingMax = 4 * time.Second
)

var (
	// The chime lane's hourly budgets ("chime:b"), isolated from conversations and reactions: a member's
	// message, a group and the whole bot. A silent answer spends its unit too. Package variables only so
	// a test can shrink them.
	chatChimeUserHourlyBudget   int64 = 2
	chatChimeChatHourlyBudget   int64 = 6
	chatChimeGlobalHourlyBudget int64 = 100

	// chimeTypingPerChar is the pause per character before a chime-in is sent, a variable only so a
	// test can remove it.
	chimeTypingPerChar = 40 * time.Millisecond

	chatChimeQueue chan chatChimeJob
	// chatChimeProcess runs one job; the worker reaches it only through this variable (the reply guard
	// of TestCommandRepliesStayInsideTheHandler follows plain function names from go statements).
	chatChimeProcess = chatChimeProcessJob
)

// The in-memory counters, per replica, for the developer /stats: numbers only.
var (
	chatChimeSentCount     atomic.Int64
	chatChimeSilentCount   atomic.Int64
	chatChimeShedCount     atomic.Int64
	chatChimeCappedCount   atomic.Int64
	chatChimeQuestionCount atomic.Int64
)

// chatChimeStatsSection is the chime-in part of the developer /stats.
func chatChimeStatsSection() string {
	return fmt.Sprintf(
		"\n    <b>Chime-ins:</b> sent %d, silent %d, shed %d, capped %d, questions %d",
		chatChimeSentCount.Load(), chatChimeSilentCount.Load(), chatChimeShedCount.Load(), chatChimeCappedCount.Load(), chatChimeQuestionCount.Load(),
	)
}

// chatChimeJob is one message (or one unanswered question) the bot may speak up about. It holds a first
// name and text for the prompt and IDs for Telegram and the guards, never a card, a topic or a note.
type chatChimeJob struct {
	bot       *gotgbot.Bot
	chatID    int64
	chatTitle string
	userID    int64
	messageID int64
	threadID  int64
	provider  string
	// mode is the dial setting the job was started under; the worker re-reads it.
	mode int
	kind chatprompt.ChimeTrigger
	turn chatprompt.Turn
	// askedAt is when a question was asked, for the "N minutes ago" of its prompt.
	askedAt time.Time
	// chatCooldownTaken marks a question job: its timer took the chat cooldown at fire time and never
	// started a sender cooldown, so a job that posts nothing gives back the chat cooldown alone.
	chatCooldownTaken bool
	// media carries a non-spoiler photo, regular static sticker, or animation/video thumbnail for
	// vision-aware chime-ins (CHIME-01). Bytes are downloaded only after all gates and budgets pass.
	media               *chatMediaRef
	mediaKind           string
	caption             string
	hasText             bool
	matchedTopics       []string
	visionCooldownTaken bool
	banterDrop          bool
	// avoided is the group's avoided-phrase list, read with the job's settings (Phase 48).
	avoided   []presence.AvoidPhrase
	dropMoods []string
	// sentAt is the Telegram date of the triggering message (the question's, for a question job): a forget
	// marker at or after it keeps the speaker's notes out of the request (MEM-01).
	sentAt int64
	// numberedNames is the plain name behind each numbered one of the conversation, set by chatChimeDecide.
	numberedNames map[string]string
	// memoryNotes are the triggering speaker's own notes of this group, read by chatChimeDecide only while the
	// owner's Memories switch is on and the speaker was not forgotten (MEM-01).
	memoryNotes []string
	// ownWords is the topic's kept lines of the bot, read while the chat writes a daily memory.
	ownWords []chatOwnWord
	// lorebookAlways and lorebookHits are matched admin-written lorebook entries (Phase 49).
	lorebookAlways []chatprompt.LorebookItem
	lorebookHits   []chatprompt.LorebookItem
}

func chatChimeEnsureWorkers() {
	chatChimeQueue = make(chan chatChimeJob, chatChimeQueueCapacity)
	go chatChimeWorker()
}

func chatChimeWorker() {
	defer error_handling.RecoverFromPanic("chatChimeWorker", "Chat")
	for job := range chatChimeQueue {
		func() {
			defer chatJobs.finish()
			defer error_handling.RecoverFromPanic("chatChimeProcess", "Chat")
			if chatContext().Err() != nil {
				chatChimeShedCount.Add(1)
				chatChimeRelease(presenceRedisClient(), job)
				return
			}
			chatChimeProcess(job)
		}()
	}
}

// chatChimeEnqueue hands a job to the lane, shedding it when the queue is full or the process is
// draining. The caller gives the cooldowns back for a job that was not queued.
func chatChimeEnqueue(job chatChimeJob) bool {
	chatEnsureWorkers()
	chatJobs.start()
	if chatDraining.Load() {
		chatJobs.finish()
		chatChimeShedCount.Add(1)
		return false
	}
	select {
	case chatChimeQueue <- job:
		return true
	default:
		chatJobs.finish()
		chatChimeShedCount.Add(1)
		log.WithFields(log.Fields{"chat_id": job.chatID, "user_id": job.userID}).Debug("[Chime] queue full, job shed")
		return false
	}
}

// chatChimeRelease gives back what the job's trigger started: both cooldowns for a message the gate
// passed, the chat cooldown alone for a question the timer fired, plus the vision cooldown if taken.
func chatChimeRelease(client *redis.Client, job chatChimeJob) {
	if job.visionCooldownTaken {
		chimeReleaseVisionCooldown(client, job.chatID)
	}
	if job.chatCooldownTaken {
		chimeReleaseChatCooldown(client, job.chatID)
		return
	}
	chimeReleaseCooldowns(client, job.chatID, job.userID)
}

type chatChimeCand struct {
	userID    int64
	text      string
	caption   string
	hasText   bool
	media     *chatMediaRef
	mediaKind string
}

// chatChimeCandidate judges a message from the message alone, with no Redis and no database read beyond the
// shared presence gate: the server can converse, no static reaction or active-floor turn took the message,
// the sender and the chat are allowed, and the message is either a top-level text (>= 8 runes) or an
// admissible non-spoiler media item (evaluated against pres.ChimeMedia in chatChimeWatch).
func chatChimeCandidate(b *gotgbot.Bot, ctx *ext.Context) (chatChimeCand, bool) {
	if !chatAnyProviderConfigured() {
		return chatChimeCand{}, false
	}
	if ctx != nil && ctx.Data != nil {
		if reacted, _ := ctx.Data[presenceStaticReactedKey].(bool); reacted {
			return chatChimeCand{}, false
		}
		if floored, _ := ctx.Data[chatActiveFloorEnqueuedKey].(bool); floored {
			return chatChimeCand{}, false
		}
	}
	userID, allowed := presenceMessageAllowed(b, ctx)
	if !allowed {
		return chatChimeCand{}, false
	}
	msg := ctx.EffectiveMessage
	if msg.ForwardOrigin != nil || extraction.ReplyTarget(msg) != nil {
		return chatChimeCand{}, false
	}
	if text := strings.TrimSpace(msg.Text); utf8.RuneCountInString(text) >= chatChimeMinRunes {
		return chatChimeCand{userID: userID, text: text, hasText: true}, true
	}
	mediaRef, mediaKind := chatExtractChimeMediaRef(msg)
	if mediaRef == nil {
		return chatChimeCand{}, false
	}
	caption := strings.TrimSpace(msg.Caption)
	turnText := chatMediaLabel(msg)
	if caption != "" {
		turnText = turnText + " " + caption
	}
	return chatChimeCand{
		userID:    userID,
		text:      turnText,
		caption:   caption,
		hasText:   utf8.RuneCountInString(caption) >= chatChimeMinRunes,
		media:     mediaRef,
		mediaKind: mediaKind,
	}, true
}

func chatChimeWatchSettings(ctx *ext.Context, cand chatChimeCand) (presence.Settings, chimeProfile, string, bool) {
	chat := ctx.EffectiveChat
	pres, err := presenceSettingsOnce(ctx, chat.Id, chatWatchTimeout)
	if err != nil || !presence.ValidChimeMode(pres.ChimeMode) || pres.ChimeMode == presence.ChimeModeOff {
		return presence.Settings{}, chimeProfile{}, "", false
	}
	if cand.media != nil && !pres.ChimeMedia {
		return presence.Settings{}, chimeProfile{}, "", false
	}
	profile, ok := chimeProfiles[pres.ChimeMode]
	if !ok {
		return presence.Settings{}, chimeProfile{}, "", false
	}
	lookupCtx, cancel := context.WithTimeout(context.Background(), chatWatchTimeout)
	defer cancel()
	conv, err := chatSettingsLookup(lookupCtx, chat.Id)
	if err != nil || !conv.Enabled || !conv.LogEnabled || !chatProviderConfigured(conv.Provider) {
		return presence.Settings{}, chimeProfile{}, "", false
	}
	return pres, profile, conv.Provider, true
}

func chatChimeWatchTakeGates(client *redis.Client, chatID int64, cand chatChimeCand, pres presence.Settings, profile chimeProfile) ([]string, bool) {
	if cand.media != nil && chimeHasVisionCooldown(client, chatID) {
		return nil, false
	}
	lookupCtx, cancel := context.WithTimeout(context.Background(), chatWatchTimeout)
	defer cancel()
	win, matched := chatChimeRollWin(cand, pres.ChimeTopicList(), profile.chancePct)
	day := chimeDayOf(lookupCtx, chatID)
	if !chimeTakeGate(client, chatID, cand.userID, profile, win, day) {
		return nil, false
	}
	if cand.media != nil && !chimeTakeVisionCooldown(lookupCtx, client, chatID) {
		chimeReleaseCooldowns(client, chatID, cand.userID)
		return nil, false
	}
	return matched, true
}

// chatChimeWatch is the message path. It runs after the conversation watcher's own branches and before
// the reaction watcher, with the cheapest checks first and no operational Redis I/O while chime-ins are
// off, ChimeMedia is off for media, or the owner's conversations are off. It makes no provider call and downloads nothing.
func chatChimeWatch(b *gotgbot.Bot, ctx *ext.Context) {
	defer error_handling.RecoverFromPanic("chatChimeWatch", "Chat")
	cand, ok := chatChimeCandidate(b, ctx)
	if !ok {
		return
	}
	pres, profile, provider, ok := chatChimeWatchSettings(ctx, cand)
	if !ok {
		return
	}
	client := presenceRedisClient()
	if client == nil {
		return
	}
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	if cand.media == nil && cand.hasText && chimeIsQuestion(cand.text) {
		chimeScheduleQuestion(b, msg, cand.userID)
	}
	matched, ok := chatChimeWatchTakeGates(client, chat.Id, cand, pres, profile)
	if !ok {
		return
	}
	job := chatChimeJob{
		bot: b, chatID: chat.Id, chatTitle: chat.Title, userID: cand.userID, messageID: msg.MessageId,
		threadID: chatMessageThreadID(msg), provider: provider, mode: pres.ChimeMode, kind: chatprompt.ChimeMessage,
		turn:                chatprompt.Turn{Name: ctx.EffectiveSender.User.FirstName, Text: cand.text},
		media:               cand.media,
		mediaKind:           cand.mediaKind,
		caption:             cand.caption,
		hasText:             cand.hasText,
		matchedTopics:       matched,
		visionCooldownTaken: cand.media != nil,
		sentAt:              chatChimeSentAt(msg.Date),
	}
	if !chatChimeEnqueue(job) {
		chatChimeRelease(client, job)
	}
}

// chatChimeSentAt is the unix second a chime-in job's trigger was sent: Telegram's own date, or now when the
// update carries none.
func chatChimeSentAt(date int64) int64 {
	if date > 0 {
		return date
	}
	return chimeNow().Unix()
}

// chatChimeMemoryNotes reads the triggering speaker's notes of this group for the request (MEM-01): only while
// the owner's Memories switch is on (chatMemoriesOn: conversations on, no Staff Group) and the speaker was not
// forgotten at or after the trigger (chatIsForgotten, which fails closed on an unreadable marker). The read is
// fresh, scoped to this group and this member alone, lexguard-cleaned and empty on any error.
func chatChimeMemoryNotes(ctx context.Context, client *redis.Client, job chatChimeJob) []string {
	if !chatMemoriesOn(ctx, job.chatID) || chatIsForgotten(ctx, client, job.chatID, job.userID, job.sentAt) {
		return nil
	}
	return chatMemoryNotesFor(ctx, job.chatID, job.userID)
}

// chatChimeOfferTimeout bounds the read of the owner's Memories switch before a posted chime-in is offered to
// the memory writer.
const chatChimeOfferTimeout = 2 * time.Second

// chatChimeOfferMemory hands a posted chime-in exchange to the memory writer lane (MEM-03) while the owner's
// Memories switch is on (chatMemoriesOn: conversations on, no Staff Group), exactly as a reply to an addressed
// message is. The writer's own guards (the forget marker, the breaker, the cooldown, the budgets and the fresh
// switches) run in its lane, which is joined to StopChat; a chime-in with the switch off offers nothing.
func chatChimeOfferMemory(ctx context.Context, sendJob chatJob, reply string) {
	readCtx, cancel := context.WithTimeout(ctx, chatChimeOfferTimeout)
	defer cancel()
	if chatMemoriesOn(readCtx, sendJob.chatID) {
		chatMemoryOfferHook(sendJob, reply)
	}
}

func chatChimeRollWin(cand chatChimeCand, topics []string, chancePct int) (int, []string) {
	if cand.media != nil {
		matched := chimeMatchedTopics(cand.caption, topics)
		if len(matched) > 0 || chatReactRoll(chancePct) {
			return 1, matched
		}
		return 0, nil
	}
	if chimeTopicHit(cand.text, topics) || chatReactRoll(chancePct) {
		return 1, nil
	}
	return 0, nil
}

// chimeEnd is how a step of a chime-in job ended it.
type chimeEnd int

const (
	chimeContinue chimeEnd = iota
	// chimeShed is a job that could not or must not go on (the log line names why).
	chimeShed
	// chimeCapped is a job that met the day's cap or an hourly budget.
	chimeCapped
	// chimeSilent is a model that chose not to speak.
	chimeSilent
)

// chimeVerdict is a step's answer: go on, or end the job in one of the ways above.
type chimeVerdict struct {
	end chimeEnd
	why string
}

func (v chimeVerdict) done() bool { return v.end != chimeContinue }

// count books the end of a job. A shed logs its reason with the chat and user IDs and nothing else.
func (v chimeVerdict) count(fields log.Fields) {
	switch v.end {
	case chimeCapped:
		chatChimeCappedCount.Add(1)
	case chimeSilent:
		chatChimeSilentCount.Add(1)
	case chimeShed:
		chatChimeShedCount.Add(1)
		log.WithFields(fields).Debugf("[Chime] shed: %s", v.why)
	}
}

func chimeShedBecause(why string) chimeVerdict { return chimeVerdict{end: chimeShed, why: why} }

// chatChimeSettings re-reads the group's settings for a job: a switch turned off while the job waited (an 8
// minute question included) silences it, and the dial's bar is the current one. It fills in the job's provider
// and mode.
func chatChimeSettings(ctx context.Context, job *chatChimeJob) (chimeProfile, chimeVerdict) {
	pres, err := presenceSettingsGet(ctx, job.chatID)
	if err != nil || !presence.ValidChimeMode(pres.ChimeMode) || pres.ChimeMode == presence.ChimeModeOff {
		return chimeProfile{}, chimeShedBecause("chime-ins off or unreadable")
	}
	if job.media != nil && !pres.ChimeMedia {
		return chimeProfile{}, chimeShedBecause("chime media off")
	}
	profile, ok := chimeProfiles[pres.ChimeMode]
	if !ok {
		return chimeProfile{}, chimeShedBecause("no profile")
	}
	conv, err := chatSettingsLookup(ctx, job.chatID)
	if err != nil || !conv.Enabled || !conv.LogEnabled || !chatProviderConfigured(conv.Provider) {
		return chimeProfile{}, chimeShedBecause("conversations or the log off, or unreadable")
	}
	job.provider, job.mode = conv.Provider, pres.ChimeMode
	job.banterDrop = pres.MediaBanter && pres.ChimeMediaDrop
	job.avoided = pres.AvoidPhraseList()
	if presenceIsStaffGroup(job.chatID) {
		return chimeProfile{}, chimeShedBecause("staff group")
	}
	if presenceHushed(job.chatID) {
		return chimeProfile{}, chimeShedBecause("quiet or lockdown")
	}
	// The breaker is read, never recorded: an unprompted feature must not trip the conversation's.
	if chatBreaker(job.provider).isPaused(job.chatID, raidNow()) {
		return chimeProfile{}, chimeShedBecause("provider paused")
	}
	if !chatAudienceAllows(ctx, job.bot, conv.Audience, job.chatID, job.userID) {
		return chimeProfile{}, chimeShedBecause("audience")
	}
	return profile, chimeVerdict{}
}

// chatChimeAdmit runs the checks a job needs before it reads the thread: the settings and the day's cap.
// The hourly budgets are taken later, by chatChimeReserve, once the thread guards passed. It returns the dial's profile and the group's day.
func chatChimeAdmit(ctx context.Context, client *redis.Client, job *chatChimeJob) (chimeProfile, string, chimeVerdict) {
	profile, v := chatChimeSettings(ctx, job)
	if v.done() {
		return profile, "", v
	}
	day := chimeDayOf(ctx, job.chatID)
	if chimeCapReached(ctx, client, job.chatID, profile, day) {
		return profile, day, chimeVerdict{end: chimeCapped}
	}
	return profile, day, chimeVerdict{}
}

// chatChimeReserve takes the job's hourly budget units. It runs right before the model call,
// after every guard that can end the job without one (CHT-05), so a shed job spends nothing.
func chatChimeReserve(client *redis.Client, job chatChimeJob) chimeVerdict {
	switch chatReserveWith(client, job.chatID, job.userID, "chime:b",
		chatChimeUserHourlyBudget, chatChimeChatHourlyBudget, chatChimeGlobalHourlyBudget) {
	case chatBudgetCapped:
		return chimeVerdict{end: chimeCapped}
	case chatBudgetFault:
		return chimeShedBecause("budget counter")
	}
	return chimeVerdict{}
}

func chatChimeDownloadMedia(ctx, root context.Context, job chatChimeJob) (chatDownloadedMedia, chimeVerdict) {
	if job.media == nil {
		return chatDownloadedMedia{}, chimeVerdict{}
	}
	media := chatDownloadMedia(ctx, job.bot, job.chatID, job.userID, job.provider, []chatMediaRef{*job.media})
	if root.Err() != nil {
		return chatDownloadedMedia{}, chimeShedBecause("shutdown")
	}
	if len(media.Attachments) == 0 && !job.hasText {
		return chatDownloadedMedia{}, chimeShedBecause("media download failed")
	}
	return media, chimeVerdict{}
}

var (
	chatMediaTagValuePattern = regexp.MustCompile(`(?i)\[\[MEDIA:([^\]\n]*)\]\]`)
	chatMediaTagAnyPattern   = regexp.MustCompile(`(?i)\[\[MEDIA[^\n]*?(?:\]\]|$)`)
)

// chatExtractMediaTag extracts a valid canonical mood from [[MEDIA:<mood>]] and unconditionally
// strips all [[MEDIA:...]] markup (including malformed, unknown, or unclosed tags) from clean.
func chatExtractMediaTag(text string) (clean string, mood string) {
	for _, match := range chatMediaTagValuePattern.FindAllStringSubmatch(text, -1) {
		if len(match) < 2 {
			continue
		}
		cand := strings.ToLower(strings.TrimSpace(match[1]))
		if showsUpIsCanonicalMood(cand) {
			mood = cand
		}
	}
	stripped := chatMediaTagAnyPattern.ReplaceAllString(text, "")
	for strings.Contains(stripped, "  ") {
		stripped = strings.ReplaceAll(stripped, "  ", " ")
	}
	return strings.TrimSpace(stripped), mood
}

type chatChimeOutput struct {
	Text string
	Mood string
}

func chatChimeLoadDropItems(ctx context.Context, job *chatChimeJob) []models.ChatPresenceMedia {
	if !job.banterDrop {
		return nil
	}
	items, err := showsUpBanterMedia(ctx, job.chatID)
	if err != nil || len(items) == 0 {
		return nil
	}
	job.dropMoods = showsUpBanterAvailableMoods(items)
	return items
}

func chatChimeFilterAndGuard(ctx, root context.Context, job chatChimeJob, profile chimeProfile, request chatRequest, answer *chatAnswer, hasDropItems bool) (chatChimeOutput, chimeVerdict) {
	parsed, status := chatprompt.ParseChimeJSON(answer.Text)
	switch {
	case status == chatprompt.ChimeParseError:
		return chatChimeOutput{}, chimeShedBecause("unreadable answer")
	case status == chatprompt.ChimeParseSilent || parsed.Score < profile.scoreBar:
		return chatChimeOutput{}, chimeVerdict{end: chimeSilent}
	}
	cleanSay, mediaMood := chatExtractMediaTag(chatPlainNames(parsed.Say, job.numberedNames))
	text := chatFilterReplyMax(cleanSay, chatprompt.ChimeMaxRunes)
	if text == "" {
		return chatChimeOutput{}, chimeShedBecause("blank after filtering")
	}
	out, retryAns, v := chatChimeGuardSay(ctx, root, job, profile, request, chatChimeOutput{Text: text, Mood: mediaMood})
	if v.done() {
		return chatChimeOutput{}, v
	}
	if len(job.avoided) > 0 {
		var silent bool
		if out, silent = chatChimeApplyAvoided(out, job.avoided); silent {
			return chatChimeOutput{}, chimeVerdict{end: chimeSilent}
		}
	}
	answer.InputTokens += retryAns.InputTokens
	answer.OutputTokens += retryAns.OutputTokens
	if !job.banterDrop || !hasDropItems {
		out.Mood = ""
	}
	return out, chimeVerdict{}
}

// chatChimeDecide reads the thread, asks the model and returns the line to post: the guards that need the
// thread, the request, the model's answer and the dial's bar, the filter, the stale check and the cap once
// more right before the send. A model that stays silent, or whose answer is not a line worth posting, ends
// the job here.
func chatChimeDecide(ctx, root context.Context, client *redis.Client, job chatChimeJob, profile chimeProfile, day string) (chatChimeOutput, []models.ChatPresenceMedia, chatAnswer, chimeVerdict) {
	entries, err := chatChimeEntries(ctx, client, job)
	if err != nil {
		return chatChimeOutput{}, nil, chatAnswer{}, chimeShedBecause("log unreadable: " + chatRedisErrClass(err))
	}
	if chimeTwoPersonExchange(entries, chimeNow()) {
		return chatChimeOutput{}, nil, chatAnswer{}, chimeShedBecause("two members are talking to each other")
	}
	// The job carries its trigger's text from before it was queued: a trigger taken back since is not sent to
	// the provider, and (below) not answered when that happened while the provider thought.
	if chatTakenBack(ctx, client, job.chatID, job.userID, job.sentAt, job.messageID) {
		return chatChimeOutput{}, nil, chatAnswer{}, chimeShedBecause("the trigger was taken back, or its marks are unreadable")
	}
	if v := chatChimeReserve(client, job); v.done() {
		return chatChimeOutput{}, nil, chatAnswer{}, v
	}
	media, v := chatChimeDownloadMedia(ctx, root, job)
	if v.done() {
		return chatChimeOutput{}, nil, chatAnswer{}, v
	}
	dropItems := chatChimeLoadDropItems(ctx, &job)
	job.memoryNotes = chatChimeMemoryNotes(ctx, client, job)
	job.ownWords = chatTopicOwnWords(ctx, client, job.chatID, job.threadID, 0)
	transcript := chatReadHistoryEntriesThread(ctx, client, job.chatID, job.threadID)
	before, _, _, numbered := chimeConversation(job, entries, transcript)
	job.numberedNames = numbered
	job.lorebookAlways, job.lorebookHits = lorebookFor(ctx, client, job.chatID, job.threadID, lorebookScan{
		Message: job.turn.Text,
		Turns:   lorebookScanTurns(before),
	})
	request := chatChimeRequestWithMedia(ctx, job, entries, transcript, media)

	answer, err := chatConverse(ctx, root, chatCall{Lane: aiusage.LaneChime, ChatID: job.chatID}, job.provider, request)
	if err != nil {
		if root.Err() != nil || errors.Is(err, context.Canceled) {
			return chatChimeOutput{}, nil, answer, chimeShedBecause("shutdown")
		}
		return chatChimeOutput{}, nil, answer, chimeShedBecause("provider error: " + chatErrorClass(err))
	}
	if answer.Outcome == chatRefused {
		return chatChimeOutput{}, nil, answer, chimeShedBecause("refused")
	}
	if answer.TextOnly && job.media != nil && !job.hasText {
		return chatChimeOutput{}, nil, answer, chimeShedBecause("vision unsupported")
	}
	if answer.TextOnly && request.UserNoMedia != "" {
		request.Attachments = nil
		request.User = request.UserNoMedia
	}
	out, v := chatChimeFilterAndGuard(ctx, root, job, profile, request, &answer, len(dropItems) > 0)
	if v.done() {
		return chatChimeOutput{}, nil, answer, v
	}
	if job.kind == chatprompt.ChimeMessage && !chimeThreadNewestIs(ctx, client, job) {
		return chatChimeOutput{}, nil, answer, chimeShedBecause("the conversation moved on")
	}
	if chatTakenBack(ctx, client, job.chatID, job.userID, job.sentAt, job.messageID) {
		return chatChimeOutput{}, nil, answer, chimeShedBecause("the trigger was taken back, or its marks are unreadable")
	}
	// The day's cap again right before the send: a question timer and the message path can both be in
	// flight, and the cap counts lines sent.
	if chimeCapReached(ctx, client, job.chatID, profile, day) {
		return chatChimeOutput{}, nil, answer, chimeVerdict{end: chimeCapped}
	}
	return out, dropItems, answer, chimeVerdict{}
}

// chatChimeGuardSay checks a parsed chime line via the shared lexical output guard in JSON mode
// before typing or stale checks run, keeping cooldowns releasable on drop or silence.
func chatChimeGuardSay(ctx, root context.Context, job chatChimeJob, profile chimeProfile, request chatRequest, initial chatChimeOutput) (chatChimeOutput, chatAnswer, chimeVerdict) {
	guarded, retryAns, status := chatGuardEnforce(ctx, root, chatGuardSpec[chatChimeOutput]{
		Lane:     aiusage.LaneChime,
		ChatID:   job.chatID,
		Provider: job.provider,
		Req:      request,
		Initial:  initial,
		Texts:    []string{initial.Text},
		JSONMode: true,
		Parse: func(ans chatAnswer) (chatChimeOutput, []string, chatGuardParseOutcome) {
			p, parseStatus := chatprompt.ParseChimeJSON(ans.Text)
			switch {
			case parseStatus == chatprompt.ChimeParseError:
				return chatChimeOutput{}, nil, chatGuardParseFailed
			case parseStatus == chatprompt.ChimeParseSilent || p.Score < profile.scoreBar:
				return chatChimeOutput{}, nil, chatGuardParseSilent
			}
			cleanSay, retryMood := chatExtractMediaTag(chatPlainNames(p.Say, job.numberedNames))
			cleaned := chatFilterReplyMax(cleanSay, chatprompt.ChimeMaxRunes)
			if cleaned == "" {
				return chatChimeOutput{}, nil, chatGuardParseFailed
			}
			return chatChimeOutput{Text: cleaned, Mood: retryMood}, []string{cleaned}, chatGuardParsed
		},
	})
	switch status {
	case chatGuardShutdown:
		return chatChimeOutput{}, chatAnswer{}, chimeShedBecause("shutdown")
	case chatGuardSilent:
		return chatChimeOutput{}, chatAnswer{}, chimeVerdict{end: chimeSilent}
	case chatGuardDropped:
		return chatChimeOutput{}, chatAnswer{}, chimeShedBecause("lexical policy")
	}
	return guarded, retryAns, chimeVerdict{}
}

// chatChimeProcessJob runs one chime-in job under chatContext(). Every step that cannot be answered, and
// every answer that is not a line worth posting, ends the job with nothing sent and the cooldowns the
// trigger started given back: silence is the expected outcome and must not start a quiet period.
func chatChimeProcessJob(job chatChimeJob) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatJobTimeout)
	defer cancel()
	fields := log.Fields{"chat_id": job.chatID, "user_id": job.userID}

	client := presenceRedisClient()
	posted := false
	defer func() {
		if !posted {
			chatChimeRelease(client, job)
		}
	}()
	ended := func(v chimeVerdict) bool {
		if v.done() {
			v.count(fields)
		}
		return v.done()
	}

	if client == nil {
		ended(chimeShedBecause("no redis"))
		return
	}
	profile, day, v := chatChimeAdmit(ctx, client, &job)
	if ended(v) {
		return
	}
	out, dropItems, answer, v := chatChimeDecide(ctx, root, client, job, profile, day)
	if ended(v) {
		return
	}
	sendJob := chatJob{
		bot: job.bot, chatID: job.chatID, userID: job.userID, messageID: job.messageID, threadID: job.threadID,
		sentAt: job.sentAt, provider: job.provider, turn: job.turn,
		// A question job carries its asker's text without the media flag a message job sets.
		hasText: job.hasText || job.kind == chatprompt.ChimeQuestion,
	}
	// "Typing" is shown only once the model chose to speak: most jobs end in silence, and a typing
	// indicator that ends in nothing is the one thing this lane must not do.
	chatSendTyping(ctx, job.bot, sendJob)
	if !chimeWait(ctx, chimeTypingBeat(out.Text)) {
		ended(chimeShedBecause("shutdown"))
		return
	}
	if chatIsQuiet(job.chatID) {
		ended(chimeShedBecause("quiet"))
		return
	}
	sent, err := chatSendReply(ctx, job.bot, sendJob, out.Text)
	if err != nil {
		if chatReplyTargetGone(err) {
			ended(chimeShedBecause("the message was deleted before the line"))
			return
		}
		ended(chimeShedBecause("send failed: " + chatSendErrClass(err)))
		return
	}
	posted = true
	chatChimeSentCount.Add(1)
	// The line is counted and remembered whatever happens to the context now: it was posted.
	record := context.WithoutCancel(ctx)
	chimeCountSent(record, client, job.chatID, day)
	now := time.Now().Unix()
	member := chatHistoryEntry{UserID: job.userID, Name: job.turn.Name, Text: job.turn.Text, MessageID: job.messageID, At: cmp.Or(job.sentAt, now)}
	reply := chatHistoryEntry{Text: out.Text, MessageID: sent.MessageId, ReplyTo: job.messageID, At: now}
	if err := chatRecordExchangeThread(client, job.chatID, job.threadID, member, reply); err != nil {
		log.WithFields(fields).Debug("[Chime] the exchange could not be recorded")
	}
	chatKeepSent(record, client, job.chatID, sent, chatOwnWord{
		AnsweredID: job.userID, Thread: job.threadID, ReplyTo: []int64{job.messageID}, Text: out.Text,
	})
	chatRememberLine(client, job.chatID, sent, chatOwnLine{UserID: job.userID, Chime: true})
	chatChimeOfferMemory(record, sendJob, out.Text)
	if job.banterDrop && out.Mood != "" && len(dropItems) > 0 {
		replyTarget := sent.MessageId
		if replyTarget == 0 {
			replyTarget = job.messageID
		}
		showsUpBanterSendChimeMedia(ctx, client, job.bot, job.chatID, job.threadID, job.userID, replyTarget, dropItems, out.Mood)
	}
	log.WithFields(fields).Debugf("[Chime] posted (%d input, %d output tokens)", answer.InputTokens, answer.OutputTokens)
}

// chatChimeEntries reads the thread's logged messages, oldest first. For a message job they end with the
// trigger (the log watcher records it just after this watcher, so it is added when it is not there yet);
// for a question job they include everything said since. The request shows the newest chatChimeContextEntries
// of them; older ones only say whom a line replies to.
func chatChimeEntries(ctx context.Context, client *redis.Client, job chatChimeJob) ([]chatLogEntry, error) {
	before := job.messageID + 1
	if job.kind == chatprompt.ChimeQuestion {
		before = math.MaxInt64
	}
	entries, err := chatLogRecentThreadWithin(ctx, client, job.chatID, job.threadID, before, chatLogMax, 0)
	if err != nil {
		return nil, err
	}
	if job.kind == chatprompt.ChimeMessage && (len(entries) == 0 || entries[len(entries)-1].MessageID != job.messageID) {
		entries = append(entries, chatLogEntry{
			MessageID: job.messageID, UserID: job.userID, Name: job.turn.Name, Text: job.turn.Text,
			Thread: job.threadID, At: chimeNow().Unix(),
		})
	}
	return entries, nil
}

// chimeThreadNewestIs reports whether the trigger is still the newest message of its thread. A log that
// cannot be read, or that does not hold the trigger, is "no": unknown never speaks.
func chimeThreadNewestIs(ctx context.Context, client *redis.Client, job chatChimeJob) bool {
	entries, err := chatLogRecentThreadWithin(ctx, client, job.chatID, job.threadID, math.MaxInt64, 1, 0)
	return err == nil && len(entries) == 1 && entries[0].MessageID == job.messageID
}

// chatChimeRequest assembles the three strings of a chime-in request: the conversation persona as the
// static text (so the provider's prompt cache is shared), the group's dynamic block with the tone, the
// style and the admins' card and the code-owned chime-in instruction, and the thread as the user text.
func chatChimeRequest(ctx context.Context, job chatChimeJob, entries []chatLogEntry, transcript []chatHistoryEntry) chatRequest {
	return chatChimeRequestWithMedia(ctx, job, entries, transcript, chatDownloadedMedia{})
}

func chatChimeRequestWithMedia(ctx context.Context, job chatChimeJob, entries []chatLogEntry, transcript []chatHistoryEntry, media chatDownloadedMedia) chatRequest {
	code, language := chatLanguageName(ctx, job.chatID)
	replyLanguage := chatprompt.ReplyLanguageName(code, language)
	now := chimeNow().In(chatClock(ctx, job.chatID))
	voice := chatVoiceOf(ctx, job.chatID, job.threadID)
	before, since, trigger, _ := chimeConversation(job, entries, transcript)
	before, since = chatDropForeignBotTurns(before, code), chatDropForeignBotTurns(since, code)
	minutes := 0
	if job.kind == chatprompt.ChimeQuestion && !job.askedAt.IsZero() {
		minutes = int(chimeNow().Sub(job.askedAt).Minutes())
	}
	lore := chatLoreFor(ctx, job.chatID)
	summary := chatSummaryFor(ctx, job.chatID, job.threadID)
	days := chatDaysFor(ctx, job.chatID, job.provider, "")
	wrapUser := func(body string) string {
		user := chatprompt.ClockLine(now) + chatprompt.TodayNotesSection(days.Today) + chatprompt.UserWithLorebook(job.lorebookHits, chatprompt.UserWithMemory(job.memoryNotes, body))
		if dropNote := chatprompt.ChimeMediaDropNote(job.dropMoods); dropNote != "" {
			user += "\n\n" + dropNote
		}
		if reminder := chatprompt.ReplyLanguageReminder(replyLanguage); reminder != "" {
			user += "\n\n" + reminder
		}
		// The persona reminder is the last thing in the user text, after every member part.
		return user + "\n\n" + chatprompt.PersonaReminderChime(code)
	}
	req := chatRequest{
		Static: chatprompt.StaticFor(code),
		Dynamic: chatprompt.ChimeDynamic(chatprompt.Chat{
			Title: job.chatTitle, Language: language, Date: now.Format("2006-01-02"), BotUsername: job.bot.Username,
			Tone: voice.Tone, Card: voice.Card, Style: voice.Style, ReplyLanguage: replyLanguage,
		}, job.kind),
		MaxTokens:  chatprompt.ChimeMaxTokens,
		Background: chatBackgroundOf(days.View, summary, lore, job.lorebookAlways),
	}
	if job.media != nil {
		contextLines, sender := chatprompt.ConversationLines(before, trigger.At), cmp.Or(trigger.Label, trigger.Name)
		matchingTopic := len(job.matchedTopics) > 0
		if len(media.Attachments) > 0 {
			req.Attachments = media.Attachments
			req.User = wrapUser(chatprompt.ChimeUserWithMedia(job.chatTitle, language, sender, job.caption, job.mediaKind, matchingTopic, job.matchedTopics, contextLines))
			if job.hasText {
				req.UserNoMedia = wrapUser(chatprompt.ChimeUserWithMediaNoMedia(job.chatTitle, language, sender, job.caption, job.mediaKind, matchingTopic, job.matchedTopics, contextLines))
			}
		} else {
			req.User = wrapUser(chatprompt.ChimeUserWithMediaNoMedia(job.chatTitle, language, sender, job.caption, job.mediaKind, matchingTopic, job.matchedTopics, contextLines))
		}
		return req
	}
	req.User = wrapUser(chatprompt.ChimeUser(before, since, trigger, job.kind, minutes))
	return req
}

// chimeConversation builds the conversation the model judges by, rendered as a reply's (chatLineTurns): the
// thread's newest logged messages and the bot's own earlier lines of this thread, in message order. A bot
// line belongs to the thread when the member message it answered is one of those logged messages (the
// transcript stores each exchange as that member line followed by the bot's reply), and it is shown only from
// the oldest of them on, so another topic's lines and old ones never appear. For a question, what was sent
// after the question is returned apart, so the model can tell an answer already given from one still
// missing; for a message everything is "before". The trigger is the request's own section; it comes back with
// the name the conversation uses for its author and with its time. numbered is chatLineTurns'.
func chimeConversation(job chatChimeJob, entries []chatLogEntry, transcript []chatHistoryEntry) (before, since []chatprompt.Turn, trigger chatprompt.Turn, numbered map[string]string) {
	recent := slices.DeleteFunc(slices.Clone(entries), func(entry chatLogEntry) bool { return !chatStillRecent(entry.At) })
	recent = recent[max(0, len(recent)-chatChimeContextEntries):]
	inThread := make(map[int64]bool, len(recent))
	oldest, newest := int64(math.MaxInt64), int64(0)
	for _, entry := range recent {
		inThread[entry.MessageID] = true
		oldest, newest = min(oldest, entry.MessageID), max(newest, entry.MessageID)
	}
	// What the bot said among the messages shown, not only its replies of the transcript.
	said := slices.DeleteFunc(slices.Clone(job.ownWords), func(w chatOwnWord) bool {
		return w.MessageID < oldest || w.MessageID > newest
	})
	var own []chatHistoryEntry
	for i, h := range transcript {
		if h.Role == "b" && h.MessageID > oldest && i > 0 && transcript[i-1].Role == "u" && inThread[transcript[i-1].MessageID] {
			own = append(own, h)
		}
	}
	recent = slices.DeleteFunc(recent, func(entry chatLogEntry) bool { return entry.MessageID == job.messageID })
	maxRunes := chatChimeMaxRunes
	if job.provider == chatconv.ProviderFeatherless {
		maxRunes = chatTimelineSmallRunes // chatChimeContextEntries is the small number of lines already.
	}
	lines := chatKeepLines(chatAddOwnLines(chatJoinLines(recent, own), said), chatChimeContextEntries, maxRunes)
	turns, names, numbered := chatLineTurns(lines, entries, job.bot.Username, chatLogEntry{UserID: job.userID, Name: job.turn.Name})
	split := len(turns)
	if job.kind == chatprompt.ChimeQuestion {
		if at := slices.IndexFunc(lines, func(l chatLine) bool { return l.MessageID > job.messageID }); at >= 0 {
			split = at
		}
	}
	trigger = job.turn
	trigger.Label = names[job.userID]
	if job.sentAt > 0 {
		trigger.At = time.Unix(job.sentAt, 0)
	}
	return turns[:split], turns[split:], trigger, numbered
}

// chimeTwoPersonExchange reports whether two members are talking to each other: the last four entries come
// from exactly two members, each with at least two of them, and all four are within three minutes of now.
// It is the mechanical stand-in for "not in the middle of two people talking"; a group of three or more, or
// one person alone, is not protected. An undated entry is not within the window.
func chimeTwoPersonExchange(entries []chatLogEntry, now time.Time) bool {
	if len(entries) < chimeExchangeEntries {
		return false
	}
	last := entries[len(entries)-chimeExchangeEntries:]
	counts := map[int64]int{}
	for _, entry := range last {
		if entry.At <= 0 || now.Sub(time.Unix(entry.At, 0)) > chimeExchangeWindow {
			return false
		}
		counts[entry.UserID]++
	}
	if len(counts) != 2 {
		return false
	}
	for _, n := range counts {
		if n < 2 {
			return false
		}
	}
	return true
}

// chimeTypingBeat is the pause before a chime-in is sent: a little per character, at most four seconds.
func chimeTypingBeat(text string) time.Duration {
	return min(time.Duration(utf8.RuneCountInString(text))*chimeTypingPerChar, chimeTypingMax)
}

// chimeWait waits d and reports false when the context ended first.
func chimeWait(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
