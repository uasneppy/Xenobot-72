package modules

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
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
// The Message log, and with it the topic summary and long-term recall, follow the same rule (review B14): the
// log watcher at group 14 skips an update whose message a watcher is removing in the update's own run
// (updateRemovedByModeration), and both late removals call chatForgetModerated after their delete call, because
// the log wrote the message during the update. So does the blacklist deleting an edit, whose earlier text the
// log wrote when the message was new. The requirements' job hand-off marks the update as pending only
// (markUpdateModerationPending), so the log still records a message whose job then deletes nothing.
//
// Stated limits: the AI spam capture waits for the verdict, so the room note of a message that AI spam judges
// comes one provider round trip later; the hold is in process, so a removal decided on another replica is
// covered only by the Redis marker; a message the requirements hand to a job in a group with Delete messages on
// is never captured even when the job then deletes nothing (the safe direction). A message is marked when
// moderation decided to remove it, whether or not the delete call then succeeded.

// updateModeratedKey is the ctx.Data boolean handoff key of a message moderation is removing.
const updateModeratedKey = "chat.moderated"

// updateModerationHoldKey is the ctx.Data handoff key of the moderationHolds of a message the AI spam filter or
// the picture check has accepted for judgement.
const updateModerationHoldKey = "chat.moderation_hold"

// chatModeratedTTL is how long a Redis moderation marker lives: far longer than a writer job waits and runs.
const chatModeratedTTL = time.Hour

// updateModerationPendingKey is the ctx.Data boolean handoff key that sits beside updateModeratedKey while the
// mark only says the message may be removed later (markUpdateModerationPending).
const updateModerationPendingKey = "chat.moderated_pending"

// markUpdateModerated records on the update that the group's moderation is removing its message.
func markUpdateModerated(ctx *ext.Context) {
	if ctx == nil {
		return
	}
	if ctx.Data == nil {
		ctx.Data = map[string]any{}
	}
	ctx.Data[updateModeratedKey] = true
	// The removal is decided now, whatever an earlier hand-off left open.
	delete(ctx.Data, updateModerationPendingKey)
	noteUpdateTaken(ctx)
}

// updateTakenKey is the ctx.Data key of the flag updateTakenFlag hands out.
const updateTakenKey = "chat.moderated_flag"

// updateTakenFlag is for a judge that answers after the update, when ctx.Data is no longer its to read: the
// flag says that a rule removed the update's message or tried to, now or later in the same update.
func updateTakenFlag(ctx *ext.Context) *atomic.Bool {
	if flag, ok := ctx.Data[updateTakenKey].(*atomic.Bool); ok {
		return flag
	}
	flag := new(atomic.Bool)
	unclean, _ := ctx.Data[updateUncleanKey].(bool)
	flag.Store(unclean || updateRemovedByModeration(ctx))
	newcomerMemo(ctx, updateTakenKey, flag)
	return flag
}

func noteUpdateTaken(ctx *ext.Context) {
	if flag, ok := ctx.Data[updateTakenKey].(*atomic.Bool); ok {
		flag.Store(true)
	}
}

// markUpdateModerationPending marks the update for a removal that is only possible: the member requirements'
// job hand-off, whose job may delete the message long after the update and most often deletes nothing. Every
// reader of updateModerated sees the mark as before. The Message log alone tells the two apart
// (updateRemovedByModeration): it still records such a message, because the group's briefs would otherwise lose
// the first message of every member the job only looks up, and chatForgetModerated takes it out again when the
// job does delete it. A mark a watcher already decided is left as it is.
func markUpdateModerationPending(ctx *ext.Context) {
	if ctx == nil {
		return
	}
	if ctx.Data == nil {
		ctx.Data = map[string]any{}
	}
	if marked, _ := ctx.Data[updateModeratedKey].(bool); marked {
		return
	}
	ctx.Data[updateModeratedKey] = true
	ctx.Data[updateModerationPendingKey] = true
}

// updateModerated reports whether a watcher marked the update's message as being removed by moderation.
func updateModerated(ctx *ext.Context) bool {
	if ctx == nil {
		return false
	}
	marked, _ := ctx.Data[updateModeratedKey].(bool)
	return marked
}

// updateRemovedByModeration reports whether a watcher is removing the update's message in the update's own run
// (a blacklist, a lock, antiflood), as opposed to a hand-off that may remove it later.
func updateRemovedByModeration(ctx *ext.Context) bool {
	if !updateModerated(ctx) {
		return false
	}
	pending, _ := ctx.Data[updateModerationPendingKey].(bool)
	return !pending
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

// chatForgetModeratedTimeout bounds the clean-up of one late removal.
const chatForgetModeratedTimeout = 3 * time.Second

// chatForgetModerated takes a message that moderation removed after its update ended out of the conversation's
// stores (review B14). The log watcher wrote it during the update, long before the verdict, so without this its
// text would stay in the Message log, feed the topic summary and be embedded and kept as a recall chunk for up
// to 90 days. The update-time removals need none of it: the log watcher skips an update a watcher is removing.
//
// It writes the 7-day tombstone /aiforget uses first, so a summary or embed run that already holds the line
// drops it and a redelivered update is not logged again, then deletes the log entry and the recall chunks that
// carry the message. Both late removals, and the blacklist deleting an edit, call it after their delete call,
// so the Telegram delete never waits on it. It is best effort: a failure is logged by IDs only and the tombstone still keeps the line out of later
// runs. It does nothing without Redis or a conversation provider, or when the group's Message log is known to
// be off. A topic summary a finished run already wrote is not rewritten, and the conversation transcript is
// not touched.
func chatForgetModerated(chatID, messageID int64) {
	client := chatRedisClient()
	if client == nil || chatID == 0 || messageID <= 0 || !chatAnyProviderConfigured() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatForgetModeratedTimeout)
	defer cancel()
	// A setting that cannot be read goes on: the steps below find nothing when nothing was logged.
	if settings, err := chatSettingsLookup(ctx, chatID); err == nil && !settings.LogEnabled {
		return
	}
	fields := log.Fields{"chat_id": chatID, "message_id": messageID}
	if err := chatMarkAIForgotten(ctx, client, chatID, messageID); err != nil {
		log.WithFields(fields).Warnf("[Chat] the tombstone of a moderated message could not be written: %s", chatRedisErrClass(err))
	}
	entry, logged, readErr := chatLogEntryAt(ctx, client, chatID, messageID)
	if readErr != nil {
		log.WithFields(fields).Debugf("[Chat] the log entry of a moderated message could not be read: %s", chatRedisErrClass(readErr))
	}
	removed, delErr := chatLogDeleteMessageFor(ctx, client, chatID, messageID)
	if delErr != nil {
		log.WithFields(fields).Warnf("[Chat] the log entry of a moderated message could not be deleted: %s", chatRedisErrClass(delErr))
	}
	if readErr == nil && delErr == nil && !logged && !removed {
		// Never logged: no summary input and no recall chunk can hold it.
		return
	}
	// recall.DeleteByMessage reads every chunk of the chat, so it runs only when the topic's newest stored chunk
	// reaches the message or that cannot be told. A chunk stored after this read is undone by the embed
	// worker's own marker check, which now finds the tombstone.
	if logged {
		if lastID, err := recall.NewestLastID(ctx, chatID, entry.Thread); err == nil && lastID < messageID {
			return
		}
	}
	if _, err := chatRecallDeleteByMessage(ctx, chatID, messageID); err != nil {
		log.WithFields(fields).Warn("[Chat] the recall chunks of a moderated message could not be deleted")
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

// Defer parks the offer until the hold is settled. Several offers (the room memory, the newcomer
// count) run in the order they were parked.
func (h *moderationHold) Defer(offer func()) {
	if h == nil || offer == nil {
		return
	}
	h.mu.Lock()
	if !h.settled {
		if earlier := h.offer; earlier != nil {
			later := offer
			offer = func() {
				runModerationOffer(earlier)
				runModerationOffer(later)
			}
		}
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

// setUpdateModerationHold records the hold of one judge of the update's message (the AI spam filter, the
// picture check): a message may have both.
func setUpdateModerationHold(ctx *ext.Context, hold *moderationHold) {
	if ctx == nil || hold == nil {
		return
	}
	if ctx.Data == nil {
		ctx.Data = map[string]any{}
	}
	ctx.Data[updateModerationHoldKey] = append(updateModerationHolds(ctx), hold)
}

// updateModerationHolds returns the holds of the update's message, none when no judge accepted it.
func updateModerationHolds(ctx *ext.Context) []*moderationHold {
	if ctx == nil {
		return nil
	}
	holds, _ := ctx.Data[updateModerationHoldKey].([]*moderationHold)
	return holds
}

// deferModerated runs offer once every judge of the update's message has released it, never when one of
// them does not, and at once when none holds it.
func deferModerated(ctx *ext.Context, offer func()) {
	for _, hold := range updateModerationHolds(ctx) {
		held, next := hold, offer
		offer = func() { held.Defer(next) }
	}
	offer()
}
