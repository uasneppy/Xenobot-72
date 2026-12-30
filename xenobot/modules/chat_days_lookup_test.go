//go:build testtools

package modules

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/daydate"
)

func daysOlder(env *chatDaysEnv, provider, ask string) []chatprompt.DayMemory {
	return chatDaysFor(context.Background(), env.chatID, provider, ask).Older
}

func daysDatesOf(days []chatprompt.DayMemory) []string {
	var out []string
	for _, d := range days {
		out = append(out, d.Date.Format(chatDaysDateShape))
	}
	return out
}

func TestDaysNamedRangeOfThirty(t *testing.T) {
	env := newChatDaysEnv(t)
	trip := daysDate(t, env, 30)
	var month []string
	for back := 8; back < 75; back++ {
		text := "An ordinary evening."
		if back == 30 {
			text = "We decided to take the trip by train."
		}
		if d := daysDate(t, env, back); d.Year() == trip.Year() && d.Month() == trip.Month() {
			daysSeed(t, env, back, 50, "", text)
			month = append(month, env.date(back))
		}
	}
	ask := "what did we decide about the trip in " + trip.Month().String() + "?"
	got := daysDatesOf(daysOlder(env, chatconv.ProviderAnthropic, ask))
	if len(got) != min(7, len(month)) || !slices.Contains(got, env.date(30)) {
		t.Fatalf("%q picked %v of %d days, want 7 with %s", ask, got, len(month), env.date(30))
	}
	// The other six are spread over the month, not its newest week.
	slices.Sort(got)
	slices.Sort(month)
	if len(month) > 14 && (got[0] > month[len(month)/4] || got[len(got)-1] < month[3*len(month)/4]) {
		t.Errorf("picked %v: not spread over %s to %s", got, month[0], month[len(month)-1])
	}
	if small := daysDatesOf(daysOlder(env, chatconv.ProviderFeatherless, ask)); len(small) != 2 || !slices.Contains(small, env.date(30)) {
		t.Errorf("Featherless picked %v, want 2 with %s", small, env.date(30))
	}
}

func TestDaysNamedRangeRoom(t *testing.T) {
	env := newChatDaysEnv(t)
	points := make([]string, chatprompt.DayMaxPoints)
	for i := range points {
		points[i] = strings.Repeat("є", chatprompt.DayPointMaxRunes-1) + "."
	}
	for back := 12; back < 19; back++ {
		daysSeed(t, env, back, 50, "", points...)
	}
	for provider, limit := range map[string]int{chatconv.ProviderAnthropic: 9000, chatconv.ProviderFeatherless: 3000} {
		older := daysOlder(env, provider, "what happened two weeks ago?")
		n := utf8.RuneCountInString(chatprompt.OlderDaysSection(time.Now(), older))
		if len(older) == 0 || n > limit {
			t.Errorf("%s: %d days in %d characters, want some within %d", provider, len(older), n, limit)
		}
	}
}

func TestDaysNamedDayNotStored(t *testing.T) {
	env := newChatDaysEnv(t)
	daysSeed(t, env, 30, 50, "", "A pie.")
	day := daysDate(t, env, 20)
	ask := "what happened on " + day.Format("2 January") + "?"
	older := daysOlder(env, chatconv.ProviderAnthropic, ask)
	if len(older) != 1 || !older[0].Missing || !older[0].Date.Equal(day) {
		t.Errorf("%q = %+v, want the day said to be missing", ask, older)
	}
}

func TestDaysRecurringTopic(t *testing.T) {
	env := newChatDaysEnv(t)
	for back := 10; back < 50; back++ {
		text := "An ordinary evening."
		if back%15 == 0 {
			text = "Another round of chess."
		}
		daysSeed(t, env, back, 50, "", text)
	}
	got := daysDatesOf(daysOlder(env, chatconv.ProviderAnthropic, "who plays chess?"))
	if want := []string{env.date(15), env.date(30), env.date(45)}; !slices.Equal(got, want) {
		t.Errorf("a recurring topic found %v, want %v", got, want)
	}
}

func TestDaysNotWrittenAndFirstDay(t *testing.T) {
	env := newChatDaysEnv(t)
	ctx := context.Background()

	// Switched on today: nothing is closed, and the memory still says when it starts.
	view := chatDaysFor(ctx, env.chatID, chatconv.ProviderAnthropic, "").View
	if view.Since.Format(chatDaysDateShape) != env.today || len(view.Missing)+len(view.Unwritten) != 0 {
		t.Errorf("first day: %+v", view)
	}
	if chatprompt.DaysSection(view) == "" {
		t.Error("first day: no section")
	}

	daysSeed(t, env, 4, 50, "", "A walk.")
	daysSeed(t, env, 3, 50, "", "A day that is deleted.")
	rows, err := daymem.List(ctx, env.chatID, 0, 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("List: %v, %d", err, len(rows))
	}
	if ok, err := daymem.DeleteDay(ctx, env.chatID, rows[0].ID); err != nil || !ok {
		t.Fatalf("DeleteDay: %v %v", ok, err)
	}
	daysSeed(t, env, 2, 50, "", "A pie.")
	view = chatDaysFor(ctx, env.chatID, chatconv.ProviderAnthropic, "").View
	dates := func(all []time.Time) (out []string) {
		for _, d := range all {
			out = append(out, d.Format(chatDaysDateShape))
		}
		return out
	}
	if got := dates(view.Missing); !slices.Equal(got, []string{env.date(3)}) {
		t.Errorf("missing = %v, want the deleted day", got)
	}
	if got := dates(view.Unwritten); !slices.Equal(got, []string{env.date(1)}) {
		t.Errorf("unwritten = %v, want yesterday", got)
	}
}

func TestDaysFeatherlessNotes(t *testing.T) {
	env := newChatDaysEnv(t)
	daysNotes(t, env, 0, strings.Split("a1,a2,a3,a4,a5,a6,a7,a8,a9,a10", ",")...)
	got := chatDaysFor(context.Background(), env.chatID, chatconv.ProviderFeatherless, "").Today
	if len(got) != 8 || got[0] != "a3" {
		t.Errorf("Featherless notes = %v, want the newest 8", got)
	}
}

func TestDaysPickNearestToTheDayMeant(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC) }
	var memories []chatprompt.DayMemory // Newest first, as the rows are read.
	for d := 30; d >= 1; d-- {
		text := "An ordinary evening."
		if d == 3 {
			text = "The trip is by train."
		}
		memories = append(memories, chatprompt.DayMemory{Date: day(d), Points: []string{text}})
	}
	ranges := []daydate.Range{{From: day(1), To: day(30), Near: day(20)}}
	got := chatDaysPick(day(30), memories, nil, ranges, "and the trip?", chatDaysLimitsOf(chatconv.ProviderAnthropic))
	var picked []int
	for _, m := range got {
		picked = append(picked, m.Date.Day())
	}
	slices.Sort(picked)
	// The day sharing a word, then the six nearest to the 20th.
	if len(picked) != 7 || picked[0] != 3 || picked[1] < 17 || picked[6] > 23 || !slices.Contains(picked, 20) {
		t.Errorf("picked days %v", picked)
	}
}

// TestDaysLookupCost: 2,000 points are looked up in under 50 ms; the limit here leaves room for -race and a
// busy machine, and the log says what it took.
func TestDaysLookupCost(t *testing.T) {
	const days, each = 167, 12
	rows := make([]daymem.Day, days)
	for i := range rows {
		date := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -i)
		rows[i] = daymem.Day{Kind: "day", Date: date.Format(chatDaysDateShape), Messages: 50}
		for k := range each {
			rows[i].Points = append(rows[i].Points, daymem.Point{
				Text: "The group talked about the garden, the trip and number " + strconv.Itoa(i*each+k) + " for a while.",
			})
		}
	}
	view := chatprompt.DaysView{Now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), Today: "2026-12-01"}
	start := time.Now()
	got := chatDaysLookup(rows, "what did we decide about the trip in October?", view, "2026-11-24",
		chatDaysLimitsOf(chatconv.ProviderAnthropic))
	took := time.Since(start)
	t.Logf("lookup over %d points took %s", days*each, took)
	if len(got) == 0 || took > 500*time.Millisecond {
		t.Errorf("%d days in %s", len(got), took)
	}
}

// Days are written oldest first, so a date before the newest closed one is never written.
func TestDaysMissingBeforeTheNewestClosedDay(t *testing.T) {
	env := newChatDaysEnv(t)
	daysSeed(t, env, 6, 50, "", "A walk.")
	daysSeed(t, env, 3, 50, "", "A pie.")
	view := chatDaysFor(context.Background(), env.chatID, chatconv.ProviderAnthropic, "").View
	dates := func(all []time.Time) (out []string) {
		for _, d := range all {
			out = append(out, d.Format(chatDaysDateShape))
		}
		return out
	}
	if got, want := dates(view.Missing), []string{env.date(5), env.date(4)}; !slices.Equal(got, want) {
		t.Errorf("missing = %v, want %v", got, want)
	}
	if got, want := dates(view.Unwritten), []string{env.date(2), env.date(1)}; !slices.Equal(got, want) {
		t.Errorf("unwritten = %v, want %v", got, want)
	}
}

func TestDaysTwoWeeksAgo(t *testing.T) {
	env := newChatDaysEnv(t)
	for back := 1; back <= 30; back++ {
		daysSeed(t, env, back, 50, "", "An ordinary evening.")
	}
	for _, provider := range []string{chatconv.ProviderAnthropic, chatconv.ProviderFeatherless} {
		got := daysDatesOf(daysOlder(env, provider, "що було два тижні тому?"))
		if !slices.Contains(got, env.date(14)) {
			t.Errorf("%s: two weeks ago picked %v, without %s", provider, got, env.date(14))
		}
	}
}

// Two ranges in one message are both seen, whichever of them means a day most.
func TestDaysTwoRanges(t *testing.T) {
	env := newChatDaysEnv(t)
	for back := 1; back <= 45; back++ {
		daysSeed(t, env, back, 50, "", "An ordinary evening.")
	}
	today, err := time.Parse(chatDaysDateShape, env.today)
	if err != nil {
		t.Fatal(err)
	}
	march := time.Date(today.Year(), time.March, 1, 0, 0, 0, 0, time.UTC)
	if !march.Before(today.AddDate(0, 0, -60)) {
		march = march.AddDate(-1, 0, 0)
	}
	for d := range 20 {
		daysSeed(t, env, int(today.Sub(march.AddDate(0, 0, d)).Hours()/24), 50, "", "A day of spring.")
	}
	inMarch := func(dates []string) (n int) {
		for _, date := range dates {
			if strings.HasPrefix(date, march.Format("2006-01")) {
				n++
			}
		}
		return n
	}
	november := today.AddDate(0, 0, -30).Month()
	for _, provider := range []string{chatconv.ProviderAnthropic, chatconv.ProviderFeatherless} {
		got := daysDatesOf(daysOlder(env, provider, "що було два тижні тому і в березні?"))
		if !slices.Contains(got, env.date(14)) || inMarch(got) == 0 {
			t.Errorf("%s: two weeks ago and March picked %v, want %s and a day of March", provider, got, env.date(14))
		}
	}

	ask := "у п'ятницю ми згадували поїздку, а що вирішили в " + []string{
		"січні", "лютому", "березні", "квітні", "травні", "червні",
		"липні", "серпні", "вересні", "жовтні", "листопаді", "грудні",
	}[november-1] + "?"
	got := chatDaysFor(context.Background(), env.chatID, chatconv.ProviderAnthropic, ask)
	dates := daysDatesOf(got.Older)
	slices.Sort(dates)
	first := today.AddDate(0, 0, -45).Format(chatDaysDateShape)
	if len(dates) != 7 || dates[0] > first[:8]+"25" || len(got.View.Days) == 0 {
		t.Errorf("%q picked %v, want 7 days of the month and Friday in view", ask, dates)
	}
	var span int
	if len(dates) > 1 {
		a, _ := time.Parse(chatDaysDateShape, dates[0])
		b, _ := time.Parse(chatDaysDateShape, dates[len(dates)-1])
		span = int(b.Sub(a).Hours() / 24)
	}
	if span < 14 {
		t.Errorf("%q picked %v: not spread over the month", ask, dates)
	}
}

// Only what is picked is checked for blocked words, however many points share a word with the question.
func TestDaysLookupChecksOnlyWhatItPicks(t *testing.T) {
	checked := 0
	mreqSwap(t, &chatDaysLexClean, func(texts []string) []string {
		checked += len(texts)
		return chatFilterLexClean(texts)
	})
	rows := make([]daymem.Day, 167)
	for i := range rows {
		date := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -i)
		rows[i] = daymem.Day{Kind: "day", Date: date.Format(chatDaysDateShape), Messages: 50}
		for range 12 {
			rows[i].Points = append(rows[i].Points, daymem.Point{Text: "Група обговорювала поїздку до Львова й квитки."})
		}
	}
	view := chatprompt.DaysView{Now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), Today: "2026-12-01"}
	got := chatDaysLookup(rows, "що було торік про поїздку?", view, "2026-11-24", chatDaysLimitsOf(chatconv.ProviderAnthropic))
	if len(got) != 7 || checked > 7*12 {
		t.Errorf("%d days picked, %d points checked", len(got), checked)
	}
}

// A date named with no year that comes round again within weeks is not said to be forgotten: the coming one
// may be meant. A stored day of that date is still shown.
func TestDaysLookupDateThatComesRoundSoon(t *testing.T) {
	view := chatprompt.DaysView{Now: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC), Today: "2026-12-30"}
	view.Since = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	limits := chatDaysLimitsOf(chatconv.ProviderAnthropic)
	lookup := func(rows []daymem.Day, ask string) []chatprompt.DayMemory {
		return chatDaysLookup(rows, ask, view, "2026-12-23", limits)
	}
	if got := lookup(nil, "what happened on 31 December?"); len(got) != 0 {
		t.Errorf("31 December, nothing stored: %+v", got)
	}
	if got := lookup(nil, "what happened on 25 November?"); len(got) != 1 || !got[0].Missing {
		t.Errorf("25 November, nothing stored: %+v, want it said to be missing", got)
	}
	stored := []daymem.Day{{Kind: "day", Date: "2025-12-31", Messages: 50,
		Points: []daymem.Point{{Text: "The fireworks."}}}}
	got := lookup(stored, "what happened on 31 December?")
	if len(got) != 1 || got[0].Missing || len(got[0].Points) != 1 {
		t.Errorf("31 December, stored: %+v", got)
	}
}
