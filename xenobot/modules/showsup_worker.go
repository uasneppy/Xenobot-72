package modules

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reminder"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// The Shows Up worker (Phase 39, P39-07, P39-18). One loop, started in postInit right after the follow-up loop,
// delivers the due reminders of the remind command (showsup_remind.go): in the member's private chat, a forward of
// the message they reacted to and one line with a jump button. Each row is claimed by token and taken (deleted) right
// before the forward, so a restart, a second replica, a shutdown or a failed write can lose a reminder but never send
// it twice, and a /forgetme, a leave, a removed reaction or an Off that deleted or took the row first means nothing is
// sent. The loop adds no shutdown drain: its context is the conversation pool's, every row it handles is counted in
// chatJobs, and its row writes run on a context a shutdown cannot cancel. It needs no provider. Each tick also runs
// the ritual cycle (showsup_ritual.go), which hands the due morning and night lines to the ritual lane and needs one.

var (
	showsUpWorkerMu sync.Mutex
	// showsUpWorkerDone is closed when the running loop ended; nil before the first start.
	showsUpWorkerDone chan struct{}
)

var (
	// showsUpRemindProcess handles one claimed row; a variable so the goroutine reaches the sends only through it
	// (TestCommandRepliesStayInsideTheHandler) and a test can install another.
	showsUpRemindProcess = showsUpRemindProcessRow
	// showsUpRemindTake deletes a claimed row by its token and reports whether it did, and showsUpRemindSwitch reads
	// the group's switches fresh; variables so a test can make them fail.
	showsUpRemindTake   = reminder.Take
	showsUpRemindSwitch = presence.GetFresh

	// showsUpTick is the time between two cycles. showsUpRemindBatch is the rows one cycle claims,
	// showsUpRemindStaleClaim the age after which a claim belongs to a worker that stopped and
	// showsUpRemindCycleGuard the age of a cycle after which it starts no more rows. showsUpRemindJobTimeout bounds one
	// row (a paced getChatMember, a paced forward and a paced line), so a cycle starts its last row before 4 minutes
	// and ends it before 4 minutes 30 seconds, plus its 5 s writes: inside the 10 minute stale release.
	showsUpTick             = time.Minute
	showsUpRemindBatch      = 10
	showsUpRemindStaleClaim = 10 * time.Minute
	showsUpRemindCycleGuard = 4 * time.Minute
	showsUpRemindJobTimeout = 30 * time.Second
	// showsUpRemindBusyWait is the delay after an answer that could not be read or a rate limit.
	showsUpRemindBusyWait = 10 * time.Minute
	// showsUpRemindOverdueDays is how many local days after its due day a reminder is still delivered.
	showsUpRemindOverdueDays = 2
	// showsUpRemindWindowStart and showsUpRemindWindowEnd are the local hours between which a reminder is delivered.
	showsUpRemindWindowStart = 9
	showsUpRemindWindowEnd   = 21

	// The reminder counters of the delivery (P39-23), in memory per replica; a dropped row counts in
	// showsUpRemindDroppedCount (showsup_remind.go).
	showsUpRemindSentCount     atomic.Int64
	showsUpRemindDeferredCount atomic.Int64
)

// StartShowsUpWorker starts the Shows Up loop: one tick at once, then one per showsUpTick until the conversation
// pool's context ends. It returns at once while a loop runs, so a second call starts no second loop, and it starts a
// new one after the pool was restored. There is no stop function: StopChat's cancel ends the loop, and a row cut off
// before its take stays claimed until the stale release.
func StartShowsUpWorker(b *gotgbot.Bot) {
	showsUpWorkerMu.Lock()
	defer showsUpWorkerMu.Unlock()
	if showsUpWorkerRunning() {
		return
	}
	ctx, every, done := chatContext(), showsUpTick, make(chan struct{})
	showsUpWorkerDone = done
	go func() {
		defer close(done)
		defer error_handling.RecoverFromPanic("showsUpWorker", "Presence")
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			showsUpTickRecovered(ctx, b)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// showsUpTickRecovered runs one tick; a panic in it ends that tick, not the loop.
func showsUpTickRecovered(ctx context.Context, b *gotgbot.Bot) {
	defer error_handling.RecoverFromPanic("showsUpTick", "Presence")
	showsUpTickOnce(ctx, b)
}

// showsUpWorkerRunning reports whether a loop runs; the caller holds showsUpWorkerMu.
func showsUpWorkerRunning() bool {
	if showsUpWorkerDone == nil {
		return false
	}
	select {
	case <-showsUpWorkerDone:
		return false
	default:
		return true
	}
}

// showsUpTickOnce is one tick of the loop: the reminder cycle, the ritual cycle, then the birthday greeting cycle
// (presence_community.go), which needs no provider, and the holiday greetings (showsup_holiday.go). It starts by storing the AI usage counts (ai_usage.go).
func showsUpTickOnce(ctx context.Context, b *gotgbot.Bot) {
	aiUsageFlush(ctx)
	// One chat under a Telegram limit of its own must not hold up the rows of the others.
	ctx = ratelimit.ShortChatWait(ctx)
	runShowsUpRemindCycle(ctx, b)
	runShowsUpRitualCycle(ctx, b)
	runShowsUpBirthdayCycle(ctx, b)
	runShowsUpHolidayCycle(ctx, b)
	runDaysCycle(ctx)
	runRecallSweepCycle(ctx)
	runKnowledgeEmbedSweepCycle(ctx)
}

// runShowsUpRemindCycle releases the stale claims, then claims the due reminders and handles them one after another
// (P39-07). It returns how many rows it claimed. Without Redis it claims nothing, so every row waits and none is lost.
func runShowsUpRemindCycle(ctx context.Context, b *gotgbot.Bot) int {
	if ctx.Err() != nil || chatDraining.Load() {
		return 0
	}
	start := showsUpNow()
	if !showsUpRemindReleaseStale(ctx, start) || chatRedisClient() == nil {
		return 0
	}
	token := reminder.NewClaimToken()
	rows := showsUpRemindClaim(ctx, start, token)
	for _, row := range rows {
		showsUpHandleRow(ctx, b, row, token, start)
	}
	return len(rows)
}

// showsUpRemindReleaseStale gives back the claims of a worker that stopped, free; false when it could not.
func showsUpRemindReleaseStale(ctx context.Context, start time.Time) bool {
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	if _, err := reminder.ReleaseStale(record, start.Add(-showsUpRemindStaleClaim)); err != nil {
		log.Debug("[Presence] the stale reminder claims could not be released")
		return false
	}
	return true
}

// showsUpRemindClaim claims up to showsUpRemindBatch due rows with the token; none on an error.
func showsUpRemindClaim(ctx context.Context, start time.Time, token string) []models.ChatReminder {
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	rows, err := reminder.ClaimDue(record, start, showsUpRemindBatch, token)
	if err != nil {
		log.Debug("[Presence] the due reminders could not be claimed")
		return nil
	}
	return rows
}

// showsUpHandleRow runs one claimed row as a job of the conversation pool: counted in chatJobs before chatDraining is
// read, given back free when the process drains or the cycle ran long.
func showsUpHandleRow(ctx context.Context, b *gotgbot.Bot, row models.ChatReminder, token string, start time.Time) {
	if showsUpNow().Sub(start) > showsUpRemindCycleGuard {
		showsUpRemindGiveBack(ctx, row, token, row.DueAt)
		return
	}
	chatJobs.start()
	defer chatJobs.finish()
	if chatDraining.Load() {
		showsUpRemindGiveBack(ctx, row, token, row.DueAt)
		return
	}
	func() {
		defer error_handling.RecoverFromPanic("showsUpRemindProcess", "Presence")
		showsUpRemindProcess(b, row, token)
	}()
}

// showsUpRemindGiveBack hands a claimed row back as pending, due at due, with no attempt counted.
func showsUpRemindGiveBack(ctx context.Context, row models.ChatReminder, token string, due time.Time) {
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	// Release counts no attempt here, so the maximum it would apply to a counted one is never used.
	if err := reminder.Release(record, row.ID, token, false, 1, due); err != nil {
		log.WithFields(log.Fields{"chat_id": row.ChatID, "user_id": row.UserID}).Debug("[Presence] a reminder could not be given back")
	}
}

// showsUpRemindNextTen is the next 10:00 the delivery window allows: today's when the local hour is before the window
// opens, else tomorrow's.
func showsUpRemindNextTen(now time.Time, loc *time.Location) time.Time {
	local := now.In(loc)
	next := time.Date(local.Year(), local.Month(), local.Day(), showsUpRemindDueHour, 0, 0, 0, loc)
	if local.Hour() >= showsUpRemindWindowStart {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// showsUpRemindOutcome is how a step of a row ended it.
type showsUpRemindOutcome int

const (
	// showsUpRemindNext means the row goes on to the next step.
	showsUpRemindNext showsUpRemindOutcome = iota
	// showsUpRemindDrop means the row must not be sent: it is taken (deleted) by its token.
	showsUpRemindDrop
	// showsUpRemindLost means the row was deleted or taken over by someone else: nothing is written.
	showsUpRemindLost
	// showsUpRemindLater gives the row back free (or, once taken, puts it back), due at the verdict's time.
	showsUpRemindLater
	// showsUpRemindDone means the reminder was forwarded.
	showsUpRemindDone
)

// showsUpRemindStep is a step's answer.
type showsUpRemindStep struct {
	outcome showsUpRemindOutcome
	due     time.Time
	why     string
}

// showsUpRemindJob is the state of one row's job.
type showsUpRemindJob struct {
	b      *gotgbot.Bot
	row    models.ChatReminder
	token  string
	root   context.Context
	ctx    context.Context
	client *redis.Client
	loc    *time.Location
	taken  bool // the row was deleted by showsUpRemindTake: a later "later" restores it
}

func (j *showsUpRemindJob) now() time.Time { return showsUpNow().In(j.loc) }

func (j *showsUpRemindJob) busy(why string) showsUpRemindStep {
	return showsUpRemindStep{outcome: showsUpRemindLater, due: showsUpNow().Add(showsUpRemindBusyWait), why: why}
}

func showsUpRemindDropStep(why string) showsUpRemindStep {
	return showsUpRemindStep{outcome: showsUpRemindDrop, why: why}
}

// showsUpRemindProcessRow handles one claimed row in the design's order (P39-07): overdue, the Staff Group, the
// switch, the window, the forget marker, the member, the forget marker again, then the take and the forward. Every row
// ends in exactly one of: forwarded, dropped, given back.
func showsUpRemindProcessRow(b *gotgbot.Bot, row models.ChatReminder, token string) {
	defer error_handling.RecoverFromPanic("showsUpRemindProcessRow", "Presence")
	root := chatContext()
	ctx, cancel := context.WithTimeout(ratelimit.ShortChatWait(root), showsUpRemindJobTimeout)
	defer cancel()
	job := &showsUpRemindJob{b: b, row: row, token: token, root: root, ctx: ctx, client: chatRedisClient()}
	if job.client == nil {
		job.end(job.busy("no redis"))
		return
	}
	job.loc = chatClock(ctx, row.ChatID)
	steps := []func() showsUpRemindStep{
		job.overdue, job.group, job.window, job.forgotten, job.cancelled, job.member, job.forgotten, job.cancelled,
	}
	for _, step := range steps {
		if result := step(); result.outcome != showsUpRemindNext {
			job.end(result)
			return
		}
	}
	job.end(job.forward())
}

// overdue drops a reminder whose due day, in the group's zone, is more than showsUpRemindOverdueDays days ago.
func (j *showsUpRemindJob) overdue() showsUpRemindStep {
	due := j.row.DueAt.In(j.loc)
	last := time.Date(due.Year(), due.Month(), due.Day()+showsUpRemindOverdueDays, 0, 0, 0, 0, j.loc)
	if j.now().Format(time.DateOnly) > last.Format(time.DateOnly) {
		return showsUpRemindDropStep("overdue")
	}
	return showsUpRemindStep{}
}

// group drops a reminder of a Staff Group or of a group whose Remind switch is off, read fresh; an unreadable answer
// for either waits (WR-02).
func (j *showsUpRemindJob) group() showsUpRemindStep {
	switch row := presenceStaffLookup(j.row.ChatID); {
	case row == presenceUnknownStaffGroup:
		return j.busy("staff group unreadable")
	case row != nil:
		return showsUpRemindDropStep("staff group")
	}
	settings, err := showsUpRemindSwitch(j.ctx, j.row.ChatID)
	switch {
	case err != nil:
		return j.busy("switch unreadable")
	case !settings.ReactRemind:
		return showsUpRemindDropStep("remind off")
	}
	return showsUpRemindStep{}
}

// window gives a reminder back, due at the next 10:00, outside 09:00 to 21:00 of the group's zone.
func (j *showsUpRemindJob) window() showsUpRemindStep {
	if hour := j.now().Hour(); hour < showsUpRemindWindowStart || hour >= showsUpRemindWindowEnd {
		return showsUpRemindStep{outcome: showsUpRemindLater, due: showsUpRemindNextTen(showsUpNow(), j.loc), why: "outside the window"}
	}
	return showsUpRemindStep{}
}

// forgotten drops a reminder created at or before the member's forget marker (a /forgetme or a seen leave whose
// delete could not reach this row); a marker that cannot be read waits. It runs again right before the take, so a
// forget during the member read is honoured too.
func (j *showsUpRemindJob) forgotten() showsUpRemindStep {
	at, err := chatForgottenAt(j.ctx, j.client, j.row.ChatID, j.row.UserID)
	switch {
	case err != nil:
		return j.busy("forget marker unreadable")
	case at > 0 && j.row.CreatedAt.Unix() <= at:
		return showsUpRemindDropStep("member forgotten")
	}
	return showsUpRemindStep{}
}

// cancelled drops a reminder whose 🫡 cancel tombstone is set (a removal while a forward was taken or a delete that
// raced Restore); an unreadable tombstone waits.
func (j *showsUpRemindJob) cancelled() showsUpRemindStep {
	cancelled, err := showsUpRemindIsCancelled(j.ctx, j.client, j.row.ChatID, j.row.MessageID, j.row.UserID)
	switch {
	case err != nil:
		return j.busy("cancel marker unreadable")
	case cancelled:
		return showsUpRemindDropStep("reminder cancelled")
	}
	return showsUpRemindStep{}
}

// member reads the member's live status through the conversation pacer: someone who left, was kicked or is
// restricted out of the group, and a Telegram 4xx other than 429, drop the reminder; an answer that cannot be read
// waits; a shutdown gives the row back unchanged.
func (j *showsUpRemindJob) member() showsUpRemindStep {
	var found gotgbot.ChatMember
	err := chatPaced(j.ctx, j.row.ChatID, func(callCtx context.Context) error {
		var getErr error
		found, getErr = j.b.GetChatMemberWithContext(callCtx, j.row.ChatID, j.row.UserID, nil)
		return getErr
	})
	if err != nil {
		if j.root.Err() != nil {
			return showsUpRemindStep{outcome: showsUpRemindLater, due: j.row.DueAt, why: "shutdown"}
		}
		if isTelegramClientError(err) {
			return showsUpRemindDropStep("member not found")
		}
		return j.busy("member unreadable")
	}
	if found == nil {
		return j.busy("member unreadable")
	}
	return showsUpRemindMemberStep(found.MergeChatMember())
}

// showsUpRemindMemberStep judges a member's live record: in the group goes on, gone drops, anything else waits.
func showsUpRemindMemberStep(merged gotgbot.MergedChatMember) showsUpRemindStep {
	switch merged.Status {
	case gotgbot.ChatMemberStatusCreator, gotgbot.ChatMemberStatusAdministrator, gotgbot.ChatMemberStatusMember:
		return showsUpRemindStep{}
	case gotgbot.ChatMemberStatusRestricted:
		if merged.IsMember {
			return showsUpRemindStep{}
		}
		return showsUpRemindDropStep("member restricted out")
	case gotgbot.ChatMemberStatusLeft, gotgbot.ChatMemberStatusKicked:
		return showsUpRemindDropStep("member left")
	}
	return showsUpRemindStep{outcome: showsUpRemindLater, due: showsUpNow().Add(showsUpRemindBusyWait), why: "member status unknown"}
}

// forward takes the row and forwards the message to the member's private chat. The take deletes the row before the
// forward, so nothing after it (a failed write, a crash) can send the reminder twice, and a row someone else deleted
// or took first sends nothing. A rate limit, which forwards nothing, puts the row back due in ten minutes; a 400 (the
// message is gone or protected), a 403 (the member blocked the bot) and any other failure, an unknown outcome
// included, leave it deleted, because a lost reminder is better than a second one.
func (j *showsUpRemindJob) forward() showsUpRemindStep {
	record, cancel := showsUpRecordContext(j.ctx)
	taken, err := showsUpRemindTake(record, j.row.ID, j.token)
	cancel()
	switch {
	case err != nil:
		log.WithFields(j.fields()).Warn("[Presence] the reminder could not be taken for the forward")
		return j.busy("take failed")
	case !taken:
		return showsUpRemindStep{outcome: showsUpRemindLost, why: "no longer held"}
	}
	j.taken = true
	var copied *gotgbot.Message
	err, issued := showsUpPaced(j.ctx, j.row.UserID, func(callCtx context.Context) error {
		var forwardErr error
		copied, forwardErr = j.b.ForwardMessageWithContext(callCtx, j.row.UserID, j.row.ChatID, j.row.MessageID, nil)
		return forwardErr
	})
	switch {
	case err == nil:
		j.line(copied)
		return showsUpRemindStep{outcome: showsUpRemindDone, why: "forwarded"}
	case !issued && j.root.Err() != nil:
		return showsUpRemindStep{outcome: showsUpRemindLater, due: j.row.DueAt, why: "shutdown"}
	case !issued || showsUpRateLimited(err):
		return j.busy("rate limited")
	}
	log.WithFields(j.fields()).Debugf("[Presence] the reminder forward failed: %s", chatSendErrClass(err))
	return showsUpRemindDropStep("forward failed")
}

// line sends the one line that follows the forward, in reply to the forwarded copy, with the jump button when the
// group is a supergroup. It is best effort: the forward was the reminder, so a failure here is only logged.
func (j *showsUpRemindJob) line(copied *gotgbot.Message) {
	title := ""
	if chat, err := chats.GetChatBasicInfoCachedContext(j.ctx, j.row.ChatID); err == nil && chat != nil {
		title = chat.ChatName
	}
	text := chatCannedTextWith(j.row.ChatID, "showsup_remind_line", i18n.TranslationParams{"group": showsUpRemindTitle(title, j.row.ChatID)})
	if text == "" {
		return
	}
	opts := &gotgbot.SendMessageOpts{LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true}}
	if copied != nil {
		opts.ReplyParameters = &gotgbot.ReplyParameters{MessageId: copied.MessageId, AllowSendingWithoutReply: true}
	}
	if markup := showsUpRemindKeyboard(j.row.ChatID, j.row.MessageID); markup != nil {
		opts.ReplyMarkup = *markup
	}
	// The line has no second chance, so a short limit of the member's own chat is waited out.
	err := chatPaced(ratelimit.WaitForChat(j.ctx), j.row.UserID, func(callCtx context.Context) error {
		_, sendErr := j.b.SendMessageWithContext(callCtx, j.row.UserID, text, opts)
		return sendErr
	})
	if err != nil {
		log.WithFields(j.fields()).Debugf("[Presence] the reminder line was not sent: %s", chatSendErrClass(err))
	}
}

func (j *showsUpRemindJob) fields() log.Fields {
	return log.Fields{"chat_id": j.row.ChatID, "user_id": j.row.UserID}
}

// end books how the row ended: a forwarded reminder is counted, a dropped row is taken by its token (unless the
// forward already took it), and a row given back is released free, or put back with its ID once it was taken (only
// a rate limit, which forwarded nothing, does that). Every write runs on a context a shutdown cannot cancel.
func (j *showsUpRemindJob) end(result showsUpRemindStep) {
	record, cancel := showsUpRecordContext(j.ctx)
	defer cancel()
	var err error
	switch result.outcome {
	case showsUpRemindDone:
		showsUpCount(&showsUpRemindSentCount, "remind", "sent")
	case showsUpRemindDrop:
		if !j.taken {
			_, err = showsUpRemindTake(record, j.row.ID, j.token)
		}
		showsUpCount(&showsUpRemindDroppedCount, "remind", "dropped")
	case showsUpRemindLost:
		showsUpCount(&showsUpRemindDroppedCount, "remind", "dropped")
	case showsUpRemindLater:
		if j.taken {
			if cancelled, cErr := showsUpRemindIsCancelled(record, j.client, j.row.ChatID, j.row.MessageID, j.row.UserID); cErr == nil && cancelled {
				showsUpCount(&showsUpRemindDroppedCount, "remind", "dropped")
				log.WithFields(j.fields()).Debug("[Presence] taken reminder was cancelled, not restored")
				return
			}
			var restored bool
			if restored, err = reminder.Restore(record, j.row, result.due); err == nil && !restored {
				log.WithFields(j.fields()).Debug("[Presence] a taken reminder could not be put back; it is dropped")
			}
		} else {
			err = reminder.Release(record, j.row.ID, j.token, false, 1, result.due)
		}
		showsUpCount(&showsUpRemindDeferredCount, "remind", "deferred")
	}
	if err != nil {
		log.WithFields(j.fields()).Warnf("[Presence] %s: the reminder could not be updated", result.why)
		return
	}
	log.WithFields(j.fields()).Debugf("[Presence] reminder: %s", result.why)
}
