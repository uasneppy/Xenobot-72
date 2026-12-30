package modules

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// A message the group's own moderation removed (a blacklist hit, a lock, an antiflood burst, an AI spam
// verdict, a member requirement) must never feed the ambient room-life memory (Phase 46 review WR-04 and, for
// the two removals that land after the update, WR-01 of the second pass): its text would go to the AI provider
// and could be kept as a note for up to 180 days. Three signals carry that, all decided before the ambient
// capture can send anything to a provider:
//
//   - The watchers that delete a message in the update's own run (blacklists, locks, antiflood, blocked forwards) mark the update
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
// The Redis marker (chatMarkModerated, written by every deletion on purpose just before its delete call and
// read by the ambient writer right before its provider call and again right before its write, chatIsModerated,
// fail closed) stays as a second line for a removal nobody could announce earlier. The AI spam filter reads it
// too, before it asks an admin about a message it was not sure about (aispamTaken).
//
// The Message log, and with it the topic summary and long-term recall, follow the same rule (review B14): the
// log watcher at group 14 skips an update whose message a watcher is removing in the update's own run
// (updateRemovedByModeration), and both late removals call chatForgetModerated once the message is gone, because
// the log wrote the message during the update. So does the blacklist deleting an edit, whose earlier text the
// log wrote when the message was new, and so does everything else the bot deletes on purpose (Phase 58). The requirements' job hand-off marks the update as pending only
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

// chatMarkModerated writes the markers of messages the bot is about to delete on purpose, whether or not the
// delete then succeeds. Every such deletion comes through one of modRemove, modDeleteMany, modDeleteForAdmin,
// purgeMsgs, memberReqDeleteMessage and deletionAct (a late edit), which call it; a self-destruct,
// which comes a minute after its message at the earliest, does not. It is best effort and Redis only: without a
// client nothing is written, because no reader of the markers runs without one. A failed write is logged by
// IDs and the error class.
func chatMarkModerated(chatID int64, messageIDs ...int64) {
	client := chatRedisClient()
	if client == nil || chatID == 0 || len(messageIDs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	_, err := client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, id := range messageIDs {
			if id > 0 {
				pipe.Set(ctx, chatModeratedKey(chatID, id), "1", chatModeratedTTL)
			}
		}
		return nil
	})
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] a moderation marker could not be written: %s", chatRedisErrClass(err))
	}
}

// chatForgetModeratedTimeout bounds the clean-up of one removal.
const chatForgetModeratedTimeout = 3 * time.Second

// chatForgetModerated takes messages the bot deleted on purpose out of everything the AI keeps, as /aiforget
// does: a moderation removal that landed after the message's update ended (review B14), an admin's /del or
// /purge, the earlier messages of a flood burst, a self-destruct. Without it their text stays in the Message
// log, feeds the topic summary and is kept as a recall chunk for up to 90 days. The update-time removals need
// none of it for their own message: the log watcher skips an update a watcher is removing.
//
// It writes the 7-day tombstone /aiforget uses first, so a run that already holds a line drops it and a
// redelivered update is not logged again, then deletes the log entries (a run of IDs is one range delete), the
// transcript lines, the summaries that had read one of the messages and the recall chunks that carry one. The
// caller runs it after its delete call, so the Telegram delete never waits on it, and only for messages that are
// gone from the group: what people can still read stays. It is best effort: a failure
// is logged by the chat ID and a count only, and the tombstones still keep the lines out of later runs. It does
// nothing without Redis or a conversation provider, or in a group whose conversations and Message log are known
// to be off; the daily memory is looked at first, by its own rule. authors is who wrote which of the messages, as far as the log knew them.
func chatForgetModerated(chatID int64, messageIDs ...int64) (authors map[int64][]int64) {
	ids := slices.Clone(messageIDs)
	slices.Sort(ids)
	ids = slices.DeleteFunc(slices.Compact(ids), func(id int64) bool { return id <= 0 })
	if chatID == 0 || len(ids) == 0 {
		return nil
	}
	// First: the daily memory outlives the log, and stays without Redis or a provider key.
	chatForgetModeratedDays(chatID, ids)
	client := chatRedisClient()
	if client == nil || !chatAnyProviderConfigured() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatForgetModeratedTimeout)
	defer cancel()
	// Settings that cannot be read go on: the steps below find nothing when nothing was kept.
	settings, settingsErr := chatSettingsLookup(ctx, chatID)
	if settingsErr == nil && !chatGroupAllowed(chatID) {
		// Every switch reads off there, whatever is still kept from before the server's list.
		settings.Enabled, settings.LogEnabled = true, true
	}
	if settingsErr == nil && !settings.LogEnabled && !settings.Enabled {
		return nil
	}
	fields := log.Fields{"chat_id": chatID, "messages": len(ids)}
	if err := chatMarkAIForgotten(ctx, client, chatID, ids...); err != nil {
		log.WithFields(fields).Warnf("[Chat] the tombstones of deleted messages could not be written: %s", chatRedisErrClass(err))
	}
	if _, err := chatHistoryDeleteMessages(ctx, client, chatID, ids...); err != nil {
		log.WithFields(fields).Warnf("[Chat] the transcript lines of deleted messages could not be deleted: %s", chatRedisErrClass(err))
	}
	if settingsErr == nil && !settings.LogEnabled {
		return nil // only the log feeds the summaries and recall
	}
	lowest, topics, authors, err := chatLogTake(ctx, client, chatID, ids)
	switch {
	case err != nil:
		log.WithFields(fields).Warnf("[Chat] the log entries of deleted messages could not be deleted: %s", chatRedisErrClass(err))
	case lowest == 0:
		return nil // never logged: no summary and no recall chunk can hold them
	}
	if err := topicsummary.DeleteReached(ctx, chatID, lowest, topics...); err != nil {
		log.WithFields(fields).Warn("[Chat] the topic summaries of deleted messages could not be deleted")
	}
	if _, err := recall.DeleteByMessages(ctx, chatID, ids...); err != nil {
		log.WithFields(fields).Warn("[Chat] the recall chunks of deleted messages could not be deleted")
	}
	return authors
}

// chatForgetModeratedDays takes the deleted messages out of the daily memory, unless the group's Daily
// memory is known to be off. A group not on the server's list reads every switch off, whatever is kept.
func chatForgetModeratedDays(chatID int64, ids []int64) {
	ctx, cancel := context.WithTimeout(context.Background(), chatDaysReadTimeout)
	defer cancel()
	settings, err := chatSettingsLookup(ctx, chatID)
	if err == nil && !settings.DaysEnabled && chatGroupAllowed(chatID) {
		return
	}
	// The tombstone first: a day being written looks for it after its write.
	if client := chatRedisClient(); client != nil {
		if err := chatMarkAIForgotten(ctx, client, chatID, ids...); err != nil {
			log.WithField("chat_id", chatID).Warnf("[Chat] the tombstones of deleted messages could not be written: %s", chatRedisErrClass(err))
		}
	}
	if _, err := chatDaysForgetMessages(ctx, chatID, ids...); err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "messages": len(ids)}).
			Warn("[Chat] the daily memory of deleted messages could not be deleted")
	}
}

// chatLogTake deletes the messages (sorted IDs) from the group's log and says what the AI may have read of
// them: lowest is the lowest of their IDs that was logged, or may have been because it is older than the log
// reaches, and topics are the topics to look in, none for all of them. lowest is 0 when none was ever logged.
// authors is who wrote which of the logged ones.
func chatLogTake(ctx context.Context, client *redis.Client, chatID int64, ids []int64) (lowest int64, topics []int64, authors map[int64][]int64, err error) {
	takeCtx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	key := chatLogKey(chatID)
	var first *redis.ZSliceCmd
	var held []*redis.StringSliceCmd
	_, err = client.TxPipelined(takeCtx, func(pipe redis.Pipeliner) error {
		first = pipe.ZRangeWithScores(takeCtx, key, 0, 0)
		for from := 0; from < len(ids); {
			to := from
			for to+1 < len(ids) && ids[to+1] == ids[to]+1 {
				to++
			}
			low, high := strconv.FormatInt(ids[from], 10), strconv.FormatInt(ids[to], 10)
			held = append(held, pipe.ZRangeArgs(takeCtx, redis.ZRangeArgs{Key: key, Start: low, Stop: high, ByScore: true}))
			pipe.ZRemRangeByScore(takeCtx, key, low, high)
			from = to + 1
		}
		return nil
	})
	if err != nil {
		return ids[0], nil, nil, err
	}
	authors = map[int64][]int64{}
	for _, run := range held {
		for _, raw := range run.Val() {
			var entry chatLogEntry
			if json.Unmarshal([]byte(raw), &entry) != nil {
				continue
			}
			if lowest == 0 {
				lowest = entry.MessageID
			}
			if !slices.Contains(topics, entry.Thread) {
				topics = append(topics, entry.Thread)
			}
			authors[entry.UserID] = append(authors[entry.UserID], entry.MessageID)
		}
	}
	if oldest := first.Val(); len(oldest) == 0 || int64(oldest[0].Score) > ids[0] {
		return ids[0], nil, authors, nil
	}
	return lowest, topics, authors, nil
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
