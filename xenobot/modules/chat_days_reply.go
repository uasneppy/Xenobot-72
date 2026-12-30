package modules

import (
	"context"
	"slices"
	"time"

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
	chatDaysViewed = 7
	// chatDaysViewedSmall replaces it for Featherless, whose plans have a 32K context and no fallback from a
	// request that is too large.
	chatDaysViewedSmall = 2
	chatDaysTodayNotes  = 20
	// chatDaysOlderPoints bounds the points one lookup reads, chatDaysOlderMax the days or months it adds.
	chatDaysOlderPoints = 2000
	chatDaysOlderMax    = 3
)

// chatDaysContext is the daily memory of one job: the days in view, today's notes and the older days looked up.
type chatDaysContext struct {
	View  chatprompt.DaysView
	Today []string
	Older []chatprompt.DayMemory
}

// chatDaysFor reads the chat's daily memory for one request. ask is what the member asked, "" for no lookup of
// older days; provider is the one the request goes to. It is the zero value with Daily memory off and when the days cannot be read; older days that
// cannot be read are left out. The reads end early enough to leave the send its time.
func chatDaysFor(ctx context.Context, chatID int64, provider, ask string) chatDaysContext {
	optional, cancelOptional := chatOptionalCallContext(ctx)
	defer cancelOptional()
	ctx, cancel := context.WithTimeout(optional, chatDaysReadTimeout)
	defer cancel()
	if !chatDaysOn(ctx, chatID) {
		return chatDaysContext{}
	}
	loc := chatClock(ctx, chatID)
	now := chatDaysNow().In(loc)
	today := dayDateOf(now, loc)
	viewed := chatDaysViewed
	if provider == chatconv.ProviderFeatherless {
		viewed = chatDaysViewedSmall
	}
	from := dayShift(today, -viewed)
	rows, err := daymem.Recent(ctx, chatID, from)
	var first string
	if err == nil {
		_, first, err = daymem.Count(ctx, chatID)
	}
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the daily memory could not be read for a reply")
		return chatDaysContext{}
	}
	out := chatDaysView(rows, first, today, viewed)
	out.View.Now = now
	if ask == "" {
		return out
	}
	older, err := daymem.Older(ctx, chatID, from, chatDaysOlderPoints)
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] older days could not be read for a reply")
		return out
	}
	out.Older = chatDaysLookup(older, ask, today)
	return out
}

// chatDaysView turns the stored rows of the last days into what a request shows. A date still in notes after
// its day ended is that day, not closed yet; the running day's notes are never a day.
func chatDaysView(rows []daymem.Day, first, today string, viewed int) chatDaysContext {
	out := chatDaysContext{View: chatprompt.DaysView{Today: today}}
	// The mood is the last closed day's, and only until the next one closes.
	moodFrom := dayShift(today, -2)
	at := map[string]int{}
	for _, row := range rows {
		if row.Date > today {
			continue
		}
		if row.Kind == models.ChatDayNotes && row.Date == today {
			points := chatDayPointTexts(row)
			out.Today = points[max(len(points)-chatDaysTodayNotes, 0):]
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
	since, err := time.Parse(chatDaysDateShape, first)
	if err != nil {
		return out
	}
	out.View.Since = since
	for back := viewed; back > 0; back-- {
		date := dayShift(today, -back)
		if _, stored := at[date]; stored || date < first {
			continue
		}
		if missed, err := time.Parse(chatDaysDateShape, date); err == nil {
			out.View.Missing = append(out.View.Missing, missed)
		}
	}
	return out
}

func chatDayPointTexts(row daymem.Day) []string {
	texts := make([]string, len(row.Points))
	for i, p := range row.Points {
		texts[i] = p.Text
	}
	return chatFilterLexClean(texts)
}

// chatDaysLookup picks at most chatDaysOlderMax older days or months (newest first): those a date in ask names,
// then those sharing a rare word with it.
func chatDaysLookup(rows []daymem.Day, ask, today string) []chatprompt.DayMemory {
	memories := make([]chatprompt.DayMemory, len(rows))
	var docs []string
	var docRow []int
	for i, row := range rows {
		date, _ := time.Parse(chatDaysDateShape, row.Date)
		memory := chatprompt.DayMemory{Date: date, Month: row.Kind == models.ChatDayMonth}
		memory.Quiet = !memory.Month && row.Messages < chatDaysQuiet
		if !memory.Quiet {
			memory.Points = chatDayPointTexts(row)
		}
		memories[i] = memory
		for _, point := range memory.Points {
			docs, docRow = append(docs, point), append(docRow, i)
		}
	}
	var picked []int
	pick := func(i int) {
		if len(picked) < chatDaysOlderMax && !slices.Contains(picked, i) {
			picked = append(picked, i)
		}
	}
	if now, err := time.Parse(chatDaysDateShape, today); err == nil {
		for _, named := range daydate.Find(ask, now) {
			chatDaysPickRange(memories, named, pick)
		}
	}
	for _, hit := range wordrank.Rank(ask, docs) {
		if hit.Rare {
			pick(docRow[hit.Index])
		}
	}
	out := make([]chatprompt.DayMemory, len(picked))
	for i, row := range picked {
		out[i] = memories[row]
	}
	return out
}

// chatDaysPickRange picks the days and months a named range touches, those with something to tell first.
func chatDaysPickRange(memories []chatprompt.DayMemory, named daydate.Range, pick func(int)) {
	from, to := named.From.Format(chatDaysDateShape), named.To.Format(chatDaysDateShape)
	for _, quiet := range []bool{false, true} {
		for i, m := range memories {
			last := m.Date
			if m.Month {
				last = m.Date.AddDate(0, 1, -1)
			}
			if m.Quiet == quiet && (quiet || len(m.Points) > 0) &&
				m.Date.Format(chatDaysDateShape) <= to && last.Format(chatDaysDateShape) >= from {
				pick(i)
			}
		}
	}
}
