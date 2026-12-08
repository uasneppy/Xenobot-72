package modules

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// A message the group's own moderation removed (a blacklist hit, a lock, an antiflood burst, an AI spam
// verdict, a member requirement) must never feed the ambient room-life memory (Phase 46 review WR-04 and, for
// the two removals that land after the update, WR-01 of the second pass): its text would go to the AI provider
// and could be kept as a note for up to 180 days. Three signals carry that, all decided before the ambient
// capture can send anything to a provider:
//
//   - The watchers that delete a message in the update's own run (blacklists, locks, antiflood) mark the update
//     (markUpdateModerated) before they delete, and the conversation watcher at group 13 reads the mark. They all
//     return ext.ContinueGroups, so the mark is the only thing that tells a later group the message is going.
//   - The member requirements' watcher (group -2) marks the update when it hands the message to an enforcement
//     job in a group whose Delete messages switch is on, because that job can end in a delete of this very
//     message long after the update finished (memberReqStartJob). The message is then not captured at all.
//   - The AI spam filter judges a message after the update finished, so it hands the update a moderationHold
//     (checkAISpam) and the room watcher parks its capture on it (chatMemoryWatchRoom): the verdict releases the
//     capture when it keeps the message or fails (nothing is deleted) and drops it when it deletes the message
//     or is cut off, so a deleted message's text never reaches the provider.
//
// The Redis marker (chatMarkModerated, written by both late removals just before their delete call and read
// by the ambient writer right before its provider call and again right before its write, chatIsModerated, fail
// closed) stays as a second line for a removal nobody could announce earlier.
//
// Stated limits: the AI spam capture waits for the verdict, so the room note of a message that AI spam judges
// comes one provider round trip later; the hold is in process, so a removal decided on another replica is
// covered only by the Redis marker; a message the requirements hand to a job in a group with Delete messages on
// is never captured even when the job then deletes nothing (the safe direction). A message is marked when
// moderation decided to remove it, whether or not the delete call then succeeded.

// updateModeratedKey is the ctx.Data boolean handoff key of a message moderation is removing.
const updateModeratedKey = "chat.moderated"

// updateModerationHoldKey is the ctx.Data handoff key of the moderationHold of a message the AI spam filter has
// accepted for judgement.
const updateModerationHoldKey = "chat.moderation_hold"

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

// moderationHold is the in-process hand-off between the AI spam judge and the ambient capture of one message
// (Phase 46 review WR-01, second pass). The judge settles it exactly once, with Release (the message stays: a
// keep verdict or a failed check, which acts on nothing) or Drop (the verdict deletes it, or the check was cut
// off). The capture parks its offer with Defer: it runs once, right after a Release, never after a Drop, and
// at once when the hold was already released. It blocks nobody and starts no goroutine: the offer runs on the
// goroutine that settles the hold, or on the caller's own. All methods are safe on a nil hold and under
// concurrent use.
type moderationHold struct {
	mu       sync.Mutex
	settled  bool
	released bool
	offer    func()
}

func newModerationHold() *moderationHold { return &moderationHold{} }

// Defer parks the offer until the hold is settled.
func (h *moderationHold) Defer(offer func()) {
	if h == nil || offer == nil {
		return
	}
	h.mu.Lock()
	if !h.settled {
		h.offer = offer
		h.mu.Unlock()
		return
	}
	released := h.released
	h.mu.Unlock()
	if released {
		runModerationOffer(offer)
	}
}

// Release settles the hold as "the message is not being removed" and runs the parked offer, if any.
func (h *moderationHold) Release() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.settled {
		h.mu.Unlock()
		return
	}
	h.settled, h.released = true, true
	offer := h.offer
	h.offer = nil
	h.mu.Unlock()
	runModerationOffer(offer)
}

// Drop settles the hold as "the message is gone or unknown" and discards the parked offer. After a Release it
// does nothing, so the judge can defer it unconditionally.
func (h *moderationHold) Drop() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.settled = true
	h.offer = nil
	h.mu.Unlock()
}

func runModerationOffer(offer func()) {
	if offer == nil {
		return
	}
	defer error_handling.RecoverFromPanic("moderationHoldOffer", "Chat")
	offer()
}

// setUpdateModerationHold records the AI spam hold of the update's message.
func setUpdateModerationHold(ctx *ext.Context, hold *moderationHold) {
	if ctx == nil || hold == nil {
		return
	}
	if ctx.Data == nil {
		ctx.Data = map[string]any{}
	}
	ctx.Data[updateModerationHoldKey] = hold
}

// updateModerationHold returns the AI spam hold of the update's message, or nil when the filter did not accept
// the message for judgement.
func updateModerationHold(ctx *ext.Context) *moderationHold {
	if ctx == nil {
		return nil
	}
	hold, _ := ctx.Data[updateModerationHoldKey].(*moderationHold)
	return hold
}
