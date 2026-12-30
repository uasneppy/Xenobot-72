package modules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
)

// The AI candidate watcher and the raid AI pool of automatic raid detection (RAID-04,
// RAID-05). A watcher at handler group 2, between the commands at 0 and /aispam at 3,
// picks the texts of members who joined this supergroup in the last 24 hours that a cheap
// rule finds suspicious (a link, a forward, or a text the sender just repeated, D-01) and
// hands them to a pool of workers that asks TypeSafe once per text. A spam verdict is
// reported to the AI burst counter (raid_ai_count.go) and nothing else.
//
// AI never decides alone about a member: nothing here restricts or bans, only the picture switch
// of the AI spam filter deletes (a new member's spam picture, P52-03), and the watcher never
// ends an update or waits on AI. A slow, failing or paused provider is no verdict.
// No message text or image is logged or stored: the repeat test keeps only a short hash of
// a new member's recent texts, and the logs carry only chat, user and message IDs.

const (
	// raidAIGroup is the handler group of the candidate watcher: after the commands (0),
	// whose handled texts end the update and are never judged, and before /aispam (3).
	raidAIGroup = 2

	// raidPartAIRepeat starts the key of a new member's recent text hashes; the user ID
	// follows (xenobot:raid:{<chat>}:ar:<user>).
	raidPartAIRepeat = "ar"
	// raidAIRepeatHistory is how many hashes of a new member's texts are kept (the newest).
	raidAIRepeatHistory = 5
	// raidAIRepeatTTL lets an idle member's hashes expire on their own.
	raidAIRepeatTTL = time.Hour
	// raidAIRepeatMinRunes is the shortest normalised text that can count as a repeat, so
	// "ok" sent twice never does.
	raidAIRepeatMinRunes = 10

	// raidAIQueueCapacity is how many checks the raid AI pool queues before it sheds (D-18).
	raidAIQueueCapacity = 128
	// raidAIWorkerCount is how many checks the pool runs at once (D-18).
	raidAIWorkerCount = 4
)

// raidAIStopWait is the longest StopRaidAI waits for the checks and the lockdown starts in
// flight at shutdown, after it cancelled them. A check cut off is no verdict and a start
// left behind is settled by the lockdown worker, so the wait is short on purpose. A variable
// so a test can shorten it; production code never reassigns it.
var raidAIStopWait = 1 * time.Second

// ENABLE_AISPAM is the global AI kill switch: with it off the raid AI path sends nothing to
// any provider (TypeSafe for texts, Anthropic Claude or Featherless AI for images), whatever
// keys are set (WR-02).

// moderationAIProvider returns which provider runs AI moderation checks (raid image checks and
// the AI spam-name rule): "anthropic", "featherless", or "" when inert.
func moderationAIProvider() string {
	cfg := config.AppConfig
	if cfg == nil || !cfg.EnableAISpam {
		return ""
	}
	hasAnthropic := cfg.AnthropicAPIKey != ""
	hasFeatherless := cfg.FeatherlessAPIKey != "" && cfg.FeatherlessModel != ""
	switch cfg.AIModerationProvider {
	case "anthropic":
		if hasAnthropic {
			return "anthropic"
		}
		return ""
	case "featherless":
		if hasFeatherless {
			return "featherless"
		}
		return ""
	default:
		if hasAnthropic {
			return "anthropic"
		}
		if hasFeatherless {
			return "featherless"
		}
		return ""
	}
}

// raidAITextConfigured reports whether a provider is set up to judge texts: the same
// TypeSafe configuration /aispam needs, which includes the ENABLE_AISPAM kill switch.
func raidAITextConfigured() bool {
	return config.AppConfig.EnableAISpam && config.AppConfig.TypeSafeAPIKey != ""
}

// raidAIImageConfigured reports whether a provider is set up to judge images: ENABLE_AISPAM on
// and either Anthropic or Featherless (key + explicit FEATHERLESS_MODEL) configured.
func raidAIImageConfigured() bool {
	return moderationAIProvider() != ""
}

// raidAIConfigured reports whether any AI provider of the raid path is set up and not
// switched off by ENABLE_AISPAM.
func raidAIConfigured() bool {
	return raidAITextConfigured() || raidAIImageConfigured()
}

// aispamWillJudge reports whether /aispam will judge the update's text at group 3: the gates of
// checkAISpam, the TypeSafe configuration, the chat's own /aispam mode (practice included), a
// breaker that is not paused, the right to delete and a message it does not leave unchecked. Where it
// holds, the raid path leaves the text to /aispam, whose delete verdict feeds the same burst counter (D-03, D-19).
func aispamWillJudge(b *gotgbot.Bot, ctx *ext.Context, chatID, userID int64) bool {
	if !raidAITextConfigured() || aispamBreakerPaused(chatID) {
		return false
	}
	mode := aispamModeNow(context.Background(), chatID)
	return mode != aispam.ModeOff && (mode != aispam.ModeOn || !aispamRightMissing(b, chatID)) && !aispamSkips(ctx, userID)
}

// raidAITextHash is the repeat test's fingerprint of a text: lower-cased, whitespace
// collapsed and trimmed, then the first 8 bytes of its SHA-256 in hex. A text shorter than
// raidAIRepeatMinRunes after that has no fingerprint (empty), so it can never repeat. The
// text itself is never stored (D-15).
func raidAITextHash(text string) string {
	normalised := strings.ToLower(strings.Join(strings.Fields(text), " "))
	if utf8.RuneCountInString(normalised) < raidAIRepeatMinRunes {
		return ""
	}
	sum := sha256.Sum256([]byte(normalised))
	return hex.EncodeToString(sum[:8])
}

// raidAICandidateScript tells whether the sender is a new member (joined within the recent
// window) and, for a new member, whether the text hash is one of their last few, then
// records it. A member who is not new records nothing, so established members leave no
// trace. An empty hash records nothing and is never a repeat.
//
// KEYS: 1 joined set, 2 the member's hash list. ARGV: 1 now (ms), 2 recent window (ms),
// 3 user ID, 4 hash (may be empty), 5 history size, 6 TTL (ms). It returns {new, repeated}.
var raidAICandidateScript = redis.NewScript(`
local joinedAt = redis.call('ZSCORE', KEYS[1], ARGV[3])
if not joinedAt or tonumber(joinedAt) <= tonumber(ARGV[1]) - tonumber(ARGV[2]) then
  return {0, 0}
end
local repeated = 0
if ARGV[4] ~= '' then
  local seen = redis.call('LRANGE', KEYS[2], 0, -1)
  for _, h in ipairs(seen) do
    if h == ARGV[4] then repeated = 1 break end
  end
  redis.call('LPUSH', KEYS[2], ARGV[4])
  redis.call('LTRIM', KEYS[2], 0, tonumber(ARGV[5]) - 1)
  redis.call('PEXPIRE', KEYS[2], ARGV[6])
end
return {1, repeated}
`)

// raidAICheckCandidate asks the candidate script about one text of userID in the chat, with the
// chat's own new-member window. One script call under raidRedisTimeout; an error is returned for
// the caller to treat as "no information" (the watcher continues and sends nothing).
func raidAICheckCandidate(client *redis.Client, chatID, userID int64, hash string) (isNew, repeated bool, err error) {
	window := advRaidRecentWindow(advThresholdsFor(context.Background(), chatID))
	return raidAICheckCandidateWithin(client, chatID, userID, hash, window)
}

// raidAICheckCandidateWithin is raidAICheckCandidate for members who joined within window.
func raidAICheckCandidateWithin(
	client *redis.Client, chatID, userID int64, hash string, recentWindow time.Duration,
) (isNew, repeated bool, err error) {
	keys := []string{
		raidKey(chatID, raidPartJoined),
		raidKey(chatID, raidPartAIRepeat+":"+strconv.FormatInt(userID, 10)),
	}
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	answer, err := raidAICandidateScript.Run(ctx, client, keys,
		raidNow().UnixMilli(),
		recentWindow.Milliseconds(),
		strconv.FormatInt(userID, 10),
		hash,
		raidAIRepeatHistory,
		raidAIRepeatTTL.Milliseconds(),
	).Int64Slice()
	if err != nil {
		return false, false, err
	}
	if len(answer) != 2 {
		return false, false, fmt.Errorf("AI candidate script returned %d values, want 2", len(answer))
	}
	return answer[0] == 1, answer[1] == 1, nil
}

// raidAIJob is one check for the pool. It carries copies, never the update, so a worker
// holds nothing of the dispatcher. The text is sent to TypeSafe and is never logged. An
// image job has a media reference and no text: the frame is fetched by the worker and is
// the only thing that goes to Anthropic.
type raidAIJob struct {
	bot         *gotgbot.Bot
	chat        gotgbot.Chat
	userID      int64
	messageID   int64
	itemKey     string
	text        string
	linkDomains []string
	isForward   bool
	title       string
	language    string
	media       *raidAIMedia

	// The rest belongs to image jobs. noRaid is set when the raid trigger did not ask (only the
	// picture switch did), so the verdict counts toward no lockdown. edited is an edit, which the album
	// gate does not stop. deletePicture lets the verdict
	// delete the message of member; hold parks the room-memory capture of its caption until then.
	noRaid        bool
	edited        bool
	deletePicture bool
	member        gotgbot.User
	threadID      int64
	hold          *moderationHold
	// caption and view are what a deleted picture's evidence shows and what a mark would be about.
	caption string
	view    moderationView
	// repeatOn is aispamTask.repeatOn.
	repeatOn bool
}

// raidAIWatcher is the group 2 candidate watcher. It returns ext.ContinueGroups on every
// path, so /aispam, antiflood, locks and the rest still see the message, and it neither
// waits on AI nor acts: it costs one settings read and one Redis script call, and a
// suspicious text of a new member goes to the pool.
func (m moduleStruct) raidAIWatcher(b *gotgbot.Bot, ctx *ext.Context) error {
	defer error_handling.RecoverFromPanic("raidAIWatcher", "Lockdown")
	raidAIWatch(b, ctx)
	return ext.ContinueGroups
}

// raidAIWatch applies the candidate rules of D-01 and D-02 to one message, cheapest first
// (the way raidFloodCountUpdate orders its checks): the chat type, the sender's shape, and
// the item, which sends a text to the text rules and a photo, GIF, sticker or video to the
// image rules. A caption is never judged here: it belongs to /aispam. An edit is judged only for
// the picture switch: its text is never a raid candidate, and an edit of a message too old to
// delete is ignored.
func raidAIWatch(b *gotgbot.Bot, ctx *ext.Context) {
	chat := ctx.EffectiveChat
	if chat == nil || chat.Type != "supergroup" {
		return
	}
	userID, ok := raidFloodSenderCounts(b, ctx)
	if !ok {
		return
	}
	msg := ctx.EffectiveMessage
	if msg == nil || modStaleEdit(ctx) {
		return
	}
	if msg.Text != "" {
		if !modIsEdit(ctx) {
			raidAIWatchText(b, ctx, chat, userID, msg)
		}
		return
	}
	if media, ok := raidAIMediaRef(msg); ok {
		raidAIWatchImage(b, ctx, chat, userID, msg, media)
	}
}

// raidAIWatchText applies the text rules to one text of a supergroup member: the
// configuration, Redis, the chat's settings, the candidate script and its rule, and last
// the carve-outs that cost a lookup.
func raidAIWatchText(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, userID int64, msg *gotgbot.Message) {
	if !raidAITextConfigured() {
		return
	}
	client := raidRedis()
	if client == nil {
		return
	}

	settingsCtx, cancel := context.WithTimeout(context.Background(), raidSettingsTimeout)
	settings, err := raidSettingsLookup(settingsCtx, chat.Id)
	cancel()
	if err != nil {
		log.Debugf("[RaidDetection] settings of chat %d could not be read, checking nothing: %v", chat.Id, err)
		return
	}
	if settings == nil || !settings.AIEnabled {
		return
	}

	// D-03: where /aispam will judge this text at group 3, the raid path sends nothing and
	// reuses /aispam's own delete verdict (raidAIRecordVerdict), so a message gets at most
	// one TypeSafe call. A practice verdict is no delete verdict, so there the rules below
	// still pick the candidate and the practice check carries it.
	practice := false
	if aispamWillJudge(b, ctx, chat.Id, userID) {
		if practice = aispamModeNow(context.Background(), chat.Id) == aispam.ModePractice; !practice {
			return
		}
	}

	isNew, repeated, err := raidAICheckCandidate(client, chat.Id, userID, raidAITextHash(msg.Text))
	if err != nil {
		log.Debugf("[RaidDetection] AI candidate script for chat %d failed: %v", chat.Id, err)
		return
	}
	if !isNew {
		return
	}
	domains := aispamLinkDomains(msg, msg.Text)
	if len(domains) == 0 && msg.ForwardOrigin == nil && !repeated {
		return
	}
	if aispamCarvedOut(b, ctx, chat.Id, userID) {
		return
	}

	job := raidAIJob{
		bot:         b,
		chat:        *chat,
		userID:      userID,
		messageID:   msg.MessageId,
		itemKey:     raidAIItemKey(msg),
		text:        msg.Text,
		linkDomains: domains,
		isForward:   msg.ForwardOrigin != nil,
		title:       chat.Title,
		language:    lang.GetLanguage(ctx),
	}
	if practice {
		setRaidCandidate(ctx, job)
		return
	}
	raidAIEnqueue(job)
}

// raidAIWatchImage applies the image rule to one photo, GIF, sticker or video of a
// supergroup member: only a new member's media is a candidate (D-01), and the frame that
// would be sent is already chosen (media). Two things can ask for the check, the raid
// trigger and the picture switch of the AI spam filter (P52-03), and one job serves both.
// The order is the text path's: the provider is configured (without one nothing is fetched
// and nothing leaves, D-11, D-21), Redis, the settings, the candidate script with an empty
// hash (so only "is the sender new" is asked and nothing is recorded), the carve-outs, then
// the enqueue. The media job carries no caption or text, so none can reach the provider
// (D-12). An edit is asked for by the picture switch alone, and not at all while the picture it
// carries is the one last judged for the message.
func raidAIWatchImage(
	b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, userID int64, msg *gotgbot.Message, media raidAIMedia,
) {
	if !raidAIImageConfigured() {
		return
	}
	client := raidRedis()
	if client == nil {
		return
	}

	edited := modIsEdit(ctx)
	if edited && modPictureJudged(chat.Id, msg.MessageId, media.FileUniqueID) {
		return
	}
	stillNew := func() bool {
		return newcomerSettingsOf(ctx, chat.Id).NeedsRows() && newcomerRowOf(ctx, chat.Id, userID).isNew &&
			!presenceIsStaffGroupMemo(ctx, chat.Id)
	}
	countRaid, deletePicture := raidAIImageAskedBy(client, chat.Id, userID, edited, stillNew)
	// A picture the newcomer rules are about to delete needs no verdict to delete it, and one the bot has no
	// right to delete gets none for that. A practice deletes nothing.
	deletePicture = deletePicture && !newcomerWillRemove(b, ctx) &&
		(!aispamRightMissing(b, chat.Id) || aispamModeNow(context.Background(), chat.Id) == aispam.ModePractice)
	if !countRaid && !deletePicture {
		return
	}
	if aispamCarvedOut(b, ctx, chat.Id, userID) {
		return
	}

	job := raidAIJob{
		bot:       b,
		chat:      *chat,
		userID:    userID,
		messageID: msg.MessageId,
		itemKey:   raidAIItemKey(msg),
		media:     &media,
		noRaid:    !countRaid,
		edited:    edited,
	}
	if deletePicture {
		job.deletePicture = true
		job.caption, job.view = msg.Caption, moderationViewOf(msg)
		job.language = lang.GetLanguage(ctx)
		job.repeatOn = newcomerSettingsOf(ctx, chat.Id).RepeatAction != newcomers.RepeatOff
		if msg.From != nil {
			job.member = *msg.From
		}
		if msg.IsTopicMessage {
			job.threadID = msg.MessageThreadId
		}
		// The room memory sees new messages only, so an edit has nothing to hold.
		if msg.Caption != "" && !edited {
			job.hold = newModerationHold()
		}
	}
	if raidAIEnqueue(job) {
		setUpdateModerationHold(ctx, job.hold)
	}
}

// raidAIImageAskedBy says who wants one picture of userID judged: the raid trigger (the sender is
// new by the group's own window) and the picture switch (the sender joined within 24 hours,
// whatever that window is, whoever let them in, or is stillNew). Unreadable raid settings ask for nothing, and the raid
// trigger never asks about an edit.
func raidAIImageAskedBy(
	client *redis.Client, chatID, userID int64, edited bool, stillNew func() bool,
) (countRaid, deletePicture bool) {
	settingsCtx, cancel := context.WithTimeout(context.Background(), raidSettingsTimeout)
	settings, err := raidSettingsLookup(settingsCtx, chatID)
	cancel()
	if err != nil {
		log.Debugf("[RaidDetection] settings of chat %d could not be read, checking nothing: %v", chatID, err)
		return false, false
	}
	countRaid = !edited && settings != nil && settings.AIEnabled
	deletePicture = aispamPicturesOn(context.Background(), chatID)
	if !countRaid && !deletePicture {
		return false, false
	}

	newWithin := func(window time.Duration) bool {
		isNew, _, err := raidAICheckCandidateWithin(client, chatID, userID, "", window)
		if err != nil {
			log.Debugf("[RaidDetection] AI candidate script for chat %d failed: %v", chatID, err)
		}
		return err == nil && isNew
	}
	countRaid = countRaid && newWithin(advRaidRecentWindow(advThresholdsFor(context.Background(), chatID)))
	// Someone an admin added or approved is not in the join counter, but has joined all the same.
	deletePicture = deletePicture && (newWithin(raidRecentWindow) || raidArrivedRecently(client, chatID, userID) || stillNew())
	return countRaid, deletePicture
}

//
// The raid AI pool
//

var (
	raidAIWorkersOnce sync.Once
	raidAIQueue       chan raidAIJob
	// raidAIJobs counts the checks queued or running. It is a counter and not a
	// sync.WaitGroup for the reason raidPostTracker gives: a drain that gives up after its
	// wait must not meet a late start.
	raidAIJobs raidPostTracker
	// raidAIDraining is set before the shutdown drain, so a late update is shed instead of
	// started.
	raidAIDraining atomic.Bool

	// raidAIProcess runs one job. It is a variable only so a test can install a gated
	// processor; production code never reassigns it.
	raidAIProcess = raidAIProcessJob
)

// raidAIPoolContext holds the context every call of the pool derives from. Cancelling it
// aborts every HTTP call in flight at once, which is what the shutdown drain does first.
var raidAIPoolContext struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
}

// raidAIContext returns the pool's context, creating it on first use. A raid AI job derives
// its provider call from it, so StopRaidAI can cancel every check in flight at once.
func raidAIContext() context.Context {
	raidAIPoolContext.mu.Lock()
	defer raidAIPoolContext.mu.Unlock()
	if raidAIPoolContext.ctx == nil {
		raidAIPoolContext.ctx, raidAIPoolContext.cancel = context.WithCancel(context.Background())
	}
	return raidAIPoolContext.ctx
}

// raidAICancel cancels the pool's context, creating it first when no job ever ran, so a
// later job finds it already cancelled.
func raidAICancel() {
	raidAIContext()
	raidAIPoolContext.mu.Lock()
	defer raidAIPoolContext.mu.Unlock()
	raidAIPoolContext.cancel()
}

var (
	raidAIChecked atomic.Int64
	raidAISpam    atomic.Int64
	raidAIKept    atomic.Int64
	raidAIShed    atomic.Int64
	raidAIFailed  atomic.Int64
	// raidAICapped counts the image (D-20) and raid-only text (LKR-08) checks an hourly
	// budget refused.
	raidAICapped atomic.Int64
	// raidAICached counts the image checks that cost no provider call: a verdict served from
	// the cache, a photo of a settled album or a check skipped for the fire latch.
	raidAICached atomic.Int64
)

// RaidAIStats is the raid AI path's counters (D-15).
type RaidAIStats struct {
	// Checked is the provider answers that carried a verdict.
	Checked int64
	// Spam is the checked answers that were a spam verdict, each reported to the burst count while
	// the raid trigger asked.
	Spam int64
	// Kept is the checked answers that were not.
	Kept int64
	// Shed is the checks never run: the queue was full, the process was draining or the
	// chat's breaker was paused.
	Shed int64
	// Failed is the checks that got no verdict from the provider.
	Failed int64
	// Blocked is the image checks the provider refused to judge (a refusal stop). A refusal is no
	// verdict and is counted apart from Failed, so an owner can see how many images the
	// provider declines to judge.
	Blocked int64
	// Capped is the checks an hourly provider budget refused: an image check (20 per account in
	// a group, 150 per group, 500 in all) or a raid-only text check (10 per account in a group,
	// 200 per group, 1000 in all). A capped check is no verdict and costs nothing.
	Capped int64
	// Cached is the image checks that needed no provider call: the image's verdict was cached,
	// another photo already settled its album, or a lockdown was being started.
	Cached int64
}

// GetRaidAIStats reports the raid AI path's counters.
func GetRaidAIStats() RaidAIStats {
	return RaidAIStats{
		Checked: raidAIChecked.Load(),
		Spam:    raidAISpam.Load(),
		Kept:    raidAIKept.Load(),
		Shed:    raidAIShed.Load(),
		Failed:  raidAIFailed.Load(),
		Blocked: raidAIBlocked.Load(),
		Capped:  raidAICapped.Load(),
		Cached:  raidAICached.Load(),
	}
}

func raidAIEnsureWorkers() {
	raidAIWorkersOnce.Do(func() {
		// A fixed pool: a provider brownout sheds checks instead of growing goroutines.
		raidAIQueue = make(chan raidAIJob, raidAIQueueCapacity)
		raidAIContext()
		for range raidAIWorkerCount {
			go raidAIWorker()
		}
	})
}

func raidAIWorker() {
	defer error_handling.RecoverFromPanic("raidAIWorker", "Lockdown")

	for job := range raidAIQueue {
		func() {
			defer raidAIJobs.finish()
			defer error_handling.RecoverFromPanic("raidAIProcess", "Lockdown")
			// A queued job the shutdown drain cancelled is dropped as no verdict.
			if raidAIContext().Err() != nil {
				raidAIShed.Add(1)
				return
			}
			raidAIProcess(job)
		}()
	}
}

// raidAIEnqueue hands a check to the pool, shedding it when the queue is full or the
// process is draining. A shed check means "not checked", which only lowers the AI count.
func raidAIEnqueue(job raidAIJob) bool {
	raidAIEnsureWorkers()

	// The counter is taken before the drain flag is read, like aispamEnqueue: a check
	// counted here is either waited for or sees the flag and is shed without any work.
	raidAIJobs.start()
	if raidAIDraining.Load() {
		raidAIJobs.finish()
		raidAIShed.Add(1)
		return false
	}

	select {
	case raidAIQueue <- job:
		return true
	default:
		raidAIJobs.finish()
		raidAIShed.Add(1)
		log.WithFields(log.Fields{
			"chat_id": job.chat.Id,
			"user_id": job.userID,
		}).Debug("[RaidDetection] AI queue full, check shed")
		return false
	}
}

// raidAIProcessJob runs one queued check: an image job goes to the Claude check, any other
// to TypeSafe.
func raidAIProcessJob(job raidAIJob) {
	if job.media != nil {
		raidAIProcessImage(raidAIContext(), job)
		return
	}
	// A job queued before the kill switch or the key went away is dropped, not sent.
	if !raidAITextConfigured() {
		return
	}
	raidAIProcessText(job)
}

// raidAIState is what the raid-only text check sends to TypeSafe (WR-03), a subset of
// /aispam's aispamState: the chat's title and language, the sender's first-seen days and
// messages-last-hour (always 1 here: the raid path keeps no sender history), and the
// message's text with its link domains and forward flag. It never carries the chat's
// description or rules, the sender's warn count, a reply flag or any recent message,
// because the chat never switched /aispam on. It has no field for them on purpose.
type raidAIState struct {
	Chat    raidAIChatState    `json:"chat"`
	Sender  raidAISenderState  `json:"sender"`
	Message raidAIMessageState `json:"message"`
}

type raidAIChatState struct {
	Title    string `json:"title"`
	Language string `json:"language"`
}

type raidAISenderState struct {
	FirstSeenDaysAgo int `json:"first_seen_days_ago"`
	MessagesLastHour int `json:"messages_last_hour"`
}

type raidAIMessageState struct {
	Text        string   `json:"text,omitempty"`
	HasLink     bool     `json:"has_link"`
	LinkDomains []string `json:"link_domains,omitempty"`
	IsForward   bool     `json:"is_forward"`
}

// raidAIStateOf builds the TypeSafe state of one raid-only text job. The same truncation
// limits as /aispam apply to the title and the text.
func raidAIStateOf(job raidAIJob) raidAIState {
	return raidAIState{
		Chat: raidAIChatState{
			Title:    aispamTruncate(job.title, aispamMaxTitleLen),
			Language: job.language,
		},
		Sender: raidAISenderState{
			FirstSeenDaysAgo: aispamFirstSeenDaysAgo(job.userID),
			MessagesLastHour: 1,
		},
		Message: raidAIMessageState{
			Text:        jev.MessageText(job.text),
			HasLink:     len(job.linkDomains) > 0,
			LinkDomains: job.linkDomains,
			IsForward:   job.isForward,
		},
	}
}

// raidAIProcessText asks TypeSafe about one new member's text and reports a spam verdict to
// the AI burst counter. It never deletes, restricts, bans or posts. It shares /aispam's
// per-chat breaker silently: a paused chat is not asked, a failure counts toward the
// breaker but its notice is never posted from here (the chat may never have enabled
// /aispam), and a success resets it. It never reads or writes the /aispam sender history,
// which stores raw text, and logs only IDs.
func raidAIProcessText(job raidAIJob) {
	if aispamBreakerPaused(job.chat.Id) {
		raidAIShed.Add(1)
		return
	}
	// The breaker comes before the budget, so a paused chat spends no unit. The hourly text
	// budgets (LKR-08) bound what a raid of fresh accounts can make TypeSafe cost; a refusal
	// is capped and a Redis error shed, both no verdict.
	if !raidAIReserveTextBudget(raidRedis(), job.chat.Id, job.userID) {
		return
	}

	// The call derives from the pool's context, so the shutdown drain aborts it.
	poolCtx := raidAIContext()
	sent := poolCtx.Err() == nil
	verdict, err := aispamJevDecide(poolCtx, config.AppConfig.TypeSafeAPIKey, raidAIStateOf(job))
	aiCountJev(sent, job.chat.Id, aiusage.LaneRaidText, verdict, err)
	if err != nil {
		if poolCtx.Err() != nil {
			// Cut off by the shutdown drain: no verdict, and not the provider's failure, so
			// the chat's breaker is left alone.
			raidAIShed.Add(1)
			return
		}
		raidAIFailed.Add(1)
		log.WithFields(log.Fields{
			"chat_id":    job.chat.Id,
			"user_id":    job.userID,
			"message_id": job.messageID,
			"error":      err,
		}).Warn("[RaidDetection] AI text check failed, no verdict")
		// The return is ignored on purpose: the raid path tells the owner of the bot of a refusal and
		// never posts to the group.
		_ = aispamNoteFailure(poolCtx, job.bot, job.chat.Id, err)
		return
	}
	_ = aispamCheckWorked(poolCtx, job.chat.Id)
	raidAIChecked.Add(1)

	spam := aispamIsDelete(verdict)
	log.WithFields(log.Fields{
		"chat_id":     job.chat.Id,
		"user_id":     job.userID,
		"message_id":  job.messageID,
		"decision":    aispamDecisionName(spam),
		"probability": verdict.DeleteProbability,
	}).Info("[RaidDetection] AI text verdict")

	if !spam {
		raidAIKept.Add(1)
		return
	}
	raidAISpam.Add(1)
	raidAIRecordVerdict(job.bot, job.chat, job.userID, job.itemKey)
}

// StopRaidAI is the shutdown drain of the raid AI pool. It sets raidAIDraining, so a late
// update is shed, cancels the pool's context first (every AI call in flight aborts at once,
// and a check cut off is no verdict, the safe side), then waits at most raidAIStopWait for
// the jobs and for the lockdown starts a verdict asked for (raidAIFires), and reports
// whether both went idle. Queued jobs are dropped as no verdict. A start still running when
// the wait ends is cut off with the process and leaves at worst an unconfirmed row that the
// lockdown worker settles. It is registered after the database close, because a start reads
// and writes the database.
func StopRaidAI() bool {
	raidAIDraining.Store(true)
	raidAICancel()

	timeout := time.After(raidAIStopWait)
	for _, tracker := range []*raidPostTracker{&raidAIJobs, &raidAIFires} {
		select {
		case <-tracker.idleChan():
		case <-timeout:
			log.Warn("[RaidDetection] shutdown drain timed out with AI checks or lockdown starts still in flight")
			return false
		}
	}
	return true
}
