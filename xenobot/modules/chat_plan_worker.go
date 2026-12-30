package modules

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/groupplan"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// The lines about a group's plans (phase 61): one before a plan and one the day after, in the topic it was
// made in. It runs on the follow-up loop's tick and shares the follow-ups' window, day cap and quiet period.
// A row is claimed by token and taken right before its send, so no line is ever posted twice.

const (
	planBudgetFamily = "plan:b"
	// planSendKey notes in Redis which claim is sending; every delete of the chat's plans deletes it first
	// (chatDaysDeletePlans), so a line that was never sent does not bring a deleted plan back.
	planSendKey = "plan:send"

	// planBeforeClock is when the line before a plan with no time goes, planEveningHour when a line that
	// would fall before planEarliestHour or at planLatestHour or later goes, the evening before.
	planBeforeClock  = 11
	planAfterClock   = 11
	planLead         = 3 * time.Hour
	planEarliestHour = 10
	planLatestHour   = 21
	planEveningHour  = 19
	// A plan made less than planNotice before its line's moment gets none, and a line before that is planLate
	// past its moment is not sent. planLate is under planLead, so a late one never goes once the plan has
	// begun. The line after may wait planAfterDays.
	planNotice    = 6 * time.Hour
	planLate      = 2 * time.Hour
	planAfterDays = 2
	// planMaxAttempts is the failed tries after which a line counts as silent.
	planMaxAttempts = 3
)

var (
	planChatHourlyBudget   int64 = 4
	planGlobalHourlyBudget int64 = 60

	// planProcess handles one claimed row; a variable so the goroutine reaches the send only through it
	// (TestCommandRepliesStayInsideTheHandler).
	planProcess = planProcessRow

	planSentCount     atomic.Int64
	planSilentCount   atomic.Int64
	planDroppedCount  atomic.Int64
	planDeferredCount atomic.Int64
	planFailedCount   atomic.Int64
)

// planStatsSection is the plan part of the developer /stats.
func planStatsSection() string {
	return fmt.Sprintf(
		"\n    <b>Plan lines:</b> sent %d, silent %d, dropped %d, deferred %d, failed %d",
		planSentCount.Load(), planSilentCount.Load(), planDroppedCount.Load(), planDeferredCount.Load(),
		planFailedCount.Load(),
	)
}

// planMoment is when the line before a plan goes: three hours before its time, or at 11:00 that day when it
// has none. A moment at night becomes 19:00 the evening before. clock is "" or HH:MM.
func planMoment(date, clock string, loc *time.Location) (time.Time, bool) {
	day, err := time.Parse(chatDaysDateShape, date)
	if err != nil {
		return time.Time{}, false
	}
	at := func(days, hour, minute int) time.Time {
		return time.Date(day.Year(), day.Month(), day.Day()+days, hour, minute, 0, 0, loc)
	}
	if clock == "" {
		return at(0, planBeforeClock, 0), true
	}
	t, err := time.Parse("15:04", clock)
	if err != nil {
		return time.Time{}, false
	}
	moment := at(0, t.Hour(), t.Minute()).Add(-planLead)
	if moment.Before(at(0, planEarliestHour, 0)) || !moment.Before(at(0, planLatestHour, 0)) {
		return at(-1, planEveningHour, 0), true
	}
	return moment, true
}

// planBefore is planMoment for a plan made at made; ok is false when that is too late to announce it.
func planBefore(date, clock string, made time.Time, loc *time.Location) (due time.Time, ok bool) {
	due, ok = planMoment(date, clock, loc)
	if !ok || due.Sub(made) < planNotice {
		return time.Time{}, false
	}
	return due, true
}

// planAfter is when the line after a plan goes: 11:00 the next day. Zero for a string that is no date.
func planAfter(date string, loc *time.Location) time.Time {
	day, err := time.Parse(chatDaysDateShape, date)
	if err != nil {
		return time.Time{}
	}
	return time.Date(day.Year(), day.Month(), day.Day()+1, planAfterClock, 0, 0, 0, loc)
}

// runPlanCycle claims the due plan lines and handles them one after another. It returns how many it claimed.
func runPlanCycle(ctx context.Context, b *gotgbot.Bot) int {
	ctx = ratelimit.ShortChatWait(ctx)
	if ctx.Err() != nil || chatDraining.Load() || !chatAnyProviderConfigured() {
		return 0
	}
	start := followupNow()
	record, cancel := followupRecordContext(ctx)
	defer cancel()
	if _, err := groupplan.ReleaseStale(record, start.Add(-followupStaleClaim)); err != nil {
		log.Debug("[Plan] the stale claims could not be released")
		return 0
	}
	if chatRedisClient() == nil {
		return 0
	}
	token := followup.NewClaimToken()
	plans, err := groupplan.ClaimDue(record, start, followupBatch, token)
	if err != nil {
		log.Debug("[Plan] the due plans could not be claimed")
		return 0
	}
	for _, plan := range plans {
		planHandle(ctx, b, plan, token, start)
	}
	return len(plans)
}

// planHandle runs one claimed row as a job of the conversation pool.
func planHandle(ctx context.Context, b *gotgbot.Bot, plan groupplan.Plan, token string, start time.Time) {
	chatJobs.start()
	defer chatJobs.finish()
	if chatDraining.Load() || followupNow().Sub(start) > followupCycleGuard {
		record, cancel := followupRecordContext(ctx)
		defer cancel()
		if err := groupplan.Release(record, plan.ID, token, plan.DueAt, false); err != nil {
			log.WithField("chat_id", plan.ChatID).Debug("[Plan] a row could not be released")
		}
		return
	}
	defer error_handling.RecoverFromPanic("planProcess", "Chat")
	planProcess(b, plan, token)
}

// planRun is the state of one row's job. The verdicts are the follow-ups'.
type planRun struct {
	b        *gotgbot.Bot
	plan     groupplan.Plan
	token    string
	root     context.Context
	ctx      context.Context
	client   *redis.Client
	loc      *time.Location
	conv     chatconv.Settings
	sources  []int64 // the plan's members who have not been forgotten since it was made
	gapTaken bool
}

func (r *planRun) before() bool     { return r.plan.Next == models.ChatPlanBefore }
func (r *planRun) local() time.Time { return followupNow().In(r.loc) }
func (r *planRun) fields() log.Fields {
	return log.Fields{"chat_id": r.plan.ChatID, "row_id": r.plan.ID}
}

func (r *planRun) later(d time.Duration, why string) followupVerdict {
	return followupVerdict{end: followupDefer, due: followupNow().Add(d), gapBack: true, why: why}
}

func (r *planRun) shutdown() followupVerdict { return r.later(0, "shutdown") }

func planProcessRow(b *gotgbot.Bot, plan groupplan.Plan, token string) {
	defer error_handling.RecoverFromPanic("planProcessRow", "Chat")
	root := chatContext()
	ctx, cancel := context.WithTimeout(ratelimit.ShortChatWait(root), followupJobTimeout)
	defer cancel()
	run := &planRun{b: b, plan: plan, token: token, root: root, ctx: ctx, client: chatRedisClient()}
	run.finish(run.decide())
}

// decide runs the steps in order and returns the first that ends the row.
func (r *planRun) decide() followupVerdict {
	if r.client == nil {
		return r.later(followupBusyWait, "no redis")
	}
	loc, err := chatDaysClock(r.ctx, r.plan.ChatID)
	if err != nil {
		return r.later(followupBusyWait, "zone unreadable")
	}
	r.loc = loc
	for _, step := range []func() followupVerdict{
		r.checkLate, r.checkStaff, r.checkSwitches, r.checkSelfDestruct, r.checkRemoved, r.checkTiming, r.takeGate,
		r.checkBreakerAndBudgets,
	} {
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

// checkLate moves a line before whose moment passed more than planLate ago on to the line after, without a word, and
// drops a line after that is more than two days late. A moment still ahead, as after a change of the group's
// zone, is waited for.
func (r *planRun) checkLate() followupVerdict {
	if r.before() {
		moment, ok := planMoment(r.plan.Date, r.plan.Time, r.loc)
		switch {
		case !ok:
			return followupDropped("unreadable day")
		case followupNow().Sub(moment) > planLate:
			return r.silence("too late")
		case followupNow().Before(moment):
			return r.wait(moment)
		}
		return followupVerdict{}
	}
	after := planAfter(r.plan.Date, r.loc)
	if after.IsZero() || followupNow().After(after.AddDate(0, 0, planAfterDays)) {
		return followupDropped("overdue")
	}
	if followupNow().Before(after) {
		return r.wait(after)
	}
	return followupVerdict{}
}

func (r *planRun) wait(until time.Time) followupVerdict {
	return followupVerdict{end: followupDefer, due: until, gapBack: true, why: "not yet"}
}

// checkStaff drops the plan of a Staff Group. A group that cannot be told apart from one waits.
func (r *planRun) checkStaff() followupVerdict {
	switch row := presenceStaffLookup(r.plan.ChatID); {
	case row == presenceUnknownStaffGroup:
		return r.later(followupBusyWait, "staff group unreadable")
	case row != nil:
		return followupDropped("staff group")
	}
	return followupVerdict{}
}

// checkSelfDestruct makes the plan wait while the group's members' messages delete themselves (P61-14): no
// line is written from them then.
func (r *planRun) checkSelfDestruct() followupVerdict {
	destructs, err := chatDaysSelfDestruct(r.ctx, r.plan.ChatID)
	switch {
	case err != nil:
		return r.later(followupBusyWait, "deletion rules unreadable")
	case destructs:
		return r.later(followupRetryWait, "messages self-destruct")
	}
	return followupVerdict{}
}

// checkSwitches drops the plan of a group whose switches are off, all read fresh. Staff Groups are checkStaff's
// business: an answer that cannot be read must not delete a plan here.
func (r *planRun) checkSwitches() followupVerdict {
	conv, err := chatDaysConvFresh(r.ctx, r.plan.ChatID)
	if err != nil {
		return r.later(followupBusyWait, "switches unreadable")
	}
	if !chatDaysOwnerOn(conv) || !chatProviderConfigured(conv.Provider) {
		return followupDropped("daily memory off")
	}
	on, err := dayPlansOn(r.ctx, r.plan.ChatID)
	if err != nil {
		return r.later(followupBusyWait, "switches unreadable")
	}
	if !on {
		return followupDropped("group plans off")
	}
	r.conv = conv
	return followupVerdict{}
}

// checkRemoved drops a plan one of whose messages was taken back, or whose members were all forgotten since it
// was made or have opted out: a delete that could not run then must not be undone by a line now. An unreadable mark waits, and
// a lexguard-blocked phrase never goes out.
func (r *planRun) checkRemoved() followupVerdict {
	if lexguard.Check(r.plan.What).Blocked {
		return followupDropped("lexical policy")
	}
	entries := make([]chatLogEntry, len(r.plan.Messages))
	for i, id := range r.plan.Messages {
		entries[i] = chatLogEntry{MessageID: id}
	}
	removed, err := chatSummaryAIForgottenSet(r.ctx, r.client, r.plan.ChatID, entries)
	if err != nil {
		return r.later(followupBusyWait, "marks unreadable")
	}
	if slices.ContainsFunc(r.plan.Messages, func(id int64) bool { return removed[id] }) {
		return followupDropped("message taken back")
	}
	opted, err := daymem.OptedOut(r.ctx, r.plan.ChatID)
	if err != nil {
		return r.later(followupBusyWait, "opt-outs unreadable")
	}
	r.sources = r.sources[:0]
	for _, id := range r.plan.Sources {
		at, err := chatForgottenAt(r.ctx, r.client, r.plan.ChatID, id)
		if err != nil {
			return r.later(followupBusyWait, "marks unreadable")
		}
		if !opted[id] && (at == 0 || at < r.plan.MadeAt.Unix()) {
			r.sources = append(r.sources, id)
		}
	}
	if len(r.sources) == 0 {
		return followupDropped("members forgotten")
	}
	return followupVerdict{}
}

// checkTiming defers during a quiet time or a lockdown and outside the 09:00 to 21:00 window.
func (r *planRun) checkTiming() followupVerdict {
	if presenceHushed(r.plan.ChatID) {
		return r.later(followupRetryWait, "quiet or lockdown")
	}
	if hour := r.local().Hour(); hour < followupWindowStart || hour >= followupWindowEnd {
		return followupVerdict{end: followupDefer, due: followupNextTen(followupNow(), r.loc), gapBack: true, why: "outside the window"}
	}
	return followupVerdict{}
}

func (r *planRun) dayKey() string {
	return presenceFollowupDayKey(r.plan.ChatID, r.local().Format(followupDayKeyForm))
}

// takeGate applies the day's cap and the gap the follow-ups share.
func (r *planRun) takeGate() followupVerdict {
	gateCtx, cancel := context.WithTimeout(r.ctx, chatRedisTimeout)
	defer cancel()
	result, err := followupGateScript.Run(gateCtx, r.client, []string{
		presenceFollowupGapKey(r.plan.ChatID), r.dayKey(),
	}, followupDayCap, int64(followupGap.Seconds())).Int()
	switch {
	case err != nil:
		log.WithFields(r.fields()).Debugf("[Plan] gate failed: %s", chatRedisErrClass(err))
		return r.later(followupBusyWait, "gate unreadable")
	case result == 2:
		return followupVerdict{end: followupDefer, due: followupTomorrowTen(followupNow(), r.loc), why: "day cap"}
	case result == 1:
		return r.later(followupGap, "gap held")
	}
	r.gapTaken = true
	return followupVerdict{}
}

func (r *planRun) checkBreakerAndBudgets() followupVerdict {
	if chatBreaker(r.conv.Provider).isPaused(r.plan.ChatID, raidNow()) {
		return r.later(followupRetryWait, "provider paused")
	}
	if chatReserveChat(r.client, r.plan.ChatID, planBudgetFamily, planChatHourlyBudget, planGlobalHourlyBudget) != chatBudgetReserved {
		return r.later(followupRetryWait, "budget")
	}
	return followupVerdict{}
}

// room is the topic's latest messages and the bot's own lines in it, oldest first. checkSwitches has just
// required the Message log to be on.
func (r *planRun) room() []chatprompt.RoomLine {
	lines, err := chatRoomLines(r.ctx, r.client, r.plan.ChatID, r.plan.ThreadID, 0, 0, r.loc)
	if err != nil {
		log.WithFields(r.fields()).Debugf("[Plan] the topic's messages could not be read: %s", chatRedisErrClass(err))
	}
	words, err := chatOwnWords(r.ctx, r.client, r.plan.ChatID, 0)
	if err != nil {
		log.WithFields(r.fields()).Debugf("[Plan] the own lines could not be read: %s", chatRedisErrClass(err))
		return lines
	}
	words = slices.DeleteFunc(words, func(w chatOwnWord) bool { return w.Thread != r.plan.ThreadID })
	words = words[max(len(words)-followupRoomLines, 0):]
	for _, w := range words {
		marks := chatOwnMarks(w)
		if _, ok := chatSummaryCheckInputMarkers(r.ctx, r.client, r.plan.ChatID, marks, false); !ok || lexguard.Check(w.Text).Blocked {
			continue
		}
		at := time.Unix(w.At, 0)
		lines = append(lines, chatprompt.RoomLine{
			Turn: chatprompt.Turn{Bot: true, Text: w.Text, At: at}, Day: at.In(r.loc).Format(followupDayLayout),
		})
	}
	slices.SortStableFunc(lines, func(a, b chatprompt.RoomLine) int { return a.At.Compare(b.At) })
	return lines[max(len(lines)-followupRoomLines, 0):]
}

// request builds the one provider request: the shared persona text, the group's usual dynamic block with the
// line's instruction, and the plan and the room as untrusted notes.
func (r *planRun) request() chatRequest {
	const shape = "Monday, " + followupDayLayout
	today := r.local().Format(shape)
	when := r.plan.Date
	if day, err := time.Parse(chatDaysDateShape, r.plan.Date); err == nil {
		when = day.Format(shape)
	}
	if r.plan.Time != "" {
		when += " " + r.plan.Time
	}
	group, code := chatSelfStartedChat(r.ctx, r.b, r.plan.ChatID, r.plan.ThreadID, r.local().Format(followupDayLayout))
	user := chatprompt.PlanUser(r.plan.What, when, today, r.room())
	if reminder := chatprompt.ReplyLanguageReminder(group.ReplyLanguage); reminder != "" {
		user += "\n\n" + reminder
	}
	return chatRequest{
		Static:    chatprompt.StaticFor(code),
		Dynamic:   chatprompt.PlanDynamic(group, r.before()),
		User:      user,
		MaxTokens: chatprompt.FollowupMaxTokens,
	}
}

// ask makes the one provider call and returns the line to post. None of its failures counts toward the
// group's breaker.
func (r *planRun) ask() (string, followupVerdict) {
	req := r.request()
	answer, err := chatConverse(r.ctx, r.root, chatCall{Lane: aiusage.LanePlan, ChatID: r.plan.ChatID}, r.conv.Provider, req)
	if err != nil {
		if r.root.Err() != nil {
			return "", r.shutdown()
		}
		log.WithFields(r.fields()).Debugf("[Plan] the provider failed: %s", chatErrorClass(err))
		return "", r.failed("provider error")
	}
	if answer.Outcome == chatRefused {
		return "", r.failed("refused")
	}
	text := chatFilterReplyMax(answer.Text, chatprompt.ChimeMaxRunes)
	if text == "" || chatIsSilenceReply(answer.Text) || chatIsSilenceReply(text) {
		return "", r.silence("silent")
	}
	guarded, _, status := chatGuardEnforce(r.ctx, r.root, chatGuardSpec[string]{
		Lane:     aiusage.LanePlan,
		ChatID:   r.plan.ChatID,
		Provider: r.conv.Provider,
		Req:      req,
		Initial:  text,
		Texts:    []string{text},
		Parse: chatGuardParsePlain(func(a chatAnswer) string {
			return chatFilterReplyMax(a.Text, chatprompt.ChimeMaxRunes)
		}),
	})
	if status == chatGuardShutdown && r.root.Err() != nil {
		return "", r.shutdown()
	}
	if status != chatGuardOK || chatIsSilenceReply(guarded) {
		return "", r.silence("nothing to say")
	}
	return guarded, followupVerdict{}
}

// failed is a try the provider failed or refused: the line is asked again later, and the third such try
// counts as silence.
func (r *planRun) failed(why string) followupVerdict {
	planFailedCount.Add(1)
	if r.plan.Attempts+1 >= planMaxAttempts {
		return r.silence(why)
	}
	v := r.later(followupRetryWait, why)
	v.end = followupRetry
	return v
}

// silence takes the row as a sent line does and says nothing: the line before moves on to the line after, the
// line after deletes the plan.
func (r *planRun) silence(why string) followupVerdict {
	if v := r.take(); v.end != followupGo {
		return v
	}
	return followupVerdict{end: followupSilent, gapBack: true, why: why}
}

// take moves the row past this line, before what cannot be undone.
func (r *planRun) take() followupVerdict {
	record, cancel := followupRecordContext(r.ctx)
	defer cancel()
	taken, err := groupplan.Take(record, r.plan, r.token, planAfter(r.plan.Date, r.loc))
	switch {
	case err != nil:
		log.WithFields(r.fields()).Warn("[Plan] the row could not be taken")
		return r.later(followupBusyWait, "take failed")
	case !taken:
		return followupVerdict{end: followupGone, why: "no longer held"}
	}
	return followupVerdict{}
}

// deliver checks again what may have changed during the provider call, takes the row and posts the line in the
// plan's topic, with no reply target and no sound. A send Telegram surely did not receive puts the row back; an
// unknown outcome leaves it taken, because a lost line is better than a second one.
func (r *planRun) deliver(text string) followupVerdict {
	for _, step := range []func() followupVerdict{
		r.checkLate, r.checkTiming, r.checkStaff, r.checkSwitches, r.checkSelfDestruct, r.checkRemoved,
	} {
		if v := step(); v.end != followupGo {
			v.gapBack = true
			return v
		}
	}
	record, cancel := followupRecordContext(r.ctx)
	defer cancel()
	sendKey := chatDaysKey(r.plan.ChatID, planSendKey)
	if err := r.client.Set(record, sendKey, r.token+strconv.FormatInt(r.plan.ID, 10), followupStaleClaim).Err(); err != nil {
		return r.later(followupBusyWait, "no redis")
	}
	if v := r.take(); v.end != followupGo {
		return v
	}
	var sent *gotgbot.Message
	err, issued := showsUpPaced(r.ctx, r.plan.ChatID, func(callCtx context.Context) error {
		var sendErr error
		sent, sendErr = r.b.SendMessageWithContext(callCtx, r.plan.ChatID, text, &gotgbot.SendMessageOpts{
			MessageThreadId:     r.plan.ThreadID,
			DisableNotification: true,
			LinkPreviewOptions:  &gotgbot.LinkPreviewOptions{IsDisabled: true},
		})
		return sendErr
	})
	// The gap is given back only when the line surely is not out.
	notSent := true
	switch {
	case err == nil:
		r.afterSend(sent, text)
		return followupVerdict{end: followupSent}
	case !issued || (r.root.Err() == nil && showsUpRateLimited(err)):
		r.untake()
	case chatIsThreadNotFound(err):
		r.remove()
	default:
		notSent = isTelegramClientError(err)
		log.WithFields(r.fields()).Debugf("[Plan] the send failed: %s", chatSendErrClass(err))
	}
	planFailedCount.Add(1)
	return followupVerdict{end: followupGone, gapBack: notSent, why: "not sent"}
}

// remove deletes the plan whatever its state.
func (r *planRun) remove() {
	record, cancel := followupRecordContext(r.ctx)
	defer cancel()
	if err := groupplan.Delete(record, r.plan.ChatID, r.plan.ID); err != nil {
		log.WithFields(r.fields()).Debug("[Plan] a plan could not be deleted")
	}
}

// untake puts a taken line back after a send that never happened. The take may have deleted the row, so the
// switches and marks are read again, and so is the send note a wipe of the memory removes.
func (r *planRun) untake() {
	record, cancel := followupRecordContext(r.ctx)
	defer cancel()
	r.ctx = record
	// A Staff Group or deletion rules that cannot be read do not lose the line: the next claim reads them
	// again before anything is posted.
	if row := presenceStaffLookup(r.plan.ChatID); row != nil && row != presenceUnknownStaffGroup {
		r.remove()
		return
	}
	for _, step := range []func() followupVerdict{r.checkSwitches, r.checkRemoved} {
		switch v := step(); v.end {
		case followupGo:
		case followupDrop:
			r.remove()
			return
		default:
			return
		}
	}
	held, err := r.client.Get(record, chatDaysKey(r.plan.ChatID, planSendKey)).Result()
	if err != nil || held != r.token+strconv.FormatInt(r.plan.ID, 10) {
		return
	}
	plan := r.plan
	plan.Sources = r.sources
	if _, err := groupplan.Untake(record, plan, followupNow().Add(followupBusyWait)); err != nil {
		log.WithFields(r.fields()).Debug("[Plan] a line could not be put back")
	}
}

// afterSend books a posted line: the day is counted and the line is remembered as the bot's own words.
func (r *planRun) afterSend(sent *gotgbot.Message, text string) {
	planSentCount.Add(1)
	record, cancel := followupRecordContext(r.ctx)
	defer cancel()
	pipe := r.client.TxPipeline()
	key := r.dayKey()
	pipe.Incr(record, key)
	pipe.Expire(record, key, followupDayTTL)
	if _, err := pipe.Exec(record); err != nil {
		log.WithFields(r.fields()).Debugf("[Plan] the day count failed: %s", chatRedisErrClass(err))
	}
	if sent == nil {
		return
	}
	if err := chatRecordBotTurn(r.client, r.plan.ChatID, r.plan.ThreadID, chatHistoryEntry{
		Text: text, MessageID: sent.MessageId, At: followupNow().Unix(),
	}); err != nil {
		log.WithFields(r.fields()).Debugf("[Plan] the line could not be remembered: %s", chatRedisErrClass(err))
	}
	chatRememberLine(r.client, r.plan.ChatID, sent, chatOwnLine{})
	chatKeepSent(record, r.client, r.plan.ChatID, sent, chatOwnWord{
		Thread: r.plan.ThreadID, About: r.plan.Sources, From: r.plan.Messages, Text: text,
	})
}

// finish books the end of a row on a context a shutdown cannot cancel.
func (r *planRun) finish(v followupVerdict) {
	if v.end == followupSent {
		return
	}
	record, cancel := followupRecordContext(r.ctx)
	defer cancel()
	if v.gapBack && r.gapTaken {
		if err := r.client.Del(record, presenceFollowupGapKey(r.plan.ChatID)).Err(); err != nil {
			log.WithFields(r.fields()).Debugf("[Plan] the gap could not be given back: %s", chatRedisErrClass(err))
		}
	}
	var err error
	switch v.end {
	case followupDrop:
		planDroppedCount.Add(1)
		err = groupplan.Drop(record, r.plan.ID, r.token)
	case followupDefer, followupRetry:
		planDeferredCount.Add(1)
		err = groupplan.Release(record, r.plan.ID, r.token, v.due, v.end == followupRetry)
	case followupSilent:
		planSilentCount.Add(1)
	default:
	}
	if err != nil {
		log.WithFields(r.fields()).Debug("[Plan] a row could not be written back")
	}
	log.WithFields(r.fields()).Debugf("[Plan] %s", v.why)
}
