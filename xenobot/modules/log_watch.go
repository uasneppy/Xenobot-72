package modules

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"
)

// The log watchers see every update before the handlers that may end it (the lockdown guard at -7,
// the greetings at 0), never change it, make no call in the handler and post to the log channel in
// the background.
const logWatchGroup = -11

// logWatchers are the handlers of that group; each file of the module adds its own from init. Every
// one returns ext.ContinueGroups on every path.
var logWatchers []ext.Handler

var logEventsModule = moduleStruct{moduleName: "LogEvents"}

// LoadLogEvents registers the log watchers.
func LoadLogEvents(dispatcher *ext.Dispatcher) {
	for _, h := range logWatchers {
		dispatcher.AddHandlerToGroup(h, logWatchGroup)
	}
}

func init() {
	RegisterLegacyModule(logEventsModule.moduleName, 1, LoadLogEvents)
}

// logGroupChat reports whether chat is one the watchers log.
func logGroupChat(chat gotgbot.Chat) bool {
	return chat.Type == "group" || chat.Type == "supergroup"
}

// logLater runs run in the background when chat has a channel for category, so a watcher that has to
// ask something first does not make the update wait. It counts in raidPosts like every post; with no
// place left (logSlotTake) it counts the event for the summary instead.
func logLater(chat gotgbot.Chat, category, kind string, run func(context.Context)) {
	logLaterOnce(chat, category, kind, nil, run)
}

// logLaterOnce is logLater for an event two updates tell: when neither fits, first lets one of them be
// counted. It is asked only then.
func logLaterOnce(
	chat gotgbot.Chat, category, kind string, first func(context.Context) bool, run func(context.Context),
) {
	slot := logSlotTakeFor(chat.Id, kind)
	if slot == nil {
		if first == nil || first(context.Background()) {
			logCountSkipped(chat.Id, category, kind)
		}
		return
	}
	logGoSlot(slot, func(ctx context.Context) {
		if _, ok := logChannelOf(ctx, chat.Id, category); ok {
			run(ctx)
		}
	})
}

// logClaimTTL is how long a second delivery of one update, or its copy on another replica, is
// ignored.
const logClaimTTL = time.Minute

var logClaims struct {
	sync.Mutex
	until map[string]time.Time
}

// logClaim reports whether this is the first call for (what, chat, user, date) within logClaimTTL.
// date is the update's own, so a member who really leaves and comes back is not taken for a
// redelivery. It does not touch claimRecentJoinProcessing, which decides the welcome and the captcha.
func logClaim(ctx context.Context, what string, chatID, userID, date int64) bool {
	return logClaimFor(ctx, what, chatID, userID, date, logClaimTTL)
}

// logClaimFor is logClaim kept for ttl.
func logClaimFor(ctx context.Context, what string, chatID, userID, date int64, ttl time.Duration) bool {
	key := "xenobot:log:" + what + ":{" + strconv.FormatInt(chatID, 10) + "}:" + strconv.FormatInt(userID, 10) +
		":" + strconv.FormatInt(date, 10)
	if client := modLogRedis(); client != nil {
		ctx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
		defer cancel()
		ok, err := client.SetNX(ctx, key, 1, ttl).Result()
		if err == nil {
			return ok
		}
		log.Debugf("[LogChannel] the %s claim of chat %d failed: %s", what, chatID, escalationErrClass(err))
	}
	logClaims.Lock()
	defer logClaims.Unlock()
	now := logNow()
	if until, ok := logClaims.until[key]; ok && now.Before(until) {
		return false
	}
	if logClaims.until == nil {
		logClaims.until = map[string]time.Time{}
	}
	if len(logClaims.until) >= logLocalChatsMax {
		for k, until := range logClaims.until {
			if !now.Before(until) {
				delete(logClaims.until, k)
			}
		}
		if len(logClaims.until) >= logLocalChatsMax {
			clear(logClaims.until)
		}
	}
	logClaims.until[key] = now.Add(ttl)
	return true
}
