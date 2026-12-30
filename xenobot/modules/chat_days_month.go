package modules

import (
	"context"
	"slices"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// Folding old days into months: one call over a month's points, and the days go only in the transaction that
// stores the month.

const (
	// chatDaysMonthAfter is how old, in days, every day of a month is before it is folded.
	chatDaysMonthAfter = 90
	// chatDaysMonthTTL outlives the day its key stands for.
	chatDaysMonthTTL = 48 * time.Hour
)

// month folds the chat's oldest due month, at most one month and one call a day: today's key is set once
// nothing is due or the provider was asked. A fold that stopped before that is tried again after
// chatDaysRetryWait, under the same key.
func (j *dayJob) month(today string) {
	out, asked := dayStopped, false
	month, days, err := daymem.MonthDue(j.ctx, j.chatID, dayShift(today, -chatDaysMonthAfter))
	switch {
	case err != nil:
		showsUpCount(&chatDaysShedCount, "days", "shed")
	case month == "":
		out = dayWritten
	default:
		out, asked = j.fold(month, days)
	}
	key := chatDaysKey(j.chatID, "month:"+today)
	switch {
	case asked || out == dayWritten:
		j.set(key, chatDaysMonthTTL)
	case out == dayStopped && j.root.Err() == nil:
		j.set(key, chatDaysRetryWait)
	}
}

// fold writes the month and replaces its days with it. asked reports that the provider was called. A month
// with no points is stored without a call; a call that brings no usable point leaves the days.
func (j *dayJob) fold(month string, days []daymem.Day) (out dayOutcome, asked bool) {
	provider, model, ok, err := chatDaysPermit(j.ctx, j.chatID)
	switch {
	case err != nil:
		return dayStopped, false
	case !ok:
		return dayHeld, false
	}
	opted, err := daymem.OptedOut(j.ctx, j.chatID)
	if err != nil {
		return dayStopped, false
	}
	forgotten, err := j.forgottenSince(j.ctx, time.Now().Add(-chatForgotSetTTL).Unix())
	if err != nil {
		return dayStopped, false
	}
	keptBack := func(id int64) bool {
		_, left := forgotten[id]
		return left || opted[id]
	}

	var r dayRequest
	var dayIDs, pointIDs, linked []int64
	for _, d := range days {
		dayIDs = append(dayIDs, d.ID)
		// A month stored before stands for all of its days, so its notes go without a date.
		on := d.Date
		if d.Kind == "month" {
			on = ""
		}
		for _, p := range d.Points {
			pointIDs = append(pointIDs, p.ID)
			// A removal that failed earlier is finished here.
			if slices.ContainsFunc(slices.Concat(p.About, p.Sources), keptBack) {
				continue
			}
			linked = append(append(linked, p.About...), p.Sources...)
			r.lines = append(r.lines, dayLine{
				item: chatprompt.DayItem{Note: true, On: on, Text: p.Text}, about: p.About, sources: p.Sources,
				messages: p.Messages, note: true, own: p.Own, fit: p.Fit,
			})
		}
	}
	if len(r.lines) == 0 {
		return j.storeMonth(month, dayIDs, pointIDs, nil), false
	}
	switch chatReserveChat(j.client, j.chatID, chatDaysBudgetFamily, chatDaysChatHourlyBudget, chatDaysGlobalHourlyBudget) {
	case chatBudgetCapped:
		showsUpCount(&chatDaysCappedCount, "days", "capped")
		return dayStopped, false
	case chatBudgetFault:
		return dayStopped, false
	}
	named, err := j.monthPeople(&r, month, linked)
	if err != nil {
		return dayStopped, false
	}
	answer, out := j.ask(provider, model, chatprompt.MonthStatic(), chatprompt.MonthMaxPoints, r)
	if out != dayWritten {
		return out, out != dayStopped
	}
	// Read after the call, so a forget that landed during it is honoured.
	kept, err := j.keptOut(j.ctx)
	if err != nil {
		return dayStopped, true
	}
	points, _ := j.accept(r, answer, kept, named)
	if len(points) == 0 {
		showsUpCount(&chatDaysFailedCount, "days", "failed")
		log.WithField("chat_id", j.chatID).Debug("[Chat] a month's answer held no usable point")
		return dayUnreadable, true
	}
	return j.storeMonth(month, dayIDs, pointIDs, points), true
}

// monthPeople frames the request of a month with everybody its points are linked to, most of whom are no
// longer in the log: their names come from the users table. It returns them for matching names in the answer.
func (j *dayJob) monthPeople(r *dayRequest, month string, linked []int64) ([]dayPerson, error) {
	slices.Sort(linked)
	linked = slices.Compact(linked)
	rows, err := user.FindUsersByIDs(linked)
	if err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(linked))
	for _, id := range linked {
		names[id] = rows[id].Name
	}
	// The name in the log is the one the group knows.
	for _, e := range j.ring {
		if _, ok := names[e.UserID]; ok {
			names[e.UserID] = e.Name
		}
	}
	var people []chatLogEntry
	var named []dayPerson
	number := map[int64]int{}
	for _, id := range linked {
		if names[id] == "" {
			continue
		}
		people = append(people, chatLogEntry{UserID: id, Name: names[id]})
		named = append(named, dayPerson{ID: id, Name: names[id]})
		number[id] = len(people)
	}
	for _, l := range r.lines {
		for _, id := range l.about {
			if n := number[id]; n != 0 {
				l.item.About = append(l.item.About, n)
			}
		}
		r.writer.Items = append(r.writer.Items, l.item)
	}
	j.frame(j.ctx, r, people)
	first, err := time.Parse("2006-01", month)
	if err != nil {
		return nil, err
	}
	r.writer.Date = first.Format("January 2006")
	return named, nil
}

// storeMonth replaces the days with the month while the switches still hold. A removal during the call
// changed what was read, so nothing is stored; one after the write finds the points by their links.
func (j *dayJob) storeMonth(month string, dayIDs, pointIDs []int64, points []daymem.Point) dayOutcome {
	if j.root.Err() != nil {
		return dayStopped
	}
	_, _, ok, err := chatDaysAllowed(j.ctx, j.chatID)
	switch {
	case err != nil:
		return dayStopped
	case !ok:
		return dayHeld
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(j.root), chatDaysWriteTimeout)
	defer cancel()
	stored, err := daymem.StoreMonth(ctx, j.chatID, month, dayIDs, pointIDs, points)
	if err != nil {
		log.WithField("chat_id", j.chatID).Warn("[Chat] a month of the daily memory could not be written")
		return dayStopped
	}
	if !stored {
		return dayStopped
	}
	return dayWritten
}
