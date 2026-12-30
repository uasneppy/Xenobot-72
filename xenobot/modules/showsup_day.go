package modules

import (
	"context"
	"slices"
	"time"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// What a morning or night line takes from the daily memory (phase 61): the mood of the last closed day and,
// for the morning line where the admins allow it, one point of an earlier day. Everything that cannot be read
// leaves the line plain.

const (
	// showsUpDayBack is how many days back a point may come from; showsUpDayMoodBack how old the last closed
	// day may be for its mood: yesterday, or the day before while yesterday is not closed yet.
	showsUpDayBack     = 3
	showsUpDayMoodBack = 2
	// showsUpDaySaid is the most own lines shown beside a point.
	showsUpDaySaid = 10
	// showsUpDayOffers bounds how many removed points one line passes over.
	showsUpDayOffers = 3
)

// showsUpDay is the daily memory of one line. point.ID is 0 without a point.
type showsUpDay struct {
	chatID int64
	client *redis.Client
	// from is the oldest date a point may have, since that moment in Unix seconds.
	from  string
	since int64
	mood  string
	said  []string
	point daymem.Point
	// noted is the date of the point's day.
	noted time.Time
}

// showsUpDayOf reads what the line of this task takes; with Daily memory off it takes nothing and reads
// nothing. A point is marked offered here, and settle gives it back if the line is never sent.
func showsUpDayOf(ctx context.Context, client *redis.Client, task chatRitualTask,
	conv chatconv.Settings, settings presence.Settings,
) showsUpDay {
	d := showsUpDay{chatID: task.chatID, client: client}
	if !chatDaysSwitched(task.chatID, conv) {
		return d
	}
	loc, err := chatDaysClock(ctx, task.chatID)
	if err != nil {
		return d
	}
	today := dayDateOf(showsUpNow(), loc)
	d.from = dayShift(today, -showsUpDayBack)
	d.since = dayStart(d.from, loc).Unix()
	days, err := daymem.Recent(ctx, task.chatID, dayShift(today, -showsUpDayMoodBack))
	if err != nil {
		log.WithField("chat_id", task.chatID).Debug("[Chat] the last day could not be read for a ritual")
		return d
	}
	for _, day := range days { // Oldest first: the last closed day decides, its mood empty or not.
		if day.Kind == models.ChatDayDay {
			d.mood = day.Mood
		}
	}
	if task.kind != chatprompt.RitualMorning || !settings.RitualMemory {
		return d
	}
	// Asked before anything is offered: a point must not be used up while none may be said.
	if ok, err := d.allowed(ctx); err != nil || !ok {
		return d
	}
	d.offer(ctx)
	if d.point.ID != 0 {
		d.said = showsUpDayOwnLines(ctx, client, task.chatID, dayStart(dayShift(today, -1), loc).Unix())
	}
	return d
}

// offer takes the newest point that still stands. One removed meanwhile stays marked, so it is not asked for
// again; one that could not be checked is given back.
func (d *showsUpDay) offer(ctx context.Context) {
	for range showsUpDayOffers {
		point, ok, err := daymem.OfferMorning(ctx, d.chatID, d.from)
		if err != nil || !ok {
			return
		}
		d.point = point
		stands, err := d.stands(ctx)
		if stands {
			return
		}
		if err != nil {
			d.giveBack(ctx)
		}
		d.point = daymem.Point{}
		if err != nil {
			return
		}
	}
}

// allowed reports whether a point may be said at all: the switches on, read fresh, and no self-destructing
// messages (P61-14).
func (d *showsUpDay) allowed(ctx context.Context) (bool, error) {
	conv, err := chatDaysConvFresh(ctx, d.chatID)
	if err != nil || !chatDaysSwitched(d.chatID, conv) {
		return false, err
	}
	settings, err := showsUpRitualSwitch(ctx, d.chatID)
	if err != nil || !settings.RitualMemory {
		return false, err
	}
	destructs, err := chatDaysSelfDestruct(ctx, d.chatID)
	return err == nil && !destructs, err
}

// stands reports whether the offered point may still be said: allowed, still stored and nobody or nothing it
// came from taken back.
func (d *showsUpDay) stands(ctx context.Context) (bool, error) {
	if ok, err := d.allowed(ctx); err != nil || !ok {
		return false, err
	}
	days, err := daymem.Recent(ctx, d.chatID, d.from)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(days, func(day daymem.Day) bool {
		return slices.ContainsFunc(day.Points, func(p daymem.Point) bool { return p.ID == d.point.ID })
	})
	if i < 0 {
		return false, nil
	}
	if d.noted, err = time.Parse(chatDaysDateShape, days[i].Date); err != nil {
		return false, err
	}
	job := &dayJob{chatID: d.chatID, client: d.client}
	gone, err := job.takenBack(ctx, []daymem.Point{d.point}, d.since)
	if err != nil {
		return false, err
	}
	return !gone(d.point), nil
}

// ownWord adds to a kept line where its point came from, so that the line leaves with it.
func (d *showsUpDay) ownWord(w chatOwnWord) chatOwnWord {
	if d == nil || d.point.ID == 0 {
		return w
	}
	people := slices.Concat(d.point.About, d.point.Sources)
	slices.Sort(people)
	w.About = slices.DeleteFunc(slices.Compact(people), func(id int64) bool { return id == 0 })
	w.From = d.point.Messages
	return w
}

// settle gives the point back unless the line was sent, or may have been.
func (d *showsUpDay) settle(ctx context.Context, why string) {
	if d.point.ID != 0 && why != showsUpRitualSentWhy && why != showsUpRitualUnknownWhy {
		d.giveBack(ctx)
	}
}

func (d *showsUpDay) giveBack(ctx context.Context) {
	ctx, cancel := showsUpRecordContext(ctx)
	defer cancel()
	if err := daymem.ReturnMorning(ctx, d.chatID, d.point.ID); err != nil {
		log.WithField("chat_id", d.chatID).Debug("[Chat] the point of an unsent morning line could not be given back")
	}
}

// showsUpDayOwnLines is what the bot said since sinceUnix, the newest showsUpDaySaid, without the lines that
// answered somebody opted out, forgotten or a message taken back. None when that cannot be checked.
func showsUpDayOwnLines(ctx context.Context, client *redis.Client, chatID, sinceUnix int64) []string {
	words, err := chatOwnWords(ctx, client, chatID, sinceUnix)
	if err != nil {
		return nil
	}
	opted, err := daymem.OptedOut(ctx, chatID)
	if err != nil {
		return nil
	}
	stands, ok := chatOwnStanding(ctx, client, chatID, words)
	if !ok {
		return nil
	}
	var said []string
	for i := len(words) - 1; i >= 0 && len(said) < showsUpDaySaid; i-- {
		if w := words[i]; !chatOwnOptedOut(w, opted) && !lexguard.Check(w.Text).Blocked && stands(w) {
			said = append(said, w.Text)
		}
	}
	slices.Reverse(said)
	return said
}
