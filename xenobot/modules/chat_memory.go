package modules

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberactivity"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reminder"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatreply"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// Per-member memories (Phase 36). With the group owner's Memories switch on (and conversations on), the
// conversation feature keeps up to 12 short notes about a member, in that group only: after a reply to the
// member's own addressed message, a small writer lane asks the group's provider to update the member's
// notes from that message alone, and the next conversation turn for the same member gets those notes in
// its user text. The notes never reach a brief, a /judge verdict, a reaction or a toy, and are deleted by
// the member's /forgetme and by the owner turning the switch (or conversations) off.
//
// The writer is its own lane, joined to StopChat like the others (chatJobs, chatDraining, chatContext):
// a note cut off at shutdown is simply not written, so there is nothing to resume and no drain is added.
// It makes no Telegram call of any kind, so it can never reply to a command a wrapper has deleted
// (TestCommandRepliesStayInsideTheHandler), and a failure of it is never a provider failure of the group.

const (
	// chatMemoryQueueCapacity is how many writer jobs wait at most; a full queue sheds.
	chatMemoryQueueCapacity = 16
	// chatMemoryWorkerCount is how many notebooks are updated at once on a replica.
	chatMemoryWorkerCount = 1
	// chatMemoryJobTimeout bounds one writer job: one provider call with its retry.
	chatMemoryJobTimeout = 50 * time.Second
	// chatMemoryMinRunes is the shortest message worth a writer call: a short line holds no stable fact.
	chatMemoryMinRunes = 25
	// chatMemoryReadTimeout bounds the read of a member's notes before a reply.
	chatMemoryReadTimeout = 2 * time.Second
	// chatForgetTimeout bounds the deletes of one leaving member's data.
	chatForgetTimeout = 5 * time.Second
	// chatMemoryBudgetFamily is the budget family of the writer (xenobot:chat:mem:b:...).
	chatMemoryBudgetFamily = "mem:b"
	// followupDueHour is the hour of the day, in the group's zone, a follow-up is asked about: the day after
	// the event, in the morning.
	followupDueHour = 10
	// chatMemoryRoomMinRunes is the shortest ambient room message (MEM-03) worth a writer call.
	chatMemoryRoomMinRunes = 30
	// chatMemoryRoomBudgetFamily is the budget family of the ambient room-life writer
	// (xenobot:chat:mem:rm:b:...), apart from the addressed writer's, so ambient chatter can never spend
	// the budget a member's own addressed updates need.
	chatMemoryRoomBudgetFamily = "mem:rm:b"
)

var (
	// chatMemoryCooldown is the least time between two writer calls for one member in one group. A
	// variable only so a test can shorten it.
	chatMemoryCooldown = 15 * time.Minute
	// chatMemoryUserHourlyBudget, chatMemoryChatHourlyBudget and chatMemoryGlobalHourlyBudget are the
	// writer calls one member may cost in one group, one group may cost and the whole bot may spend in one
	// UTC hour. Package variables only so a test can shrink them.
	chatMemoryUserHourlyBudget   int64 = 4
	chatMemoryChatHourlyBudget   int64 = 20
	chatMemoryGlobalHourlyBudget int64 = 200

	// chatMemoryRoomChatCooldown and chatMemoryRoomUserCooldown are the least time between two ambient
	// room-life captures in one group and for one member of it (MEM-03). Both are claimed before the job is
	// queued, so one noisy room cannot fill the writer queue; chatMemoryRoomQueueMax is what keeps many rooms
	// together from starving the addressed updates.
	chatMemoryRoomChatCooldown = 3 * time.Minute
	chatMemoryRoomUserCooldown = 30 * time.Minute
	// chatMemoryRoomQueueMax is how many ambient captures may wait in the writer queue at once on a replica (a
	// quarter of it). The cooldowns above bound one group, not the fleet: with hundreds of active groups on one
	// replica every group can offer a job every 3 minutes into the same single-worker queue, so without this
	// bound ambient captures would fill it and shed the addressed updates and chime-in offers (review WR-03).
	// A variable only so a test can change it.
	chatMemoryRoomQueueMax int64 = chatMemoryQueueCapacity / 4
	// chatMemoryRoomUserHourlyBudget, chatMemoryRoomChatHourlyBudget and chatMemoryRoomGlobalHourlyBudget are
	// the ambient writer calls one member may cost in one group, one group may cost and the whole bot may spend
	// in one UTC hour.
	chatMemoryRoomUserHourlyBudget   int64 = 2
	chatMemoryRoomChatHourlyBudget   int64 = 8
	chatMemoryRoomGlobalHourlyBudget int64 = 100

	chatMemoryQueue chan chatMemoryTask
	// chatMemoryProcess runs one writer job; a variable only so a test can install a gated one, and so a
	// goroutine reaches the job through a variable and not a function that could reply.
	chatMemoryProcess = chatMemoryProcessTask
	// chatMemorySettingsFresh reads the group's switch from the database right before a write, so a switch
	// turned off a moment ago is honoured on every replica. A variable only so a test can swap it.
	chatMemorySettingsFresh = chatConvGetFresh
	// chatMemoryNow is the writer's clock, a variable only so a test can fix the day.
	chatMemoryNow = time.Now
	// chatFollowupAdd stores one follow-up, a variable only so a test can swap it.
	chatFollowupAdd = followup.Add
	// chatFollowupHorizonDays is how many days ahead a follow-up's day may lie. A variable only so a test
	// can change it.
	chatFollowupHorizonDays = 60

	// chatMemoryRoomQueued is how many ambient captures wait in the queue (taken at enqueue, given back when the
	// worker dequeues the job, whatever becomes of it).
	chatMemoryRoomQueued atomic.Int64

	chatMemoryWrittenCount   atomic.Int64
	chatMemoryUnchangedCount atomic.Int64
	chatMemoryFailedCount    atomic.Int64
	chatMemoryShedCount      atomic.Int64
	chatMemoryCappedCount    atomic.Int64

	chatFollowupStoredCount  atomic.Int64
	chatFollowupRefusedCount atomic.Int64
)

// chatMemoryTask is one writer job: the member and group by ID, the provider to ask, the member's own
// message and the bot's reply. It holds no name and no username, and no Telegram client.
type chatMemoryTask struct {
	chatID, userID int64
	messageID      int64
	// joinedIDs are the earlier messages of a turn written in several (chat_intake.go).
	joinedIDs []int64
	threadID  int64
	// sentAt is the source message's Telegram date; a forget marker at or after it stops the job.
	sentAt         int64
	provider       string
	message, reply string
	// roomCapture marks an ambient room-life message (MEM-03): nobody addressed the bot, so the job has no reply
	// and runs under its own budget family, and it re-reads the admins' room-memory switch right before the
	// provider call and again right before the write.
	roomCapture bool
}

// messageIDs is every message the task's text was written in.
func (t chatMemoryTask) messageIDs() []int64 { return append(slices.Clone(t.joinedIDs), t.messageID) }

// chatMemoryStatsSection is the memory part of the developer /stats: numbers only.
func chatMemoryStatsSection() string {
	return fmt.Sprintf(
		"\n    <b>Memories:</b> written %d, unchanged %d, failed %d, shed %d, capped %d",
		chatMemoryWrittenCount.Load(), chatMemoryUnchangedCount.Load(), chatMemoryFailedCount.Load(),
		chatMemoryShedCount.Load(), chatMemoryCappedCount.Load(),
	)
}

func chatMemoryEnsureWorkers() {
	chatMemoryQueue = make(chan chatMemoryTask, chatMemoryQueueCapacity)
	for range chatMemoryWorkerCount {
		go chatMemoryWorker()
	}
}

func chatMemoryWorker() {
	defer error_handling.RecoverFromPanic("chatMemoryWorker", "Chat")
	for task := range chatMemoryQueue {
		if task.roomCapture {
			chatMemoryRoomQueued.Add(-1)
		}
		func() {
			defer chatJobs.finish()
			defer error_handling.RecoverFromPanic("chatMemoryProcess", "Chat")
			if chatContext().Err() != nil {
				chatMemoryShedCount.Add(1)
				return
			}
			chatMemoryProcess(task)
		}()
	}
}

// chatMemoryEnqueue hands a writer job to the lane, shedding it when the process is draining or the
// queue is full, and an ambient capture also when chatMemoryRoomQueueMax ambient captures already wait. A shed
// job loses one update of a notebook and nothing else.
func chatMemoryEnqueue(task chatMemoryTask) bool {
	if task.roomCapture && chatMemoryRoomQueued.Add(1) > chatMemoryRoomQueueMax {
		chatMemoryRoomQueued.Add(-1)
		chatMemoryShedCount.Add(1)
		log.WithFields(log.Fields{"chat_id": task.chatID, "user_id": task.userID}).Debug("[Chat] too many ambient captures wait, capture shed")
		return false
	}
	chatEnsureWorkers()
	chatJobs.start()
	if chatDraining.Load() {
		chatJobs.finish()
		if task.roomCapture {
			chatMemoryRoomQueued.Add(-1)
		}
		chatMemoryShedCount.Add(1)
		return false
	}
	select {
	case chatMemoryQueue <- task:
		return true
	default:
		chatJobs.finish()
		if task.roomCapture {
			chatMemoryRoomQueued.Add(-1)
		}
		chatMemoryShedCount.Add(1)
		log.WithFields(log.Fields{"chat_id": task.chatID, "user_id": task.userID}).Debug("[Chat] memory queue full, update shed")
		return false
	}
}

// chatMemoryCooldownKey is one member's writer cooldown in one group.
func chatMemoryCooldownKey(chatID, userID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:mem:cd:" + strconv.FormatInt(userID, 10)
}

// chatMemoryRoomChatCooldownKey is the ambient capture's cooldown of one group.
func chatMemoryRoomChatCooldownKey(chatID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:mem:rm:cd"
}

// chatMemoryRoomUserCooldownKey is the ambient capture's cooldown of one member in one group.
func chatMemoryRoomUserCooldownKey(chatID, userID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:mem:rm:cd:" + strconv.FormatInt(userID, 10)
}

// chatMemoryRoomCooling reports whether either ambient cooldown is running, so the watcher spends no
// Telegram lookup on a member who cannot be captured now. An unreadable key counts as cooling: unknown never
// captures.
func chatMemoryRoomCooling(client *redis.Client, chatID, userID int64) bool {
	if client == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	n, err := client.Exists(ctx, chatMemoryRoomChatCooldownKey(chatID), chatMemoryRoomUserCooldownKey(chatID, userID)).Result()
	return err != nil || n > 0
}

// chatMemoryRoomRelease gives both ambient cooldowns back; a refused or shed capture costs nobody a quiet period.
func chatMemoryRoomRelease(client *redis.Client, chatID, userID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	_ = client.Del(ctx, chatMemoryRoomChatCooldownKey(chatID), chatMemoryRoomUserCooldownKey(chatID, userID)).Err()
}

// chatMemoryOfferRoom claims both ambient cooldowns and then queues the capture of one ambient room message
// (MEM-03). The caller (the conversation watcher) has judged every gate; the cooldowns come before the queue so a
// noisy room cannot saturate it. A refused claim, a shed job and a failed enqueue leave no cooldown behind.
func chatMemoryOfferRoom(client *redis.Client, task chatMemoryTask) bool {
	if client == nil {
		return false
	}
	task.roomCapture = true
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	if !chatClaimCooldown(ctx, client, chatMemoryRoomChatCooldownKey(task.chatID), chatMemoryRoomChatCooldown) {
		return false
	}
	if !chatClaimCooldown(ctx, client, chatMemoryRoomUserCooldownKey(task.chatID, task.userID), chatMemoryRoomUserCooldown) {
		chatMemoryRoomRelease(client, task.chatID, task.userID)
		return false
	}
	if !chatMemoryEnqueue(task) {
		chatMemoryRoomRelease(client, task.chatID, task.userID)
		return false
	}
	return true
}

// chatMemoryRoomStillOn re-reads, from the database and not the cache, what an ambient capture needs: the
// admins' room-memory switch and a group that is no Staff Group (a failed Staff Group read counts as one). The
// owner's own switches are re-read by chatMemoryOwnerStillOn.
func chatMemoryRoomStillOn(ctx context.Context, chatID int64) bool {
	pres, err := presence.GetFresh(ctx, chatID)
	return err == nil && pres.RoomMemoryEnabled && !presenceIsStaffGroup(chatID)
}

// chatMemoryOwnerStillOn re-reads the owner's switches from the database right before a write: the
// conversation and Memories switches for every capture, and the Message log too for an ambient one.
func chatMemoryOwnerStillOn(ctx context.Context, task chatMemoryTask) bool {
	fresh, err := chatMemorySettingsFresh(ctx, task.chatID)
	if err != nil || !fresh.Enabled || !fresh.MemoriesEnabled {
		return false
	}
	return !task.roomCapture || fresh.LogEnabled
}

// chatMemoriesOn reports whether the group's owner has turned memories on for a group whose
// conversations are on and that is not a Staff Group. An unreadable setting is off.
func chatMemoriesOn(ctx context.Context, chatID int64) bool {
	conv, err := chatSettingsLookup(ctx, chatID)
	if err != nil || !conv.Enabled || !conv.MemoriesEnabled {
		return false
	}
	return !presenceIsStaffGroup(chatID)
}

// chatFollowupsOn reports whether the writer may also extract dated follow-ups: the owner's Memories
// switch is on (chatMemoriesOn) and the group's admins turned Follow-ups on. An unreadable setting is off.
func chatFollowupsOn(ctx context.Context, chatID int64) bool {
	if !chatMemoriesOn(ctx, chatID) {
		return false
	}
	pres, err := presenceSettingsGet(ctx, chatID)
	return err == nil && pres.FollowupsEnabled
}

// chatFollowupDue is when a follow-up for the given day is asked about: the day after, at followupDueHour
// in the group's zone. Go computes it, never the model.
func chatFollowupDue(eventOn time.Time, loc *time.Location) time.Time {
	return time.Date(eventOn.Year(), eventOn.Month(), eventOn.Day()+1, followupDueHour, 0, 0, 0, loc)
}

// chatFollowupStore stores the follow-ups of one writer answer that pass Go's rules: a real day from today
// to today plus chatFollowupHorizonDays in the group's zone, and a phrase the notes filter keeps whole.
// Everything else, and every cap, is counted and logged by IDs only. It writes nothing for an item it
// refuses and never fails the writer job.
func chatFollowupStore(ctx context.Context, task chatMemoryTask, items []chatprompt.FollowupItem, now time.Time, loc *time.Location) {
	fields := log.Fields{"chat_id": task.chatID, "user_id": task.userID}
	local := now.In(loc)
	today := local.Format("2006-01-02")
	last := time.Date(local.Year(), local.Month(), local.Day()+chatFollowupHorizonDays, 0, 0, 0, 0, loc).Format("2006-01-02")
	for _, item := range items {
		day, err := time.ParseInLocation("2006-01-02", item.Date, loc)
		if err != nil || item.Date < today || item.Date > last {
			chatFollowupRefusedCount.Add(1)
			continue
		}
		if kept := chatMemoryAcceptNotes([]string{item.What}); len(kept) != 1 || kept[0] != item.What {
			chatFollowupRefusedCount.Add(1)
			continue
		}
		result, err := chatFollowupAdd(ctx, followup.Entry{
			ChatID: task.chatID, UserID: task.userID, MessageID: task.messageID, ThreadID: task.threadID,
			What: item.What, EventOn: item.Date, DueAt: chatFollowupDue(day, loc),
		})
		switch {
		case err != nil:
			chatFollowupRefusedCount.Add(1)
			log.WithFields(fields).Warn("[Chat] a follow-up could not be stored")
		case result != followup.Added:
			chatFollowupRefusedCount.Add(1)
			log.WithFields(fields).Debugf("[Chat] a follow-up was not stored (result %d)", int(result))
		default:
			chatFollowupStoredCount.Add(1)
		}
	}
}

// chatFilterLexClean returns the subset of items passing lexguard.Check, preserving order and
// returning nil when empty or when every item is blocked.
func chatFilterLexClean(items []string) []string {
	var clean []string
	for _, item := range items {
		if lexguard.Check(item).Blocked {
			continue
		}
		clean = append(clean, item)
	}
	return clean
}

// chatMemoryNotesFor reads the speaker's notes for a reply: fresh, this group only, none on any error.
func chatMemoryNotesFor(ctx context.Context, chatID, userID int64) []string {
	readCtx, cancel := context.WithTimeout(ctx, chatMemoryReadTimeout)
	defer cancel()
	notes, err := membermem.Get(readCtx, chatID, userID)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debug("[Chat] the member notes could not be read")
		return nil
	}
	return chatFilterLexClean(notes)
}

// chatForgetMember deletes everything the conversation feature keeps about one member in one group: the
// member's notes, the member's follow-ups, pending and acting alike (a worker that holds one finds it gone
// at its next check), the member's reminders, birthday and activity row (Phase 47). It runs when the bot sees the member leave or be removed, and nowhere else keeps a
// member's data past the member. A failed delete is logged by IDs and never returned, so it can never block
// the goodbye or any other work of the leave; each delete is tried whatever the other did.
func chatForgetMember(ctx context.Context, chatID, userID int64) {
	chatForgetMemberAt(ctx, chatID, userID, 0)
}

// chatRemindersDeleteMember deletes one member's reminders of one group (Phase 39), pending and acting alike; a
// variable only so a test can make the delete fail.
var chatRemindersDeleteMember = reminder.DeleteMember

// chatBirthdaysDeleteMember deletes one member's stored birthday of one group (Phase 47); a variable only so a
// test can make the delete fail.
var chatBirthdaysDeleteMember = birthdays.Delete

// chatActivityDeleteMember deletes one member's activity row of one group (Phase 47); a variable only so a test
// can make the delete fail.
var chatActivityDeleteMember = memberactivity.DeleteMember

// chatForgetMemberAt is chatForgetMember with the leave's Telegram date (0 when unknown). In a group whose
// memories are on, whose Remind switch is on (P39-19), whose owner's recall switch is on (Phase 50), whose Message
// log is on (the daily memory reads it later, when it is turned on), or whose log
// keeps names or texts, it first writes the member's forget marker, so a message handled late stores nothing in the
// log, a notes writer queued or running across the leave writes nothing back and
// the follow-up, reminder and embed workers drop what the deletes below could not remove. The member's reminders
// of the group are deleted with the notes, the follow-ups and the recall chunks. In a group whose birthday greetings are on it also writes the birthday forget marker (a switch read that
// fails counts as on), so a birthday row the delete below could not remove is never greeted for a date saved before the
// leave; with greetings off a surviving row is caught only by the greeting's live member lookup, which deletes the row of
// a member who is gone.
func chatForgetMemberAt(ctx context.Context, chatID, userID, at int64) {
	// kept is whether the bot had something of the member here, or cannot tell: only then may their name stay
	// among those the daily memory leaves out, or anybody could hide a word from it by joining and leaving.
	kept, newlyForgotten := chatLogHasMember(ctx, chatID, userID), false
	if chatMemoriesOn(ctx, chatID) || chatRemindOn(ctx, chatID) || chatRecallOn(ctx, chatID) ||
		chatMessageLogOn(ctx, chatID) || logKeepsMembers(ctx, chatID) {
		newlyForgotten = !chatInForgotSet(ctx, chatID, userID)
		chatMarkForgotten(ctx, chatID, userID, at)
	}
	if chatBirthdaysOn(ctx, chatID) {
		chatMarkBirthdayForgotten(ctx, chatID, userID, at)
	}
	fields := log.Fields{"chat_id": chatID, "user_id": userID}
	notes, err := membermem.Delete(ctx, chatID, userID)
	if err != nil {
		log.WithFields(fields).Warn("[Chat] the notes of a leaving member could not be deleted")
	}
	kept = kept || notes || err != nil
	if _, err := logForgetMember(ctx, chatID, userID); err != nil {
		log.WithFields(fields).Warn("[Chat] the log's records of a leaving member could not be deleted")
	}
	followups, err := chatFollowupsDeleteMember(ctx, chatID, userID)
	if err != nil {
		log.WithFields(fields).Warn("[Chat] the follow-ups of a leaving member could not be deleted")
	}
	kept = kept || followups > 0 || err != nil
	reminders, err := chatRemindersDeleteMember(ctx, chatID, userID)
	if err != nil {
		log.WithFields(fields).Warn("[Chat] the reminders of a leaving member could not be deleted")
	}
	kept = kept || reminders > 0 || err != nil
	birthday, err := chatBirthdaysDeleteMember(ctx, chatID, userID)
	if err != nil {
		log.WithFields(fields).Warn("[Chat] the birthday of a leaving member could not be deleted")
	}
	kept = kept || birthday || err != nil
	activity, err := chatActivityDeleteMember(ctx, chatID, userID)
	if err != nil {
		log.WithFields(fields).Warn("[Chat] the activity of a leaving member could not be deleted")
	}
	kept = kept || activity || err != nil
	recalled, err := chatRecallDeleteByUser(ctx, chatID, userID)
	if err != nil {
		log.WithFields(fields).Warn("[Chat] the recall chunks of a leaving member could not be deleted")
	}
	kept = kept || recalled > 0 || err != nil
	// Last, on its own time, and whatever the switches say: a moved group keeps its days while Daily memory is off.
	theirs, _, err := chatDaysForget(ctx, chatID, userID, kept, nil)
	if err != nil {
		log.WithFields(fields).Warn("[Chat] the daily memory of a leaving member could not be deleted")
		if err := chatDaysRememberLeft(ctx, chatID, userID); err != nil {
			log.WithFields(fields).Warnf("[Chat] the removal could not be noted for later: %s", chatRedisErrClass(err))
		}
	}
	if newlyForgotten && !kept && theirs == 0 && err == nil {
		chatDropForgotSet(ctx, chatID, userID)
	}
}

// chatLogHasMember reports whether the message log holds a line of the member; an unreadable log counts as yes.
func chatLogHasMember(ctx context.Context, chatID, userID int64) bool {
	ring, err := chatDaysRing(ctx, chatID)
	return err != nil || slices.ContainsFunc(ring, func(e chatLogEntry) bool { return e.UserID == userID })
}

// chatInForgotSet reports whether an earlier forget still keeps the member out; unreadable counts as yes.
func chatInForgotSet(ctx context.Context, chatID, userID int64) bool {
	client := chatRedisClient()
	if client == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	at, err := client.ZScore(ctx, chatForgotSetKey(chatID), strconv.FormatInt(userID, 10)).Result()
	if errors.Is(err, redis.Nil) {
		return false
	}
	return err != nil || at >= float64(time.Now().Add(-chatForgotSetTTL).Unix())
}

// chatDropForgotSet takes back a name the bot had nothing under. The forget marker stays.
func chatDropForgotSet(ctx context.Context, chatID, userID int64) {
	client := chatRedisClient()
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), chatRedisTimeout)
	defer cancel()
	if err := client.ZRem(ctx, chatForgotSetKey(chatID), userID).Err(); err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debugf("[Chat] a leaver could not be taken back: %s", chatRedisErrClass(err))
	}
}

// chatMessageLogOn reports whether the group's owner keeps the Message log, which widens the forget marker of a
// seen leave: a day written later is made from that log. A setting that cannot be read counts as on.
func chatMessageLogOn(ctx context.Context, chatID int64) bool {
	conv, err := chatSettingsLookup(ctx, chatID)
	return err != nil || conv.LogEnabled
}

// chatRemindOn reports whether the group's admins turned Remind on, which widens the forget marker of a seen leave
// (P39-19). A setting that cannot be read counts as on: the marker only ever stops a send.
func chatRemindOn(ctx context.Context, chatID int64) bool {
	settings, err := presenceSettingsGet(ctx, chatID)
	return err != nil || settings.ReactRemind
}

// chatBirthdaysOn reports whether the group's admins turned birthday greetings on, which writes the birthday forget
// marker of a seen leave (Phase 47). A setting that cannot be read counts as on: the marker only ever holds a greeting back.
func chatBirthdaysOn(ctx context.Context, chatID int64) bool {
	settings, err := presenceSettingsGet(ctx, chatID)
	return err != nil || settings.BirthdaysEnabled
}

// chatForgetKey is the forget marker of one member in one group (Phase 38 review CR-01): the unix second at
// which the member was forgotten (/forgetme, or a leave the bot saw).
func chatForgetKey(chatID, userID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:forgot:" + strconv.FormatInt(userID, 10)
}

// chatForgotSetTTL is how long the daily memory keeps a forgotten member's name out of what it writes:
// longer than the message log reaches.
const chatForgotSetTTL = 8 * 24 * time.Hour

// chatForgotSetKey is a sorted set of the IDs of the members forgotten in one group, scored by when. It holds
// no name.
func chatForgotSetKey(chatID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:forgotset"
}

// chatNoteForgotten adds the member to that set beside their forget marker, and drops the expired ones.
func chatNoteForgotten(ctx context.Context, client *redis.Client, chatID, userID, at int64) error {
	setCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	key := chatForgotSetKey(chatID)
	pipe := client.TxPipeline()
	pipe.ZAdd(setCtx, key, redis.Z{Score: float64(max(time.Now().Unix(), at)), Member: userID})
	pipe.ZRemRangeByScore(setCtx, key, "-inf", strconv.FormatInt(time.Now().Add(-chatForgotSetTTL).Unix(), 10))
	pipe.Expire(setCtx, key, chatForgotSetTTL)
	_, err := pipe.Exec(setCtx)
	return err
}

// chatForgetMarkerTTL is how long a forget marker lives: longer than any follow-up row can wait for its
// delivery (the horizon, the days a row stays askable after its event and after a quiet time that held it back,
// and two days of margin), so the follow-up worker still sees the marker when a row the forget could not delete
// comes due.
func chatForgetMarkerTTL() time.Duration {
	return time.Duration(chatFollowupHorizonDays+2*followupOverdueDays+chatQuietMaxDays+2) * 24 * time.Hour
}

// chatMarkForgotten records that the member was forgotten, at the later of now and at (the forget event's
// Telegram date, 0 when unknown). It runs BEFORE the deletes it guards: a writer that writes after the
// deletes then always sees the marker in its check after the write. Without a Redis client nothing is
// written, because no writer and no worker run without one. A failed write is logged by IDs.
func chatMarkForgotten(ctx context.Context, chatID, userID, at int64) {
	if err := chatMarkForgottenStrict(ctx, chatID, userID, at); err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Warnf("[Chat] the forget marker could not be written: %s", chatRedisErrClass(err))
	}
}

// chatMarkForgottenStrict is chatMarkForgotten that returns the write's error (nil when there is no Redis client,
// because nothing then needs the marker), for a caller that must answer honestly when it failed.
func chatMarkForgottenStrict(ctx context.Context, chatID, userID, at int64) error {
	client := chatRedisClient()
	if client == nil {
		return nil
	}
	if err := chatSetForgetMarker(ctx, client, chatForgetKey(chatID, userID), at); err != nil {
		return err
	}
	return chatNoteForgotten(ctx, client, chatID, userID, at)
}

// chatSetForgetMarker writes one forget marker key: the later of now and at, expiring after chatForgetMarkerTTL.
func chatSetForgetMarker(ctx context.Context, client *redis.Client, key string, at int64) error {
	setCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	return client.Set(setCtx, key, max(time.Now().Unix(), at), chatForgetMarkerTTL()).Err()
}

// chatBirthdayForgetKey is the member's birthday forget marker in one group (Phase 47, P47-07): the unix second at which
// a /forgetme or a leave the bot saw asked for the stored birthday to go. It is a key of its own, and not the marker
// above, because the /memories Clear all writes that one and deliberately keeps the birthday: only the birthday greeting
// reads this key, so Clear all can never hold a greeting back, and no other feature's reading of the marker changes.
func chatBirthdayForgetKey(chatID, userID int64) string {
	return chatKeyPrefix + "{" + strconv.FormatInt(chatID, 10) + "}:forgotb:" + strconv.FormatInt(userID, 10)
}

// chatMarkBirthdayForgotten records the birthday forget marker, at the later of now and at, before the deletes it
// guards, so a greeting that listed the member's row before a delete that then failed still gives the claim back. Without
// a Redis client nothing is written (the greeting needs Redis too). A failed write is logged by IDs.
func chatMarkBirthdayForgotten(ctx context.Context, chatID, userID, at int64) {
	client := chatRedisClient()
	if client == nil {
		return
	}
	if err := chatSetForgetMarker(ctx, client, chatBirthdayForgetKey(chatID, userID), at); err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Warnf("[Chat] the birthday forget marker could not be written: %s", chatRedisErrClass(err))
	}
}

// chatBirthdayHeldBack reports whether the birthday greeting must skip the member: a birthday forget marker at or after
// the moment the date was saved (setUnix; 0 for a row an older build wrote, which yields to any marker). It fails closed
// like chatIsForgotten: no Redis client, no chat or member, or a marker that cannot be read all hold the greeting back.
func chatBirthdayHeldBack(ctx context.Context, client *redis.Client, chatID, userID, setUnix int64) bool {
	if client == nil || chatID == 0 || userID == 0 {
		return true
	}
	getCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	at, err := client.Get(getCtx, chatBirthdayForgetKey(chatID, userID)).Int64()
	if errors.Is(err, redis.Nil) {
		return false
	}
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debugf("[Chat] the birthday forget marker could not be read: %s", chatRedisErrClass(err))
		return true
	}
	return at > 0 && (setUnix <= 0 || at >= setUnix)
}

// chatForgetMemberStrict is what a member's own explicit request to delete everything kept about them in one group
// runs (the /memories Clear all): the forget marker first, so a writer queued or running across the request writes
// nothing back, then the notes, the follow-ups and the reminders, each tried whatever the others did. It returns
// the joined errors of the marker write and the three deletes, nil only when all of them succeeded, so the caller
// never reports "deleted" for data that is still stored. It logs nothing: the errors may carry driver text.
func chatForgetMemberStrict(ctx context.Context, chatID, userID, at int64) error {
	markErr := chatMarkForgottenStrict(ctx, chatID, userID, at)
	_, notesErr := membermem.Delete(ctx, chatID, userID)
	_, followupErr := chatFollowupsDeleteMember(ctx, chatID, userID)
	_, remindErr := chatRemindersDeleteMember(ctx, chatID, userID)
	return errors.Join(markErr, notesErr, followupErr, remindErr)
}

// chatForgottenAt returns the member's forget marker, 0 when there is none, or the read error.
func chatForgottenAt(ctx context.Context, client *redis.Client, chatID, userID int64) (int64, error) {
	getCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	at, err := client.Get(getCtx, chatForgetKey(chatID, userID)).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return at, err
}

// chatIsForgotten reports whether the member was forgotten (a /forgetme or a leave the bot saw) at or after
// the source message's Telegram date sentAt; with no date (sentAt <= 0) any marker counts. It fails closed:
// no Redis client, no chat or member, or a marker that cannot be read all count as forgotten, because an
// unknown answer never reads or writes a member's notes.
func chatIsForgotten(ctx context.Context, client *redis.Client, chatID, userID, sentAt int64) bool {
	if client == nil || chatID == 0 || userID == 0 {
		return true
	}
	at, err := chatForgottenAt(ctx, client, chatID, userID)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debugf("[Chat] the forget marker could not be read: %s", chatRedisErrClass(err))
		return true
	}
	return at > 0 && (sentAt <= 0 || at >= sentAt)
}

// chatMemoryForgotten reports whether the member was forgotten at or after the task's source message. A
// marker that cannot be read counts as forgotten: an unknown answer never writes.
func chatMemoryForgotten(ctx context.Context, client *redis.Client, task chatMemoryTask) bool {
	return chatIsForgotten(ctx, client, task.chatID, task.userID, task.sentAt)
}

// chatMemoryUndoIfForgotten runs after the writer wrote. When the member was forgotten at or after the
// task's source message (a /forgetme or a leave that landed between the check before the write and the
// write), it deletes the member's notes and follow-ups of the group again, so nothing written from a message
// sent before the forget survives. Only a marker it read deletes: a read error deletes nothing, because the
// check before the write passed. It runs on a context a cancelled job cannot cut short and reports whether it
// deleted.
func chatMemoryUndoIfForgotten(ctx context.Context, client *redis.Client, task chatMemoryTask) bool {
	record, cancel := context.WithTimeout(context.WithoutCancel(ctx), chatForgetTimeout)
	defer cancel()
	at, err := chatForgottenAt(record, client, task.chatID, task.userID)
	if err != nil || at == 0 || at < task.sentAt {
		return false
	}
	fields := log.Fields{"chat_id": task.chatID, "user_id": task.userID}
	if _, err := membermem.Delete(record, task.chatID, task.userID); err != nil {
		log.WithFields(fields).Warn("[Chat] notes written across a forget could not be deleted")
	}
	if _, err := chatFollowupsDeleteMember(record, task.chatID, task.userID); err != nil {
		log.WithFields(fields).Warn("[Chat] follow-ups written across a forget could not be deleted")
	}
	chatMemoryShedCount.Add(1)
	log.WithFields(fields).Debug("[Chat] the member was forgotten during the update; what it wrote was deleted")
	return true
}

// chatMemoryOfferHook is how chatProcessJob offers a finished exchange to the writer lane. It is set in
// init because chatProcessJob is the value of chatProcess, which the lane's own enqueue path (through
// chatEnsureWorkers and chatWorker) reads: a direct call would be an initialization cycle.
var chatMemoryOfferHook func(job chatJob, reply string)

func init() { chatMemoryOfferHook = chatMemoryOffer }

// chatMemoryOffer queues the update of the speaker's notebook after a reply was sent and recorded. A
// message with no text of its own, one too short to hold a stable fact, or a turn with a forwarded text, whose
// facts are somebody else's, is not offered.
func chatMemoryOffer(job chatJob, reply string) {
	if !job.hasText || job.forwarded || utf8.RuneCountInString(strings.TrimSpace(job.turn.Text)) < chatMemoryMinRunes {
		return
	}
	chatMemoryEnqueue(chatMemoryTask{
		chatID: job.chatID, userID: job.userID, messageID: job.messageID, joinedIDs: job.joinedIDs, threadID: job.threadID, sentAt: job.sentAt,
		provider: job.provider, message: job.turn.Text, reply: reply,
	})
}

var (
	chatMemoryDigits = regexp.MustCompile(`\d`)
	// chatMemoryLinkMarkers are the fragments that mark a link whatever chatSanitizeText made of it (MEM-03):
	// a scheme, a www host and a Telegram link are never a note, in any letter case.
	chatMemoryLinkMarkers = []string{"http://", "https://", "www.", "t.me/", "tg://"}
)

// chatMemoryHasLink reports whether a note carries a link marker.
func chatMemoryHasLink(note string) bool {
	lower := strings.ToLower(note)
	for _, marker := range chatMemoryLinkMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// chatMemoryAcceptNotes is the module's last filter over the writer's list, after the strict parse:
// a note that holds a link (a scheme, www., t.me/), an @handle or email address, angle brackets or a long
// number (a phone number, an ID, a card) is dropped, whatever the model made of the instruction not to keep
// them. It never edits a note: a note that needs editing is not kept.
func chatMemoryAcceptNotes(notes []string) []string {
	kept := make([]string, 0, len(notes))
	for _, note := range notes {
		if chatMemoryAcceptsNote(note, len(chatMemoryDigits.FindAllString(note, -1))) {
			kept = append(kept, note)
		}
	}
	return membermem.Normalize(kept)
}

// chatMemoryMaxDigits is how many digits of a note may belong to a number; seven may be a phone number.
const chatMemoryMaxDigits = 6

// chatMemoryAcceptsNote is the filter for one note; digits is how many of its digits count toward a long number.
func chatMemoryAcceptsNote(note string, digits int) bool {
	cleaned := membermem.Clean(note)
	return cleaned != "" && cleaned == note && !chatreply.HasLink(cleaned) && !strings.ContainsAny(cleaned, "@<>") &&
		!chatMemoryHasLink(cleaned) && digits <= chatMemoryMaxDigits && !lexguard.Check(cleaned).Blocked
}

// chatMemoryAdmit runs the cheap guards of a writer job, in order, before any provider call: Redis, the provider
// and the owner's switches, for an ambient capture the admins' room switch read fresh and the moderation marker
// of its message (a message the group's moderation removed is never captured), the forget marker, the
// /aiforget tombstone of its message (chatAIForgot), the breaker, the cooldown (an ambient capture claimed
// its own before it was queued) and the hourly budgets. Every refusal is counted and leaves the stored notes
// as they were.
func chatMemoryAdmit(ctx context.Context, client *redis.Client, task chatMemoryTask) bool {
	if client == nil || !chatProviderConfigured(task.provider) || !chatMemoriesOn(ctx, task.chatID) {
		chatMemoryShedCount.Add(1)
		return false
	}
	if task.roomCapture && (!chatMemoryRoomStillOn(ctx, task.chatID) || !chatMemoryOwnerStillOn(ctx, task) ||
		chatIsModerated(ctx, client, task.chatID, task.messageID)) {
		chatMemoryShedCount.Add(1)
		return false
	}
	if chatMemoryForgotten(ctx, client, task) || chatAIForgotAny(ctx, client, task.chatID, task.messageIDs()) ||
		chatBreaker(task.provider).isPaused(task.chatID, raidNow()) {
		chatMemoryShedCount.Add(1)
		return false
	}
	family, user, group, global := chatMemoryBudgetFamily, chatMemoryUserHourlyBudget, chatMemoryChatHourlyBudget, chatMemoryGlobalHourlyBudget
	if task.roomCapture {
		family, user, group, global = chatMemoryRoomBudgetFamily, chatMemoryRoomUserHourlyBudget, chatMemoryRoomChatHourlyBudget, chatMemoryRoomGlobalHourlyBudget
	} else if !chatClaimCooldown(ctx, client, chatMemoryCooldownKey(task.chatID, task.userID), chatMemoryCooldown) {
		chatMemoryShedCount.Add(1)
		return false
	}
	switch chatReserveWith(client, task.chatID, task.userID, family, user, group, global) {
	case chatBudgetCapped:
		chatMemoryCappedCount.Add(1)
		return false
	case chatBudgetFault:
		chatMemoryShedCount.Add(1)
		return false
	}
	return true
}

// chatMemoryWritable is the last check before a write: the member was not forgotten, and the task's message
// not removed with /aiforget, while the provider thought, and the owner's switches (and for an ambient
// capture the admins' room switch) are still on in the database and, for an ambient capture, moderation has
// not removed its message meanwhile. A false answer is counted as shed.
func chatMemoryWritable(ctx context.Context, client *redis.Client, task chatMemoryTask) bool {
	if chatMemoryForgotten(ctx, client, task) || chatAIForgotAny(ctx, client, task.chatID, task.messageIDs()) ||
		!chatMemoryOwnerStillOn(ctx, task) ||
		(task.roomCapture && (!chatMemoryRoomStillOn(ctx, task.chatID) || chatIsModerated(ctx, client, task.chatID, task.messageID))) {
		chatMemoryShedCount.Add(1)
		return false
	}
	return true
}

// chatMemoryProcessTask updates one member's notebook: the cheap guards first (no provider call before
// all of them hold), then one provider call through the shared helper, then one write. Every refusal and
// every failure leaves the stored notes as they were; none of them is a provider failure of the group.
func chatMemoryProcessTask(task chatMemoryTask) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatMemoryJobTimeout)
	defer cancel()
	fields := log.Fields{"chat_id": task.chatID, "user_id": task.userID}

	client := chatRedisClient()
	if !chatMemoryAdmit(ctx, client, task) {
		return
	}

	existing, err := membermem.Get(ctx, task.chatID, task.userID)
	if err != nil {
		// Unknown notes are never overwritten: a write from a list the writer could not see would lose them.
		chatMemoryShedCount.Add(1)
		log.WithFields(fields).Debug("[Chat] the member notes could not be read for an update")
		return
	}
	withFollowups := chatFollowupsOn(ctx, task.chatID)
	loc := chatClock(ctx, task.chatID)
	now := chatMemoryNow()
	request := chatRequest{
		Static:    chatprompt.MemoryStatic(),
		Dynamic:   "Today's date: " + now.In(loc).Format("2006-01-02") + ".",
		User:      chatprompt.MemoryUser(chatFilterLexClean(existing), task.message, task.reply),
		MaxTokens: chatprompt.MemoryMaxTokens,
	}
	if withFollowups {
		request.Static = chatprompt.MemoryStaticWithFollowups()
		request.Dynamic = "Today's date: " + now.In(loc).Format("2006-01-02 (Monday)") + "."
		request.MaxTokens = chatprompt.MemoryFollowupMaxTokens
	}
	answer, err := chatConverse(ctx, root, chatCall{Lane: aiusage.LaneMemory, ChatID: task.chatID}, task.provider, request)
	if err != nil {
		if root.Err() != nil || ctx.Err() != nil {
			chatMemoryShedCount.Add(1)
			return
		}
		chatMemoryFailedCount.Add(1)
		log.WithFields(fields).Debugf("[Chat] the memory update failed: %s", chatErrorClass(err))
		return
	}
	if answer.Outcome == chatRefused {
		chatMemoryUnchangedCount.Add(1)
		return
	}
	var (
		parsed []string
		items  []chatprompt.FollowupItem
		ok     bool
	)
	if withFollowups {
		parsed, items, ok = chatprompt.ParseMemoryJSONWithFollowups(answer.Text)
	} else {
		parsed, ok = chatprompt.ParseMemoryJSON(answer.Text)
	}
	if !ok {
		chatMemoryFailedCount.Add(1)
		log.WithFields(fields).Debug("[Chat] the memory update was not a notes object")
		return
	}
	notes := chatMemoryKeepPinned(existing, chatMemoryAcceptNotes(parsed))
	unchanged := slices.Equal(notes, existing)
	if unchanged {
		// An answer that confirms the stored notes still shows the member is active: keep them from ageing out.
		if err := membermem.Touch(ctx, task.chatID, task.userID); err != nil {
			log.WithFields(fields).Debug("[Chat] the member notes could not be touched")
		}
		if !withFollowups || len(items) == 0 {
			chatMemoryUnchangedCount.Add(1)
			return
		}
	}
	// The owner (or the admins, for an ambient capture) may have turned the feature off, or the member
	// forgotten, while the provider was thinking: read it all again now, and write nothing when it is off.
	if !chatMemoryWritable(ctx, client, task) {
		return
	}
	if unchanged {
		chatMemoryUnchangedCount.Add(1)
		chatFollowupStoreFresh(ctx, task, items, now, loc)
		chatMemoryUndoIfForgotten(ctx, client, task)
		return
	}
	// The write is compare-and-swap against the list this run read: a /forgetme (or any other change) that
	// landed while the provider was thinking leaves the notes as they now are, so a forgotten note is never
	// brought back by a run that read it before the delete.
	applied, err := membermem.ReplaceIf(ctx, task.chatID, task.userID, existing, notes)
	if err != nil {
		chatMemoryFailedCount.Add(1)
		log.WithFields(fields).Warn("[Chat] the member notes could not be written")
		return
	}
	if !applied {
		chatMemoryShedCount.Add(1)
		log.WithFields(fields).Debug("[Chat] the member notes changed during the update; nothing was written")
		return
	}
	chatMemoryWrittenCount.Add(1)
	if withFollowups {
		chatFollowupStoreFresh(ctx, task, items, now, loc)
	}
	chatMemoryUndoIfForgotten(ctx, client, task)
}

// chatFollowupStoreFresh stores the follow-ups after one more fresh read of the admins' Follow-ups switch,
// so a switch turned off while the provider was thinking is honoured. The owner's switch was read fresh by
// the caller.
func chatFollowupStoreFresh(ctx context.Context, task chatMemoryTask, items []chatprompt.FollowupItem, now time.Time, loc *time.Location) {
	if len(items) == 0 {
		return
	}
	if pres, err := presence.GetFresh(ctx, task.chatID); err != nil || !pres.FollowupsEnabled {
		chatFollowupRefusedCount.Add(int64(len(items)))
		return
	}
	chatFollowupStore(ctx, task, items, now, loc)
}
