package modules

import (
	"context"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"
)

// A message the group's own moderation removed (a blacklist hit, a lock, an antiflood burst, an AI spam
// verdict, a member requirement) must never feed the ambient room-life memory (Phase 46 review WR-04): its text
// would go to the AI provider and could be kept as a note for up to 180 days. Two signals carry that:
//
//   - The watchers that delete a message in the update's own run (blacklists, locks, antiflood) mark the update
//     (markUpdateModerated) before they delete, and the conversation watcher at group 13 reads the mark. They all
//     return ext.ContinueGroups, so the mark is the only thing that tells a later group the message is going.
//   - The deletions that happen after the update has finished (the AI spam verdict, the member requirements'
//     job) write a short-lived Redis marker (chatMarkModerated) before they delete, and the ambient writer reads
//     it right before its provider call and again right before its write (chatIsModerated, fail closed).
//
// A message is marked when moderation decided to remove it, whether or not the delete call then succeeded.
// Stated limit: a verdict that lands after the writer's last check cannot be seen by it.

// updateModeratedKey is the ctx.Data boolean handoff key of a message moderation is removing.
const updateModeratedKey = "chat.moderated"

// chatModeratedTTL is how long a Redis moderation marker lives: far longer than a writer job waits and runs.
const chatModeratedTTL = time.Hour

// markUpdateModerated records on the update that the group's moderation is removing its message.
func markUpdateModerated(ctx *ext.Context) {
	if ctx == nil {
		return
	}
	if ctx.Data == nil {
		ctx.Data = map[string]any{}
	}
	ctx.Data[updateModeratedKey] = true
}

// updateModerated reports whether a watcher marked the update's message as being removed by moderation.
func updateModerated(ctx *ext.Context) bool {
	if ctx == nil {
		return false
	}
	marked, _ := ctx.Data[updateModeratedKey].(bool)
	return marked
}

// chatModeratedKey is the marker of one removed message.
func chatModeratedKey(chatID, messageID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:mod:" + strconv.FormatInt(messageID, 10)
}

// chatMarkModerated writes the marker of a message moderation is removing after its update ended. It is best
// effort and Redis only: without a client nothing is written, because no ambient writer runs without one. A
// failed write is logged by IDs and the error class.
func chatMarkModerated(chatID, messageID int64) {
	client := chatRedisClient()
	if client == nil || chatID == 0 || messageID <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	if err := client.Set(ctx, chatModeratedKey(chatID, messageID), "1", chatModeratedTTL).Err(); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] a moderation marker could not be written: %s", chatRedisErrClass(err))
	}
}

// chatIsModerated reports whether the message carries a moderation marker (a message with no ID cannot carry
// one). It fails closed: no client or a marker that cannot be read counts as moderated, because an unknown
// answer never captures.
func chatIsModerated(ctx context.Context, client *redis.Client, chatID, messageID int64) bool {
	if client == nil || chatID == 0 {
		return true
	}
	if messageID <= 0 {
		return false
	}
	readCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	n, err := client.Exists(readCtx, chatModeratedKey(chatID, messageID)).Result()
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] a moderation marker could not be read: %s", chatRedisErrClass(err))
		return true
	}
	return n > 0
}
