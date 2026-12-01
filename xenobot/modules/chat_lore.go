package modules

import (
	"context"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
)

// Group lore callbacks (Phase 38). With the owner's Conversations and Message log switches on and the
// admins' Lore switch on, the group's stored lore reaches a conversation reply's and a chime-in's user text
// as untrusted background (chatprompt.UserWithLore), never the static or dynamic system parts. A read that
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
	return lore.Items
}

// The lore gate (Phase 38). Lore is written on a slow cadence, never per message: the message log watcher
// counts each newly logged message of an opted-in chat and one Lua script decides when a run may start.

// chatLoreTask is one lore run the gate let through.
type chatLoreTask struct {
	chatID   int64
	provider string
}

// chatLoreOffer hands a task to the lore lane and reports whether it was queued. It is a no-op until the lane
// is wired; a variable so a test can record the offers.
var chatLoreOffer = func(chatLoreTask) bool { return false }

// chatLoreThreshold is the number of counted messages before a run may start, chatLoreCooldown the quiet
// period after a run and chatLoreDayCap the runs a chat may have on one local day. Variables only for tests.
var (
	chatLoreThreshold int64 = 150
	chatLoreCooldown        = 6 * time.Hour
	chatLoreDayCap    int64 = 3
)

const (
	chatLoreCountTTL = 7 * 24 * time.Hour
	chatLoreDayTTL   = 48 * time.Hour
)

// chatLoreGateScript counts one message and answers 1 only for the one call that may start a run: the count
// is at the threshold, no cooldown runs and the day's cap is open. It resets the counter, starts the cooldown
// and counts the day before any job exists, so a failed job never loops.
// KEYS: count, cooldown, day. ARGV: threshold, cooldown seconds, day cap, count TTL seconds, day TTL seconds.
var chatLoreGateScript = redis.NewScript(`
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
	}, strconv.FormatInt(chatLoreThreshold, 10), int64(chatLoreCooldown.Seconds()), strconv.FormatInt(chatLoreDayCap, 10),
		int64(chatLoreCountTTL.Seconds()), int64(chatLoreDayTTL.Seconds())).Int()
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
