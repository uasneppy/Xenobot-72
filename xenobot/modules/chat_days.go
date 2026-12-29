package modules

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// The daily memory (phase 61): notes while a day runs and one memory of it once it ended, both written from
// the message log and the bot's own lines. This file holds the switches, the dates and the lane;
// chat_days_write.go is one call and what it stores, chat_days_cycle.go which day is written when. Nothing
// here sends anything to Telegram, and no failure counts for the provider's breaker.

const (
	// chatDaysStartHour is the local hour a day starts at (P61-01).
	chatDaysStartHour = 4
	chatDaysDateShape = "2006-01-02"

	chatDaysQueueCapacity = 32
	chatDaysWorkerCount   = 2
	// chatDaysJobTimeout bounds one job (up to chatDaysMaxRuns calls a day it writes), and a group's claim
	// outlives it.
	chatDaysJobTimeout   = 6 * time.Minute
	chatDaysCallTimeout  = time.Minute
	chatDaysClaimTTL     = chatDaysJobTimeout + time.Minute
	chatDaysReadTimeout  = 2 * time.Second
	chatDaysWriteTimeout = 5 * time.Second
	chatDaysCountTTL     = 7 * 24 * time.Hour

	chatDaysBudgetFamily = "day:b"
)

// The kinds of work of the lane. chatDaysMonth has no work yet: the months are folded by a later task.
const (
	chatDaysNotes   = "notes"
	chatDaysClose   = "close"
	chatDaysCatchup = "catchup"
	chatDaysMonth   = "month" //nolint:unused // Task 11 folds the months
)

var (
	// Notes are due after chatDaysThreshold logged messages, or chatDaysSmallThreshold of them and
	// chatDaysSmallAge since the last run, chatDaysCooldown apart at least. Variables only for tests.
	chatDaysThreshold      int64 = 150
	chatDaysSmallThreshold int64 = 30
	chatDaysSmallAge             = 4 * time.Hour
	chatDaysCooldown             = 5 * time.Minute

	chatDaysChatHourlyBudget   int64 = 30
	chatDaysGlobalHourlyBudget int64 = 600

	// chatDaysNow is the clock that says which day it is; a variable so a test can set it.
	chatDaysNow = time.Now

	chatDaysQueue chan dayTask
	// chatDaysOffer hands the lane one task; chatDaysProcess runs it. A variable also so the goroutine
	// reaches the job through a variable (TestCommandRepliesStayInsideTheHandler).
	chatDaysOffer   = chatDaysEnqueue
	chatDaysProcess = chatDaysProcessTask
	// chatDaysCheckWaits are the waits between tries of the checks made after a write. A variable for tests.
	chatDaysCheckWaits = []time.Duration{200 * time.Millisecond, 600 * time.Millisecond, 1500 * time.Millisecond}
	// chatDaysConvFresh reads the owner's switches from the database before anything is written.
	chatDaysConvFresh = chatConvGetFresh
	// The deletions of what a switch-off or a self-destruct rule takes back. Variables for tests.
	chatDaysDeleteChat = daymem.DeleteChat
	chatDaysDeleteDay  = daymem.DeleteDay

	// chatDaysInflight holds the tasks queued or running on this replica, one per chat and kind.
	chatDaysInflight sync.Map

	chatDaysNotesCount  atomic.Int64
	chatDaysClosedCount atomic.Int64
	chatDaysFailedCount atomic.Int64
	chatDaysShedCount   atomic.Int64
	chatDaysCappedCount atomic.Int64
)

// dayTask is one job of the lane: a chat, a date ("" is today) and a kind of work.
type dayTask struct {
	chatID int64
	date   string
	kind   string
}

type dayTaskKey struct {
	chatID int64
	kind   string
}

func (t dayTask) key() dayTaskKey { return dayTaskKey{chatID: t.chatID, kind: t.kind} }

// dayDateOf is the date of the day t belongs to in loc: before 04:00 it is still the day before.
func dayDateOf(t time.Time, loc *time.Location) string {
	local := t.In(loc)
	// Noon, so that stepping back a day can never land in a skipped or doubled hour.
	noon := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, loc)
	if local.Hour() < chatDaysStartHour {
		noon = noon.AddDate(0, 0, -1)
	}
	return noon.Format(chatDaysDateShape)
}

// dayStart is the moment the day of date starts in loc; zero for a string that is no date.
func dayStart(date string, loc *time.Location) time.Time {
	d, err := time.Parse(chatDaysDateShape, date)
	if err != nil {
		return time.Time{}
	}
	return time.Date(d.Year(), d.Month(), d.Day(), chatDaysStartHour, 0, 0, 0, loc)
}

// dayShift is the date days after date (before it when negative); "" for a string that is no date.
func dayShift(date string, days int) string {
	d, err := time.Parse(chatDaysDateShape, date)
	if err != nil {
		return ""
	}
	return d.AddDate(0, 0, days).Format(chatDaysDateShape)
}

// chatDaysOwnerOn reports whether the owner's four switches are on: Conversations, Message log, Memory and
// Daily memory.
func chatDaysOwnerOn(conv chatconv.Settings) bool {
	return conv.Enabled && conv.LogEnabled && conv.MemoriesEnabled && conv.DaysEnabled
}

// chatDaysSwitched reports whether a daily memory may be written: the four switches on and no Staff Group. A
// Staff Group answer that cannot be read is yes, so this never decides a deletion.
func chatDaysSwitched(chatID int64, conv chatconv.Settings) bool {
	return chatDaysOwnerOn(conv) && !presenceIsStaffGroup(chatID)
}

// chatDaysOn is chatDaysSwitched on the cached setting. A setting that cannot be read is off.
func chatDaysOn(ctx context.Context, chatID int64) bool {
	conv, err := chatConvGet(ctx, chatID)
	return err == nil && chatDaysSwitched(chatID, conv)
}

// dayWriterOf is who writes the memory: Claude with CHAT_MEMORY_MODEL when the server has its key, else the
// group's own provider and model.
func dayWriterOf(conv chatconv.Settings) (provider, model string, ok bool) {
	if chatProviderConfigured(chatconv.ProviderAnthropic) {
		return chatconv.ProviderAnthropic, config.AppConfig.ChatMemoryModel, true
	}
	if chatProviderConfigured(conv.Provider) {
		return conv.Provider, "", true
	}
	return "", "", false
}

// chatDaysSelfDestruct reports whether members' messages delete themselves in the chat (P61-14).
func chatDaysSelfDestruct(ctx context.Context, chatID int64) (bool, error) {
	rules, err := deletionRulesLookup(ctx, chatID)
	if err != nil || rules == nil {
		return false, fmt.Errorf("read the deletion rules of chat %d: %w", chatID, err)
	}
	delay, stored := rules.Delays[deletion.KindMemberSelfDestruct]
	return stored && deletion.ValidateRuleDelay(deletion.KindMemberSelfDestruct, delay) == nil, nil
}

// chatDaysClock is the group's zone, chatClock with its error: a zone that cannot be read must not be taken
// for the default, which could end a day that is still running.
func chatDaysClock(ctx context.Context, chatID int64) (*time.Location, error) {
	value, err := chatTimezoneLookup(ctx, chatID)
	if err != nil {
		return nil, fmt.Errorf("read the timezone of chat %d: %w", chatID, err)
	}
	if loc, ok := parseStoredTimezone(value); ok {
		return loc, nil
	}
	return defaultChatLocation(), nil
}

// chatDaysAllowed says who may write the chat's memory: the switches on, read fresh, the writer the owner
// agreed to and no self-destruct rule. err is a check that could not be read.
func chatDaysAllowed(ctx context.Context, chatID int64) (provider, model string, ok bool, err error) {
	conv, err := chatDaysConvFresh(ctx, chatID)
	if err != nil || !chatDaysSwitched(chatID, conv) {
		return "", "", false, err
	}
	destructs, err := chatDaysSelfDestruct(ctx, chatID)
	if err != nil || destructs {
		return "", "", false, err
	}
	provider, model, ok = dayWriterOf(conv)
	if !ok || provider != conv.DaysWriter {
		return "", "", false, nil
	}
	return provider, model, true, nil
}

// chatDaysPermit is chatDaysAllowed for a call that is about to be made: the provider must not be paused.
func chatDaysPermit(ctx context.Context, chatID int64) (provider, model string, ok bool, err error) {
	provider, model, ok, err = chatDaysAllowed(ctx, chatID)
	if ok && chatBreaker(provider).isPaused(chatID, raidNow()) {
		ok = false
	}
	return provider, model, ok, err
}

// chatDaysKey is one of the chat's daily memory keys (the chat ID is a hash tag).
func chatDaysKey(chatID int64, part string) string { return presenceChatTag(chatID) + "days:" + part }

// KEYS: count, cooldown, last run.
// ARGV: threshold, cooldown seconds, count TTL seconds, small threshold, small age seconds, now.
var chatDaysGateScript = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
redis.call('EXPIRE', KEYS[1], ARGV[3])
local now = tonumber(ARGV[6])
local last = tonumber(redis.call('GET', KEYS[3]) or '0')
if last <= 0 then
	redis.call('SET', KEYS[3], tostring(now), 'EX', ARGV[3])
	last = now
else
	redis.call('EXPIRE', KEYS[3], ARGV[3])
end
local dueSmall = (n >= tonumber(ARGV[4])) and ((now - last) >= tonumber(ARGV[5]))
if n < tonumber(ARGV[1]) and not dueSmall then return 0 end
if redis.call('EXISTS', KEYS[2]) == 1 then return 0 end
redis.call('SET', KEYS[2], '1', 'EX', ARGV[2])
redis.call('SET', KEYS[1], '0', 'EX', ARGV[3])
redis.call('SET', KEYS[3], tostring(now), 'EX', ARGV[3])
return 1
`)

// chatDaysGate counts one logged message and reports whether a run of notes is due.
func chatDaysGate(ctx context.Context, client *redis.Client, chatID int64) bool {
	runCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	passed, err := chatDaysGateScript.Run(runCtx, client,
		[]string{chatDaysKey(chatID, "n"), chatDaysKey(chatID, "cd"), chatDaysKey(chatID, "last")},
		strconv.FormatInt(chatDaysThreshold, 10), int64(chatDaysCooldown.Seconds()), int64(chatDaysCountTTL.Seconds()),
		strconv.FormatInt(chatDaysSmallThreshold, 10), int64(chatDaysSmallAge.Seconds()), chatDaysNow().Unix()).Int()
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] day gate failed: %s", chatRedisErrClass(err))
		return false
	}
	return passed == 1
}

// chatDaysAfterLog runs after the message log recorded a new message. With Daily memory off it makes no Redis
// call.
func chatDaysAfterLog(ctx *ext.Context, chatID int64, settings chatconv.Settings, client *redis.Client) {
	if !settings.Enabled || !settings.LogEnabled || !settings.MemoriesEnabled || !settings.DaysEnabled || client == nil {
		return
	}
	if presenceIsStaffGroupMemo(ctx, chatID) || !chatDaysGate(context.Background(), client, chatID) {
		return
	}
	chatDaysOffer(dayTask{chatID: chatID, date: dayDateOf(chatDaysNow(), chatClockOf(chatID)), kind: chatDaysNotes})
}

func chatDaysEnsureWorkers() {
	chatDaysQueue = make(chan dayTask, chatDaysQueueCapacity)
	for range chatDaysWorkerCount {
		go chatDaysWorker()
	}
}

func chatDaysWorker() {
	defer error_handling.RecoverFromPanic("chatDaysWorker", "Chat")
	for task := range chatDaysQueue {
		func() {
			defer chatJobs.finish()
			defer chatDaysInflight.Delete(task.key())
			defer error_handling.RecoverFromPanic("chatDaysProcess", "Chat")
			if chatContext().Err() != nil {
				showsUpCount(&chatDaysShedCount, "days", "shed")
				return
			}
			chatDaysProcess(task)
		}()
	}
}

// chatDaysEnqueue queues one task unless the same kind of work for the chat already waits or runs here.
func chatDaysEnqueue(task dayTask) bool {
	chatEnsureWorkers()
	if _, busy := chatDaysInflight.LoadOrStore(task.key(), struct{}{}); busy {
		return false
	}
	chatJobs.start()
	if !chatDraining.Load() {
		select {
		case chatDaysQueue <- task:
			return true
		default:
		}
	}
	chatJobs.finish()
	chatDaysInflight.Delete(task.key())
	showsUpCount(&chatDaysShedCount, "days", "shed")
	return false
}

// chatDaysClaim takes the chat's one run, so two replicas or two ticks never send the same lines twice. It is
// per chat and not per date, because the covered position is one number per chat. The release gives back
// only this claim.
func chatDaysClaim(ctx context.Context, client *redis.Client, chatID int64) (release func(), ok bool) {
	key, token := chatDaysKey(chatID, "run"), followup.NewClaimToken()
	claimCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	ok, err := client.SetNX(claimCtx, key, token, chatDaysClaimTTL).Result()
	if err != nil || !ok {
		return nil, false
	}
	return func() {
		// A shutdown must not leave the claim behind: the day is written after the restart.
		done, cancel := context.WithTimeout(context.WithoutCancel(ctx), chatRedisTimeout)
		defer cancel()
		if err := client.Eval(done, adminIndexSweepUnlockScript, []string{key}, token).Err(); err != nil {
			log.WithField("chat_id", chatID).Debugf("[Chat] a day claim could not be released: %s", chatRedisErrClass(err))
		}
	}, true
}

func chatDaysStatsSection() string {
	return fmt.Sprintf("\n        days: notes %d, closed %d, failed %d, shed %d, capped %d",
		chatDaysNotesCount.Load(), chatDaysClosedCount.Load(), chatDaysFailedCount.Load(),
		chatDaysShedCount.Load(), chatDaysCappedCount.Load())
}
