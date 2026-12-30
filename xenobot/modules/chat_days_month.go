package modules

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/wordrank"
)

// Folding old days into months: one call over a month's points, and the days go only in the transaction that
// stores the month.

const (
	// chatDaysMonthAfter is how old, in days, every day of a month is before it is folded.
	chatDaysMonthAfter = 90
	// chatDaysMonthTTL outlives the day its key stands for.
	chatDaysMonthTTL = 48 * time.Hour
	// chatDaysMonthLeast is the fewest points an answer must bring to replace a month's days.
	chatDaysMonthLeast = 5
	// A month whose answer could not be used chatDaysMonthMaxTries times is passed over until its count,
	// which lives chatDaysMonthTryTTL from the last try, expires.
	chatDaysMonthMaxTries = 3
	chatDaysMonthTryTTL   = 30 * 24 * time.Hour
)

// month folds the chat's oldest due month, at most one month and one call a day: today's key is set once
// nothing is due or the provider was asked. A fold that stopped before that is tried again after
// chatDaysRetryWait, under the same key.
func (j *dayJob) month(today string) {
	key := chatDaysKey(j.chatID, "month:"+today)
	ctx, cancel := context.WithTimeout(j.ctx, chatRedisTimeout)
	defer cancel()
	// A task queued before another replica was done with the day finds the key.
	if n, err := j.client.Exists(ctx, key).Result(); err != nil || n > 0 {
		return
	}
	out, asked := dayStopped, false
	month, days, err := j.monthDue(dayShift(today, -chatDaysMonthAfter))
	switch {
	case err != nil:
		showsUpCount(&chatDaysShedCount, "days", "shed")
	case month == "":
		out = dayWritten
	default:
		out, asked = j.fold(month, days)
	}
	if j.unusable {
		j.countMonthTry(month)
	}
	switch {
	case asked || out == dayWritten:
		j.set(key, chatDaysMonthTTL)
	case out == dayStopped && j.root.Err() == nil:
		j.set(key, chatDaysRetryWait)
	}
}

// monthDue is the oldest due month that has not failed chatDaysMonthMaxTries times.
func (j *dayJob) monthDue(before string) (string, []daymem.Day, error) {
	from := ""
	for {
		month, days, err := daymem.MonthDue(j.ctx, j.chatID, from, before)
		if err != nil || month == "" {
			return "", nil, err
		}
		ctx, cancel := context.WithTimeout(j.ctx, chatRedisTimeout)
		tries, err := j.client.Get(ctx, chatDaysKey(j.chatID, "month:try:"+month)).Int()
		cancel()
		if err != nil && !errors.Is(err, redis.Nil) {
			return "", nil, err
		}
		if tries < chatDaysMonthMaxTries {
			return month, days, nil
		}
		first, err := time.Parse("2006-01", month)
		if err != nil {
			return "", nil, err
		}
		from = first.AddDate(0, 1, 0).Format("2006-01-02")
	}
}

// countMonthTry counts an answer for the month that could not be used.
func (j *dayJob) countMonthTry(month string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(j.ctx), chatRedisTimeout)
	defer cancel()
	key := chatDaysKey(j.chatID, "month:try:"+month)
	pipe := j.client.TxPipeline()
	pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, chatDaysMonthTryTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		log.WithField("chat_id", j.chatID).Debugf("[Chat] a month's try could not be counted: %s", chatRedisErrClass(err))
	}
}

// fold writes the month and replaces its days with it. asked reports that the provider was called. A month
// of no more notes than it may hold points is stored as it is, without a call; a call that brings too few
// usable points leaves the days.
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
	// Few enough already: a model could only lose some of them, or their links.
	if len(r.lines) <= chatprompt.MonthMaxPoints {
		return j.storeMonth(month, dayIDs, pointIDs, asPoints(r.lines)), false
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
		// A call that went out is the day's call, also when the job's time ended before the answer.
		return out, j.sent
	}
	// Read after the call, so a forget that landed during it is honoured.
	kept, err := j.keptOut(j.ctx)
	if err != nil {
		return dayStopped, true
	}
	citeMerged(&answer, r.lines)
	points, _ := j.accept(r, answer, kept, named)
	if len(points) < chatDaysMonthLeast {
		j.unusable = true
		showsUpCount(&chatDaysFailedCount, "days", "failed")
		log.WithField("chat_id", j.chatID).Debug("[Chat] a month's answer held too few usable points")
		return dayUnreadable, true
	}
	return j.storeMonth(month, dayIDs, pointIDs, points), true
}

// asPoints keeps a month's notes as its points, each with its own links.
func asPoints(lines []dayLine) []daymem.Point {
	points := make([]daymem.Point, len(lines))
	for i, l := range lines {
		points[i] = daymem.Point{
			Text: l.item.Text, About: l.about, Sources: l.sources, Messages: l.messages, Own: l.own, Fit: l.fit,
		}
	}
	return points
}

// citeMerged gives the links of every note that no point cites to each point that shares a rare word with
// it, else to the point it matches best, as if that point had cited it: a model that merged a repeat without
// citing it would leave nothing to remove it by. The note is ranked against the points, so that repeats of
// a topic do not make its words common. A note that shares no word with any point gives its links to nobody:
// what it said was dropped.
func citeMerged(answer *chatprompt.DayAnswer, lines []dayLine) {
	cited := map[int]bool{}
	texts := make([]string, len(answer.Points))
	for i, p := range answer.Points {
		texts[i] = p.Text
		for _, n := range p.Lines {
			cited[n] = true
		}
	}
	for i, l := range lines {
		// Raw messages are never merged repeats of a note.
		if cited[i+1] || !l.note {
			continue
		}
		hits := wordrank.Rank(l.item.Text, texts)
		rare := slices.DeleteFunc(slices.Clone(hits), func(h wordrank.Hit) bool { return !h.Rare })
		if len(rare) == 0 {
			rare = hits[:min(len(hits), 1)]
		}
		for _, h := range rare {
			answer.Points[h.Index].Lines = append(answer.Points[h.Index].Lines, i+1)
		}
	}
}

// monthPeople frames the request of a month with everybody its notes are about, most of whom are no longer
// in the log: their first names come from the users table. It returns everybody the notes are linked to,
// by their full names too, for matching names in the answer.
func (j *dayJob) monthPeople(r *dayRequest, month string, linked []int64) ([]dayPerson, error) {
	slices.Sort(linked)
	linked = slices.Compact(linked)
	rows, err := user.FindUsersByIDs(linked)
	if err != nil {
		return nil, err
	}
	logged := map[int64]string{}
	for _, e := range j.ring {
		logged[e.UserID] = e.Name
	}
	about := map[int64]bool{}
	for _, l := range r.lines {
		for _, id := range l.about {
			about[id] = true
		}
	}
	var people []chatLogEntry
	var named []dayPerson
	number := map[int64]int{}
	for _, id := range linked {
		full := rows[id].Name
		// The name in the log is the one the group knows; the users table also holds surnames.
		shown := logged[id]
		if first := strings.Fields(full); shown == "" && len(first) > 0 {
			shown = first[0]
		}
		if shown == "" {
			continue
		}
		if full != "" {
			named = append(named, dayPerson{ID: id, Name: full})
		}
		if shown != full {
			named = append(named, dayPerson{ID: id, Name: shown})
		}
		if about[id] {
			people = append(people, chatLogEntry{UserID: id, Name: shown})
			number[id] = len(people)
		}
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
