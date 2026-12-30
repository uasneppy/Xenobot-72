package modules

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/groupplan"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/wordrank"
)

// The group's plans as the daily memory's writer keeps them: the open ones are shown to it, and its answer
// holds what is new, changed or called off. chat_plan_worker.go posts the lines about them.

const (
	// dayPlansMax is how many plans a group keeps, dayPlanDaysAhead how far ahead one may be.
	dayPlansMax      = 5
	dayPlanDaysAhead = 60
	dayPlanMinRunes  = 3
	dayPlanMaxRunes  = 120
	// dayPlanSources is how many members must have taken part in a new plan.
	dayPlanSources = 2
)

// dayPlans are the open plans a call shows, numbered from 1 in this order.
type dayPlans struct{ open []groupplan.Plan }

// dayPlansOn reads the admins' Group plans switch fresh.
func dayPlansOn(ctx context.Context, chatID int64) (bool, error) {
	pres, err := presence.GetFresh(ctx, chatID)
	return err == nil && pres.PlansEnabled, err
}

// addPlans puts the open plans into the request while Group plans are on. A switch or list that cannot be
// read leaves the plans out of this call, and so unchanged.
func (j *dayJob) addPlans(r *dayRequest) {
	if on, err := dayPlansOn(j.ctx, j.chatID); err != nil || !on {
		return
	}
	open, err := groupplan.Open(j.ctx, j.chatID)
	if err != nil {
		log.WithField("chat_id", j.chatID).Debug("[Chat] the open plans could not be read")
		return
	}
	r.plans = &dayPlans{open: open}
	for i, p := range open {
		r.writer.Plans = append(r.writer.Plans, chatprompt.DayPlan{N: i + 1, What: p.What, Date: p.Date, Time: p.Time})
	}
}

func (r dayRequest) openPlanNumbers() []int {
	numbers := make([]int, len(r.writer.Plans))
	for i, p := range r.writer.Plans {
		numbers[i] = p.N
	}
	return numbers
}

// dayPlanCheck is what the entries of one answer are judged against.
type dayPlanCheck struct {
	j      *dayJob
	r      dayRequest
	kept   dayKeptOut
	people []dayPerson
	// unnamed is set when the members' names cannot be read: then no new phrase is taken.
	unnamed    bool
	now        time.Time
	today, far string
}

// syncPlans applies the answer's plans to the group's, then removes what was taken back since start.
func (j *dayJob) syncPlans(r dayRequest, answer chatprompt.DayAnswer, kept dayKeptOut, start int64) {
	if r.plans == nil || len(answer.Plans) == 0 || j.root.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(j.root), chatDaysWriteTimeout)
	defer cancel()
	if on, err := dayPlansOn(ctx, j.chatID); err != nil || !on {
		return
	}
	now := chatDaysNow()
	today := now.In(j.loc).Format(chatDaysDateShape)
	c := dayPlanCheck{j: j, r: r, kept: kept, people: j.ringPeople(), now: now, today: today, far: dayShift(today, dayPlanDaysAhead)}
	c.addMembers()
	plans := c.list(answer)
	if err := groupplan.Sync(ctx, j.chatID, plans); err != nil {
		log.WithField("chat_id", j.chatID).Warn("[Chat] the group's plans could not be written")
		return
	}
	j.takeBackPlans(ctx, plans, start)
}

// addMembers adds to the people whose names a phrase may not hold everybody the shown lines, notes and open
// plans are about or from: some are known to the writer only through those.
func (c *dayPlanCheck) addMembers() {
	var ids []int64
	for _, line := range c.r.lines {
		ids = dayUnion(ids, slices.Concat(line.about, line.sources))
	}
	for _, p := range c.r.plans.open {
		ids = dayUnion(ids, p.Sources)
	}
	rows, err := user.FindUsersByIDs(ids)
	if err != nil {
		c.unnamed = true
		return
	}
	for _, id := range ids {
		if name := rows[id].Name; name != "" {
			c.people = append(c.people, dayPerson{ID: id, Name: name})
		}
	}
}

// doubles reports whether a new entry repeats one of the plans.
func (c dayPlanCheck) doubles(a chatprompt.DayPlan, plans []groupplan.Plan) bool {
	what := chatPlainNames(a.What, c.r.numbered)
	return slices.ContainsFunc(plans, func(p groupplan.Plan) bool {
		return p.Date == a.Date && p.Time == a.Time && strings.EqualFold(p.What, what)
	})
}

// calledOff reports whether one of the lines can call a plan off: a member's message of this run.
func (c dayPlanCheck) calledOff(lines []int) bool {
	said := slices.DeleteFunc(slices.Clone(lines), func(n int) bool { return c.r.lines[n-1].note || c.r.lines[n-1].own })
	_, _, _, ok := c.from(said)
	return len(said) > 0 && ok
}

// list is the group's list after the answer: the open plans, changed or called off as its entries say, then
// the new ones up to dayPlansMax. An open plan no entry names stays as it is.
func (c dayPlanCheck) list(answer chatprompt.DayAnswer) []groupplan.Plan {
	open := c.r.plans.open
	after := slices.Clone(open)
	gone := make([]bool, len(open))
	seen := make([]bool, len(open))
	for _, a := range answer.Plans {
		if a.N == 0 || seen[a.N-1] {
			continue
		}
		seen[a.N-1] = true
		if a.Off {
			gone[a.N-1] = c.calledOff(a.Lines)
			continue
		}
		p, keep := c.changed(open[a.N-1], a)
		after[a.N-1], gone[a.N-1] = p, !keep
	}
	var stay, fresh []groupplan.Plan
	for i, p := range after {
		if !gone[i] {
			stay = append(stay, p)
		}
	}
	// The new ones come second, so that each is compared with the plans as they were and as they are now.
	for _, a := range answer.Plans {
		if a.N != 0 || c.doubles(a, open) || c.doubles(a, stay) || c.doubles(a, fresh) {
			continue
		}
		if p, ok := c.added(a); ok {
			fresh = append(fresh, p)
		}
	}
	return append(stay, fresh[:min(len(fresh), max(dayPlansMax-len(stay), 0))]...)
}

// inRange reports whether a plan may be made for or moved to date.
func (c dayPlanCheck) inRange(date string) bool { return date >= c.today && date <= c.far }

// text is the entry's phrase when it may be stored: plain, short and naming no member.
func (c dayPlanCheck) text(raw string) (string, bool) {
	what := chatPlainNames(raw, c.r.numbered)
	if n := utf8.RuneCountInString(what); c.unnamed || n < dayPlanMinRunes || n > dayPlanMaxRunes || !dayAcceptPoint(what) {
		return "", false
	}
	if len(dayPeopleInText(what, c.people)) > 0 {
		return "", false
	}
	for _, names := range c.kept.names {
		if slices.ContainsFunc(names, func(name string) bool { return wordrank.Mentions(what, name) }) {
			return "", false
		}
	}
	return what, true
}

// from is who and what the entry's lines are: the members who took part (the bot's own lines bring none), the
// messages and the topic of the first line. ok is false when a line's member is kept out of the memory.
func (c dayPlanCheck) from(lines []int) (sources, messages []int64, topic int64, ok bool) {
	sorted := slices.Sorted(slices.Values(lines))
	topicFound := false
	for _, n := range sorted {
		line := c.r.lines[n-1]
		if !topicFound && !line.note {
			topic, topicFound = line.item.Topic, true
		}
		messages = append(messages, line.messages...)
		if line.own && !line.note {
			continue
		}
		for _, id := range line.sources {
			at, forgotten := c.kept.forgotten[id]
			if c.kept.optedOut[id] || (forgotten && at >= c.lineTime(line)) {
				return nil, nil, 0, false
			}
			if id != 0 {
				sources = append(sources, id)
			}
		}
	}
	if !topicFound {
		for _, e := range c.j.ring {
			if slices.Contains(messages, e.MessageID) {
				topic = e.Thread
				break
			}
		}
	}
	return sources, messages, topic, true
}

// lineTime is when the oldest thing behind a line was said; 0 when that is not known.
func (c dayPlanCheck) lineTime(line dayLine) int64 {
	if !line.note {
		return line.at
	}
	var oldest int64
	for _, e := range c.j.ring {
		if slices.Contains(line.messages, e.MessageID) && (oldest == 0 || e.At < oldest) {
			oldest = e.At
		}
	}
	return oldest
}

// made is when the newest line the entry cites was said, a note's by the messages behind it; the run's time
// when none can be read.
func (c dayPlanCheck) made(lines []int) time.Time {
	var newest int64
	for _, n := range lines {
		line := c.r.lines[n-1]
		if !line.note {
			newest = max(newest, line.at)
			continue
		}
		for _, e := range c.j.ring {
			if slices.Contains(line.messages, e.MessageID) {
				newest = max(newest, e.At)
			}
		}
	}
	if newest <= 0 {
		return c.now
	}
	return time.Unix(newest, 0)
}

// due sets the next line of a plan made or moved by the lines.
func (c dayPlanCheck) due(p *groupplan.Plan, lines []int) {
	p.MadeAt = c.made(lines)
	if due, ok := planBefore(p.Date, p.Time, p.MadeAt, c.j.loc); ok {
		p.Next, p.DueAt = models.ChatPlanBefore, due
		return
	}
	p.Next, p.DueAt = models.ChatPlanAfter, planAfter(p.Date, c.j.loc)
}

// added is a new plan, when it may be stored.
func (c dayPlanCheck) added(a chatprompt.DayPlan) (groupplan.Plan, bool) {
	what, textOK := c.text(a.What)
	sources, messages, topic, ok := c.from(a.Lines)
	sources = dayUnion(nil, sources)
	if !textOK || !ok || !c.inRange(a.Date) || len(sources) < dayPlanSources {
		return groupplan.Plan{}, false
	}
	p := groupplan.Plan{
		ThreadID: topic, What: what, Date: a.Date, Time: a.Time,
		Sources: sources, Messages: dayUnion(nil, messages),
	}
	c.due(&p, a.Lines)
	return p, true
}

// changed is an open plan after its entry. A refused phrase keeps the old one. A plan a member moved to a day
// it may not have is not kept: its old day no longer stands. A day that has passed cannot be moved into the
// past, and a move with no member's line behind it is a slip: both change nothing.
func (c dayPlanCheck) changed(old groupplan.Plan, a chatprompt.DayPlan) (groupplan.Plan, bool) {
	p := old
	moved := a.Date != old.Date || a.Time != old.Time
	// A move with no line of a member behind it takes nothing away.
	stands := old.Date < c.today || !c.calledOff(a.Lines)
	if moved && (!c.inRange(a.Date) || !c.calledOff(a.Lines)) {
		return old, stands
	}
	sources, messages, _, ok := c.from(a.Lines)
	if !ok {
		return old, !moved
	}
	p.Sources, p.Messages = dayUnion(old.Sources, sources), dayUnion(old.Messages, messages)
	if what, ok := c.text(a.What); ok {
		p.What = what
	}
	if moved {
		p.Date, p.Time = a.Date, a.Time
		c.due(&p, a.Lines)
	}
	return p, true
}

// dayUnion is old followed by what more adds to it, each once.
func dayUnion(old, more []int64) []int64 {
	out := slices.Clone(old)
	for _, id := range more {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// takeBackPlans removes from the just written plans whoever and whatever was taken back while the call ran,
// and every plan once the switch or one of the owner's is off. A check that cannot be read is tried again; if
// it never can, the plans made from these messages go.
func (j *dayJob) takeBackPlans(ctx context.Context, plans []groupplan.Plan, start int64) {
	var sources, messages []int64
	for _, p := range plans {
		sources, messages = dayUnion(sources, p.Sources), dayUnion(messages, p.Messages)
	}
	for try := 0; ; try++ {
		err := j.dropTakenBackPlans(ctx, sources, messages, start)
		if err == nil {
			return
		}
		if try >= len(chatDaysCheckWaits) || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(chatDaysCheckWaits[try]):
		}
	}
	log.WithField("chat_id", j.chatID).Warn("[Chat] the written plans could not be checked; they are deleted")
	j.delete(ctx, "[Chat] unchecked plans could not be deleted", func(ctx context.Context) error {
		_, err := chatPlansDeleteMessage(ctx, j.chatID, messages...)
		return err
	})
}

func (j *dayJob) dropTakenBackPlans(ctx context.Context, sources, messages []int64, start int64) error {
	conv, err := chatDaysConvFresh(ctx, j.chatID)
	if err != nil {
		return err
	}
	on, err := dayPlansOn(ctx, j.chatID)
	if err != nil {
		return err
	}
	if !on || !chatDaysOwnerOn(conv) {
		_, err := chatDaysDeletePlans(ctx, j.chatID)
		return err
	}
	forgotten, forgotErr := j.forgottenSince(ctx, start)
	opted, optedErr := daymem.OptedOut(ctx, j.chatID)
	entries := make([]chatLogEntry, len(messages))
	for i, id := range messages {
		entries[i] = chatLogEntry{MessageID: id}
	}
	removed, removedErr := chatSummaryAIForgottenSet(ctx, j.client, j.chatID, entries)
	if err := errors.Join(forgotErr, optedErr, removedErr); err != nil {
		return err
	}
	var errs []error
	for _, id := range sources {
		if _, gone := forgotten[id]; gone || opted[id] {
			_, err := chatPlansDeleteMember(ctx, j.chatID, id)
			errs = append(errs, err)
		}
	}
	var gone []int64
	for _, id := range messages {
		if removed[id] {
			gone = append(gone, id)
		}
	}
	if len(gone) > 0 {
		_, err := chatPlansDeleteMessage(ctx, j.chatID, gone...)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
