package modules

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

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
	chatChimeContextEntries = 12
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
// passed, the chat cooldown alone for a question the timer fired.
func chatChimeRelease(client *redis.Client, job chatChimeJob) {
	if job.chatCooldownTaken {
		chimeReleaseChatCooldown(client, job.chatID)
		return
	}
	chimeReleaseCooldowns(client, job.chatID, job.userID)
}

// chatChimeCandidate judges a message from the message alone, with no Redis and no database read beyond the
// shared presence gate: the server can converse, no static reaction took the message, the sender and the chat
// are allowed, and the message is a top-level text with words of its own. A reply to another member would
// cut into their exchange, a forward is not the member's voice, and media is a later phase.
func chatChimeCandidate(b *gotgbot.Bot, ctx *ext.Context) (userID int64, text string, ok bool) {
	if !chatAnyProviderConfigured() {
		return 0, "", false
	}
	if ctx != nil && ctx.Data != nil {
		if reacted, _ := ctx.Data[presenceStaticReactedKey].(bool); reacted {
			return 0, "", false
		}
		if floored, _ := ctx.Data[chatActiveFloorEnqueuedKey].(bool); floored {
			return 0, "", false
		}
	}
	userID, allowed := presenceMessageAllowed(b, ctx)
	if !allowed {
		return 0, "", false
	}
	msg := ctx.EffectiveMessage
	text = strings.TrimSpace(msg.Text)
	if utf8.RuneCountInString(text) < chatChimeMinRunes || msg.ForwardOrigin != nil || extraction.ReplyTarget(msg) != nil {
		return 0, "", false
	}
	return userID, text, true
}

// chatChimeWatch is the message path. It runs after the conversation watcher's own branches and before
// the reaction watcher, with the cheapest checks first and no operational Redis I/O while chime-ins are
// off or the owner's conversations are off. It makes no provider call and sends nothing.
func chatChimeWatch(b *gotgbot.Bot, ctx *ext.Context) {
	defer error_handling.RecoverFromPanic("chatChimeWatch", "Chat")
	userID, text, ok := chatChimeCandidate(b, ctx)
	if !ok {
		return
	}
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	pres, err := presenceSettingsOnce(ctx, chat.Id, chatWatchTimeout)
	if err != nil || !presence.ValidChimeMode(pres.ChimeMode) || pres.ChimeMode == presence.ChimeModeOff {
		return
	}
	profile, ok := chimeProfiles[pres.ChimeMode]
	if !ok {
		return
	}
	lookupCtx, cancel := context.WithTimeout(context.Background(), chatWatchTimeout)
	defer cancel()
	conv, err := chatSettingsLookup(lookupCtx, chat.Id)
	if err != nil || !conv.Enabled || !conv.LogEnabled || !chatProviderConfigured(conv.Provider) {
		return
	}
	client := presenceRedisClient()
	if client == nil {
		return
	}
	// A question nobody answers may get a chime-in after a wait. Nothing is claimed for it yet.
	if chimeIsQuestion(text) {
		chimeScheduleQuestion(b, msg, userID)
	}
	// A topic of the group skips the chance roll but never the gap, the cooldowns or the cap.
	win := 0
	if chimeTopicHit(text, pres.ChimeTopicList()) || chatReactRoll(profile.chancePct) {
		win = 1
	}
	day := chimeDayOf(lookupCtx, chat.Id)
	if !chimeTakeGate(client, chat.Id, userID, profile, win, day) {
		return
	}
	job := chatChimeJob{
		bot: b, chatID: chat.Id, chatTitle: chat.Title, userID: userID, messageID: msg.MessageId,
		provider: conv.Provider, mode: pres.ChimeMode, kind: chatprompt.ChimeMessage,
		turn: chatprompt.Turn{Name: ctx.EffectiveSender.User.FirstName, Text: text},
	}
	if msg.IsTopicMessage {
		job.threadID = msg.MessageThreadId
	}
	if !chatChimeEnqueue(job) {
		chatChimeRelease(client, job)
	}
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
	profile, ok := chimeProfiles[pres.ChimeMode]
	if !ok {
		return chimeProfile{}, chimeShedBecause("no profile")
	}
	conv, err := chatSettingsLookup(ctx, job.chatID)
	if err != nil || !conv.Enabled || !conv.LogEnabled || !chatProviderConfigured(conv.Provider) {
		return chimeProfile{}, chimeShedBecause("conversations or the log off, or unreadable")
	}
	job.provider, job.mode = conv.Provider, pres.ChimeMode
	if presenceIsStaffGroup(job.chatID) {
		return chimeProfile{}, chimeShedBecause("staff group")
	}
	if presenceIsLockedDown(job.chatID) {
		return chimeProfile{}, chimeShedBecause("lockdown")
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

// chatChimeDecide reads the thread, asks the model and returns the line to post: the guards that need the
// thread, the request, the model's answer and the dial's bar, the filter, the stale check and the cap once
// more right before the send. A model that stays silent, or whose answer is not a line worth posting, ends
// the job here.
func chatChimeDecide(ctx, root context.Context, client *redis.Client, job chatChimeJob, profile chimeProfile, day string) (string, chatAnswer, chimeVerdict) {
	entries, err := chatChimeEntries(ctx, client, job)
	if err != nil {
		return "", chatAnswer{}, chimeShedBecause("log unreadable: " + chatRedisErrClass(err))
	}
	if chimeTwoPersonExchange(entries, chimeNow()) {
		return "", chatAnswer{}, chimeShedBecause("two members are talking to each other")
	}
	if v := chatChimeReserve(client, job); v.done() {
		return "", chatAnswer{}, v
	}
	request := chatChimeRequest(ctx, job, entries, chatReadHistoryEntriesThread(ctx, client, job.chatID, job.threadID))

	answer, err := chatConverse(ctx, root, chatCall{Lane: "chime", ChatID: job.chatID}, job.provider, request)
	if err != nil {
		if root.Err() != nil || errors.Is(err, context.Canceled) {
			return "", answer, chimeShedBecause("shutdown")
		}
		return "", answer, chimeShedBecause("provider error: " + chatErrorClass(err))
	}
	if answer.Outcome == chatRefused {
		return "", answer, chimeShedBecause("refused")
	}
	parsed, status := chatprompt.ParseChimeJSON(answer.Text)
	switch {
	case status == chatprompt.ChimeParseError:
		return "", answer, chimeShedBecause("unreadable answer")
	case status == chatprompt.ChimeParseSilent || parsed.Score < profile.scoreBar:
		return "", answer, chimeVerdict{end: chimeSilent}
	}
	text := chatFilterReplyMax(parsed.Say, chatprompt.ChimeMaxRunes)
	if text == "" {
		return "", answer, chimeShedBecause("blank after filtering")
	}
	text, retryAns, v := chatChimeGuardSay(ctx, root, job, profile, request, text)
	if v.done() {
		return "", answer, v
	}
	answer.InputTokens += retryAns.InputTokens
	answer.OutputTokens += retryAns.OutputTokens
	if job.kind == chatprompt.ChimeMessage && !chimeThreadNewestIs(ctx, client, job) {
		return "", answer, chimeShedBecause("the conversation moved on")
	}
	// The day's cap again right before the send: a question timer and the message path can both be in
	// flight, and the cap counts lines sent.
	if chimeCapReached(ctx, client, job.chatID, profile, day) {
		return "", answer, chimeVerdict{end: chimeCapped}
	}
	return text, answer, chimeVerdict{}
}

// chatChimeGuardSay checks a parsed chime line via the shared lexical output guard in JSON mode
// before typing or stale checks run, keeping cooldowns releasable on drop or silence.
func chatChimeGuardSay(ctx, root context.Context, job chatChimeJob, profile chimeProfile, request chatRequest, text string) (string, chatAnswer, chimeVerdict) {
	guarded, retryAns, status := chatGuardEnforce(ctx, root, chatGuardSpec[string]{
		Lane:     "chime",
		ChatID:   job.chatID,
		Provider: job.provider,
		Req:      request,
		Initial:  text,
		Texts:    []string{text},
		JSONMode: true,
		Parse: func(ans chatAnswer) (string, []string, chatGuardParseOutcome) {
			p, parseStatus := chatprompt.ParseChimeJSON(ans.Text)
			switch {
			case parseStatus == chatprompt.ChimeParseError:
				return "", nil, chatGuardParseFailed
			case parseStatus == chatprompt.ChimeParseSilent || p.Score < profile.scoreBar:
				return "", nil, chatGuardParseSilent
			}
			cleaned := chatFilterReplyMax(p.Say, chatprompt.ChimeMaxRunes)
			if cleaned == "" {
				return "", nil, chatGuardParseFailed
			}
			return cleaned, []string{cleaned}, chatGuardParsed
		},
	})
	switch status {
	case chatGuardShutdown:
		return "", chatAnswer{}, chimeShedBecause("shutdown")
	case chatGuardSilent:
		return "", chatAnswer{}, chimeVerdict{end: chimeSilent}
	case chatGuardDropped:
		return "", chatAnswer{}, chimeShedBecause("lexical policy")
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
	text, answer, v := chatChimeDecide(ctx, root, client, job, profile, day)
	if ended(v) {
		return
	}
	sendJob := chatJob{bot: job.bot, chatID: job.chatID, userID: job.userID, messageID: job.messageID, threadID: job.threadID}
	// "Typing" is shown only once the model chose to speak: most jobs end in silence, and a typing
	// indicator that ends in nothing is the one thing this lane must not do.
	chatSendTyping(ctx, job.bot, sendJob)
	if !chimeWait(ctx, chimeTypingBeat(text)) {
		ended(chimeShedBecause("shutdown"))
		return
	}
	sent, err := chatSendReply(ctx, job.bot, sendJob, text)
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
	member := chatHistoryEntry{Name: job.turn.Name, Text: job.turn.Text, MessageID: job.messageID, At: now}
	reply := chatHistoryEntry{Text: text, MessageID: sent.MessageId, At: now}
	if err := chatRecordExchangeThread(client, job.chatID, job.threadID, member, reply); err != nil {
		log.WithFields(fields).Debug("[Chime] the exchange could not be recorded")
	}
	log.WithFields(fields).Debugf("[Chime] posted (%d input, %d output tokens)", answer.InputTokens, answer.OutputTokens)
}

// chatChimeEntries reads the thread's recent messages, oldest first. For a message job they end with the
// trigger (the log watcher records it just after this watcher, so it is added when it is not there yet);
// for a question job they are the newest messages of the thread, including everything said since.
func chatChimeEntries(ctx context.Context, client *redis.Client, job chatChimeJob) ([]chatLogEntry, error) {
	before := job.messageID + 1
	if job.kind == chatprompt.ChimeQuestion {
		before = math.MaxInt64
	}
	entries, err := chatLogRecentThread(ctx, client, job.chatID, job.threadID, before, chatChimeContextEntries)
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
	code, language := chatLanguageName(ctx, job.chatID)
	replyLanguage := chatprompt.ReplyLanguageName(code, language)
	date := chimeNow().In(chatClock(ctx, job.chatID)).Format("2006-01-02")
	voice := chatVoiceOf(ctx, job.chatID, job.threadID)
	before, since := chimeConversation(job, entries, transcript)
	minutes := 0
	if job.kind == chatprompt.ChimeQuestion && !job.askedAt.IsZero() {
		minutes = int(chimeNow().Sub(job.askedAt).Minutes())
	}
	user := chatprompt.UserWithLore(chatLoreFor(ctx, job.chatID), chatprompt.ChimeUser(before, since, job.turn, job.kind, minutes))
	if reminder := chatprompt.ReplyLanguageReminder(replyLanguage); reminder != "" {
		user += "\n\n" + reminder
	}
	return chatRequest{
		Static: chatprompt.StaticFor(code),
		Dynamic: chatprompt.ChimeDynamic(chatprompt.Chat{
			Title: job.chatTitle, Language: language, Date: date, BotUsername: job.bot.Username,
			Tone: voice.Tone, Card: voice.Card, Style: voice.Style, ReplyLanguage: replyLanguage,
		}, job.kind),
		User:      user,
		MaxTokens: chatprompt.ChimeMaxTokens,
	}
}

// chimeLine is one line of the conversation a chime-in request shows, with the message ID it is ordered by.
type chimeLine struct {
	id   int64
	turn chatprompt.Turn
}

// chimeConversation builds the conversation the model judges by: the thread's logged members' messages and
// the bot's own earlier lines of this thread, in the order Telegram numbered them. A bot line belongs to the
// thread when the member message it answered is one of the thread's logged messages (the transcript stores
// each exchange as that member line followed by the bot's reply), and it is shown only from the oldest
// logged message on, so another topic's lines and old ones never appear. For a question, what was sent
// after the question is returned apart, so the model can tell an answer already given from one still
// missing; for a message everything is "before" (the trigger itself is the request's own section).
func chimeConversation(job chatChimeJob, entries []chatLogEntry, transcript []chatHistoryEntry) (before, since []chatprompt.Turn) {
	lines := make([]chimeLine, 0, len(entries)+len(transcript))
	inThread := make(map[int64]bool, len(entries))
	oldest := int64(math.MaxInt64)
	for _, entry := range entries {
		inThread[entry.MessageID] = true
		oldest = min(oldest, entry.MessageID)
		if entry.MessageID == job.messageID {
			continue
		}
		if turn, ok := chimeTurnOf(entry); ok {
			lines = append(lines, chimeLine{id: entry.MessageID, turn: turn})
		}
	}
	for i, h := range transcript {
		if h.Role != "b" || h.MessageID <= oldest || i == 0 || transcript[i-1].Role != "u" || !inThread[transcript[i-1].MessageID] {
			continue
		}
		lines = append(lines, chimeLine{id: h.MessageID, turn: chatprompt.Turn{Text: h.Text, Bot: true}})
	}
	slices.SortStableFunc(lines, func(a, b chimeLine) int { return cmp.Compare(a.id, b.id) })
	for _, l := range lines {
		if job.kind == chatprompt.ChimeQuestion && l.id > job.messageID {
			since = append(since, l.turn)
		} else {
			before = append(before, l.turn)
		}
	}
	return before, since
}

// chimeTurnOf turns a log entry into a transcript line; an entry with no text and no media tag has none.
func chimeTurnOf(entry chatLogEntry) (chatprompt.Turn, bool) {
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
		return chatprompt.Turn{}, false
	}
	return chatprompt.Turn{Name: entry.Name, Text: text}, true
}

// chimeTwoPersonExchange reports whether two members are talking to each other: the last four entries come
// from exactly two members, each with at least two of them, and all four are within three minutes of now.
// The log does not record replies, so this is the mechanical stand-in for "not in the middle of two people
// talking"; a group of three or more, or one person alone, is not protected. An undated entry is not
// within the window.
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
