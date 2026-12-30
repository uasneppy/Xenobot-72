package modules

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// The follow-up worker (Phase 38). A follow-up is something a member said is coming up on a day (a test, a
// trip, a launch); the notes writer stores it, and this loop asks about it once, the day after, in waking
// hours, as a reply to the message that created it. Every row is claimed by token, so a restart, a second
// replica or a shutdown can never make the bot ask twice. The loop adds no shutdown drain: its context is the
// conversation pool's, and every row it handles is counted in chatJobs, so StopChat ends and waits for it.

var (
	followupWorkerMu sync.Mutex
	// followupWorkerDone is closed when the running loop ended; nil before the first start.
	followupWorkerDone chan struct{}
)

var (
	// followupNow is the worker's clock, a variable only so a test can fix the hour.
	followupNow = time.Now
	// followupProcess handles one claimed row; a variable so the goroutine reaches the send only through it
	// (TestCommandRepliesStayInsideTheHandler) and a test can install a gated one.
	followupProcess = followupProcessRow
	// followupComplete deletes a claimed row that is dropped before its take; a variable so a test can make
	// one fail.
	followupComplete = followup.Complete
	// followupTake deletes a claimed row right before its send and reports whether it did; followupRestore
	// puts a taken row back after a send that never happened. Variables so a test can make them fail.
	followupTake    = followup.Take
	followupRestore = followup.Restore

	// followupTick is the time between two cycles, followupBatch the rows one cycle claims,
	// followupStaleClaim the age after which a claim belongs to a worker that stopped (above the worst
	// cycle: three rows of followupJobTimeout plus the cycle guard) and followupCycleGuard the age of a
	// cycle after which it starts no more rows.
	followupTick       = time.Minute
	followupBatch      = 3
	followupStaleClaim = 10 * time.Minute
	followupCycleGuard = 4 * time.Minute
	// followupJobTimeout bounds one row, the provider call included.
	followupJobTimeout = 60 * time.Second
	// followupMaxAttempts is the counted failures after which a row is deleted.
	followupMaxAttempts = 3
	// followupRetryWait is the delay after a counted failure or a pause, followupBusyWait the delay after a
	// rate limit or an answer that could not be read.
	followupRetryWait = 30 * time.Minute
	followupBusyWait  = 10 * time.Minute
	// followupOverdueDays is how many days after the event a follow-up is still asked: later, the moment has
	// passed.
	followupOverdueDays = 3
	// followupWindowStart and followupWindowEnd are the local hours between which a line may be posted.
	followupWindowStart = 9
	followupWindowEnd   = 21
	// followupDayCap is the follow-ups one chat gets on one local day, followupGap the quiet period after one.
	followupDayCap int64 = 3
	followupGap          = 30 * time.Minute
	// The hourly budgets of the provider call: one member, one group, the whole bot.
	followupUserHourlyBudget   int64 = 1
	followupChatHourlyBudget   int64 = 4
	followupGlobalHourlyBudget int64 = 60

	followupSentCount     atomic.Int64
	followupDroppedCount  atomic.Int64
	followupDeferredCount atomic.Int64
	followupFailedCount   atomic.Int64
	followupSilentCount   atomic.Int64
)

const (
	// followupBudgetFamily is the family of the hourly budget keys.
	followupBudgetFamily = "fu:b"
	// followupRecordTimeout bounds every row write, which runs on a context a shutdown cannot cancel.
	followupRecordTimeout = 5 * time.Second
	// followupDayTTL keeps a day's counter two days.
	followupDayTTL = 48 * time.Hour

	followupDayLayout  = "2006-01-02"
	followupDayKeyForm = "20060102"

	// followupRoomLines is how many of the topic's latest logged messages a follow-up request reads.
	followupRoomLines = 16
)

// followupGateScript checks the day's cap and takes the gap in one step. KEYS: the gap, the day counter.
// ARGV: the day cap, the gap in seconds. It answers 0 (taken), 1 (a line was posted within the gap) or 2
// (the day's cap is reached). The day counter is only read here: it counts lines sent.
var followupGateScript = redis.NewScript(`
local d = tonumber(redis.call('GET', KEYS[2]) or '0')
if d >= tonumber(ARGV[1]) then return 2 end
if redis.call('SET', KEYS[1], '1', 'NX', 'EX', ARGV[2]) then return 0 end
return 1
`)

// followupStatsSection is the follow-up part of the developer /stats: numbers of this replica since its
// last restart, no text and no ID.
func followupStatsSection() string {
	return fmt.Sprintf(
		"\n    <b>Follow-ups:</b> sent %d, silent %d, dropped %d, deferred %d, failed %d",
		followupSentCount.Load(), followupSilentCount.Load(), followupDroppedCount.Load(), followupDeferredCount.Load(),
		followupFailedCount.Load(),
	)
}

// followupRecordContext is the context of a row write: it survives a cancelled run and is bounded.
func followupRecordContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), followupRecordTimeout)
}

// followupNextTen is the next 10:00 the group's morning allows: today's when the local hour is before the
// window opens, else tomorrow's.
func followupNextTen(now time.Time, loc *time.Location) time.Time {
	local := now.In(loc)
	day := local.Day()
	if local.Hour() >= followupWindowStart {
		day++
	}
	return time.Date(local.Year(), local.Month(), day, followupDueHour, 0, 0, 0, loc)
}

// followupTomorrowTen is tomorrow at 10:00 in the group's zone.
func followupTomorrowTen(now time.Time, loc *time.Location) time.Time {
	local := now.In(loc)
	return time.Date(local.Year(), local.Month(), local.Day()+1, followupDueHour, 0, 0, 0, loc)
}

// StartFollowupWorker starts the follow-up loop: one cycle at once, then one per followupTick until the
// conversation pool's context ends. It returns at once while a loop runs, so a second call starts no second
// loop, and it starts a new one after the pool was restored. There is no stop function: StopChat's cancel
// ends the loop, and a row cut off stays claimed until the stale release.
func StartFollowupWorker(b *gotgbot.Bot) {
	followupWorkerMu.Lock()
	defer followupWorkerMu.Unlock()
	if followupWorkerDone != nil {
		select {
		case <-followupWorkerDone:
		default:
			return
		}
	}
	ctx := chatContext()
	tick := followupTick
	done := make(chan struct{})
	followupWorkerDone = done
	go func() {
		defer close(done)
		defer error_handling.RecoverFromPanic("followupWorker", "Chat")
		followupWorkerLoop(ctx, b, tick)
	}()
}

func followupWorkerLoop(ctx context.Context, b *gotgbot.Bot, tick time.Duration) {
	cycle := func() {
		runFollowupCycle(ctx, b)
		runPlanCycle(ctx, b)
	}
	cycle()
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cycle()
		}
	}
}

// runFollowupCycle claims the due rows and handles them one after another. It returns how many rows it
// claimed. Without a provider on the server it does nothing; without Redis it claims nothing, so every row
// waits and none is lost.
func runFollowupCycle(ctx context.Context, b *gotgbot.Bot) int {
	// One chat under a Telegram limit of its own must not hold up the rows of the others.
	ctx = ratelimit.ShortChatWait(ctx)
	if ctx.Err() != nil || chatDraining.Load() || !chatAnyProviderConfigured() {
		return 0
	}
	start := followupNow()
	record, cancel := followupRecordContext(ctx)
	_, err := followup.ReleaseStale(record, start.Add(-followupStaleClaim))
	cancel()
	if err != nil {
		log.Debug("[Followup] the stale claims could not be released")
		return 0
	}
	if chatRedisClient() == nil {
		return 0
	}
	record, cancel = followupRecordContext(ctx)
	token := followup.NewClaimToken()
	rows, err := followup.ClaimDue(record, start, followupBatch, token)
	cancel()
	if err != nil {
		log.Debug("[Followup] the due follow-ups could not be claimed")
		return 0
	}
	for _, row := range rows {
		followupHandleRow(ctx, b, row, token, start)
	}
	return len(rows)
}

// followupHandleRow runs one claimed row as a job of the conversation pool: counted in chatJobs before
// chatDraining is read, released free when the process drains or the cycle ran long.
func followupHandleRow(ctx context.Context, b *gotgbot.Bot, row models.ChatFollowup, token string, start time.Time) {
	if followupNow().Sub(start) > followupCycleGuard {
		followupReleaseFree(ctx, row, token)
		return
	}
	chatJobs.start()
	defer chatJobs.finish()
	if chatDraining.Load() {
		followupReleaseFree(ctx, row, token)
		return
	}
	func() {
		defer error_handling.RecoverFromPanic("followupProcess", "Chat")
		followupProcess(b, row, token)
	}()
}

// followupReleaseFree hands a row back unchanged: still due, no attempt counted.
func followupReleaseFree(ctx context.Context, row models.ChatFollowup, token string) {
	record, cancel := followupRecordContext(ctx)
	defer cancel()
	if err := followup.Release(record, row.ID, token, false, followupMaxAttempts, row.DueAt); err != nil {
		log.WithFields(log.Fields{"chat_id": row.ChatID, "user_id": row.UserID, "row_id": row.ID}).Debug("[Followup] a row could not be released")
	}
}

// followupEnd is how a step of a row ended it.
type followupEnd int

const (
	// followupGo means the row goes on to the next step.
	followupGo followupEnd = iota
	// followupDrop deletes the row: it must not be asked.
	followupDrop
	// followupGone means the row is already gone or taken over: nothing is written.
	followupGone
	// followupDefer gives the row back free, due at the verdict's time.
	followupDefer
	// followupRetry gives the row back counted, due after followupRetryWait; the last attempt deletes it.
	followupRetry
	// followupSent means the line was posted and the row completed.
	followupSent
	// followupSilent means the model read the topic and chose to say nothing; the row was taken.
	followupSilent
)

// followupVerdict is a step's answer. gapBack gives the 30 minute gap back when nothing was said.
type followupVerdict struct {
	end     followupEnd
	due     time.Time
	gapBack bool
	why     string
}

func followupDropped(why string) followupVerdict { return followupVerdict{end: followupDrop, why: why} }

func followupDeferred(due time.Time, why string) followupVerdict {
	return followupVerdict{end: followupDefer, due: due, why: why}
}

// followupRun is the state of one row's job.
type followupRun struct {
	b        *gotgbot.Bot
	row      models.ChatFollowup
	token    string
	root     context.Context
	ctx      context.Context
	client   *redis.Client
	loc      *time.Location
	conv     chatconv.Settings
	gapTaken bool
	taken    bool // the row was deleted by followupTake: finish restores it instead of releasing it
}

func (r *followupRun) local() time.Time { return followupNow().In(r.loc) }

func (r *followupRun) fields() log.Fields {
	return log.Fields{"chat_id": r.row.ChatID, "user_id": r.row.UserID, "row_id": r.row.ID}
}

func (r *followupRun) dayKey() string {
	return presenceFollowupDayKey(r.row.ChatID, r.local().Format(followupDayKeyForm))
}

// shutdown is the verdict of a job the pool's stop cut off: the row stays due and the gap is given back.
func (r *followupRun) shutdown() followupVerdict {
	return followupVerdict{end: followupDefer, due: r.row.DueAt, gapBack: true, why: "shutdown"}
}

// followupProcessRow handles one claimed row in the design's order, the cheapest and most decisive checks
// first. Every row ends in exactly one of: sent, deleted, given back free or given back counted.
func followupProcessRow(b *gotgbot.Bot, row models.ChatFollowup, token string) {
	defer error_handling.RecoverFromPanic("followupProcessRow", "Chat")
	root := chatContext()
	// The row's calls do not wait out its group's limit either: the rows behind it are of other groups.
	ctx, cancel := context.WithTimeout(ratelimit.ShortChatWait(root), followupJobTimeout)
	defer cancel()
	run := &followupRun{b: b, row: row, token: token, root: root, ctx: ctx, client: chatRedisClient()}
	if run.client == nil {
		run.finish(followupDeferred(followupNow().Add(followupBusyWait), "no redis"))
		return
	}
	run.loc = chatClock(ctx, row.ChatID)
	run.finish(run.decide())
}

// decide runs the steps in order and returns the first that ends the row.
func (r *followupRun) decide() followupVerdict {
	for _, step := range []func() followupVerdict{r.checkSwitches, r.checkForgotten, r.checkHygiene, r.checkTiming, r.checkMember, r.takeGate, r.checkBreakerAndBudgets} {
		if v := step(); v.end != followupGo {
			return v
		}
	}
	text, v := r.ask()
	if v.end != followupGo {
		return v
	}
	return r.deliver(text)
}

// checkSwitches drops a row whose moment has passed, whose chat is a Staff Group or whose switches are off,
// all read fresh. An unreadable switch is not "off": the row waits.
func (r *followupRun) checkSwitches() followupVerdict {
	eventDay, err := time.ParseInLocation(followupDayLayout, r.row.EventOn, r.loc)
	if err != nil {
		return followupDropped("unreadable day")
	}
	if v := r.checkOverdue(eventDay); v.end != followupGo {
		return v
	}
	if presenceIsStaffGroup(r.row.ChatID) {
		return followupDropped("staff group")
	}
	busy := followupDeferred(followupNow().Add(followupBusyWait), "switches unreadable")
	conv, err := chatMemorySettingsFresh(r.ctx, r.row.ChatID)
	if err != nil {
		return busy
	}
	if !conv.Enabled || !conv.MemoriesEnabled || !chatProviderConfigured(conv.Provider) {
		return followupDropped("conversations or memories off")
	}
	pres, err := presence.GetFresh(r.ctx, r.row.ChatID)
	if err != nil {
		return busy
	}
	if !pres.FollowupsEnabled {
		return followupDropped("follow-ups off")
	}
	r.conv = conv
	return followupVerdict{}
}

// checkOverdue drops a plan whose moment has passed. The days an admin asked for quiet do not count, up to the
// longest quiet time there is, so a follow-up that waited for its end is asked and not lost.
func (r *followupRun) checkOverdue(eventDay time.Time) followupVerdict {
	today := r.local().Format(followupDayLayout)
	last := eventDay.AddDate(0, 0, followupOverdueDays)
	if today <= last.Format(followupDayLayout) {
		return followupVerdict{}
	}
	quietEnd, err := chatQuietEnd(r.ctx, r.row.ChatID)
	if err != nil {
		return followupDeferred(followupNow().Add(followupBusyWait), "quiet unreadable")
	}
	waited := quietEnd.In(r.loc).AddDate(0, 0, followupOverdueDays)
	if last = last.AddDate(0, 0, chatQuietMaxDays+followupOverdueDays); waited.Before(last) {
		last = waited
	}
	if today > last.Format(followupDayLayout) {
		return followupDropped("overdue")
	}
	return followupVerdict{}
}

// checkForgotten drops a row created at or before the member's forget marker: the member ran /forgetme or
// left after telling the plan, and a delete that could not run then must not be undone by a line now. So does
// a row whose message was taken back with /aiforget or by moderation. A marker that cannot be read waits.
func (r *followupRun) checkForgotten() followupVerdict {
	at, err := chatForgottenAt(r.ctx, r.client, r.row.ChatID, r.row.UserID)
	takenBack := false
	if err == nil {
		takenBack, err = chatSummaryAIForgotten(r.ctx, r.client, r.row.ChatID, r.row.MessageID)
	}
	switch {
	case err != nil:
		log.WithFields(r.fields()).Debugf("[Followup] the forget marker could not be read: %s", chatRedisErrClass(err))
		return followupVerdict{end: followupDefer, due: followupNow().Add(followupBusyWait), gapBack: true, why: "forget marker unreadable"}
	case at > 0 && r.row.CreatedAt.Unix() <= at:
		return followupVerdict{end: followupDrop, gapBack: true, why: "member forgotten"}
	case takenBack:
		return followupVerdict{end: followupDrop, gapBack: true, why: "message taken back"}
	}
	return followupVerdict{}
}

// checkHygiene drops a legacy follow-up whose stored text violates lexical policy before any
// Telegram call, gate, budget, or provider request runs. Logs carry IDs and category only.
func (r *followupRun) checkHygiene() followupVerdict {
	if res := lexguard.Check(r.row.What); res.Blocked {
		return followupDropped("lexical policy: " + res.Category.String())
	}
	return followupVerdict{}
}

// checkTiming defers during a quiet time or a lockdown and outside the 09:00 to 21:00 window of the group's zone.
func (r *followupRun) checkTiming() followupVerdict {
	if presenceHushed(r.row.ChatID) {
		return followupDeferred(followupNow().Add(followupRetryWait), "quiet or lockdown")
	}
	if hour := r.local().Hour(); hour < followupWindowStart || hour >= followupWindowEnd {
		return followupDeferred(followupNextTen(followupNow(), r.loc), "outside the window")
	}
	return followupVerdict{}
}

// checkMember reads the member's live status through the conversation pacer: someone who left, was kicked
// or is restricted out of the group is never asked, and neither is anyone the audience setting refuses. An
// answer that cannot be read waits.
func (r *followupRun) checkMember() followupVerdict {
	var member gotgbot.ChatMember
	err := chatPaced(r.ctx, r.row.ChatID, func(callCtx context.Context) error {
		var getErr error
		member, getErr = r.b.GetChatMemberWithContext(callCtx, r.row.ChatID, r.row.UserID, nil)
		return getErr
	})
	switch {
	case err != nil && r.root.Err() != nil:
		return r.shutdown()
	case err != nil && isTelegramClientError(err):
		return followupDropped("member not found")
	case err != nil || member == nil:
		return followupDeferred(followupNow().Add(followupBusyWait), "member unreadable")
	}
	merged := member.MergeChatMember()
	switch merged.Status {
	case gotgbot.ChatMemberStatusCreator, gotgbot.ChatMemberStatusAdministrator, gotgbot.ChatMemberStatusMember:
	case gotgbot.ChatMemberStatusRestricted:
		if !merged.IsMember {
			return followupDropped("member restricted out")
		}
	case gotgbot.ChatMemberStatusLeft, gotgbot.ChatMemberStatusKicked:
		return followupDropped("member left")
	default:
		return followupDeferred(followupNow().Add(followupBusyWait), "member status unknown")
	}
	// The record just read is the live one, so the audience is judged from it and no second lookup is made.
	allowed, err := chatAudienceCheck(r.ctx, r.conv.Audience, r.row.ChatID, r.row.UserID, chatRoleFromMember(merged))
	switch {
	case err != nil && r.root.Err() != nil:
		return r.shutdown()
	case err != nil:
		return followupDeferred(followupNow().Add(followupBusyWait), "audience unreadable")
	case !allowed:
		return followupDropped("audience")
	}
	return followupVerdict{}
}

// takeGate applies the day's cap and the 30 minute gap in one Redis step.
func (r *followupRun) takeGate() followupVerdict {
	gateCtx, cancel := context.WithTimeout(r.ctx, chatRedisTimeout)
	defer cancel()
	result, err := followupGateScript.Run(gateCtx, r.client, []string{
		presenceFollowupGapKey(r.row.ChatID), r.dayKey(),
	}, followupDayCap, int64(followupGap.Seconds())).Int()
	switch {
	case err != nil:
		log.WithFields(r.fields()).Debugf("[Followup] gate failed: %s", chatRedisErrClass(err))
		return followupDeferred(followupNow().Add(followupBusyWait), "gate unreadable")
	case result == 2:
		return followupDeferred(followupTomorrowTen(followupNow(), r.loc), "day cap")
	case result == 1:
		return followupDeferred(followupNow().Add(followupGap), "gap held")
	}
	r.gapTaken = true
	return followupVerdict{}
}

// checkBreakerAndBudgets reads the provider's breaker (never recording into it) and takes the hourly budget
// units. Whatever it refuses gives the gap back.
func (r *followupRun) checkBreakerAndBudgets() followupVerdict {
	wait := followupNow().Add(followupRetryWait)
	if chatBreaker(r.conv.Provider).isPaused(r.row.ChatID, raidNow()) {
		return followupVerdict{end: followupDefer, due: wait, gapBack: true, why: "provider paused"}
	}
	switch chatReserveWith(r.client, r.row.ChatID, r.row.UserID, followupBudgetFamily,
		followupUserHourlyBudget, followupChatHourlyBudget, followupGlobalHourlyBudget) {
	case chatBudgetCapped:
		return followupVerdict{end: followupDefer, due: wait, gapBack: true, why: "budget"}
	case chatBudgetFault:
		return followupVerdict{end: followupDefer, due: wait, gapBack: true, why: "budget counter"}
	}
	return followupVerdict{}
}

// room is the latest lines of the plan's topic, oldest first, whatever their age (a follow-up comes a day
// or more after the talk), each with its day in the group's zone and whether the planning member wrote it.
// The message the plan came from is left out: it says nothing about how it went. They are for the request
// alone, read only while the owner's Message log switch, read fresh, is on; an unreadable switch counts as
// off and a failed read as an empty topic. A line forgotten (/forgetme, a leave, /aiforget) or
// lexguard-blocked is left out, and a marker that cannot be read leaves the lines out.
func (r *followupRun) room() []chatprompt.RoomLine {
	conv, err := chatMemorySettingsFresh(r.ctx, r.row.ChatID)
	if err != nil || !conv.LogEnabled {
		return nil
	}
	lines, err := chatRoomLines(r.ctx, r.client, r.row.ChatID, r.row.ThreadID, r.row.MessageID, r.row.UserID, r.loc)
	if err != nil {
		log.WithFields(r.fields()).Debugf("[Followup] the topic's messages could not be read: %s", chatRedisErrClass(err))
	}
	return lines
}

// chatRoomLines is a topic's latest logged messages for a line the bot says by itself, oldest first and
// without skipMsg, each with its day in loc and whether authorID wrote it (0 for nobody). A forgotten or
// lexguard-blocked line is left out; an unreadable marker leaves all of them out, and so does an unreadable
// log, whose error the caller logs. The caller checks the owner's Message log switch.
func chatRoomLines(ctx context.Context, client *redis.Client, chatID, threadID, skipMsg, authorID int64,
	loc *time.Location,
) ([]chatprompt.RoomLine, error) {
	entries, err := chatLogRecentThreadWithin(ctx, client, chatID, threadID, math.MaxInt64, followupRoomLines, 0)
	if err != nil {
		return nil, err
	}
	kept, ok := chatSummaryCheckInputMarkers(ctx, client, chatID, entries, true)
	if !ok {
		return nil, nil
	}
	lines := make([]chatprompt.RoomLine, 0, len(kept))
	for _, entry := range kept {
		text := entry.shownText()
		if entry.MessageID == skipMsg || text == "" || lexguard.CheckAny(entry.Name, text).Blocked {
			continue
		}
		l := chatprompt.RoomLine{Turn: chatprompt.Turn{Name: entry.Name, Text: text}, Author: authorID != 0 && entry.UserID == authorID}
		if entry.At > 0 {
			l.At = time.Unix(entry.At, 0)
			l.Day = l.At.In(loc).Format(followupDayLayout)
		}
		lines = append(lines, l)
	}
	return lines, nil
}

// chatSelfStartedChat is the group's dynamic block of a line the bot starts by itself, and its language code.
func chatSelfStartedChat(ctx context.Context, b *gotgbot.Bot, chatID, threadID int64, today string) (chatprompt.Chat, string) {
	code, language := chatLanguageName(ctx, chatID)
	title := ""
	if chat, err := chats.GetChatBasicInfoCachedContext(ctx, chatID); err == nil && chat != nil {
		title = chat.ChatName
	}
	voice := chatVoiceOf(ctx, chatID, threadID)
	return chatprompt.Chat{
		Title: title, Language: language, Date: today, BotUsername: b.Username,
		Tone: voice.Tone, Card: voice.Card, ReplyLanguage: chatprompt.ReplyLanguageName(code, language),
	}, code
}

// request builds the one provider request: the shared persona text, the group's usual dynamic block with
// the follow-up instruction, and the plan as an untrusted note. With room lines it also carries them and
// offers silence.
func (r *followupRun) request(room []chatprompt.RoomLine) chatRequest {
	today := r.local().Format(followupDayLayout)
	group, code := chatSelfStartedChat(r.ctx, r.b, r.row.ChatID, r.row.ThreadID, today)
	user := chatprompt.FollowupRoomUser(r.row.What, r.row.EventOn, today, room)
	dynamic := chatprompt.FollowupDynamic
	if len(room) > 0 {
		dynamic = chatprompt.FollowupRoomDynamic
	}
	if reminder := chatprompt.ReplyLanguageReminder(group.ReplyLanguage); reminder != "" {
		user += "\n\n" + reminder
	}
	return chatRequest{
		Static:    chatprompt.StaticFor(code),
		Dynamic:   dynamic(group),
		User:      user,
		MaxTokens: chatprompt.FollowupMaxTokens,
	}
}

// ask makes the one provider call and returns the line to post. A provider error, a refusal and a cut-off
// call give the row back (counted, except for a shutdown); a model that chose to write nothing ends the row
// without a failure, and so does the silence the model was offered. None of it counts toward the group's
// breaker.
func (r *followupRun) ask() (string, followupVerdict) {
	room := r.room()
	req := r.request(room)
	answer, err := chatConverse(r.ctx, r.root, chatCall{Lane: aiusage.LaneFollowup, ChatID: r.row.ChatID}, r.conv.Provider, req)
	if err != nil {
		if r.root.Err() != nil {
			return "", r.shutdown()
		}
		log.WithFields(r.fields()).Debugf("[Followup] the provider failed: %s", chatErrorClass(err))
		return "", followupVerdict{end: followupRetry, gapBack: true, why: "provider error"}
	}
	if answer.Outcome == chatRefused {
		return "", followupVerdict{end: followupRetry, gapBack: true, why: "refused"}
	}
	text := chatFilterReplyMax(answer.Text, chatprompt.ChimeMaxRunes)
	offered := len(room) > 0
	if offered && (chatIsSilenceReply(answer.Text) || chatIsSilenceReply(text)) {
		return "", r.silence()
	}
	if text == "" {
		return "", followupVerdict{end: followupDrop, gapBack: true, why: "nothing to say"}
	}
	guarded, _, guardStatus := chatGuardEnforce(r.ctx, r.root, chatGuardSpec[string]{
		Lane:     aiusage.LaneFollowup,
		ChatID:   r.row.ChatID,
		Provider: r.conv.Provider,
		Req:      req,
		Initial:  text,
		Texts:    []string{text},
		Parse: chatGuardParsePlain(func(a chatAnswer) string {
			return chatFilterReplyMax(a.Text, chatprompt.ChimeMaxRunes)
		}),
	})
	if guardStatus == chatGuardShutdown && r.root.Err() != nil {
		return "", r.shutdown()
	}
	if guardStatus != chatGuardOK {
		return "", followupVerdict{end: followupDrop, gapBack: true, why: "lexical guard"}
	}
	if offered && chatIsSilenceReply(guarded) {
		return "", r.silence()
	}
	return guarded, followupVerdict{}
}

// silence takes the row as a sent follow-up does, so it is never asked again, and says nothing: no line, no
// transcript turn, no day count, and the quiet period is given back.
func (r *followupRun) silence() followupVerdict {
	if v := r.take(); v.end != followupGo {
		return v
	}
	return followupVerdict{end: followupSilent, gapBack: true, why: "silent"}
}

// take deletes the row right before what cannot be undone, and reports how the row ended if it could not.
func (r *followupRun) take() followupVerdict {
	record, cancel := followupRecordContext(r.ctx)
	taken, err := followupTake(record, r.row.ID, r.token)
	cancel()
	switch {
	case err != nil:
		log.WithFields(r.fields()).Warn("[Followup] the row could not be taken for the send")
		return followupVerdict{end: followupDefer, due: followupNow().Add(followupBusyWait), gapBack: true, why: "take failed"}
	case !taken:
		return followupVerdict{end: followupGone, why: "no longer held"}
	}
	r.taken = true
	return followupVerdict{}
}

// deliver takes the row and posts the line as a reply to the member's own message. The take deletes the row
// before the send, so nothing that happens after the send (a failed write, a crash) can make the bot ask
// twice, and a /forgetme, a leave, an Off or a stale release that removed or took the row during the provider
// call means nothing is sent. A deleted source message retracts the follow-up; a rate limit, which sends
// nothing, puts the row back; any other failure, an unknown outcome included, leaves it deleted, because a
// lost follow-up is better than a second one.
func (r *followupRun) deliver(text string) followupVerdict {
	if hour := r.local().Hour(); hour < followupWindowStart || hour >= followupWindowEnd {
		return followupVerdict{end: followupDefer, due: followupNextTen(followupNow(), r.loc), gapBack: true, why: "outside the window"}
	}
	if chatIsQuiet(r.row.ChatID) {
		return followupVerdict{end: followupDefer, due: followupNow().Add(followupRetryWait), gapBack: true, why: "quiet"}
	}
	// A forget that landed during the provider call and whose delete failed is still honoured here.
	if v := r.checkForgotten(); v.end != followupGo {
		return v
	}
	if v := r.take(); v.end != followupGo {
		return v
	}
	job := chatJob{bot: r.b, chatID: r.row.ChatID, userID: r.row.UserID, messageID: r.row.MessageID, threadID: r.row.ThreadID}
	sent, err := chatSendReply(r.ctx, r.b, job, text)
	switch {
	case err == nil:
		r.afterSend(sent, text)
		return followupVerdict{end: followupSent}
	case chatReplyTargetGone(err):
		return followupVerdict{end: followupDrop, gapBack: true, why: "source deleted"}
	case errors.Is(err, ratelimit.ErrRateLimited) || followupIsTooManyRequests(err):
		return followupVerdict{end: followupDefer, due: followupNow().Add(followupBusyWait), gapBack: true, why: "rate limited"}
	}
	log.WithFields(r.fields()).Debugf("[Followup] the send failed: %s", chatSendErrClass(err))
	return followupDropped("send failed")
}

func followupIsTooManyRequests(err error) bool {
	var tgErr *gotgbot.TelegramError
	return errors.As(err, &tgErr) && tgErr.Code == 429
}

// afterSend books a posted line: the day is counted, and the line's ID and cleaned text are
// recorded in :mine and the topic's rolling transcript so a reply or follow-up keeps context. The
// row was already taken before the send. It runs on a context a shutdown cannot cancel, because the
// line is already out.
func (r *followupRun) afterSend(sent *gotgbot.Message, text string) {
	record, cancel := followupRecordContext(r.ctx)
	defer cancel()
	pipe := r.client.TxPipeline()
	key := r.dayKey()
	pipe.Incr(record, key)
	pipe.Expire(record, key, followupDayTTL)
	if _, err := pipe.Exec(record); err != nil {
		log.WithFields(r.fields()).Debugf("[Followup] the day count failed: %s", chatRedisErrClass(err))
	}
	if sent != nil {
		if err := chatRecordBotTurn(r.client, r.row.ChatID, r.row.ThreadID, chatHistoryEntry{
			Text:      text,
			MessageID: sent.MessageId,
			ReplyTo:   r.row.MessageID,
			At:        followupNow().Unix(),
		}); err != nil {
			log.WithFields(r.fields()).Debugf("[Followup] the line could not be remembered: %s", chatRedisErrClass(err))
		}
		chatKeepSent(record, r.client, r.row.ChatID, sent, chatOwnWord{
			AnsweredID: r.row.UserID, Thread: r.row.ThreadID, ReplyTo: []int64{r.row.MessageID}, Text: text,
		})
		chatRememberLine(r.client, r.row.ChatID, sent, chatOwnLine{UserID: r.row.UserID})
	}
	followupSentCount.Add(1)
}

// finish books the end of a row: the gap is given back when asked and taken, then the row is deleted, given
// back or left as the verdict says. Every write runs on a context a shutdown cannot cancel.
func (r *followupRun) finish(v followupVerdict) {
	if v.end == followupSent {
		return
	}
	record, cancel := followupRecordContext(r.ctx)
	defer cancel()
	if v.gapBack && r.gapTaken {
		if err := r.client.Del(record, presenceFollowupGapKey(r.row.ChatID)).Err(); err != nil {
			log.WithFields(r.fields()).Debugf("[Followup] the gap could not be given back: %s", chatRedisErrClass(err))
		}
	}
	var err error
	switch v.end {
	case followupDrop:
		if !r.taken {
			err = followupComplete(record, r.row.ID, r.token)
		}
		followupDroppedCount.Add(1)
	case followupGone:
		followupDroppedCount.Add(1)
	case followupSilent:
		followupSilentCount.Add(1)
	case followupDefer:
		if r.taken {
			err = r.restore(record, v.due)
		} else {
			err = followup.Release(record, r.row.ID, r.token, false, followupMaxAttempts, v.due)
		}
		followupDeferredCount.Add(1)
	case followupRetry:
		err = followup.Release(record, r.row.ID, r.token, true, followupMaxAttempts, followupNow().Add(followupRetryWait))
		followupFailedCount.Add(1)
	}
	if err != nil {
		log.WithFields(r.fields()).Warnf("[Followup] %s: the row could not be updated", v.why)
		return
	}
	log.WithFields(r.fields()).Debugf("[Followup] %s", v.why)
}

// restore puts a taken row back as pending, due at due: the send that followed the take never happened. A
// row of the same member and day stored meanwhile wins, and the follow-up is then dropped.
func (r *followupRun) restore(record context.Context, due time.Time) error {
	restored, err := followupRestore(record, r.row, due)
	if err == nil && !restored {
		log.WithFields(r.fields()).Debug("[Followup] a taken row could not be put back; the follow-up is dropped")
	}
	return err
}
