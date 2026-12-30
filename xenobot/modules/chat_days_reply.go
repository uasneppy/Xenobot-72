package modules

import (
	"cmp"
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
	// chatDaysAskRunes is how much of a question is searched for dates and words: Find is quadratic on odd
	// input.
	chatDaysAskRunes = 1500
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

// chatDaysLexClean is chatFilterLexClean for the looked-up days; a variable so a test can count what it checks.
var chatDaysLexClean = chatFilterLexClean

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
	older, err := chatDaysOlderRows(ctx, chatID, from, chatDaysDates(ask, today))
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] older days could not be read for a reply")
		return out
	}
	out.Older = chatDaysLookup(older, ask, out.View, from, limits)
	return out
}

// chatDaysDates are the past dates a question names, today's date given.
func chatDaysDates(ask, today string) []daydate.Range {
	now, err := time.Parse(chatDaysDateShape, today)
	if err != nil {
		return nil
	}
	if runes := []rune(ask); len(runes) > chatDaysAskRunes {
		ask = string(runes[:chatDaysAskRunes])
	}
	return daydate.Find(ask, now)
}

// chatDaysOlderRows are the newest older days and months, and those of the named ranges that lie behind
// them, each once, newest first. A named day is so always among them when it is stored.
func chatDaysOlderRows(ctx context.Context, chatID int64, before string, named []daydate.Range) ([]daymem.Day, error) {
	rows, err := daymem.OlderTexts(ctx, chatID, before, chatDaysOlderPoints)
	if err != nil {
		return nil, err
	}
	read := make(map[int64]bool, len(rows))
	for _, row := range rows {
		read[row.ID] = true
	}
	for _, r := range named {
		found, err := daymem.NamedTexts(ctx, chatID, r.From.Format(chatDaysDateShape), r.To.Format(chatDaysDateShape),
			before, chatDaysOlderPoints)
		if err != nil {
			return nil, err
		}
		for _, row := range found {
			if !read[row.ID] {
				rows, read[row.ID] = append(rows, row), true
			}
		}
	}
	slices.SortStableFunc(rows, func(a, b daymem.Day) int { return cmp.Compare(b.Date, a.Date) })
	return rows, nil
}

// chatDaysStored is what the view is made of: the days and notes from a date on, the dates from then with
// nothing left to write (a deleted one among them) and the first day remembered.
type chatDaysStored struct {
	rows   []daymem.Day
	closed map[string]bool
	first  string
}

func chatDaysRead(ctx context.Context, chatID int64, from string) (s chatDaysStored, err error) {
	if s.rows, err = daymem.RecentTexts(ctx, chatID, from); err != nil {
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
	chatDaysGaps(&out.View, stored.closed, at, since, today, limits.viewed)
	return out
}

// chatDaysGaps names the ended days in view that are not shown: missing, or not written down yet.
func chatDaysGaps(view *chatprompt.DaysView, closed map[string]bool, shown map[string]int, since, today string, viewed int) {
	// Days are written oldest first, so a date before the newest closed or deleted one is never written.
	newest := ""
	for date, done := range closed {
		if done && date < today {
			newest = max(newest, date)
		}
	}
	for back := viewed; back > 0; back-- {
		date := dayShift(today, -back)
		if _, ok := shown[date]; ok || date < since {
			continue
		}
		missed, err := time.Parse(chatDaysDateShape, date)
		switch {
		case err != nil:
		case closed[date] || date < newest:
			view.Missing = append(view.Missing, missed)
		default:
			view.Unwritten = append(view.Unwritten, missed)
		}
	}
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
	for i, row := range rows {
		date, _ := time.Parse(chatDaysDateShape, row.Date)
		memory := chatprompt.DayMemory{Date: date, Month: row.Kind == models.ChatDayMonth}
		memory.Quiet = !memory.Month && row.Messages < chatDaysQuiet
		if !memory.Quiet {
			memory.Points = chatDayRawTexts(row)
		}
		memories[i] = memory
	}
	ranges := chatDaysDates(ask, view.Today)
	if runes := []rune(ask); len(runes) > chatDaysAskRunes {
		ask = string(runes[:chatDaysAskRunes])
	}

	// A named day with no row is said to be missing. Days in view are worded by the view.
	since := view.Since.Format(chatDaysDateShape)
	var unknown []chatprompt.DayMemory
	for _, named := range ranges {
		date := named.From.Format(chatDaysDateShape)
		// A day that comes round again soon may be the coming one, so nothing is said to be missing.
		if named.ComesSoon || !named.From.Equal(named.To) || date >= view.Today || (date >= from && date >= since) {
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

// chatDaysDistance is how far a day or month is from the day a range means most.
func chatDaysDistance(m chatprompt.DayMemory, near time.Time) time.Duration {
	first, last := chatDaysSpan(m)
	return max(first.Sub(near), near.Sub(last), 0)
}

// chatDaysPicked collects the days of one lookup within its two limits.
type chatDaysPicked struct {
	now      time.Time
	memories []chatprompt.DayMemory
	limits   chatDaysLimits
	// tried are the days already taken or refused: room only shrinks, so none is looked at twice.
	tried map[int]bool
	out   []chatprompt.DayMemory
	used  int
}

func (p *chatDaysPicked) full() bool { return len(p.out) >= p.limits.older }

func (p *chatDaysPicked) size(days []chatprompt.DayMemory) int {
	return utf8.RuneCountInString(chatprompt.OlderDaysSection(p.now, days))
}

// add takes memory i if it fits and reports whether it did. Its points are checked for blocked words only
// when there is room for it. The first one loses points until it fits.
func (p *chatDaysPicked) add(i int) bool {
	if p.full() || p.tried[i] {
		return false
	}
	p.tried[i] = true
	m := p.memories[i]
	raw := 0
	for _, point := range m.Points {
		raw += utf8.RuneCountInString(point)
	}
	first := len(p.out) == 0
	if !first && p.used+raw > p.limits.olderRunes {
		return false
	}
	m.Points = chatDaysLexClean(slices.Clone(m.Points))
	if len(m.Points) == 0 && !m.Quiet {
		return false
	}
	for first && len(m.Points) > 1 && p.size([]chatprompt.DayMemory{m}) > p.limits.olderRunes {
		m.Points = m.Points[:len(m.Points)-1]
	}
	days := append(slices.Clip(p.out), m)
	size := p.size(days)
	if size > p.limits.olderRunes {
		return false
	}
	p.out, p.used = days, size
	return true
}

// chatDaysSpread orders days, given oldest first, so that any number of them from the start lies evenly over
// all: both ends, then the middles of the gaps.
func chatDaysSpread(days []int) []int {
	if len(days) < 3 {
		return days
	}
	order := []int{days[0], days[len(days)-1]}
	for gaps := [][2]int{{0, len(days) - 1}}; len(gaps) > 0; gaps = gaps[1:] {
		low, high := gaps[0][0], gaps[0][1]
		if high-low < 2 {
			continue
		}
		mid := (low + high) / 2
		order = append(order, days[mid])
		gaps = append(gaps, [2]int{low, mid}, [2]int{mid, high})
	}
	return order
}

// chatDaysRangeOrder is the days of one range in the order it asks for them: those sharing a word with the question
// (hits, best first), then those nearest to the day meant, or spread over the range when none is meant most,
// then the quiet ones.
func chatDaysRangeOrder(memories []chatprompt.DayMemory, named daydate.Range, hits []int) []int {
	var queue, rest, quiet []int
	shares := map[int]bool{}
	for _, i := range hits {
		if !shares[i] && chatDaysOverlap(memories[i], named) {
			shares[i] = true
			queue = append(queue, i)
		}
	}
	for i := len(memories) - 1; i >= 0; i-- { // The rows are newest first; these are oldest first.
		switch {
		case shares[i] || !chatDaysOverlap(memories[i], named):
		case memories[i].Quiet:
			quiet = append(quiet, i)
		case len(memories[i].Points) > 0:
			rest = append(rest, i)
		}
	}
	if named.Near.IsZero() {
		rest = chatDaysSpread(rest)
	} else {
		slices.SortStableFunc(rest, func(a, b int) int {
			return cmp.Compare(chatDaysDistance(memories[a], named.Near), chatDaysDistance(memories[b], named.Near))
		})
	}
	return append(append(queue, rest...), quiet...)
}

// inTurns takes one day from each queue in turn, so that every named range is seen, until nothing more fits.
func (p *chatDaysPicked) inTurns(queues [][]int) {
	for more := true; more && !p.full(); {
		more = false
		for n := range queues {
			for len(queues[n]) > 0 {
				i := queues[n][0]
				queues[n] = queues[n][1:]
				if p.add(i) {
					more = true
					break
				}
			}
		}
	}
}

// chatDaysPick fills the older section, newest first: first the unknown named days, then the named ranges in
// turn; what is left goes to days outside them sharing a word that is not too common.
func chatDaysPick(now time.Time, memories, unknown []chatprompt.DayMemory, ranges []daydate.Range, ask string,
	limits chatDaysLimits,
) []chatprompt.DayMemory {
	p := &chatDaysPicked{now: now, memories: memories, limits: limits, tried: map[int]bool{}}
	p.out = unknown[:min(len(unknown), limits.older)]
	p.used = p.size(p.out)

	var docs []string
	var docOf []int
	for i, m := range memories {
		for _, point := range m.Points {
			docs, docOf = append(docs, point), append(docOf, i)
		}
	}
	var hits, outside []int
	for _, hit := range wordrank.Rank(ask, docs) {
		i := docOf[hit.Index]
		hits = append(hits, i)
		named := slices.ContainsFunc(ranges, func(r daydate.Range) bool { return chatDaysOverlap(memories[i], r) })
		if !named && hit.Recurring {
			outside = append(outside, i)
		}
	}
	queues := make([][]int, len(ranges))
	for n, named := range ranges {
		queues[n] = chatDaysRangeOrder(memories, named, hits)
	}
	p.inTurns(queues)
	for _, i := range outside {
		p.add(i)
	}
	slices.SortStableFunc(p.out, func(a, b chatprompt.DayMemory) int { return b.Date.Compare(a.Date) })
	return p.out
}
