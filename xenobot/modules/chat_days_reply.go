package modules

import (
	"context"
	"slices"
	"time"
	"unicode/utf8"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/daydate"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/wordrank"
)

// What a reply and a chime-in read of the daily memory. Reading does not care whether writing is paused; it
// stops only when the switches say off (a Staff Group and a moved supergroup included). Nothing here filters
// by person: forgetting removes from the store.

const (
	// chatDaysViewed is how many past days every reply sees, chatDaysTodayNotes how many of today's notes.
	chatDaysViewed     = 7
	chatDaysTodayNotes = 20
	// chatDaysOlderPoints bounds the points one lookup reads; chatDaysOlderMax the days or months it adds,
	// within chatDaysOlderRunes characters.
	chatDaysOlderPoints = 2000
	chatDaysOlderMax    = 7
	chatDaysOlderRunes  = 9000
)

// chatDaysLimits is how much of the daily memory one request carries.
type chatDaysLimits struct{ viewed, today, older, olderRunes int }

// chatDaysLimitsOf gives Featherless less: its plans have a 32K context and no fallback from a request that is
// too large.
func chatDaysLimitsOf(provider string) chatDaysLimits {
	if provider == chatconv.ProviderFeatherless {
		return chatDaysLimits{viewed: 2, today: 8, older: 2, olderRunes: 3000}
	}
	return chatDaysLimits{chatDaysViewed, chatDaysTodayNotes, chatDaysOlderMax, chatDaysOlderRunes}
}

// chatDaysContext is the daily memory of one job: the days in view, today's notes and the older days looked up.
type chatDaysContext struct {
	View  chatprompt.DaysView
	Today []string
	Older []chatprompt.DayMemory
}

// chatDaysFor reads the chat's daily memory for one request. ask is what the member asked, "" for no lookup of
// older days; provider is the one the request goes to. It is the zero value with Daily memory off and when the
// days cannot be read; older days that cannot be read are left out. The reads end early enough to leave the
// send its time.
func chatDaysFor(ctx context.Context, chatID int64, provider, ask string) chatDaysContext {
	optional, cancelOptional := chatOptionalCallContext(ctx)
	defer cancelOptional()
	ctx, cancel := context.WithTimeout(optional, chatDaysReadTimeout)
	defer cancel()
	if !chatDaysOn(ctx, chatID) {
		return chatDaysContext{}
	}
	limits := chatDaysLimitsOf(provider)
	loc := chatClock(ctx, chatID)
	now := chatDaysNow().In(loc)
	today := dayDateOf(now, loc)
	from := dayShift(today, -limits.viewed)
	stored, err := chatDaysRead(ctx, chatID, from)
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the daily memory could not be read for a reply")
		return chatDaysContext{}
	}
	out := chatDaysView(stored, today, limits)
	out.View.Now = now
	if ask == "" {
		return out
	}
	older, err := daymem.Older(ctx, chatID, from, chatDaysOlderPoints)
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] older days could not be read for a reply")
		return out
	}
	out.Older = chatDaysLookup(older, ask, out.View, from, limits)
	return out
}

// chatDaysStored is what the view is made of: the days and notes from a date on, the dates from then with
// nothing left to write (a deleted one among them) and the first day remembered.
type chatDaysStored struct {
	rows   []daymem.Day
	closed map[string]bool
	first  string
}

func chatDaysRead(ctx context.Context, chatID int64, from string) (s chatDaysStored, err error) {
	if s.rows, err = daymem.Recent(ctx, chatID, from); err != nil {
		return s, err
	}
	if s.closed, err = daymem.Closed(ctx, chatID, from); err != nil {
		return s, err
	}
	_, s.first, err = daymem.Count(ctx, chatID)
	return s, err
}

// chatDaysView turns the stored rows of the last days into what a request shows. A date still in notes after
// its day ended is that day, not closed yet; the running day's notes are never a day.
func chatDaysView(stored chatDaysStored, today string, limits chatDaysLimits) chatDaysContext {
	out := chatDaysContext{View: chatprompt.DaysView{Today: today}}
	// The mood is the last closed day's, and only until the next one closes.
	moodFrom := dayShift(today, -2)
	// Switched on today, with nothing closed yet, the memory starts today.
	since := stored.first
	at := map[string]int{}
	for _, row := range stored.rows {
		if row.Date > today {
			continue
		}
		if since == "" || row.Date < since {
			since = row.Date
		}
		if row.Kind == models.ChatDayNotes && row.Date == today {
			points := chatDayPointTexts(row)
			out.Today = points[max(len(points)-limits.today, 0):]
			continue
		}
		i, seen := at[row.Date]
		if !seen {
			date, err := time.Parse(chatDaysDateShape, row.Date)
			if err != nil {
				continue
			}
			i = len(out.View.Days)
			at[row.Date] = i
			out.View.Days = append(out.View.Days, chatprompt.DayMemory{Date: date})
		}
		day := &out.View.Days[i]
		day.Points = append(day.Points, chatDayPointTexts(row)...)
		if row.Kind == models.ChatDayNotes {
			day.Open, day.Quiet = true, false
			continue
		}
		day.Quiet = !day.Open && row.Messages < chatDaysQuiet
		if row.Date >= moodFrom {
			out.View.Mood = row.Mood
		}
	}
	if lexguard.Check(out.View.Mood).Blocked {
		out.View.Mood = ""
	}
	if since == "" {
		since = today
	}
	out.View.Since, _ = time.Parse(chatDaysDateShape, since)
	for back := limits.viewed; back > 0; back-- {
		date := dayShift(today, -back)
		if _, shown := at[date]; shown || date < since {
			continue
		}
		missed, err := time.Parse(chatDaysDateShape, date)
		switch {
		case err != nil:
		case stored.closed[date]:
			out.View.Missing = append(out.View.Missing, missed)
		default:
			out.View.Unwritten = append(out.View.Unwritten, missed)
		}
	}
	return out
}

func chatDayPointTexts(row daymem.Day) []string {
	return chatFilterLexClean(chatDayRawTexts(row))
}

func chatDayRawTexts(row daymem.Day) []string {
	texts := make([]string, len(row.Points))
	for i, p := range row.Points {
		texts[i] = p.Text
	}
	return texts
}

// chatDaysLookup picks the older days and months for a question: the days it names that are not stored, the
// days of the ranges it names, and those sharing a word with it. from is the first date in view.
func chatDaysLookup(rows []daymem.Day, ask string, view chatprompt.DaysView, from string, limits chatDaysLimits,
) []chatprompt.DayMemory {
	// The points are filtered only once a day is picked.
	memories := make([]chatprompt.DayMemory, len(rows))
	points := 0
	for i, row := range rows {
		date, _ := time.Parse(chatDaysDateShape, row.Date)
		memory := chatprompt.DayMemory{Date: date, Month: row.Kind == models.ChatDayMonth}
		memory.Quiet = !memory.Month && row.Messages < chatDaysQuiet
		if !memory.Quiet {
			memory.Points = chatDayRawTexts(row)
		}
		memories[i] = memory
		points += len(row.Points)
	}
	now, err := time.Parse(chatDaysDateShape, view.Today)
	if err != nil {
		return nil
	}
	ranges := daydate.Find(ask, now)

	// A named day with no row is said to be missing. Days in view are worded by the view, and past a lookup
	// that was cut short nothing is known.
	since := view.Since.Format(chatDaysDateShape)
	oldest := ""
	if points >= chatDaysOlderPoints && len(rows) > 0 {
		oldest = rows[len(rows)-1].Date
	}
	var unknown []chatprompt.DayMemory
	for _, named := range ranges {
		date := named.From.Format(chatDaysDateShape)
		if !named.From.Equal(named.To) || date >= view.Today || date < oldest || (date >= from && date >= since) {
			continue
		}
		if !slices.ContainsFunc(memories, func(m chatprompt.DayMemory) bool { return chatDaysOverlap(m, named) }) {
			unknown = append(unknown, chatprompt.DayMemory{Date: named.From, Missing: true})
		}
	}
	return chatDaysPick(view.Now, memories, unknown, ranges, ask, limits)
}

// chatDaysSpan is the first and last day a day or month covers.
func chatDaysSpan(m chatprompt.DayMemory) (first, last time.Time) {
	if m.Month {
		return m.Date, m.Date.AddDate(0, 1, -1)
	}
	return m.Date, m.Date
}

func chatDaysOverlap(m chatprompt.DayMemory, named daydate.Range) bool {
	first, last := chatDaysSpan(m)
	return !first.After(named.To) && !last.Before(named.From)
}

// chatDaysDistance is how far a day or month is from the day its range means most, 0 without one.
func chatDaysDistance(m chatprompt.DayMemory, ranges []daydate.Range) time.Duration {
	best := time.Duration(-1)
	first, last := chatDaysSpan(m)
	for _, named := range ranges {
		if !chatDaysOverlap(m, named) {
			continue
		}
		var far time.Duration
		if !named.Near.IsZero() {
			far = max(first.Sub(named.Near), named.Near.Sub(last), 0)
		}
		if best < 0 || far < best {
			best = far
		}
	}
	return max(best, 0)
}

// chatDaysPicked collects the days of one lookup within its two limits.
type chatDaysPicked struct {
	now      time.Time
	memories []chatprompt.DayMemory
	limits   chatDaysLimits
	taken    map[int]bool
	out      []chatprompt.DayMemory
}

func (p *chatDaysPicked) fits(days []chatprompt.DayMemory) bool {
	return len(days) <= p.limits.older &&
		utf8.RuneCountInString(chatprompt.OlderDaysSection(p.now, days)) <= p.limits.olderRunes
}

// worded is memory i with the points a request may carry.
func (p *chatDaysPicked) worded(i int) (chatprompt.DayMemory, bool) {
	m := p.memories[i]
	m.Points = chatFilterLexClean(slices.Clone(m.Points))
	return m, len(m.Points) > 0 || m.Quiet
}

// add takes memory i if it fits. The first one loses points until it does.
func (p *chatDaysPicked) add(i int) {
	m, ok := p.worded(i)
	if !ok || p.taken[i] {
		return
	}
	for len(p.out) == 0 && len(m.Points) > 1 && !p.fits([]chatprompt.DayMemory{m}) {
		m.Points = m.Points[:len(m.Points)-1]
	}
	if days := append(slices.Clip(p.out), m); p.fits(days) {
		p.out, p.taken[i] = days, true
	}
}

// spread takes as many of the days as fit, evenly over them; they are in date order.
func (p *chatDaysPicked) spread(days []int) {
	for n := min(p.limits.older-len(p.out), len(days)); n > 0; n-- {
		picked := make([]int, n)
		trial := slices.Clip(p.out)
		for k := range picked {
			at := len(days) / 2
			if n > 1 {
				at = k * (len(days) - 1) / (n - 1)
			}
			picked[k] = days[at]
			if m, ok := p.worded(days[at]); ok {
				trial = append(trial, m)
			}
		}
		if n == 1 || p.fits(trial) {
			for _, i := range picked {
				p.add(i)
			}
			return
		}
	}
}

// chatDaysPick fills the older section, newest first: first the unknown named days, then inside the named
// ranges the days sharing a word with ask and after them those nearest to the day meant, or spread over the
// range when none is meant most; what is left goes to days outside sharing a word that is not too common.
func chatDaysPick(now time.Time, memories, unknown []chatprompt.DayMemory, ranges []daydate.Range, ask string,
	limits chatDaysLimits,
) []chatprompt.DayMemory {
	p := &chatDaysPicked{now: now, memories: memories, limits: limits, taken: map[int]bool{}}
	p.out = unknown[:min(len(unknown), limits.older)]

	var docs []string
	var docOf []int
	for i, m := range memories {
		for _, point := range m.Points {
			docs, docOf = append(docs, point), append(docOf, i)
		}
	}
	named := func(i int) bool {
		return slices.ContainsFunc(ranges, func(r daydate.Range) bool { return chatDaysOverlap(memories[i], r) })
	}
	var outside []int
	for _, hit := range wordrank.Rank(ask, docs) {
		switch i := docOf[hit.Index]; {
		case named(i):
			p.add(i)
		case hit.Recurring:
			outside = append(outside, i)
		}
	}

	var rest, quiet []int
	for i := len(memories) - 1; i >= 0; i-- { // The rows are newest first; these are oldest first.
		switch {
		case !named(i) || p.taken[i]:
		case memories[i].Quiet:
			quiet = append(quiet, i)
		case len(memories[i].Points) > 0:
			rest = append(rest, i)
		}
	}
	if slices.ContainsFunc(ranges, func(r daydate.Range) bool { return !r.Near.IsZero() }) {
		slices.SortStableFunc(rest, func(a, b int) int {
			return int(chatDaysDistance(memories[a], ranges) - chatDaysDistance(memories[b], ranges))
		})
		for _, i := range rest {
			p.add(i)
		}
	} else {
		p.spread(rest)
	}
	for _, i := range append(quiet, outside...) {
		p.add(i)
	}
	slices.SortStableFunc(p.out, func(a, b chatprompt.DayMemory) int { return b.Date.Compare(a.Date) })
	return p.out
}
