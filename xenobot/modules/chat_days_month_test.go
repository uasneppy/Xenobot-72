//go:build testtools

package modules

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
)

// seed stores one closed day.
func (e *chatDaysEnv) seed(date string, points ...daymem.Point) {
	e.t.Helper()
	if _, ok, err := daymem.Close(context.Background(), e.chatID, date, mustBasisOf(e, date), 0, 20, "calm", points); !ok || err != nil {
		e.t.Fatalf("Close %s: %v %v", date, ok, err)
	}
}

// monthDay runs the walk twice on the given day at noon: the first pass settles the past week, the second may
// fold a month.
func (e *chatDaysEnv) monthDay(year int, month time.Month, day int) {
	e.now = time.Date(year, month, day, 12, 0, 0, 0, e.loc)
	e.cycle()
	e.cycle()
}

// months returns the stored month rows, newest first.
func (e *chatDaysEnv) months() []daymem.Day {
	e.t.Helper()
	days, err := daymem.Older(context.Background(), e.chatID, "2030-01-01", 1000)
	if err != nil {
		e.t.Fatalf("daymem.Older: %v", err)
	}
	return slices.DeleteFunc(days, func(d daymem.Day) bool { return d.Kind != "month" })
}

// monthFillers are notes that share no word with each other or with the points of the answers below.
func monthFillers(from, n int) []daymem.Point {
	words := strings.Fields("apples bicycle candle drum engine feather guitar harbor island jacket kettle lantern " +
		"mirror needle orchard pillow quartz ribbon saddle teapot umbrella violin wagon yarn zipper anchor basket " +
		"compass dragon emerald falcon granite helmet ivory juniper")
	points := make([]daymem.Point, n)
	for i := range points {
		points[i] = daymem.Point{Text: words[from+i]}
	}
	return points
}

func monthPoint(text string, lines ...int) string {
	cited := make([]string, len(lines))
	for i, n := range lines {
		cited[i] = strconv.Itoa(n)
	}
	return fmt.Sprintf(`{"text":%q,"people":[],"lines":[%s],"own":false,"fit":true}`, text, strings.Join(cited, ","))
}

// monthReply is an answer of the given points and as many more as make five, each from one of the lines
// from 2 on.
func monthReply(points ...string) string {
	for i := len(points); i < 5; i++ {
		points = append(points, monthPoint(fmt.Sprintf("Something else %d", i), i+1))
	}
	return `{"points":[` + strings.Join(points, ",") + `]}`
}

// monthUsers stores users who are not in the message log, so their names come from the users table.
func monthUsers(t *testing.T, names ...string) []int64 {
	t.Helper()
	ids := make([]int64, len(names))
	for i, name := range names {
		id := uniqueLinkOwnerID()
		if err := user.EnsureUserInDb(id, "", name); err != nil {
			t.Fatalf("EnsureUserInDb: %v", err)
		}
		t.Cleanup(func() { _ = db.DB.Where("user_id = ?", id).Delete(&models.User{}).Error })
		ids[i] = id
	}
	return ids
}

// seedDecember stores a month too big to keep as it is: the two given notes are lines 1 and 9 of 17.
func (e *chatDaysEnv) seedDecember(first, ninth daymem.Point) {
	e.seed("2026-12-01", append([]daymem.Point{first}, monthFillers(0, 7)...)...)
	e.seed("2026-12-31", append([]daymem.Point{ninth}, monthFillers(7, 8)...)...)
}

func TestMonthFold(t *testing.T) {
	ctx := context.Background()

	t.Run("waits and fails", func(t *testing.T) {
		env := newChatDaysEnv(t)
		env.seedDecember(daymem.Point{Text: "a cat"}, daymem.Point{Text: "a fence"})
		env.seed("2027-01-05", daymem.Point{Text: "kept as a day"})

		// 1 December is not folded before the whole of December is 90 days old.
		env.monthDay(2027, time.March, 31)
		if len(env.months()) != 0 || len(env.provider.calls()) != 0 {
			t.Fatalf("folded early: %v, %d calls", env.kinds(), len(env.provider.calls()))
		}

		// A call that fails leaves the days, and is tried once the next day.
		env.provider.script(chatAnswerErr(context.DeadlineExceeded))
		env.monthDay(2027, time.April, 1)
		env.mr.FastForward(chatDaysRetryWait + time.Second)
		env.cycle()
		// A second replica's task of the same day asks nothing.
		chatDaysProcessTask(dayTask{chatID: env.chatID, date: "2027-04-01", kind: chatDaysMonth})
		if got := len(env.provider.calls()); got != 1 || len(env.months()) != 0 || len(env.stored()) != 3 {
			t.Fatalf("after a failure: %d calls, %v", got, env.kinds())
		}
		// So does an answer with no point, and one with fewer than five.
		for day, answer := range []string{`{"points":[]}`, `{"points":[` + monthPoint("A cat moved in", 1) + `]}`} {
			env.provider.script(chatAnswerText(answer))
			env.monthDay(2027, time.April, 2+day)
			if len(env.months()) != 0 || len(env.stored()) != 3 {
				t.Fatalf("after %s: %v", answer, env.kinds())
			}
		}
	})

	t.Run("stored with links", func(t *testing.T) {
		env := newChatDaysEnv(t)
		ids := monthUsers(t, "Olena Kovalenko", "Taras Shevchuk", "Ivan Petrenko")
		olena, taras, ivan := ids[0], ids[1], ids[2]
		env.seedDecember(
			daymem.Point{Text: "Olena brought home a cat", About: []int64{olena}, Sources: []int64{olena, ivan}, Messages: []int64{5}, Fit: true},
			daymem.Point{Text: "Taras argued about the fence", About: []int64{taras}, Sources: []int64{taras}, Messages: []int64{9}})
		env.seed("2027-01-05", daymem.Point{Text: "kept as a day"})
		env.provider.script(chatAnswerText(monthReply(monthPoint("A cat moved in", 1),
			monthPoint("There was talk of a fence", 9), monthPoint("Ivan mended a gate", 2))))
		env.monthDay(2027, time.April, 1)
		months := env.months()
		if len(months) != 1 || months[0].Date != "2026-12-01" || months[0].Messages != 40 || len(months[0].Points) != 5 {
			t.Fatalf("months = %+v, rows %v", months, env.kinds())
		}
		if got := env.kinds(); !slices.Equal(got, []string{"day 2027-01-05"}) {
			t.Fatalf("days left = %v", got)
		}
		cat, fence, gate := months[0].Points[0], months[0].Points[1], months[0].Points[2]
		if !slices.Equal(cat.About, []int64{olena}) || !slices.Equal(cat.Messages, []int64{5}) || !cat.Fit || fence.Fit {
			t.Fatalf("points = %+v", months[0].Points)
		}
		// A name that is only a source of the notes still links.
		if !slices.Equal(gate.About, []int64{ivan}) {
			t.Errorf("gate = %+v", gate)
		}

		// The request lists whom notes are about, by first name, and no surname.
		req := env.provider.calls()[0]
		for _, surname := range []string{"Kovalenko", "Shevchuk", "Petrenko", "Ivan"} {
			if strings.Contains(req.User, surname) {
				t.Errorf("the request holds %q:\n%s", surname, req.User)
			}
		}
		// IDs are not handed out in order, so neither are the people's numbers.
		n := "1"
		if strings.Contains(req.User, "2 = Olena") {
			n = "2"
		}
		if !strings.Contains(req.User, n+" = Olena\n") ||
			!strings.Contains(req.User, "(earlier note about "+n+") 2026-12-01: Olena brought home a cat") ||
			!strings.Contains(req.Dynamic, "December 2026") {
			t.Errorf("request:\n%s\n%s", req.Dynamic, req.User)
		}
		if _, err := chatDaysForgetMember(ctx, env.chatID, olena); err != nil {
			t.Fatalf("forget: %v", err)
		}
		if got := dayTexts(env.months()); slices.Contains(got, "A cat moved in") || len(got) != 4 {
			t.Errorf("after /forgetme: %v", got)
		}
	})

	t.Run("a merged note keeps its links", func(t *testing.T) {
		env := newChatDaysEnv(t)
		ids := monthUsers(t, "Olena", "Ivan")
		env.seed("2026-12-01", append([]daymem.Point{{
			Text: "Olena argued about the fence", About: []int64{ids[0]}, Sources: []int64{ids[0]}, Messages: []int64{5}, Fit: true,
		}}, monthFillers(0, 7)...)...)
		// Four repeats, none cited: the word is in too many of them to be rare among the notes.
		env.seed("2026-12-31", append([]daymem.Point{
			{Text: "The fence came up again", Sources: []int64{ids[1]}, Messages: []int64{9}},
			{Text: "More about the fence"},
			{Text: "Fence talk returned"},
			{Text: "Still the fence"},
		}, monthFillers(7, 5)...)...)
		env.provider.script(chatAnswerText(monthReply(monthPoint("The fence was argued about all month", 1))))
		env.monthDay(2027, time.April, 1)
		months := env.months()
		if len(months) != 1 {
			t.Fatalf("rows %v", env.kinds())
		}
		p := months[0].Points[0]
		if !slices.Contains(p.Sources, ids[1]) || !slices.Contains(p.Messages, int64(9)) || p.Fit {
			t.Fatalf("point = %+v", p)
		}
		if other := months[0].Points[1]; slices.Contains(other.Messages, int64(9)) {
			t.Errorf("a point that shares no word got the links: %+v", other)
		}
		if _, err := chatDaysForgetMessages(ctx, env.chatID, 9); err != nil {
			t.Fatalf("forget: %v", err)
		}
		if got := dayTexts(env.months()); slices.Contains(got, p.Text) {
			t.Errorf("after /aiforget: %v", got)
		}
	})

	t.Run("a call cut by the job's end is the day's call", func(t *testing.T) {
		env := newChatDaysEnv(t)
		env.seedDecember(daymem.Point{Text: "a cat"}, daymem.Point{Text: "a fence"})
		env.now = time.Date(2027, time.April, 1, 12, 0, 0, 0, env.loc)
		jobCtx, end := context.WithCancel(ctx)
		defer end()
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
			end()
			return chatAnswer{}, context.Canceled
		})
		job := &dayJob{ctx: jobCtx, root: ctx, client: chatRedisClient(), chatID: env.chatID, loc: env.loc, today: "2027-04-01"}
		job.month(job.today)
		env.mr.FastForward(chatDaysRetryWait + time.Second)
		chatDaysProcessTask(dayTask{chatID: env.chatID, date: job.today, kind: chatDaysMonth})
		if got := len(env.provider.calls()); got != 1 {
			t.Fatalf("%d calls", got)
		}
	})

	t.Run("removed during the call", func(t *testing.T) {
		env := newChatDaysEnv(t)
		env.seedDecember(daymem.Point{Text: "taken back later", Messages: []int64{11}}, daymem.Point{Text: "a fence"})
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
			if _, err := daymem.DeleteMessages(ctx, env.chatID, 11); err != nil {
				t.Errorf("DeleteMessages: %v", err)
			}
			return chatAnswer{Text: monthReply()}, nil
		})
		env.monthDay(2027, time.April, 1)
		if len(env.months()) != 0 || len(env.stored()) != 2 {
			t.Fatalf("after a removal during the call: %v %v", env.kinds(), dayTexts(env.stored()))
		}
	})

	t.Run("opted out", func(t *testing.T) {
		env := newChatDaysEnv(t)
		shy := uniqueLinkOwnerID()
		if err := daymem.SetOptOut(ctx, env.chatID, shy, true); err != nil {
			t.Fatalf("SetOptOut: %v", err)
		}
		env.seedDecember(daymem.Point{Text: "shy secret", About: []int64{shy}}, daymem.Point{Text: "a fence"})
		env.provider.script(chatAnswerText(monthReply()))
		env.monthDay(2027, time.April, 1)
		if got := env.provider.calls(); len(got) != 1 || strings.Contains(got[0].User, "shy secret") || len(env.months()) != 1 {
			t.Fatalf("calls %d, rows %v", len(got), env.kinds())
		}
	})

	t.Run("a small month is stored as it is", func(t *testing.T) {
		env := newChatDaysEnv(t)
		olena, taras := uniqueLinkOwnerID(), uniqueLinkOwnerID()
		cat := daymem.Point{Text: "Olena brought home a cat", About: []int64{olena}, Sources: []int64{taras}, Messages: []int64{5}, Own: true}
		env.seed("2026-12-01", append([]daymem.Point{cat}, monthFillers(0, 7)...)...)
		env.seed("2026-12-31", monthFillers(7, 7)...)
		env.seed("2027-01-05")
		env.monthDay(2027, time.May, 2)
		months := env.months()
		if len(months) != 1 || len(months[0].Points) != 15 || len(env.provider.calls()) != 0 {
			t.Fatalf("months = %+v, %d calls", months, len(env.provider.calls()))
		}
		got := months[0].Points[0]
		if got.Text != cat.Text || !slices.Equal(got.About, cat.About) || !slices.Equal(got.Sources, cat.Sources) ||
			!slices.Equal(got.Messages, cat.Messages) || !got.Own || got.Fit {
			t.Errorf("point = %+v", got)
		}
		// A month with no points at all goes the same way, at most one a day.
		env.monthDay(2027, time.May, 3)
		if len(env.months()) != 2 || len(env.provider.calls()) != 0 || len(env.stored()) != 0 {
			t.Fatalf("empty month: %d months, %v", len(env.months()), env.kinds())
		}
	})

	t.Run("a month that never works is passed over", func(t *testing.T) {
		env := newChatDaysEnv(t)
		env.seed("2026-12-01", monthFillers(0, 8)...)
		env.seed("2026-12-31", monthFillers(8, 8)...)
		env.seed("2027-01-05", monthFillers(16, 8)...)
		env.seed("2027-01-20", monthFillers(24, 8)...)
		ask := func(day int, answer, month string) {
			t.Helper()
			calls := len(env.provider.calls())
			env.provider.script(chatAnswerText(answer))
			env.monthDay(2027, time.May, day)
			got := env.provider.calls()
			if len(got) != calls+1 || !strings.Contains(got[calls].Dynamic, month) {
				t.Fatalf("day %d: %d new calls, want %s", day, len(got)-calls, month)
			}
		}
		// A provider that is down is no try of the month's.
		for day := 1; day <= chatDaysMonthMaxTries; day++ {
			env.provider.script(chatAnswerErr(context.DeadlineExceeded))
			env.monthDay(2027, time.April, day)
		}
		ask(1, `{"points":[]}`, "December 2026")
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) { return chatAnswer{Outcome: chatRefused}, nil })
		env.monthDay(2027, time.May, 2)
		// A request the provider will always refuse counts too.
		env.provider.script(chatAnswerErr(&claude.HTTPError{Status: 400, Type: "invalid_request_error"}))
		env.monthDay(2027, time.May, 3)
		ask(4, monthReply(), "January 2027")
		calls := len(env.provider.calls())
		env.monthDay(2027, time.May, 5)
		if len(env.months()) != 1 || len(env.stored()) != 2 || len(env.provider.calls()) != calls {
			t.Fatalf("after January: %v, %d calls", env.kinds(), len(env.provider.calls())-calls)
		}
		env.mr.FastForward(chatDaysMonthTryTTL + time.Second)
		ask(6, monthReply(), "December 2026")
		if len(env.months()) != 2 {
			t.Fatalf("December after the key expired: %v", env.kinds())
		}
	})
}
