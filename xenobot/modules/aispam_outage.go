package modules

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
)

// What people hear when the AI spam filter's provider fails (Phase 57). An outage of a group starts
// with the pause of its breaker, or with a key the provider refused, which pauses every group, and
// lasts, over any number of pauses, until a check in the group succeeds. It is told once: in the log
// channel, with one post when checks are back, or, with no log channel for automatic actions, in the
// group at most once in 24 hours. A refused key also goes to the owner of the bot, once per outage, and
// so does a 403 that pauses a group: it can be about that group's messages or about the account.
// The latches are in Redis, so replicas tell it once together; without Redis each replica keeps its own.

const (
	// aispamOutageLife is how long an outage stays open with no failure to renew it.
	aispamOutageLife = 7 * 24 * time.Hour
	// aispamOutageGroupEvery is how often a group with no log channel may hear of one.
	aispamOutageGroupEvery = 24 * time.Hour
	// aispamKeyOutage is the outage of a refused key, one for the whole bot.
	aispamKeyOutage = "xenobot:aispam:outage:key"
	// aispamForbiddenTold is set for aispamOutageGroupEvery once the owner of the bot heard of a 403, so
	// members who can provoke one cannot fill the owner's chat.
	aispamForbiddenTold = "xenobot:aispam:outage:forbidden"
)

// aispamKeyPause is how long no group's text is sent after the provider refused the key, as for the
// image check.
const aispamKeyPause = 5 * time.Minute

var (
	aispamKeyPauseMu   sync.Mutex
	aispamKeyPauseTill time.Time

	// aispamOutages holds the latches of this process while Redis cannot.
	aispamOutages forwardBlockTable[string]
)

func aispamOutageKey(chatID int64) string {
	return "xenobot:aispam:outage:{" + strconv.FormatInt(chatID, 10) + "}"
}

func aispamOutageGroupKey(chatID int64) string {
	return aispamOutageKey(chatID) + ":group"
}

func aispamOutageForbiddenKey(chatID int64) string {
	return aispamOutageKey(chatID) + ":forbidden"
}

// aispamKeyPaused reports whether the provider refused the key a moment ago.
func aispamKeyPaused() bool {
	aispamKeyPauseMu.Lock()
	defer aispamKeyPauseMu.Unlock()
	return raidNow().Before(aispamKeyPauseTill)
}

func aispamKeyPauseSet(till time.Time) {
	aispamKeyPauseMu.Lock()
	defer aispamKeyPauseMu.Unlock()
	aispamKeyPauseTill = till
}

// aispamKeyRefused reports whether err is the provider refusing the key or its account. It then pauses
// every group's text checks and tells the owner of the bot, once per outage.
func aispamKeyRefused(ctx context.Context, b *gotgbot.Bot, err error) bool {
	var httpErr *jev.HTTPError
	if !errors.As(err, &httpErr) || !httpErr.KeyRejected() {
		return false
	}
	if aispamKeyPaused() {
		return true // a check that was in flight when the pause began
	}
	till := raidNow().Add(aispamKeyPause)
	aispamKeyPauseSet(till)
	log.Warnf("[AISpam] the provider refused the key (HTTP %d): the text checks of every group are paused until %s",
		httpErr.Status, till.UTC().Format(time.RFC3339))
	if aispamOutageOpen(ctx, aispamKeyOutage) {
		aispamTellOwner(ctx, b, "aispam_key_rejected", httpErr.Status)
	}
	return true
}

// aispamNoteFailure notes a failed check of the chat and reports whether its checks are paused by it: a
// refused key pauses every group, any other failure counts toward the group's own pause.
func aispamNoteFailure(ctx context.Context, b *gotgbot.Bot, chatID int64, err error) bool {
	tripped := aispamBreakerRecordFailure(chatID)
	if aispamKeyRefused(ctx, b, err) {
		return true
	}
	var httpErr *jev.HTTPError
	if tripped && errors.As(err, &httpErr) && httpErr.Status == http.StatusForbidden &&
		aispamOutageOpen(ctx, aispamOutageForbiddenKey(chatID)) &&
		aispamLatchSet(ctx, aispamForbiddenTold, aispamOutageGroupEvery) {
		aispamTellOwner(ctx, b, "aispam_provider_forbidden", httpErr.Status)
	}
	return tripped
}

// aispamCheckWorked notes a check of the chat that succeeded: its failures are forgotten and the outage of
// a refused key, or of this group's 403s, is over. One that comes back while the checks are paused was sent before the pause began,
// so it says nothing about it and false is returned.
func aispamCheckWorked(ctx context.Context, chatID int64) bool {
	if aispamBreakerPaused(chatID) {
		return false
	}
	aispamBreakerRecordSuccess(chatID)
	aispamLatchTake(ctx, aispamKeyOutage)
	aispamLatchTake(ctx, aispamOutageForbiddenKey(chatID))
	return true
}

// aispamTellOwner sends the owner of the bot the one message about a refusal. It names no group.
func aispamTellOwner(ctx context.Context, b *gotgbot.Bot, key string, status int) {
	owner := config.AppConfig.OwnerId
	if b == nil || owner <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, modLogPostTimeout)
	defer cancel()
	text, _ := i18n.MustNewTranslator(lang.GetUserLanguage(ctx, owner)).
		GetString(key, i18n.TranslationParams{"status": status})
	sent, err := helpers.SendMessageWithErrorHandlingContext(ctx, b, owner, text, &gotgbot.SendMessageOpts{ParseMode: gotgbot.ParseModeHTML})
	if err != nil || sent == nil {
		log.Warnf("[AISpam] the owner of the bot was not told of the refusal: %s", escalationErrClass(err))
	}
}

// aispamOutageStarted tells the group, once per outage, that its checks are paused. A practice says
// nothing in the group itself.
func aispamOutageStarted(ctx context.Context, task aispamTask) {
	if !aispamOutageOpen(ctx, aispamOutageKey(task.chatID)) {
		return
	}
	if aispamOutagePost(ctx, task, "⏸", "log_t_ai_paused", "aispam_outage_log") || task.practice {
		return
	}
	if aispamLatchSet(ctx, aispamOutageGroupKey(task.chatID), aispamOutageGroupEvery) {
		// Its end is told nowhere in the group, so the words promise neither an end nor a post.
		aispamNotifyGroup(task.bot, task.chatID, task.language, "aispam_outage_group")
	}
}

// aispamOutageEnded closes the group's outage after a check that worked and says so in the log channel.
func aispamOutageEnded(ctx context.Context, task aispamTask) {
	if aispamLatchTake(ctx, aispamOutageKey(task.chatID)) {
		aispamOutagePost(ctx, task, "▶️", "log_t_ai_back", "aispam_outage_back")
	}
}

// aispamOutagePost posts to the group's log channel and reports whether there is one for automatic
// actions, whatever became of the post.
func aispamOutagePost(ctx context.Context, task aispamTask, icon, tag, key string) bool {
	channelID, ok := logChannelOf(ctx, task.chatID, logchannels.CategoryAutomated)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, modLogPostTimeout)
	defer cancel()
	view := logViewOf(ctx, task.chatID)
	text := aispamOutageLogPost(view, icon, tag, key).html(view, &task.chat, logNow())
	modLogSend(ctx, task.bot, task.chatID, 0, channelID, text, nil)
	return true
}

func aispamOutageLogPost(v logView, icon, tag, key string) logPost {
	return logPost{Icon: icon, Tag: tag, Body: settingsText(v.Tr, key)}
}

// aispamOutageOpen opens the outage under key and reports whether this call did; a running one is kept
// open for another aispamOutageLife.
func aispamOutageOpen(ctx context.Context, key string) bool {
	if aispamLatchSet(ctx, key, aispamOutageLife) {
		return true
	}
	aispamLatch(ctx, func(ctx context.Context, client *redis.Client) error {
		return client.Expire(ctx, key, aispamOutageLife).Err()
	}, func(now time.Time) {
		aispamOutages.put(key, forwardBlockEntry{expires: now.Add(aispamOutageLife)}, now)
	})
	return false
}

// aispamLatchSet sets a latch for life and reports whether it was not set yet.
func aispamLatchSet(ctx context.Context, key string, life time.Duration) (won bool) {
	aispamLatch(ctx, func(ctx context.Context, client *redis.Client) (err error) {
		won, err = client.SetNX(ctx, key, 1, life).Result()
		return err
	}, func(now time.Time) {
		won = aispamOutages.claim(key, forwardBlockEntry{expires: now.Add(life)}, now)
	})
	return won
}

// aispamLatchTake removes a latch and reports whether it was set, here or in Redis.
func aispamLatchTake(ctx context.Context, key string) bool {
	taken := aispamOutages.take(key, raidNow())
	aispamLatch(ctx, func(ctx context.Context, client *redis.Client) error {
		n, err := client.Del(ctx, key).Result()
		taken = taken || n > 0
		return err
	}, func(time.Time) {})
	return taken
}

// aispamLatch runs shared on Redis, or local when there is none or it fails.
func aispamLatch(ctx context.Context, shared func(context.Context, *redis.Client) error, local func(now time.Time)) {
	if client := modRedisClient(); client != nil {
		ctx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
		defer cancel()
		if shared(ctx, client) == nil {
			return
		}
	}
	local(raidNow())
}
