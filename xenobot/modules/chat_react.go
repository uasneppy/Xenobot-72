package modules

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/featherless"
)

// Contextual AI Emoji Reactions (Phase 32): unaddressed group messages that pass the Owner×Admin
// double gate (PRES-04), safety checks, and cross-replica Redis Lua throttle (REACT-01) enter a
// dedicated bounded worker lane (chatPresenceQueue) sharing StopChat (chatJobs, chatDraining,
// chatContext()) with zero new shutdown drains and zero starvation of chatQueue or chatBriefQueue.

const (
	// chatPresenceQueueCapacity bounds queued background reaction jobs; a full queue sheds.
	chatPresenceQueueCapacity = 32
	// chatPresenceWorkerCount is how many background AI reactions run concurrently per replica.
	chatPresenceWorkerCount = 2
	// chatReactJobTimeout bounds one reaction job (palette, context, media download, LLM, send).
	chatReactJobTimeout = 45 * time.Second
	// chatReactGapTTL expires idle per-chat message-gap counters.
	chatReactGapTTL = 24 * time.Hour
	// chatReactRecentLogLimit is how many preceding same-thread log messages are passed as context.
	chatReactRecentLogLimit = 5
)

// chatReactProfile defines the per-mode pre-AI throttle thresholds.
type chatReactProfile struct {
	minGap       int
	chatCooldown time.Duration
	userCooldown time.Duration
	chancePct    int
}

var (
	// chatReactProfiles holds the low and medium pre-AI throttle profiles; package var for tests.
	chatReactProfiles = map[string]chatReactProfile{
		presence.AIReactModeLow: {
			minGap:       30,
			chatCooldown: 15 * time.Minute,
			userCooldown: 10 * time.Minute,
			chancePct:    12,
		},
		presence.AIReactModeMedium: {
			minGap:       15,
			chatCooldown: 8 * time.Minute,
			userCooldown: 5 * time.Minute,
			chancePct:    25,
		},
	}

	// Dedicated hourly budgets for contextual AI reactions ("react:b"), isolated from conversations.
	// Package variables only so tests can shrink them.
	chatReactUserHourlyBudget   int64 = 6
	chatReactChatHourlyBudget   int64 = 20
	chatReactGlobalHourlyBudget int64 = 200

	chatPresenceQueue chan chatReactJob
	// chatReactProcess runs one reaction job; package variable only so tests can intercept it.
	chatReactProcess = chatReactProcessJob
	// chatReactRoll decides the probability roll using math/rand/v2 (never Lua math.random).
	chatReactRoll = func(chancePct int) bool {
		return chancePct > 0 && rand.IntN(100) < chancePct // #nosec G404 -- non-cryptographic reaction sampling
	}
)

// Per-replica atomic counters exposed in the developer /stats output.
var (
	chatReactSentCount   atomic.Int64
	chatReactNoneCount   atomic.Int64
	chatReactShedCount   atomic.Int64
	chatReactCappedCount atomic.Int64
)

// chatReactStatsSection formats the AI reactions counters for developer /stats: numbers only.
func chatReactStatsSection() string {
	return fmt.Sprintf(
		"\n    <b>AI reactions:</b> sent %d, none %d, shed %d, capped %d",
		chatReactSentCount.Load(), chatReactNoneCount.Load(), chatReactShedCount.Load(), chatReactCappedCount.Load(),
	)
}

// chatReactJob is one unaddressed group message queued for background contextual AI reaction.
type chatReactJob struct {
	bot       *gotgbot.Bot
	chatID    int64
	chatTitle string
	userID    int64
	messageID int64
	// sentAt is the message's Telegram date, for the marks that take it back (chatTakenBack).
	sentAt     int64
	threadID   int64
	provider   string
	logEnabled bool
	turn       chatprompt.Turn
	quoted     *chatprompt.Turn
	quoteText  string
	media      *chatMediaRef
	// hasText is true when the message has its own text or caption, so the turn is more than a label.
	hasText bool
	// audioSeen is 1 when the message is a voice message or an audio file, whether or not the
	// provider can hear it, so the request says so when the clip is not attached.
	audioSeen int
	// userCooldownSecs is the per-user cooldown the gate started, so a job that never reacts can
	// give it back (chatReactReleaseCooldowns).
	userCooldownSecs int
	// topics limit the reaction to messages about them (the group's admins set them); empty is no
	// limit. A NONE answer to a topic-limited job is an off-topic message, not a turn: the job gives
	// its cooldowns back, so the next message is tried, within the hourly budgets.
	topics []string
	// excluded are the reaction-command emoji whose switch is on (showsUpExcluded): the palette leaves them out, so the
	// bot never sets 🤓, 🫡 or 🏆 itself while a member could mean it as a command (SHOW-01d). Nil excludes nothing.
	excluded map[string]struct{}
}

// chatReactKindOf is the kind of message a reaction frequency is set for.
func chatReactKindOf(msg *gotgbot.Message) string {
	switch {
	case msg.Sticker != nil:
		return presence.KindSticker
	case len(msg.Photo) > 0:
		return presence.KindPhoto
	}
	return presence.KindText
}

// chatReactScaleProfile applies a group's frequency for one kind of message to the AI reaction
// mode's own throttle: Rare halves the chance and doubles the gap and both cooldowns, Often doubles
// the chance (at most 100) and halves them. Normal (the default) and Off (which never gets here)
// leave the profile as it is.
func chatReactScaleProfile(p chatReactProfile, freq int) chatReactProfile {
	switch freq {
	case presence.ReactFreqRare:
		p.minGap *= 2
		p.chatCooldown *= 2
		p.userCooldown *= 2
		p.chancePct = max(1, p.chancePct/2)
	case presence.ReactFreqOften:
		p.minGap = max(1, p.minGap/2)
		p.chatCooldown /= 2
		p.userCooldown /= 2
		p.chancePct = min(100, p.chancePct*2)
	}
	return p
}

// chatReactGateScript atomically checks and updates three same-slot {<chatID>} keys:
//   - KEYS[1]: presenceAIReactGapKey(chatID)
//   - KEYS[2]: presenceAIReactChatCooldownKey(chatID)
//   - KEYS[3]: presenceUserCooldownKey(chatID, userID) (shared with 24h 👎 retraction cooldown)
//
// ARGV: [1] gapTTLSecs, [2] minGap, [3] chatCooldownSecs, [4] userCooldownSecs, [5] win (0 or 1).
// Existing KEYS[3] TTL (such as a 24h retraction cooldown) is never overwritten.
var chatReactGateScript = redis.NewScript(`
local gap = redis.call('INCR', KEYS[1])
local gapTTL = tonumber(ARGV[1])
if gapTTL and gapTTL > 0 then
	redis.call('EXPIRE', KEYS[1], gapTTL)
end
local minGap = tonumber(ARGV[2]) or 1
if gap < minGap then
	return 0
end
if redis.call('EXISTS', KEYS[2]) == 1 or redis.call('EXISTS', KEYS[3]) == 1 then
	return 0
end
if tonumber(ARGV[5]) ~= 1 then
	return 0
end
if gapTTL and gapTTL > 0 then
	redis.call('SET', KEYS[1], '0', 'EX', gapTTL)
else
	redis.call('SET', KEYS[1], '0')
end
local chatCD = tonumber(ARGV[3])
if chatCD and chatCD > 0 then
	redis.call('SET', KEYS[2], '1', 'EX', chatCD)
end
local userCD = tonumber(ARGV[4])
if userCD and userCD > 0 then
	redis.call('SET', KEYS[3], '1', 'EX', userCD)
end
return 1
`)

// chatReactReleaseScript gives back the cooldowns the gate started for a job that never reacted:
//   - KEYS[1]: presenceAIReactChatCooldownKey(chatID)
//   - KEYS[2]: presenceUserCooldownKey(chatID, userID)
//
// ARGV[1] is the user cooldown the gate set. KEYS[2] is shared with the 24 h thumbs-down retraction
// cooldown, so it is deleted only while its TTL is no longer than the gate's own (a longer TTL
// belongs to a retraction that landed meanwhile).
var chatReactReleaseScript = redis.NewScript(`
redis.call('DEL', KEYS[1])
local ttl = redis.call('TTL', KEYS[2])
if ttl >= 0 and ttl <= tonumber(ARGV[1]) then
	redis.call('DEL', KEYS[2])
end
return 1
`)

// chatReactReleaseCooldowns gives the chat and user cooldowns back after a job that was shed,
// capped, failed or answered nothing usable. The gate starts them when it enqueues, so without this
// a dropped job would still cost the chat 8 to 15 quiet minutes. Best effort, on its own context.
func chatReactReleaseCooldowns(client *redis.Client, job chatReactJob) {
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	if err := chatReactReleaseScript.Run(ctx, client, []string{
		presenceAIReactChatCooldownKey(job.chatID),
		presenceUserCooldownKey(job.chatID, job.userID),
	}, job.userCooldownSecs).Err(); err != nil {
		log.WithField("chat_id", job.chatID).Debugf("[Presence] AI reaction cooldown release failed: %s", chatRedisErrClass(err))
	}
}

func chatPresenceEnsureWorkers() {
	chatPresenceQueue = make(chan chatReactJob, chatPresenceQueueCapacity)
	for range chatPresenceWorkerCount {
		go chatPresenceWorker()
	}
}

func chatPresenceWorker() {
	defer error_handling.RecoverFromPanic("chatPresenceWorker", "Chat")
	for job := range chatPresenceQueue {
		func() {
			defer chatJobs.finish()
			defer error_handling.RecoverFromPanic("chatReactProcess", "Chat")
			if chatContext().Err() != nil {
				chatReactShedCount.Add(1)
				return
			}
			chatReactProcess(job)
		}()
	}
}

// chatPresenceEnqueue hands a reaction job to the dedicated presence lane, shedding silently when
// draining or full without delaying chatQueue.
func chatPresenceEnqueue(job chatReactJob) bool {
	chatEnsureWorkers()
	chatJobs.start()
	if chatDraining.Load() {
		chatJobs.finish()
		chatReactShedCount.Add(1)
		return false
	}
	select {
	case chatPresenceQueue <- job:
		return true
	default:
		chatJobs.finish()
		chatReactShedCount.Add(1)
		log.WithFields(log.Fields{"chat_id": job.chatID, "user_id": job.userID}).Debug("[Chat] presence queue full, reaction shed")
		return false
	}
}

// chatExtractReactionMediaRef extracts the picture or clip for reaction vision with zero I/O: a
// photo, a sticker, the preview frame of a GIF, video, round video message or a GIF or video file,
// or a voice message or audio file (never PDFs or other documents). Whether the group's provider
// can hear a clip is decided later, when the provider is known.
func chatExtractReactionMediaRef(msg *gotgbot.Message) (chatMediaRef, bool) {
	if msg == nil {
		return chatMediaRef{}, false
	}
	switch {
	case len(msg.Photo) > 0:
		if ref, ok := raidAIPhotoRef(msg.Photo); ok {
			return chatMediaRef{FileID: ref.FileID, Kind: chatMediaImage}, true
		}
	case msg.Sticker != nil:
		return chatExtractStickerRef(msg.Sticker)
	default:
		if ref, ok := chatExtractFrameRef(msg); ok {
			return ref, true
		}
		return chatExtractAudioRef(msg)
	}
	return chatMediaRef{}, false
}

func chatReactCooldownSecs(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	secs := int(d / time.Second)
	if secs == 0 {
		return 1
	}
	return secs
}

func chatReactTakeGate(client *redis.Client, chatID, userID int64, profile chatReactProfile, win int) bool {
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	allowed, err := chatReactGateScript.Run(ctx, client, []string{
		presenceAIReactGapKey(chatID),
		presenceAIReactChatCooldownKey(chatID),
		presenceUserCooldownKey(chatID, userID),
	},
		chatReactCooldownSecs(chatReactGapTTL),
		profile.minGap,
		chatReactCooldownSecs(profile.chatCooldown),
		chatReactCooldownSecs(profile.userCooldown),
		win,
	).Int()
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Presence] AI reaction gate script failed: %s", chatRedisErrClass(err))
		return false
	}
	return allowed == 1
}

func chatReactBuildJob(
	b *gotgbot.Bot,
	msg *gotgbot.Message,
	tgChat *gotgbot.Chat,
	userID int64,
	conv chatconv.Settings,
	text string,
	mediaRef chatMediaRef,
	hasMedia bool,
) chatReactJob {
	turnText := text
	if turnText == "" {
		turnText = chatMediaLabel(msg)
	}
	job := chatReactJob{
		bot:        b,
		chatID:     tgChat.Id,
		chatTitle:  tgChat.Title,
		userID:     userID,
		messageID:  msg.MessageId,
		sentAt:     msg.Date,
		provider:   conv.Provider,
		logEnabled: conv.LogEnabled,
		turn:       chatprompt.Turn{Text: turnText},
		hasText:    text != "",
	}
	if chatMessageHasAudio(msg) {
		job.audioSeen = 1
	}
	if msg.From != nil {
		job.turn.Name = msg.From.FirstName
	}
	if msg.IsTopicMessage {
		job.threadID = msg.MessageThreadId
	}
	reply := extraction.ReplyTarget(msg)
	var quotedName string
	quotable := true
	if reply != nil {
		quotedName, quotable = chatQuotedSender(b, tgChat.Id, reply)
	}
	if reply != nil && quotable {
		quotedText := strings.TrimSpace(chatMessageText(reply))
		if quotedText == "" {
			quotedText = chatMediaLabel(reply)
		}
		if quotedText != "" {
			job.quoted = &chatprompt.Turn{Name: quotedName, Text: quotedText}
		}
	}
	if msg.Quote != nil && quotable {
		job.quoteText = strings.TrimSpace(msg.Quote.Text)
	}
	if hasMedia {
		ref := mediaRef
		job.media = &ref
	}
	return job
}

// chatReactWatch evaluates an unaddressed group message from group 13, cheapest checks first,
// preserving zero operational Redis I/O whenever EnableChat is off or AIReactMode is "off".
func chatReactWatch(b *gotgbot.Bot, ctx *ext.Context) {
	if !chatAnyProviderConfigured() {
		return
	}
	if ctx != nil && ctx.Data != nil {
		if reacted, _ := ctx.Data[presenceStaticReactedKey].(bool); reacted {
			return
		}
	}
	userID, ok := presenceMessageAllowed(b, ctx)
	if !ok || updateRemovedByModeration(ctx) {
		return
	}
	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	text := strings.TrimSpace(chatMessageText(msg))
	mediaRef, hasMedia := chatExtractReactionMediaRef(msg)
	if text == "" && !hasMedia && msg.Sticker == nil {
		return
	}

	pres, err := presenceSettingsOnce(ctx, chat.Id, chatWatchTimeout)
	if err != nil || !presence.ValidAIReactMode(pres.AIReactMode) || pres.AIReactMode == presence.AIReactModeOff {
		return
	}
	lookupCtx, cancel := context.WithTimeout(context.Background(), chatWatchTimeout)
	defer cancel()
	conv, err := chatSettingsLookup(lookupCtx, chat.Id)
	if err != nil || !conv.Enabled || !chatProviderConfigured(conv.Provider) {
		return
	}
	if hasMedia && !chatRefSendable(mediaRef, conv.Provider) {
		// A clip this provider cannot hear: a captionless voice message is not worth a job, and one
		// with words is judged on the words alone (the request says the clip is not available).
		hasMedia = false
		if text == "" {
			return
		}
	}
	// The group's frequency for this kind of message is decided before any Redis I/O: Off never
	// reacts to it, Rare and Often scale the throttle.
	kind := chatReactKindOf(msg)
	freq := pres.ReactFreqOf(kind)
	if freq == presence.ReactFreqOff {
		return
	}
	client := presenceRedisClient()
	if client == nil {
		return
	}
	profile, ok := chatReactProfiles[pres.AIReactMode]
	if !ok {
		return
	}
	profile = chatReactScaleProfile(profile, freq)
	win := 0
	if chatReactRoll(profile.chancePct) {
		win = 1
	}
	if !chatReactTakeGate(client, chat.Id, userID, profile, win) {
		return
	}

	userCooldownSecs := chatReactCooldownSecs(profile.userCooldown)
	if conv.Audience != chatconv.AudienceEveryone && !chatAudienceAllows(lookupCtx, b, conv.Audience, chat.Id, userID) {
		chatReactReleaseCooldowns(client, chatReactJob{chatID: chat.Id, userID: userID, userCooldownSecs: userCooldownSecs})
		return
	}

	job := chatReactBuildJob(b, msg, chat, userID, conv, text, mediaRef, hasMedia)
	job.userCooldownSecs = userCooldownSecs
	job.topics = pres.TopicList()
	job.excluded = showsUpExcluded(pres)
	if !chatPresenceEnqueue(job) {
		chatReactReleaseCooldowns(client, job)
	}
}

func chatIsFeatherlessMediaReject(err error) bool {
	var fErr *featherless.HTTPError
	return errors.As(err, &fErr) &&
		(chatIsRefusedRequest(fErr.Status) || fErr.Status == http.StatusUnprocessableEntity) &&
		!fErr.KeyRejected()
}

func chatReactRecentTurns(ctx context.Context, client *redis.Client, job chatReactJob) []chatprompt.Turn {
	if !job.logEnabled {
		return nil
	}
	entries, err := chatLogRecentThread(ctx, client, job.chatID, job.threadID, job.messageID, chatReactRecentLogLimit)
	if err != nil {
		log.WithField("chat_id", job.chatID).Debugf("[Presence] recent thread log lookup skipped: %s", chatRedisErrClass(err))
		return nil
	}
	if len(entries) == 0 {
		return nil
	}
	turns := make([]chatprompt.Turn, 0, len(entries))
	for _, entry := range entries {
		text := entry.shownText()
		if text == "" {
			continue
		}
		turns = append(turns, chatprompt.Turn{Name: entry.Name, Text: text})
	}
	return turns
}

func chatReactDownloadVision(ctx context.Context, job chatReactJob) chatDownloadedMedia {
	if job.media == nil {
		return chatDownloadedMedia{}
	}
	return chatDownloadMedia(ctx, job.bot, job.chatID, job.userID, job.provider, []chatMediaRef{*job.media})
}

// chatReactTakenBack is chatTakenBack for a reaction job's message.
func chatReactTakenBack(ctx context.Context, job chatReactJob) bool {
	return chatTakenBack(ctx, chatRedisClient(), job.chatID, job.userID, job.sentAt, job.messageID)
}

// chatReactApplyAnswer acts on the model's answer and reports whether the job used its turn: a
// reaction was set, or the model deliberately chose none. A refusal, a parse error and a failed
// set are not a turn, so the caller gives the cooldowns back.
func chatReactApplyAnswer(ctx context.Context, job chatReactJob, palette []string, answer chatAnswer) bool {
	if answer.Outcome == chatRefused {
		chatReactNoneCount.Add(1)
		return false
	}
	emoji, status := chatprompt.ParseReactionJSON(answer.Text, palette)
	switch status {
	case chatprompt.ReactionParseNone:
		chatReactNoneCount.Add(1)
		return len(job.topics) == 0
	case chatprompt.ReactionParseEmoji:
		// An admin may have asked for quiet while the provider thought.
		if !chatIsQuiet(job.chatID) && presenceSetReaction(ctx, job.bot, job.chatID, job.messageID, job.userID, emoji, "ai") {
			chatReactSentCount.Add(1)
			return true
		}
		chatReactShedCount.Add(1)
		return false
	default:
		log.WithFields(log.Fields{"chat_id": job.chatID, "user_id": job.userID}).Debug("[Presence] AI reaction parse error")
		chatReactShedCount.Add(1)
		return false
	}
}

// chatReactProcessJob runs one background contextual AI reaction job under chatContext().
// It enforces the lazy fail-closed quiet and lockdown checks, read-only breaker status, dedicated "react:b" budgets,
// allowed chat palette, same-thread context + photo/sticker vision with a
// text-only fallback (chatMediaRejected), and silent non-tripping error shedding (never mutating chatBreakers).
func chatReactProcessJob(job chatReactJob) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatReactJobTimeout)
	defer cancel()

	client := presenceRedisClient()
	// The gate started the chat and user cooldowns when it enqueued this job. A job that ends
	// without reacting (shed, capped, a provider error, a refusal, a failed set) gives them back, so
	// only a real turn costs the chat its quiet period.
	used := false
	defer func() {
		if !used {
			chatReactReleaseCooldowns(client, job)
		}
	}()
	if client == nil || !chatProviderConfigured(job.provider) {
		chatReactShedCount.Add(1)
		return
	}
	if presenceHushed(job.chatID) {
		chatReactShedCount.Add(1)
		return
	}
	if chatBreaker(job.provider).isPaused(job.chatID, raidNow()) {
		chatReactShedCount.Add(1)
		return
	}
	// The palette is read before any budget is spent (CHT-03): a chat that allows no emoji the
	// model may pick ends the job with no call, and must not burn the fleet-wide hourly units.
	palette, ok := presenceAllowedPalette(ctx, job.bot, job.chatID)
	palette = showsUpWithout(palette, job.excluded)
	if !ok || len(palette) == 0 {
		chatReactShedCount.Add(1)
		return
	}
	// Taken back while the job waited (/aiforget, /forgetme, moderation): nothing of it leaves the bot.
	if chatReactTakenBack(ctx, job) {
		chatReactShedCount.Add(1)
		return
	}
	switch chatReserveWith(client, job.chatID, job.userID, "react:b",
		chatReactUserHourlyBudget, chatReactChatHourlyBudget, chatReactGlobalHourlyBudget) {
	case chatBudgetCapped:
		chatReactCappedCount.Add(1)
		return
	case chatBudgetFault:
		chatReactShedCount.Add(1)
		return
	}

	recentTurns := chatReactRecentTurns(ctx, client, job)
	media := chatReactDownloadVision(ctx, job)
	if root.Err() != nil || chatReactTakenBack(ctx, job) {
		chatReactShedCount.Add(1)
		return
	}
	if job.media != nil && !job.hasText && len(media.Attachments) == 0 {
		// A picture with no words, and the picture could not be fetched: the model would pick an
		// emoji from the label alone, so shed the job instead (the cooldowns are given back).
		chatReactShedCount.Add(1)
		return
	}

	_, language := chatLanguageName(ctx, job.chatID)
	req := chatRequest{
		Static:      chatprompt.ReactionStatic(),
		Dynamic:     chatprompt.ReactionDynamic(job.chatTitle, language, palette, job.topics),
		User:        chatprompt.ReactionUserWithMedia(recentTurns, job.quoted, job.quoteText, job.turn, media.mediaNotes(job.audioSeen)),
		MaxTokens:   chatprompt.ReactionMaxTokens,
		Attachments: media.Attachments,
	}
	if len(media.Attachments) > 0 {
		req.UserNoMedia = chatprompt.ReactionUserWithMedia(recentTurns, job.quoted, job.quoteText, job.turn, media.noMediaNotes(job.audioSeen))
	}

	answer, err := chatConverse(ctx, root, chatCall{Lane: aiusage.LaneReaction, ChatID: job.chatID}, job.provider, req)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": job.chatID, "user_id": job.userID}).Debugf("[Presence] AI reaction provider error: %s", chatErrorClass(err))
		chatReactShedCount.Add(1)
		return
	}
	if answer.TextOnly && job.media != nil && !job.hasText {
		// The provider rejected the picture or clip and only a retry without it answered: with no words
		// to go on, the emoji would be picked from the label alone, so shed the job (cooldowns given back).
		chatReactShedCount.Add(1)
		return
	}
	used = chatReactApplyAnswer(ctx, job, palette, answer)
}
