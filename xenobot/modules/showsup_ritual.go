package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// Timezone rituals (Phase 39, SHOW-03, P39-13 to P39-17; extended Phase 45, RIT-01, RIT-02). With a ritual
// switched on, the group gets at most one short morning line (configurable 5..12, default 09:00) and one night
// line (configurable 18..23, default 22:00) in its own zone, plus an optional Weekly Facility Digest, posted
// quietly to RitualThreadID (or General chat). The Shows Up loop looks at groups once a minute and hands due
// tasks to the shared ritual lane under StopChat.

const (
	// chatRitualQueueCapacity is how many ritual jobs wait at most; a full queue skips the group until the next tick.
	chatRitualQueueCapacity = 64
	// chatRitualWorkerCount is how many ritual lines are prepared at once on a replica.
	chatRitualWorkerCount = 2
	// chatRitualBudgetFamily is the budget family of the lane (xenobot:chat:rit:b:...).
	chatRitualBudgetFamily = "rit:b"
	// chatRitualLane names the lane in the provider call's log line.
	chatRitualLane = aiusage.LaneRitual
	// chatDigestKind and chatDigestLane identify Weekly Facility Digest jobs inside the ritual lane.
	chatDigestKind = "digest"
	chatDigestLane = aiusage.LaneDigest
	// showsUpDigestMaxLines and showsUpDigestMaxChars bound Weekly Facility Digest log excerpts.
	showsUpDigestMaxLines = 60
	showsUpDigestMaxChars = 4000
	showsUpDigestLookback = 7 * 24 * time.Hour
)

var (
	// showsUpRitualMorningHour and showsUpRitualNightHour are the default local hours the two rituals start at, and
	// showsUpRitualWindow how long after the slot a ritual may still be sent.
	showsUpRitualMorningHour = 9
	showsUpRitualNightHour   = 22
	showsUpRitualWindow      = 15 * time.Minute
	// showsUpRitualClaimTTL is how long a day's claim and try count live (longer than any local day), and
	// showsUpRitualMaxTries how many times a day a ritual is tried before the day is given up.
	showsUpRitualClaimTTL = 36 * time.Hour
	showsUpRitualMaxTries = 3
	// showsUpRitualSeenWithin is how recent a member's message must be, showsUpRitualSeenTTL how long the note of the
	// newest one lives and showsUpRitualLastTTL how long the time of the last ritual line is kept.
	showsUpRitualSeenWithin = 24 * time.Hour
	showsUpRitualSeenTTL    = 36 * time.Hour
	showsUpRitualLastTTL    = 72 * time.Hour
	// showsUpDigestMinMessages is the minimum weekly log activity needed to post a Weekly Facility Digest.
	showsUpDigestMinMessages = 20
	// showsUpRitualPage is how many groups one tick lists.
	showsUpRitualPage = 500
	// chatRitualChatHourlyBudget is the ritual calls one group may cost in one UTC hour
	// and chatRitualGlobalHourlyBudget those of the whole bot.
	chatRitualChatHourlyBudget   int64 = 2
	chatRitualGlobalHourlyBudget int64 = 300
	// showsUpRitualOwner, showsUpRitualSwitch, and showsUpRitualClearThread read/heal settings fresh;
	// variables so tests can inject errors or observe self-healing.
	showsUpRitualOwner       = chatConvGetFresh
	showsUpRitualSwitch      = presence.GetFresh
	showsUpRitualClearThread = presence.SetRitualThreadID

	chatRitualQueue chan chatRitualTask
	// chatRitualProcess runs one ritual job; a variable so the goroutine reaches the send only through it.
	chatRitualProcess = chatRitualProcessTask

	// showsUpRitualMu guards the listing cursor and the set of rituals queued on this replica.
	showsUpRitualMu     sync.Mutex
	showsUpRitualCursor = presence.RitualCursorStart
	showsUpRitualQueued = map[string]struct{}{}

	// The ritual counters (P39-23), in memory per replica: a line sent; a look at a due group that was silent; a ritual
	// not handed or not tried (a Staff Group, a lockdown, a switch off, a full queue, a shutdown, the day's tries used
	// up); and a try that failed (a paused breaker, a budget, a provider error or refusal, an empty line, a send).
	showsUpRitualSentCount    atomic.Int64
	showsUpRitualSilentCount  atomic.Int64
	showsUpRitualSkippedCount atomic.Int64
	showsUpRitualFailedCount  atomic.Int64
)

// chatRitualTask is one ritual or Weekly Facility Digest job handed to the ritual lane.
type chatRitualTask struct {
	bot           *gotgbot.Bot
	chatID        int64
	kind          string
	day           string
	threadID      int64
	morningHour   int
	nightHour     int
	isDigest      bool
	isoYear       int
	isoWeek       int
	digestWeekday int
	digestHour    int
	// birthdayHour is the group's birthday greeting hour, read only by the community greeting kinds (Phase 47).
	birthdayHour int
	// threadFromSettings is true when threadID was read from the group's stored ritual topic (the birthday and
	// milestone jobs), so a topic found gone may heal that stored topic; a welcome-back's threadID is the member's own
	// topic and never heals it.
	threadFromSettings bool
	// userID, messageID and member name the returning member and the message a welcome-back replies to; read only by the
	// welcome-back kind (Phase 47). The member's names live in memory on the task and are never stored or logged.
	userID    int64
	messageID int64
	member    gotgbot.User
}

func (t chatRitualTask) key() string {
	return strconv.FormatInt(t.chatID, 10) + ":" + t.kind + ":" + t.day
}

func showsUpSeenKey(chatID int64) string { return presenceChatTag(chatID) + "seen" }

func showsUpRitualLastKey(chatID int64) string { return presenceChatTag(chatID) + "rit:last" }

func showsUpRitualClaimKey(chatID int64, kind, day string) string {
	return presenceChatTag(chatID) + "rit:" + kind + ":" + day
}

func showsUpRitualTryKey(chatID int64, kind, day string) string {
	return presenceChatTag(chatID) + "rit:try:" + kind + ":" + day
}

// showsUpRitualOffset is the group's stable minute offset in 0..29 (the chat ID modulo 30), which spreads the groups
// over the first half hour of a slot.
func showsUpRitualOffset(chatID int64) int {
	return int(((chatID % 30) + 30) % 30)
}

func showsUpRitualNormalizeHours(morningHour, nightHour int) (int, int) {
	if !presence.ValidRitualMorningHour(morningHour) {
		morningHour = showsUpRitualMorningHour
	}
	if !presence.ValidRitualNightHour(nightHour) {
		nightHour = showsUpRitualNightHour
	}
	return morningHour, nightHour
}

// showsUpRitualSlot is the start of the kind's ritual on the local day of local using configured hours,
// and false when that wall-clock time does not exist in the zone that day (spring-forward gap).
func showsUpRitualSlot(local time.Time, kind string, chatID int64, morningHour, nightHour int) (time.Time, bool) {
	mHour, nHour := showsUpRitualNormalizeHours(morningHour, nightHour)
	hour := mHour
	if kind == chatprompt.RitualNight {
		hour = nHour
	}
	minute := showsUpRitualOffset(chatID)
	slot := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, local.Location())
	return slot, slot.Hour() == hour && slot.Minute() == minute
}

// showsUpRitualDue reports whether now is inside the default kind's window in loc.
func showsUpRitualDue(now time.Time, loc *time.Location, kind string, chatID int64) (string, bool) {
	return showsUpRitualDueAt(now, loc, kind, chatID, showsUpRitualMorningHour, showsUpRitualNightHour)
}

// showsUpRitualDueAt reports whether now is inside the kind's configured window in loc, and the group's day (yyyymmdd).
func showsUpRitualDueAt(now time.Time, loc *time.Location, kind string, chatID int64, morningHour, nightHour int) (string, bool) {
	local := now.In(loc)
	slot, exists := showsUpRitualSlot(local, kind, chatID, morningHour, nightHour)
	if !exists || local.Before(slot) || !local.Before(slot.Add(showsUpRitualWindow)) {
		return "", false
	}
	return local.Format("20060102"), true
}

// showsUpDigestDue reports whether now is inside the group's Weekly Facility Digest window in loc,
// returning its ISO year and ISO week when due.
func showsUpDigestDue(now time.Time, loc *time.Location, chatID int64, weekday, hour int) (int, int, bool) {
	if !presence.ValidDigestWeekday(weekday) {
		weekday = presence.DefaultDigestWeekday
	}
	if !presence.IsValidDigestHour(hour) {
		hour = presence.DefaultDigestHour
	}
	local := now.In(loc)
	if int(local.Weekday()) != weekday {
		return 0, 0, false
	}
	minute := showsUpRitualOffset(chatID)
	slot := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc)
	if slot.Hour() != hour || slot.Minute() != minute {
		return 0, 0, false
	}
	if local.Before(slot) || !local.Before(slot.Add(showsUpRitualWindow)) {
		return 0, 0, false
	}
	isoYear, isoWeek := local.ISOWeek()
	return isoYear, isoWeek, true
}

// showsUpNoteSeen notes the newest member message of the group for the silent-group check: one SET of the unix time,
// kept showsUpRitualSeenTTL. Best effort.
func showsUpNoteSeen(ctx context.Context, client *redis.Client, chatID int64) {
	if client == nil {
		return
	}
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	if err := client.Set(rCtx, showsUpSeenKey(chatID), showsUpNow().Unix(), showsUpRitualSeenTTL).Err(); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Presence] a member's message could not be noted for the rituals: %s", chatRedisErrClass(err))
	}
}

// showsUpSeenWatch is the last step of the conversation watcher (P39-16): it reads the group's presence settings only
// through the update's memo (presenceSettingsPeek, never a read of its own) and writes one SET only when a ritual is
// on, so a group with rituals off costs no read and no Redis call.
func showsUpSeenWatch(ctx *ext.Context, chatID int64) {
	settings, ok := presenceSettingsPeek(ctx)
	if !ok || (!settings.RitualMorning && !settings.RitualNight) {
		return
	}
	showsUpNoteSeen(context.Background(), chatRedisClient(), chatID)
}

// showsUpRitualHeard reports whether a member's message was seen in the last showsUpRitualSeenWithin and after the last
// ritual line (P39-16). A read that fails counts as silent.
func showsUpRitualHeard(ctx context.Context, client *redis.Client, chatID int64, now time.Time) bool {
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	values, err := client.MGet(rCtx, showsUpSeenKey(chatID), showsUpRitualLastKey(chatID)).Result()
	if err != nil || len(values) != 2 {
		return false
	}
	unix := func(v any) int64 {
		text, _ := v.(string)
		n, _ := strconv.ParseInt(text, 10, 64)
		return n
	}
	seen, last := unix(values[0]), unix(values[1])
	return seen > 0 && now.Unix()-seen <= int64(showsUpRitualSeenWithin.Seconds()) && seen > last
}

// runShowsUpRitualCycle is the ritual part of a tick (P39-17, extended Phase 45): it lists the next page of groups
// with a ritual or weekly digest on and hands each due item to the ritual lane. It returns how many it handed.
func runShowsUpRitualCycle(ctx context.Context, b *gotgbot.Bot) int {
	if ctx.Err() != nil || chatDraining.Load() || !chatAnyProviderConfigured() {
		return 0
	}
	client := chatRedisClient()
	if client == nil {
		return 0
	}
	now, handed := showsUpNow(), 0
	for _, group := range showsUpRitualNextPage(ctx) {
		if ctx.Err() != nil {
			break
		}
		for _, kind := range showsUpRitualKinds(group) {
			if showsUpRitualOffer(ctx, b, client, group, kind, now) {
				handed++
			}
		}
		if group.WeeklyDigest && showsUpDigestOffer(ctx, b, client, group, now) {
			handed++
		}
	}
	return handed
}

// showsUpRitualKinds is the rituals a listed group has on.
func showsUpRitualKinds(group presence.RitualChat) []string {
	kinds := make([]string, 0, 2)
	if group.Morning {
		kinds = append(kinds, chatprompt.RitualMorning)
	}
	if group.Night {
		kinds = append(kinds, chatprompt.RitualNight)
	}
	return kinds
}

// showsUpRitualNextPage reads the groups with a ritual on after the cursor and moves it; a short page starts the next
// tick from the beginning again, and an empty tail page after a full page wraps in the same tick. A read that fails lists nothing.
func showsUpRitualNextPage(ctx context.Context) []presence.RitualChat {
	return showsUpNextPage(ctx, &showsUpRitualCursor, showsUpRitualPage, presence.ListRitualChats,
		func(group presence.RitualChat) int64 { return group.ChatID },
		"[Presence] the groups with a ritual on could not be listed")
}

// showsUpNextPage is the one cursor walk of the Shows Up loop's group listings (the rituals and the birthdays): it reads
// one page of at most size groups after *cursor, held under showsUpRitualMu, and moves the cursor to the last group listed
// or back to presence.RitualCursorStart on a short page. An empty page after a non-start cursor wraps to the start in the
// same call. A read that fails lists nothing, resets the cursor only on the wrap and logs failure at debug level.
func showsUpNextPage[T any](ctx context.Context, cursor *int64, size int,
	list func(context.Context, int64, int) ([]T, error), chatIDOf func(T) int64, failure string) []T {
	showsUpRitualMu.Lock()
	after := *cursor
	showsUpRitualMu.Unlock()
	readCtx, cancel := context.WithTimeout(ctx, showsUpRecordTimeout)
	defer cancel()
	groups, err := list(readCtx, after, size)
	if err != nil {
		log.Debug(failure)
		return nil
	}
	if len(groups) == 0 && after != presence.RitualCursorStart {
		groups, err = list(readCtx, presence.RitualCursorStart, size)
		if err != nil {
			showsUpRitualMu.Lock()
			*cursor = presence.RitualCursorStart
			showsUpRitualMu.Unlock()
			log.Debug(failure)
			return nil
		}
	}
	showsUpRitualMu.Lock()
	if len(groups) < size {
		*cursor = presence.RitualCursorStart
	} else {
		*cursor = chatIDOf(groups[len(groups)-1])
	}
	showsUpRitualMu.Unlock()
	return groups
}

// showsUpRitualOffer hands one ritual of a group to the lane, checked in the design's order before any claim (P39-17):
// the local time inside the configured window, the day's claim not taken, the ritual not already queued on this replica,
// the group heard from, no Staff Group and no lockdown. A ritual skipped here takes no claim and counts no try.
func showsUpRitualOffer(ctx context.Context, b *gotgbot.Bot, client *redis.Client, group presence.RitualChat, kind string, now time.Time) bool {
	day, due := showsUpRitualDueAt(now, chatClock(ctx, group.ChatID), kind, group.ChatID, group.MorningHour, group.NightHour)
	if !due || showsUpRitualClaimed(ctx, client, group.ChatID, kind, day) {
		return false
	}
	task := chatRitualTask{
		bot:         b,
		chatID:      group.ChatID,
		kind:        kind,
		day:         day,
		threadID:    group.ThreadID,
		morningHour: group.MorningHour,
		nightHour:   group.NightHour,
	}
	if !showsUpRitualQueue(task.key()) {
		return false
	}
	switch {
	case !showsUpRitualHeard(ctx, client, group.ChatID, now):
		showsUpCount(&showsUpRitualSilentCount, "ritual", "silent")
	case presenceIsStaffGroup(group.ChatID) || presenceHushed(group.ChatID):
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
	case chatRitualEnqueue(task):
		return true
	}
	showsUpRitualUnqueue(task.key())
	return false
}

// showsUpDigestOffer hands one Weekly Facility Digest of a group to the ritual lane when its weekly
// slot is due, the ISO week has not been delivered yet, and the group is not Staff or locked down.
func showsUpDigestOffer(ctx context.Context, b *gotgbot.Bot, client *redis.Client, group presence.RitualChat, now time.Time) bool {
	isoYear, isoWeek, due := showsUpDigestDue(now, chatClock(ctx, group.ChatID), group.ChatID, group.DigestWeekday, group.DigestHour)
	if !due || showsUpDigestDone(ctx, client, group.ChatID, isoYear, isoWeek) {
		return false
	}
	weekTag := fmt.Sprintf("%d-W%d", isoYear, isoWeek)
	if showsUpRitualClaimed(ctx, client, group.ChatID, chatDigestKind, weekTag) {
		return false
	}
	task := chatRitualTask{
		bot:           b,
		chatID:        group.ChatID,
		kind:          chatDigestKind,
		day:           weekTag,
		threadID:      group.ThreadID,
		isDigest:      true,
		isoYear:       isoYear,
		isoWeek:       isoWeek,
		digestWeekday: group.DigestWeekday,
		digestHour:    group.DigestHour,
	}
	if !showsUpRitualQueue(task.key()) {
		return false
	}
	if presenceIsStaffGroup(group.ChatID) || presenceHushed(group.ChatID) {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		showsUpRitualUnqueue(task.key())
		return false
	}
	if chatRitualEnqueue(task) {
		return true
	}
	showsUpRitualUnqueue(task.key())
	return false
}

// showsUpDigestDone reports whether the ISO-week digest key is already set (or unreadable, failing closed).
func showsUpDigestDone(ctx context.Context, client *redis.Client, chatID int64, isoYear, isoWeek int) bool {
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	n, err := client.Exists(rCtx, presenceDigestDoneKey(chatID, isoYear, isoWeek)).Result()
	return err != nil || n > 0
}

// showsUpRitualClaimed reports whether the day's claim of the ritual is taken; a read that fails counts as taken.
func showsUpRitualClaimed(ctx context.Context, client *redis.Client, chatID int64, kind, day string) bool {
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	n, err := client.Exists(rCtx, showsUpRitualClaimKey(chatID, kind, day)).Result()
	return err != nil || n > 0
}

// showsUpRitualQueue marks a ritual as queued on this replica and reports whether it was not already.
func showsUpRitualQueue(key string) bool {
	showsUpRitualMu.Lock()
	defer showsUpRitualMu.Unlock()
	if _, ok := showsUpRitualQueued[key]; ok {
		return false
	}
	showsUpRitualQueued[key] = struct{}{}
	return true
}

// showsUpRitualUnqueue forgets a queued ritual: the job ended, or it was never queued.
func showsUpRitualUnqueue(key string) {
	showsUpRitualMu.Lock()
	defer showsUpRitualMu.Unlock()
	delete(showsUpRitualQueued, key)
}

func chatRitualEnsureWorkers() {
	chatRitualQueue = make(chan chatRitualTask, chatRitualQueueCapacity)
	for range chatRitualWorkerCount {
		go chatRitualWorker()
	}
}

func chatRitualWorker() {
	defer error_handling.RecoverFromPanic("chatRitualWorker", "Chat")
	for task := range chatRitualQueue {
		func() {
			defer chatJobs.finish()
			defer showsUpRitualUnqueue(task.key())
			defer error_handling.RecoverFromPanic("chatRitualProcess", "Chat")
			if chatContext().Err() != nil {
				showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
				return
			}
			chatRitualProcess(task)
		}()
	}
}

// chatRitualEnqueue hands a ritual job to the lane, skipping it when the process is draining or the queue is full.
func chatRitualEnqueue(task chatRitualTask) bool {
	chatEnsureWorkers()
	chatJobs.start()
	if chatDraining.Load() {
		chatJobs.finish()
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return false
	}
	select {
	case chatRitualQueue <- task:
		return true
	default:
		chatJobs.finish()
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		log.WithField("chat_id", task.chatID).Debug("[Chat] ritual queue full, the group waits for the next tick")
		return false
	}
}

// showsUpRitualEnd is how a ritual job ended.
type showsUpRitualEnd int

const (
	// showsUpRitualLost: the claim was taken by another replica or an earlier job; nothing is written.
	showsUpRitualLost showsUpRitualEnd = iota
	// showsUpRitualGiveBack: nothing was sent and the ritual may be tried again inside the window.
	showsUpRitualGiveBack
	// showsUpRitualKeep: the claim stays (a line sent, an unknown send outcome, the day's tries used up).
	showsUpRitualKeep
)

// The two reasons of a send after which the line is, or may be, in the group.
const (
	showsUpRitualSentWhy    = "sent"
	showsUpRitualUnknownWhy = "send outcome unknown"
)

// chatRitualProcessTask runs one ritual (P39-17) or Weekly Facility Digest (RIT-02).
func chatRitualProcessTask(task chatRitualTask) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatJobTimeout)
	defer cancel()
	client := chatRedisClient()
	if client == nil {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return
	}
	end, why := chatRitualRun(ctx, root, client, task)
	fields := log.Fields{"chat_id": task.chatID}
	if end == showsUpRitualGiveBack {
		record, cancelRecord := showsUpRecordContext(ctx)
		defer cancelRecord()
		if err := client.Del(record, showsUpRitualClaimKey(task.chatID, task.kind, task.day)).Err(); err != nil {
			log.WithFields(fields).Debugf("[Chat] the ritual claim could not be given back: %s", chatRedisErrClass(err))
		}
	}
	log.WithFields(fields).Debugf("[Chat] %s ritual: %s", task.kind, why)
}

// chatRitualRun is the ritual job's steps; it reports how the claim ends and why, and counts the outcome.
func chatRitualRun(ctx, root context.Context, client *redis.Client, task chatRitualTask) (showsUpRitualEnd, string) {
	if chatCommunityKind(task.kind) {
		return chatCommunityRun(ctx, root, client, task)
	}
	if task.isDigest || task.kind == chatDigestKind {
		return chatRitualDigestRun(ctx, root, client, task)
	}
	day, due := showsUpRitualDueAt(showsUpNow(), chatClock(ctx, task.chatID), task.kind, task.chatID, task.morningHour, task.nightHour)
	if !due || day != task.day {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualLost, "outside window"
	}
	if !showsUpTake(ctx, client, showsUpRitualClaimKey(task.chatID, task.kind, task.day), showsUpRitualClaimTTL) {
		return showsUpRitualLost, "claimed elsewhere"
	}
	conv, settings, why := chatRitualAllowed(ctx, client, &task)
	if why == "silent" {
		showsUpCount(&showsUpRitualSilentCount, "ritual", "silent")
		return showsUpRitualGiveBack, why
	}
	if why != "" {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualGiveBack, why
	}
	if end, failWhy := chatRitualPreflight(ctx, client, task, conv.Provider); failWhy != "" {
		return end, failWhy
	}
	memory := showsUpDayOf(ctx, client, task, conv, settings)
	end, why := chatRitualWrite(ctx, root, client, task, conv, chatRitualRequest(ctx, task, conv, settings, memory), &memory)
	memory.settle(ctx, why)
	return end, why
}

// chatRitualWarnProvider is the one warning of a try whose provider call failed, so a ritual or digest
// that never arrives shows without debug logging. It holds the kind and the error class only, and a day's
// tries are bounded by showsUpRitualMaxTries.
func chatRitualWarnProvider(task chatRitualTask, err error) {
	log.WithField("chat_id", task.chatID).Warnf("[Chat] %s ritual: the provider call failed: %s", task.kind, chatErrorClass(err))
}

// chatRitualWrite asks the provider for the line and sends it.
func chatRitualWrite(ctx, root context.Context, client *redis.Client, task chatRitualTask, conv chatconv.Settings,
	req chatRequest, day *showsUpDay,
) (showsUpRitualEnd, string) {
	answer, err := chatConverse(ctx, root, chatCall{Lane: chatRitualLane, ChatID: task.chatID}, conv.Provider, req)
	if err != nil {
		if root.Err() != nil || errors.Is(err, context.Canceled) {
			showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
			return showsUpRitualGiveBack, "shutdown"
		}
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		chatRitualWarnProvider(task, err)
		return showsUpRitualGiveBack, "provider error " + chatErrorClass(err)
	}
	text := ""
	if answer.Outcome != chatRefused {
		text = chatFilterReplyMax(answer.Text, chatprompt.RitualMaxRunes)
	}
	if text == "" {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "no line"
	}
	guarded, end, why := chatRitualGuardLine(ctx, root, chatRitualLane, task, conv.Provider, req, text, chatprompt.RitualMaxRunes)
	if why != "" {
		return end, why
	}
	// A removal between the offer and the send still counts.
	if day.point.ID != 0 {
		if stands, _ := day.stands(ctx); !stands {
			showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
			return showsUpRitualGiveBack, "point taken back"
		}
	}
	return chatRitualSend(ctx, root, client, task, guarded, day)
}

func chatRitualPreflight(ctx context.Context, client *redis.Client, task chatRitualTask, provider string) (showsUpRitualEnd, string) {
	if tries, err := showsUpRitualCountTry(ctx, client, task); err != nil {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "try count failed"
	} else if tries > int64(showsUpRitualMaxTries) {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualKeep, "the day's tries are used up"
	}
	if chatBreaker(provider).isPaused(task.chatID, raidNow()) {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "provider paused"
	}
	if chatReserveChat(client, task.chatID, chatRitualBudgetFamily,
		chatRitualChatHourlyBudget, chatRitualGlobalHourlyBudget) != chatBudgetReserved {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "budget"
	}
	return showsUpRitualKeep, ""
}

func chatRitualGuardLine(ctx, root context.Context, lane string, task chatRitualTask, provider string, req chatRequest, text string, maxRunes int) (string, showsUpRitualEnd, string) {
	guarded, _, status := chatGuardEnforce(ctx, root, chatGuardSpec[string]{
		Lane:     lane,
		ChatID:   task.chatID,
		Provider: provider,
		Req:      req,
		Initial:  text,
		Texts:    []string{text},
		Parse: chatGuardParsePlain(func(a chatAnswer) string {
			return chatFilterReplyMax(a.Text, maxRunes)
		}),
	})
	switch status {
	case chatGuardShutdown:
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return "", showsUpRitualGiveBack, "shutdown"
	case chatGuardDropped:
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return "", showsUpRitualKeep, "lexical guard"
	}
	return guarded, showsUpRitualKeep, ""
}

// chatRitualAllowed runs the job's own checks after the claim: no Staff Group and no lockdown (both fail closed), the
// owner's Conversations on with a configured provider and the admins' switch of the kind on (both read fresh), and the
// group heard from. It refreshes task.threadID from settings.
func chatRitualAllowed(ctx context.Context, client *redis.Client, task *chatRitualTask) (chatconv.Settings, presence.Settings, string) {
	if presenceIsStaffGroup(task.chatID) {
		return chatconv.Settings{}, presence.Settings{}, "staff group"
	}
	if presenceHushed(task.chatID) {
		return chatconv.Settings{}, presence.Settings{}, "quiet or lockdown"
	}
	conv, err := showsUpRitualOwner(ctx, task.chatID)
	if err != nil || !conv.Enabled || !chatProviderConfigured(conv.Provider) {
		return chatconv.Settings{}, presence.Settings{}, "conversations off or unreadable"
	}
	settings, err := showsUpRitualSwitch(ctx, task.chatID)
	on := settings.RitualMorning
	if task.kind == chatprompt.RitualNight {
		on = settings.RitualNight
	}
	if err != nil || !on {
		return chatconv.Settings{}, presence.Settings{}, "switch off or unreadable"
	}
	task.threadID = settings.RitualThreadID
	if !showsUpRitualHeard(ctx, client, task.chatID, showsUpNow()) {
		return chatconv.Settings{}, presence.Settings{}, "silent"
	}
	return conv, settings, ""
}

// chatRitualDigestRun executes one Weekly Facility Digest job inside the ritual lane under StopChat.
func chatRitualDigestRun(ctx, root context.Context, client *redis.Client, task chatRitualTask) (showsUpRitualEnd, string) {
	isoYear, isoWeek, due := showsUpDigestDue(showsUpNow(), chatClock(ctx, task.chatID), task.chatID, task.digestWeekday, task.digestHour)
	if !due || isoYear != task.isoYear || isoWeek != task.isoWeek {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualLost, "outside window"
	}
	if showsUpDigestDone(ctx, client, task.chatID, isoYear, isoWeek) {
		return showsUpRitualLost, "already sent this week"
	}
	if !showsUpTake(ctx, client, showsUpRitualClaimKey(task.chatID, task.kind, task.day), showsUpRitualClaimTTL) {
		return showsUpRitualLost, "claimed elsewhere"
	}
	conv, settings, why := chatDigestAllowed(ctx, &task)
	if why != "" {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualGiveBack, why
	}
	logLines, active, err := showsUpDigestLogLines(ctx, client, task.chatID, showsUpNow())
	if err != nil {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "log unreadable"
	}
	if !active || len(logLines) == 0 {
		showsUpCount(&showsUpRitualSilentCount, "ritual", "silent")
		return showsUpRitualGiveBack, "quiet week"
	}
	if end, failWhy := chatRitualPreflight(ctx, client, task, conv.Provider); failWhy != "" {
		return end, failWhy
	}
	req, ok := chatDigestRequest(ctx, task, settings, logLines)
	if !ok {
		showsUpCount(&showsUpRitualSilentCount, "ritual", "silent")
		return showsUpRitualGiveBack, "empty digest request"
	}
	answer, err := chatConverse(ctx, root, chatCall{Lane: chatDigestLane, ChatID: task.chatID}, conv.Provider, req)
	if err != nil {
		if root.Err() != nil || errors.Is(err, context.Canceled) {
			showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
			return showsUpRitualGiveBack, "shutdown"
		}
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		chatRitualWarnProvider(task, err)
		return showsUpRitualGiveBack, "provider error " + chatErrorClass(err)
	}
	text := ""
	if answer.Outcome != chatRefused {
		text = chatFilterReplyMax(answer.Text, chatprompt.DigestMaxRunes)
	}
	if text == "" {
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "no digest"
	}
	guarded, end, why := chatRitualGuardLine(ctx, root, chatDigestLane, task, conv.Provider, req, text, chatprompt.DigestMaxRunes)
	if why != "" {
		return end, why
	}
	return chatRitualSend(ctx, root, client, task, guarded, nil)
}

func chatDigestAllowed(ctx context.Context, task *chatRitualTask) (chatconv.Settings, presence.Settings, string) {
	if presenceIsStaffGroup(task.chatID) {
		return chatconv.Settings{}, presence.Settings{}, "staff group"
	}
	if presenceHushed(task.chatID) {
		return chatconv.Settings{}, presence.Settings{}, "quiet or lockdown"
	}
	conv, err := showsUpRitualOwner(ctx, task.chatID)
	if err != nil || !conv.Enabled || !conv.LogEnabled || !chatProviderConfigured(conv.Provider) {
		return chatconv.Settings{}, presence.Settings{}, "conversations or log off"
	}
	settings, err := showsUpRitualSwitch(ctx, task.chatID)
	if err != nil || !settings.WeeklyDigest {
		return chatconv.Settings{}, presence.Settings{}, "digest off or unreadable"
	}
	task.threadID = settings.RitualThreadID
	return conv, settings, ""
}

var (
	digestMentionPattern = regexp.MustCompile(`@[A-Za-z0-9_]{3,}`)
	digestURLPattern     = regexp.MustCompile(`(?i)\b(?:https?://|t\.me/)\S+`)
)

func showsUpDigestScrubText(raw string) string {
	s := digestMentionPattern.ReplaceAllString(raw, "")
	s = digestURLPattern.ReplaceAllString(s, "")
	cleaned := chatprompt.Clean(s, chatprompt.MaxQuotedRunes)
	if cleaned == "" || lexguard.Check(cleaned).Blocked {
		return ""
	}
	return cleaned
}

// showsUpDigestLogLines reads bounded recent messages from chat_log over the past 7 days,
// formatting each with first name only and lexguard-scrubbed text (zero user IDs or @usernames).
func showsUpDigestLogLines(ctx context.Context, client *redis.Client, chatID int64, now time.Time) ([]string, bool, error) {
	if client == nil {
		return nil, false, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, chatLogReadTimeout)
	defer cancel()
	raw, err := chatLogZRevRange(rCtx, client, chatID, 0, -1)
	if err != nil {
		return nil, false, err
	}
	cutoff := now.Add(-showsUpDigestLookback).Unix()
	var (
		lines       []string
		totalRecent int
		totalRunes  int
	)
	for _, item := range raw {
		var entry chatLogEntry
		if json.Unmarshal([]byte(item), &entry) != nil {
			continue
		}
		if entry.At <= 0 || entry.At < cutoff {
			continue
		}
		totalRecent++
		line := showsUpDigestFormatEntry(entry)
		if line == "" {
			continue
		}
		lineRunes := utf8.RuneCountInString(line)
		if len(lines) >= showsUpDigestMaxLines || totalRunes+lineRunes > showsUpDigestMaxChars {
			continue
		}
		lines = append(lines, line)
		totalRunes += lineRunes
	}
	if totalRecent < showsUpDigestMinMessages || len(lines) == 0 {
		return nil, false, nil
	}
	slices.Reverse(lines)
	return lines, true, nil
}

func showsUpDigestFormatEntry(entry chatLogEntry) string {
	name := chatprompt.Name(entry.Name)
	if lexguard.Check(name).Blocked {
		name = "Member"
	}
	text := showsUpDigestScrubText(entry.Text)
	if text == "" {
		text = entry.Media
	}
	if text == "" {
		return ""
	}
	if entry.Forwarded {
		text = chatForwardedMark + " " + text
	}
	return name + ": " + text
}

// showsUpRitualCountTry counts one try of the day's ritual and returns the count.
func showsUpRitualCountTry(ctx context.Context, client *redis.Client, task chatRitualTask) (int64, error) {
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	key := showsUpRitualTryKey(task.chatID, task.kind, task.day)
	pipe := client.TxPipeline()
	count := pipe.Incr(rCtx, key)
	pipe.Expire(rCtx, key, showsUpRitualClaimTTL)
	if _, err := pipe.Exec(rCtx); err != nil {
		return 0, err
	}
	return count.Val(), nil
}

func showsUpRitualLore(ctx context.Context, chatID int64, conv chatconv.Settings, settings presence.Settings) []string {
	if !conv.LogEnabled || !settings.LoreEnabled {
		return nil
	}
	readCtx, cancel := context.WithTimeout(ctx, chatLoreReadTimeout)
	defer cancel()
	lore, err := chatLoreRead(readCtx, chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the group lore could not be read for ritual")
		return nil
	}
	clean := chatFilterLexClean(lore.Items)
	if len(clean) > 4 {
		clean = clean[:4]
	}
	return clean
}

// chatRitualRequest builds the ritual's request (P39-13, extended RIT-01): persona as static, dynamic
// block with date/weekday/tone/card, and RitualUserWithContext with lore (only when LogEnabled &&
// LoreEnabled) and chime topics, then what the daily memory adds (day).
func chatRitualRequest(ctx context.Context, task chatRitualTask, conv chatconv.Settings, settings presence.Settings, day showsUpDay) chatRequest {
	code, language := chatLanguageName(ctx, task.chatID)
	replyLanguage := chatprompt.ReplyLanguageName(code, language)
	local := showsUpNow().In(chatClock(ctx, task.chatID))
	title := ""
	if chat, err := chats.GetChatBasicInfoCachedContext(ctx, task.chatID); err == nil && chat != nil {
		title = chat.ChatName
	}
	voice := chatVoiceOf(ctx, task.chatID, task.threadID)
	loreLines := showsUpRitualLore(ctx, task.chatID, conv, settings)
	topics := chatFilterLexClean(settings.ChimeTopicList())
	user := chatprompt.RitualUserWithContext(task.kind, title, replyLanguage, local.Format("15:04"), loreLines, topics)
	user = chatprompt.RitualUserWithDay(user, day.mood, day.point.Text, day.noted, day.said)
	if reminder := chatprompt.ReplyLanguageReminder(replyLanguage); reminder != "" {
		user += "\n\n" + reminder
	}
	return chatRequest{
		Static: chatprompt.StaticFor(code),
		Dynamic: chatprompt.Dynamic(chatprompt.Chat{
			Title: title, Language: language, Date: local.Format("2006-01-02") + " (" + local.Weekday().String() + ")",
			BotUsername: task.bot.Username, Tone: voice.Tone, Card: voice.Card, ReplyLanguage: replyLanguage,
		}),
		User:      user,
		MaxTokens: chatprompt.RitualMaxTokens,
	}
}

func chatDigestRequest(ctx context.Context, task chatRitualTask, settings presence.Settings, logLines []string) (chatRequest, bool) {
	code, language := chatLanguageName(ctx, task.chatID)
	replyLanguage := chatprompt.ReplyLanguageName(code, language)
	title := ""
	if chat, err := chats.GetChatBasicInfoCachedContext(ctx, task.chatID); err == nil && chat != nil {
		title = chat.ChatName
	}
	var loreLines []string
	if settings.LoreEnabled {
		readCtx, cancel := context.WithTimeout(ctx, chatLoreReadTimeout)
		lore, err := chatLoreRead(readCtx, task.chatID)
		cancel()
		if err == nil {
			loreLines = chatFilterLexClean(lore.Items)
			if len(loreLines) > 4 {
				loreLines = loreLines[:4]
			}
		}
	}
	user := chatprompt.DigestUser(title, replyLanguage, logLines, loreLines)
	if user == "" {
		return chatRequest{}, false
	}
	if reminder := chatprompt.ReplyLanguageReminder(replyLanguage); reminder != "" {
		user += "\n\n" + reminder
	}
	return chatRequest{
		Static:    chatprompt.DigestSystem(task.bot.FirstName),
		User:      user,
		MaxTokens: chatprompt.DigestMaxTokens,
	}, true
}

func chatIsThreadNotFound(err error) bool {
	var tgErr *gotgbot.TelegramError
	if !errors.As(err, &tgErr) || tgErr.Code != 400 {
		return false
	}
	desc := strings.ToLower(tgErr.Description)
	return strings.Contains(desc, "message thread not found") ||
		strings.Contains(desc, "thread not found") ||
		strings.Contains(desc, "topic_deleted") ||
		strings.Contains(desc, "topic_closed") ||
		strings.Contains(desc, "topic closed") ||
		strings.Contains(desc, "thread_id_invalid")
}

// chatRitualSend posts the ritual or digest quietly to task.threadID (or General when 0). On Telegram 400
// thread-not-found, it self-heals RitualThreadID to 0 without tripping breakers or counting a failure.
func chatRitualSend(ctx, root context.Context, client *redis.Client, task chatRitualTask, text string,
	day *showsUpDay,
) (showsUpRitualEnd, string) {
	if chatIsQuiet(task.chatID) {
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualGiveBack, "quiet"
	}
	var sent *gotgbot.Message
	opts := &gotgbot.SendMessageOpts{
		DisableNotification: true,
		LinkPreviewOptions:  &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}
	if task.threadID > 0 {
		opts.MessageThreadId = task.threadID
	}
	err, issued := showsUpPaced(ctx, task.chatID, func(callCtx context.Context) error {
		var sendErr error
		sent, sendErr = task.bot.SendMessageWithContext(callCtx, task.chatID, text, opts)
		return sendErr
	})
	switch {
	case err == nil:
	case !issued && root.Err() != nil:
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		return showsUpRitualGiveBack, "shutdown"
	case !issued || (root.Err() == nil && showsUpRateLimited(err)):
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		return showsUpRitualGiveBack, "rate limited"
	case task.threadID > 0 && chatIsThreadNotFound(err):
		showsUpCount(&showsUpRitualSkippedCount, "ritual", "skipped")
		record, cancel := showsUpRecordContext(ctx)
		defer cancel()
		if healErr := showsUpRitualClearThread(record, task.chatID, 0, 0); healErr != nil {
			log.WithField("chat_id", task.chatID).Debug("[Chat] the deleted ritual topic could not be cleared")
		}
		return showsUpRitualGiveBack, "thread not found"
	default:
		showsUpCount(&showsUpRitualFailedCount, "ritual", "failed")
		log.WithField("chat_id", task.chatID).Warnf("[Chat] the ritual line could not be sent: %s", chatSendErrClass(err))
		return showsUpRitualKeep, showsUpRitualUnknownWhy
	}
	showsUpCount(&showsUpRitualSentCount, "ritual", "sent")
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	if task.isDigest {
		if err := client.Set(record, presenceDigestDoneKey(task.chatID, task.isoYear, task.isoWeek), "1", presenceDigestDoneTTL).Err(); err != nil {
			log.WithField("chat_id", task.chatID).Debugf("[Chat] the weekly digest marker could not be stored: %s", chatRedisErrClass(err))
		}
	} else if err := client.Set(record, showsUpRitualLastKey(task.chatID), showsUpNow().Unix(), showsUpRitualLastTTL).Err(); err != nil {
		log.WithField("chat_id", task.chatID).Debugf("[Chat] the time of the ritual line could not be stored: %s", chatRedisErrClass(err))
	}
	if sent != nil {
		if err := chatRecordBotTurn(client, task.chatID, task.threadID, chatHistoryEntry{
			Text:      text,
			MessageID: sent.MessageId,
			At:        showsUpNow().Unix(),
		}); err != nil {
			log.WithField("chat_id", task.chatID).Debugf("[Chat] the ritual line could not be remembered: %s", chatRedisErrClass(err))
		}
		// The weekly digest goes through here too and is not one of the bot's own lines.
		if task.kind == chatprompt.RitualMorning || task.kind == chatprompt.RitualNight {
			chatKeepSent(record, client, task.chatID, sent, day.ownWord(chatOwnWord{Thread: task.threadID, Text: text}))
		}
		chatRememberLine(client, task.chatID, sent, chatOwnLine{})
	}
	return showsUpRitualKeep, showsUpRitualSentWhy
}
