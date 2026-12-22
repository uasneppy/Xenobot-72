package modules

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// One message is punished once, and an edit is judged like a new message. The claim
// (modClaimPunish) is per item, a message or a whole album (raidAIItemKey), so the forward
// blocklist and the blacklist, a new message and its edits, and every replica share it.

// modStateTTL is how long a claim and a judged view are remembered, longer than
// deletionDropAge, after which an edit is ignored.
const modStateTTL = 48 * time.Hour

// modRedisClient returns the Redis client, a variable only so a test can take it away.
var modRedisClient = func() *redis.Client { return cache.GetRedisClient() }

func modDoneKey(chatID int64, item string) string {
	return "xenobot:mod:done:{" + strconv.FormatInt(chatID, 10) + "}:" + item
}

func modViewKey(chatID, msgID int64) string {
	return "xenobot:mod:view:{" + strconv.FormatInt(chatID, 10) + "}:" + strconv.FormatInt(msgID, 10)
}

// modClaimPunish takes the one punishment of item and reports whether this caller holds it.
// Without Redis or on a Redis error a new message is punished as before and an edit is not.
// release gives back a claim this call wrote, for a punishment that did not happen; it does
// nothing otherwise.
func modClaimPunish(chatID int64, item string, edited bool) (won bool, release func()) {
	keep := func() {}
	rdb := modRedisClient()
	if rdb == nil {
		return !edited, keep
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	key := modDoneKey(chatID, item)
	won, err := rdb.SetNX(ctx, key, 1, modStateTTL).Result()
	switch {
	case err != nil:
		return !edited, keep
	case !won:
		return false, keep
	}
	return true, func() {
		ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
		defer cancel()
		rdb.Del(ctx, key)
	}
}

// Who claimed an item's removal in modReportClaim.
const (
	modClaimRepeat = "repeat"
	modClaimAI     = "ai"
)

// modReportClaim notes who told of the removal of an item that the AI filter and the repeat rule may
// both delete, so one message gives one notice; the first to claim keeps it. Without an answer the
// claim is allowed.
func modReportClaim(chatID int64, item, by string) bool {
	rdb := modRedisClient()
	if rdb == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	first, err := rdb.SetNX(ctx, modToldKey(chatID, item), by, modStateTTL).Result()
	return err != nil || first
}

// modReportedBy says who claimed the item's removal, "" for nobody or without an answer.
func modReportedBy(chatID int64, item string) string {
	rdb := modRedisClient()
	if rdb == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	return rdb.Get(ctx, modToldKey(chatID, item)).Val()
}

// modReportDrop gives back a claim for a removal that did not happen.
func modReportDrop(chatID int64, item string) {
	rdb := modRedisClient()
	if rdb == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	rdb.Del(ctx, modToldKey(chatID, item))
}

func modToldKey(chatID int64, item string) string {
	return "xenobot:mod:told:{" + strconv.FormatInt(chatID, 10) + "}:" + item
}

// modRefused reports that Telegram answered a punishment with a refusal (any 4xx, a 429
// included), so nothing happened. A timeout or a 5xx is an unknown answer, not a refusal.
func modRefused(err error) bool {
	var tgErr *gotgbot.TelegramError
	return errors.As(err, &tgErr) && tgErr.Code >= 400 && tgErr.Code < 500
}

// modViewSeen stores hash as the judged view of the message and reports whether the same hash
// was already stored. Without Redis or on a Redis error it is not.
func modViewSeen(chatID, msgID int64, hash string) bool {
	rdb := modRedisClient()
	if rdb == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	previous, err := rdb.SetArgs(ctx, modViewKey(chatID, msgID), hash, redis.SetArgs{Get: true, TTL: modStateTTL}).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return false
	}
	return previous == hash
}

// modViewForget drops the judged view, so the next edit is judged again.
func modViewForget(chatID, msgID int64) {
	rdb := modRedisClient()
	if rdb == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	rdb.Del(ctx, modViewKey(chatID, msgID))
}

func modPictureKey(chatID, msgID int64) string {
	return "xenobot:mod:pic:{" + strconv.FormatInt(chatID, 10) + "}:" + strconv.FormatInt(msgID, 10)
}

// modPictureRemember notes the picture the image check last judged for the message.
func modPictureRemember(chatID, msgID int64, uniqueID string) {
	rdb := modRedisClient()
	if rdb == nil || uniqueID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	rdb.Set(ctx, modPictureKey(chatID, msgID), uniqueID, modStateTTL)
}

// modPictureJudged reports whether uniqueID is the picture last judged for the message. Without
// Redis or on a Redis error it is not.
func modPictureJudged(chatID, msgID int64, uniqueID string) bool {
	rdb := modRedisClient()
	if rdb == nil || uniqueID == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	judged, err := rdb.Get(ctx, modPictureKey(chatID, msgID)).Result()
	return err == nil && judged == uniqueID
}

// modIsEdit reports whether the update is an edited message.
func modIsEdit(ctx *ext.Context) bool {
	return ctx != nil && ctx.Update != nil && ctx.EditedMessage != nil
}

// modStaleEdit reports an edit of a message older than Telegram lets the bot delete, which no
// watcher acts on.
func modStaleEdit(ctx *ext.Context) bool {
	return modIsEdit(ctx) && deletionNow().Sub(time.Unix(ctx.EffectiveMessage.Date, 0)) > deletionDropAge
}
