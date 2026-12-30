package modules

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"
	"golang.org/x/sync/singleflight"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/featherless"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/logredact"
)

// The raid-only Claude image check (RAID-04, PLAT-02). A worker of the raid AI pool
// fetches the one frame raidAIMediaRef picked, asks Claude through the Anthropic API for a
// spam probability, and reports a verdict at or above raidAIImageBar to the AI burst
// counter. Nothing here deletes, restricts, bans or posts, and only the image and the
// code-owned instruction go to Anthropic: no caption, name, chat or user data (D-12). The
// check is inert without ANTHROPIC_API_KEY. A refused, failed, slow or unreadable answer is
// no verdict.
//
// Logs carry chat, user and message IDs, the media kind and an HTTP status only. An error
// that could carry a URL or a key is rebuilt or scrubbed before it is logged.

// raidAIImageBar is the spam probability at or above which an image verdict counts as spam
// (D-04). A code constant, and the first thing the owner tunes after the live run.
const raidAIImageBar = 0.85

const (
	// raidPartAIAlbum starts the key of an album's gate, set once a picture of it settled the album;
	// the media group ID follows.
	raidPartAIAlbum = "ag"
	// raidPartAIBudget starts the key of a chat's hourly budget; the hour stamp follows.
	raidPartAIBudget = "ab"
	// raidPartAIUserBudget starts the key of one account's hourly budget in one chat; the user
	// ID and the hour stamp follow (xenobot:raid:{<chat>}:abu:<user>:<hour>).
	raidPartAIUserBudget = "abu"
	// raidAIGlobalBudgetPrefix is the key prefix of the all-groups hourly budget; the hour stamp follows.
	raidAIGlobalBudgetPrefix = "xenobot:raid:aibudget:"
	// raidAIVerdictCachePrefix is the key prefix of a cached verdict; Telegram's file_unique_id follows.
	raidAIVerdictCachePrefix = "xenobot:raid:aiv:"

	// raidAIVerdictCacheTTL is how long one image's verdict is reused.
	raidAIVerdictCacheTTL = time.Hour
	// raidAIAlbumGateTTL is how long a settled album keeps its other pictures from being judged.
	raidAIAlbumGateTTL = 120 * time.Second
	// raidAIBudgetTTL lets an hour's budget counters expire on their own.
	raidAIBudgetTTL = 2 * time.Hour
)

// The hourly image-check budgets (D-20): code constants, held in variables only so a test can make
// them small. Production code never reassigns them. The per-account budget sits in front of
// the shared ones (WR-01): one account posting distinct photos spends its own 20 units
// and then nothing else, so it can neither empty its group's 150 nor the fleet's 500. Over
// several groups aiBudgetReserve bounds an account and new groups.
var (
	raidAIUserHourlyBudget   int64 = 20
	raidAIChatHourlyBudget   int64 = 150
	raidAIGlobalHourlyBudget int64 = 500
)

var (
	// raidAIClaudeEndpoint is the Anthropic API host. A variable only so a test points it at an
	// httptest server; production code never reassigns it.
	raidAIClaudeEndpoint = claude.DefaultEndpoint
	// raidAIClaudeHTTP is the transport of the provider calls; nil is the client's own, which
	// has the call timeout and follows no redirect. A variable only for tests.
	raidAIClaudeHTTP *http.Client
	// raidAIFeatherlessEndpoint and raidAIFeatherlessHTTP are the Featherless API host and
	// transport for raid image checks; variables only for tests.
	raidAIFeatherlessEndpoint = featherless.DefaultEndpoint
	raidAIFeatherlessHTTP     *http.Client

	// raidAIBlocked counts the image checks the provider refused to judge (a refusal stop).
	raidAIBlocked atomic.Int64

	// raidAIImageFlight lets the jobs that carry one image (one file_unique_id) in one chat at
	// the same moment share a single verdict step, so a flood of the same sticker costs one
	// call even when the posts overlap and the cache holds nothing yet. Keyed by chat and
	// file, so another chat never inherits a refusal that belongs to this one.
	raidAIImageFlight singleflight.Group
)

// raidAIHourStamp names the UTC hour of t, the suffix of the budget keys.
func raidAIHourStamp(t time.Time) string {
	return t.UTC().Format("2006010215")
}

// raidAIClaudeClient builds the Claude client of one job from the configured key and model.
// It returns nil without ANTHROPIC_API_KEY.
func raidAIClaudeClient() *claude.Client {
	key := config.AppConfig.AnthropicAPIKey
	if key == "" {
		return nil
	}
	return &claude.Client{
		Endpoint: raidAIClaudeEndpoint,
		APIKey:   key,
		Model:    config.AppConfig.AnthropicModel,
		HTTP:     raidAIClaudeHTTP,
	}
}

// raidAIFeatherlessClient builds the Featherless client of one raid image job from the
// configured key and explicit moderation model. It returns nil when either is unset.
func raidAIFeatherlessClient() *featherless.Client {
	key := config.AppConfig.FeatherlessAPIKey
	model := config.AppConfig.FeatherlessModel
	if key == "" || model == "" {
		return nil
	}
	return &featherless.Client{
		Endpoint: raidAIFeatherlessEndpoint,
		APIKey:   key,
		Model:    model,
		HTTP:     raidAIFeatherlessHTTP,
	}
}

type raidAIImageCaller struct {
	apiKey   string
	classify func(ctx context.Context, img claude.Image) (float64, error)
}

// raidAIImageCallerFor returns the image check of the configured provider, whose requests count
// for chatID, or nil without one.
func raidAIImageCallerFor(chatID int64) *raidAIImageCaller {
	switch moderationAIProvider() {
	case "anthropic":
		client := raidAIClaudeClient()
		if client == nil {
			return nil
		}
		return &raidAIImageCaller{
			apiKey: client.APIKey,
			classify: func(ctx context.Context, img claude.Image) (float64, error) {
				sent := ctx.Err() == nil
				verdict, err := client.Classify(ctx, img)
				var used aiTokens
				if err == nil {
					used = aiTokens{Input: int64(verdict.InputTokens), Output: int64(verdict.OutputTokens)}
				}
				aiCountCall(sent, chatID, aiusage.LaneRaidImage, chatconv.ProviderAnthropic, err, false, used)
				if err != nil {
					return 0, err
				}
				return verdict.SpamProbability, nil
			},
		}
	case "featherless":
		client := raidAIFeatherlessClient()
		if client == nil {
			return nil
		}
		return &raidAIImageCaller{
			apiKey: client.APIKey,
			classify: func(ctx context.Context, img claude.Image) (float64, error) {
				sent := ctx.Err() == nil
				verdict, err := client.Classify(ctx, featherless.Image{MIMEType: img.MIMEType, Data: img.Data})
				var used aiTokens
				if err == nil {
					used = aiTokens{Input: int64(verdict.InputTokens), Output: int64(verdict.OutputTokens)}
				}
				aiCountCall(sent, chatID, aiusage.LaneRaidImage, chatconv.ProviderFeatherless, err, false, used)
				if err != nil {
					return 0, err
				}
				return verdict.SpamProbability, nil
			},
		}
	}
	return nil
}

// raidAIScrub replaces every secret in text, the last line of defence for an error the
// callers above already rebuild: the bot token and the Anthropic key never reach a log.
func raidAIScrub(text string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, logredact.Placeholder)
		}
	}
	return text
}

// raidAIImageResult is what the verdict step of one image gives its jobs: the spam
// probability, and whether it was served without a provider call of this job.
type raidAIImageResult struct {
	probability float64
	cached      bool
	ok          bool
}

// raidAIProcessImage runs one image job. Before any provider call it passes, in order: the
// album gate (a picture of the album already settled it), the fire-latch skip (a lockdown was just attempted, so
// a check that only counts is wasted), the verdict cache (one image is judged once an hour), the budgets
// (20 calls per account, 150 per group and 500 in all per hour, D-20), and only then the download and the
// call. Every refusal is no verdict and is counted, and a Redis error on any guard sends
// nothing. ctx derives from the pool's context, so the shutdown drain aborts both the
// download and the call; a check cut off that way is no verdict and not a provider failure.
// A download or getFile failure is a failure of this job only. It restricts and bans nobody, and
// deletes (with the record and the notice) only for a job the picture switch asked for.
func raidAIProcessImage(ctx context.Context, job raidAIJob) {
	// A kept or unjudged picture releases the capture of its caption; a deleted or cut off one never does.
	if !raidAIJudgeImage(ctx, job) && ctx.Err() == nil {
		job.hold.Release()
	}
}

// raidAIJudgeImage runs one image job and reports whether its verdict removes the message.
func raidAIJudgeImage(ctx context.Context, job raidAIJob) (removing bool) {
	if job.media == nil || !raidAIImageConfigured() {
		return false
	}
	// The switches are read again: a picture queued before they went off, or whose settings cannot
	// be read now, is not deleted, and is not sent at all when nothing else asked for it.
	if job.deletePicture && !aispamPicturesOn(ctx, job.chat.Id) {
		job.deletePicture = false
		if job.noRaid {
			return false
		}
	}
	caller := raidAIImageCallerFor(job.chat.Id)
	if caller == nil {
		return false
	}
	redisClient := raidRedis()
	if redisClient == nil {
		raidAIShed.Add(1)
		return false
	}
	fields := log.Fields{
		"chat_id":    job.chat.Id,
		"user_id":    job.userID,
		"message_id": job.messageID,
		"media":      job.media.Kind,
	}

	if !raidAIAlbumOpen(redisClient, job) || !raidAINoFire(redisClient, &job) {
		return false
	}

	var result raidAIImageResult
	if uid := job.media.FileUniqueID; uid != "" {
		leader := false
		// The flight is per chat: a follower in another chat must not inherit a leader's
		// refusal (a capped or paused chat) when its own chat has budget.
		flightKey := strconv.FormatInt(job.chat.Id, 10) + ":" + uid
		answer, _, _ := raidAIImageFlight.Do(flightKey, func() (any, error) {
			leader = true
			return raidAIImageVerdict(ctx, caller, redisClient, job, fields), nil
		})
		result, _ = answer.(raidAIImageResult)
		if !leader {
			// Another job of this image made the call; this one reuses its answer.
			result.cached = true
		}
	} else {
		result = raidAIImageVerdict(ctx, caller, redisClient, job, fields)
	}
	if !result.ok {
		return false
	}
	if result.cached {
		raidAICached.Add(1)
	}

	removing, settled := raidAIApplyImageVerdict(ctx, job, result, fields)
	if settled {
		raidAIAlbumSettle(redisClient, job)
	}
	return removing
}

// raidAIApplyImageVerdict acts on one image verdict: it deletes the picture when the picture switch
// asked and the verdict reaches the higher of the group's image bar and aispamPictureBar (in practice
// it records that instead), and counts a spam verdict toward the lockdown when the raid trigger asked.
// It reports whether it removes, and whether the album needs no further look: practice posted it, or
// it was spam for the only trigger that asked. A confirmed deletion settles the album itself.
func raidAIApplyImageVerdict(
	ctx context.Context, job raidAIJob, result raidAIImageResult, fields log.Fields,
) (remove, settled bool) {
	bar := advRaidAIImageBar(advThresholdsFor(ctx, job.chat.Id))
	spam := result.probability >= bar
	due := job.deletePicture && result.probability >= max(bar, aispamPictureBar) &&
		raidAIPictureStillDue(ctx, job)
	mode := aispam.ModeOff
	if due {
		mode = aispamModeNow(ctx, job.chat.Id)
	}
	remove = mode == aispam.ModeOn
	// A picture judged clean needs no second look when its message is edited. One spared for another
	// reason, or whose delete may still fail, does.
	if job.deletePicture && result.probability < max(bar, aispamPictureBar) {
		modPictureRemember(job.chat.Id, job.messageID, job.media.FileUniqueID)
	}
	log.WithFields(fields).WithFields(log.Fields{
		"decision":    aispamDecisionName(spam),
		"probability": result.probability,
		"cached":      result.cached,
		"delete":      remove,
	}).Info("[RaidDetection] AI image verdict")

	task := aispamTask{
		bot: job.bot, chat: job.chat, chatID: job.chat.Id, messageID: job.messageID, itemKey: job.itemKey,
		userID: job.userID, user: job.member, threadID: job.threadID, language: job.language,
		pictureID: cmp.Or(job.media.FileUniqueID, "photo"), text: job.caption, quotedExternal: job.view.QuotedExternal,
		view: job.view, fingerprint: spamFingerprint(job.view), repeatOn: job.repeatOn,
		category: modrecords.CategoryPicture, certainty: aispamCertainty(result.probability, max(bar, aispamPictureBar)),
	}
	if remove {
		// What depends on the deletion happens when it is settled, which may be after this job.
		aispamRemoveRetrying(ctx, &raidAIJobs, task, func(removed modRemoval) {
			aispamDeleteRefused(ctx, task, removed.err)
			if removed.confirmed {
				raidAIAlbumSettle(raidRedis(), job)
			}
			aispamReportRemoval(ctx, task, removed)
		})
	}
	if mode == aispam.ModePractice {
		// Judged and recorded: an edit that keeps this picture needs no second look.
		modPictureRemember(job.chat.Id, job.messageID, job.media.FileUniqueID)
		task.edited = job.edited
		aispamPractice(task)
	}
	if !spam {
		raidAIKept.Add(1)
		return false, false // a deletion or a practice hit is always above the spam bar
	}
	raidAISpam.Add(1)
	if !job.noRaid {
		raidAIRecordVerdict(job.bot, job.chat, job.userID, job.itemKey)
	}
	return remove, mode == aispam.ModePractice || !job.deletePicture
}

// raidAIPictureStillDue is asked right before a picture is deleted, because the check took a while:
// the filter and the picture switch are still on, and the member is still not approved and not an
// administrator, and the process is not shutting down. A lookup that fails spares the picture.
func raidAIPictureStillDue(ctx context.Context, job raidAIJob) bool {
	if ctx.Err() != nil || !aispamPicturesOn(ctx, job.chat.Id) || memberDeletionExempt(job.bot, job.chat.Id, job.userID) {
		return false
	}
	// The member lookup runs on its own timeouts, so a shutdown during it is seen only here.
	return ctx.Err() == nil
}

// raidAIAlbumOpen reports whether the picture's album still needs a look. Every picture of an album
// is judged until one settles it (raidAIAlbumSettle). A message outside an album passes, and so does
// an edit, which carries a picture nobody judged. A skipped picture counts as cached; a Redis error is
// no verdict.
func raidAIAlbumOpen(client *redis.Client, job raidAIJob) bool {
	group, isAlbum := strings.CutPrefix(job.itemKey, "g:")
	if !isAlbum || job.edited {
		return true
	}
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	settled, err := client.Exists(ctx, raidKey(job.chat.Id, raidPartAIAlbum+":"+group)).Result()
	if err != nil {
		raidAIShed.Add(1)
		log.Debugf("[RaidDetection] AI image album gate for chat %d failed, no verdict: %v", job.chat.Id, err)
		return false
	}
	if settled > 0 {
		raidAICached.Add(1)
	}
	return settled == 0
}

// raidAIAlbumSettle keeps the other pictures of the album from costing a provider call. Pictures being
// judged at that moment still get their answer; the album's removal and its count are single either way.
// Best effort: a failed write costs calls only.
func raidAIAlbumSettle(client *redis.Client, job raidAIJob) {
	group, isAlbum := strings.CutPrefix(job.itemKey, "g:")
	if !isAlbum {
		return
	}
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	if err := client.Set(ctx, raidKey(job.chat.Id, raidPartAIAlbum+":"+group), "1", raidAIAlbumGateTTL).Err(); err != nil {
		log.Debugf("[RaidDetection] AI image album gate for chat %d could not be set: %v", job.chat.Id, err)
	}
}

// raidAINoFire reports false while the chat's fire latch is set and the job only counts toward a
// lockdown: a trigger just attempted one, so another check is wasted. The skipped check counts as
// cached; a Redis error is no verdict. A job of the picture switch goes on, counting nothing.
func raidAINoFire(client *redis.Client, job *raidAIJob) bool {
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	latched, err := client.Exists(ctx, raidKey(job.chat.Id, raidPartFire)).Result()
	if err != nil {
		raidAIShed.Add(1)
		log.Debugf("[RaidDetection] AI image fire check for chat %d failed, no verdict: %v", job.chat.Id, err)
		return false
	}
	if latched > 0 {
		if job.deletePicture {
			job.noRaid = true
			return true
		}
		raidAICached.Add(1)
		return false
	}
	return true
}

// raidAICachedVerdict reads the cached probability of one image. A missing, unreadable or
// out-of-range value is a miss; a Redis error is returned.
func raidAICachedVerdict(client *redis.Client, uniqueID string) (probability float64, hit bool, err error) {
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	value, err := client.Get(ctx, raidAIVerdictCachePrefix+uniqueID).Result()
	if errors.Is(err, redis.Nil) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	probability, parseErr := strconv.ParseFloat(value, 64)
	if parseErr != nil || probability < 0 || probability > 1 {
		return 0, false, nil
	}
	return probability, true, nil
}

// raidAIStoreVerdict caches the probability of one image for an hour. Only a verdict is ever
// cached, never a failure or a block. Best effort: a failed write costs a later repeat call.
func raidAIStoreVerdict(client *redis.Client, uniqueID string, probability float64) {
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	value := strconv.FormatFloat(probability, 'f', -1, 64)
	if err := client.Set(ctx, raidAIVerdictCachePrefix+uniqueID, value, raidAIVerdictCacheTTL).Err(); err != nil {
		log.Debugf("[RaidDetection] AI image verdict cache write failed: %v", err)
	}
}

// raidAIBudgetCount adds one to an hourly counter and returns what it holds then.
func raidAIBudgetCount(client *redis.Client, key string) (int64, error) {
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	pipe := client.TxPipeline()
	count := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, raidAIBudgetTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, err
	}
	return count.Val(), nil
}

// raidAIBudgetTake adds one to an hourly counter and reports whether it is still within limit.
func raidAIBudgetTake(client *redis.Client, key string, limit int64) (bool, error) {
	count, err := raidAIBudgetCount(client, key)
	return err == nil && count <= limit, err
}

// raidAIReserveBudget takes one unit of the account's hourly budget in this chat and over all chats, then of
// the chat's, then of the fleet's (aiBudgetReserve). A refusal counts as capped and a Redis error as shed;
// both are no verdict.
func raidAIReserveBudget(client *redis.Client, chatID, userID int64) bool {
	stamp := raidAIHourStamp(raidNow())
	return raidAIReserveLane(client, chatID, "image", aiLaneBudget{
		userKey:      raidKey(chatID, raidPartAIUserBudget+":"+strconv.FormatInt(userID, 10)+":"+stamp),
		accountKey:   aiAccountKey(raidAIGlobalBudgetPrefix+"u:", userID, stamp),
		chatKey:      raidKey(chatID, raidPartAIBudget+":"+stamp),
		poolKey:      raidAIGlobalBudgetPrefix + "pool:" + stamp,
		globalKey:    raidAIGlobalBudgetPrefix + stamp,
		userLimit:    raidAIUserHourlyBudget,
		chatLimit:    raidAIChatHourlyBudget,
		globalLimit:  raidAIGlobalHourlyBudget,
		accountFloor: raidAIAccountFloor,
	})
}

// raidAIImageVerdict is the step after the cheap guards: the verdict cache, the budgets, then
// the download and the provider call. It counts every outcome and returns the probability when
// there is a verdict.
func raidAIImageVerdict(
	ctx context.Context, caller *raidAIImageCaller, redisClient *redis.Client, job raidAIJob, fields log.Fields,
) raidAIImageResult {
	uid := job.media.FileUniqueID
	if uid != "" {
		probability, hit, err := raidAICachedVerdict(redisClient, uid)
		if err != nil {
			raidAIShed.Add(1)
			log.Debugf("[RaidDetection] AI image verdict cache read for chat %d failed, no verdict: %v", job.chat.Id, err)
			return raidAIImageResult{}
		}
		if hit {
			return raidAIImageResult{probability: probability, cached: true, ok: true}
		}
	}
	// The breakers come before the budget: a paused chat, or a paused provider, spends no unit.
	if raidAIImagePaused(job.chat.Id) {
		raidAIShed.Add(1)
		return raidAIImageResult{}
	}
	if !raidAIReserveBudget(redisClient, job.chat.Id, job.userID) {
		return raidAIImageResult{}
	}

	token := ""
	if job.bot != nil {
		token = job.bot.Token
	}

	image, err := raidAIDownload(ctx, job.bot, job.media.FileID)
	if err != nil {
		if ctx.Err() != nil {
			raidAIShed.Add(1)
			return raidAIImageResult{}
		}
		raidAIFailed.Add(1)
		log.WithFields(fields).Warnf("[RaidDetection] AI image download failed, no verdict: %s",
			raidAIScrub(err.Error(), token, caller.apiKey))
		return raidAIImageResult{}
	}

	probability, err := caller.classify(ctx, image)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			// Cut off by the shutdown drain: no verdict, and not the provider's failure.
			raidAIShed.Add(1)
		case errors.Is(err, claude.ErrBlocked), errors.Is(err, featherless.ErrBlocked):
			// The provider answered: a refusal to judge this image is not an outage.
			raidAIImageRecordSuccess(job.chat.Id)
			raidAIBlocked.Add(1)
			log.WithFields(fields).Info("[RaidDetection] AI image check refused by the provider, no verdict")
		default:
			raidAIImageRecordFailure(job.chat.Id, err)
			raidAIFailed.Add(1)
			entry := log.WithFields(fields)
			var claudeErr *claude.HTTPError
			var featherlessErr *featherless.HTTPError
			switch {
			case errors.As(err, &claudeErr):
				entry = entry.WithField("status", claudeErr.Status).WithField("error_type", claudeErr.Type)
			case errors.As(err, &featherlessErr):
				entry = entry.WithField("status", featherlessErr.Status).WithField("error_type", featherlessErr.Type)
			}
			entry.Warnf("[RaidDetection] AI image check failed, no verdict: %s",
				raidAIScrub(err.Error(), token, caller.apiKey))
		}
		return raidAIImageResult{}
	}
	raidAIImageRecordSuccess(job.chat.Id)
	raidAIChecked.Add(1)
	if uid != "" {
		raidAIStoreVerdict(redisClient, uid, probability)
	}
	return raidAIImageResult{probability: probability, ok: true}
}
