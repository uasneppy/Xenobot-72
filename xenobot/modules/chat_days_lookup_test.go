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
