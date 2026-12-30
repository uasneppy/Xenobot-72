//go:build testtools

package modules

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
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

func TestMonthFold(t *testing.T) {
	env := newChatDaysEnv(t)
	ctx := context.Background()
	olena, taras, shy := uniqueLinkOwnerID(), uniqueLinkOwnerID(), uniqueLinkOwnerID()
	env.seed("2026-12-01", daymem.Point{Text: "Olena brought home a cat", About: []int64{olena}, Sources: []int64{olena}, Messages: []int64{5}, Fit: true})
	env.seed("2026-12-15")
	env.seed("2026-12-31", daymem.Point{Text: "Taras argued about the fence", About: []int64{taras}, Sources: []int64{taras}, Messages: []int64{9}})
	env.seed("2027-01-05", daymem.Point{Text: "kept as a day"})
	// Nobody of them is in the message log any more: their names come from the users table.
	for id, name := range map[int64]string{olena: "Olena", taras: "Taras"} {
		if err := user.EnsureUserInDb(id, "", name); err != nil {
			t.Fatalf("EnsureUserInDb: %v", err)
		}
		t.Cleanup(func() { _ = db.DB.Where("user_id = ?", id).Delete(&models.User{}).Error })
	}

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
	if got := len(env.provider.calls()); got != 1 || len(env.months()) != 0 || len(env.stored()) != 4 {
		t.Fatalf("after a failure: %d calls, %v", got, env.kinds())
	}
	// So does an answer with no point.
	env.provider.script(chatAnswerText(`{"points":[]}`))
	env.monthDay(2027, time.April, 2)
	if len(env.months()) != 0 || len(env.stored()) != 4 {
		t.Fatalf("after an empty answer: %v", env.kinds())
	}

	env.provider.script(chatAnswerText(`{"points":[` +
		`{"text":"A cat moved in","people":[],"lines":[1],"own":false,"fit":true},` +
		`{"text":"There was talk of a fence","people":[],"lines":[2],"own":false,"fit":true}]}`))
	env.monthDay(2027, time.April, 3)
	months := env.months()
	if len(months) != 1 || months[0].Date != "2026-12-01" || months[0].Messages != 60 || len(months[0].Points) != 2 {
		t.Fatalf("months = %+v, rows %v", months, env.kinds())
	}
	if got := env.kinds(); !slices.Equal(got, []string{"day 2027-01-05"}) {
		t.Fatalf("days left = %v", got)
	}
	if n, _, err := daymem.Count(ctx, env.chatID); err != nil || n != 4 {
		t.Fatalf("Count = %d %v", n, err)
	}
	cat, fence := months[0].Points[0], months[0].Points[1]
	if !slices.Equal(cat.About, []int64{olena}) || !slices.Equal(cat.Sources, []int64{olena}) ||
		!slices.Equal(cat.Messages, []int64{5}) || !cat.Fit || fence.Fit {
		t.Fatalf("points = %+v", months[0].Points)
	}
	req := env.provider.calls()[2]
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
	if got := dayTexts(env.months()); !slices.Equal(got, []string{"There was talk of a fence"}) {
		t.Errorf("after /forgetme: %v", got)
	}

	// Something removed during the call: nothing is stored.
	env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
		if _, err := daymem.DeleteMessages(ctx, env.chatID, 11); err != nil {
			t.Errorf("DeleteMessages: %v", err)
		}
		return chatAnswer{Text: dayReply("January in short")}, nil
	})
	env.seed("2027-01-20", daymem.Point{Text: "taken back later", Messages: []int64{11}})
	env.monthDay(2027, time.May, 2)
	if len(env.months()) != 1 || len(env.stored()) != 2 || !slices.Equal(dayTexts(env.stored()), []string{"kept as a day"}) {
		t.Fatalf("after a removal during the call: %v %v", env.kinds(), dayTexts(env.stored()))
	}

	// The next try drops what an opted-out member's point says, and links a name the answer did not number.
	if err := daymem.SetOptOut(ctx, env.chatID, shy, true); err != nil {
		t.Fatalf("SetOptOut: %v", err)
	}
	env.seed("2027-01-21", daymem.Point{Text: "shy secret", About: []int64{shy}},
		daymem.Point{Text: "Olena sang", About: []int64{olena}}, daymem.Point{Text: "a long walk"})
	env.provider.script(chatAnswerText(`{"points":[{"text":"Olena had a good January","people":[],"lines":[3],"own":false,"fit":true}]}`))
	calls := len(env.provider.calls())
	env.monthDay(2027, time.May, 3)
	if got := env.provider.calls(); len(got) != calls+1 || strings.Contains(got[calls].User, "shy secret") {
		t.Fatalf("calls %d, want %d without the opted-out note", len(got), calls+1)
	}
	months = env.months()
	if len(months) != 2 || !slices.Equal(months[0].Points[0].About, []int64{olena}) {
		t.Fatalf("January = %+v", months)
	}

	// A month with no points makes no call.
	env.seed("2027-02-02")
	calls = len(env.provider.calls())
	env.monthDay(2027, time.June, 2)
	if len(env.months()) != 3 || len(env.provider.calls()) != calls || len(env.stored()) != 0 {
		t.Fatalf("empty month: %d months, %d calls, %v", len(env.months()), len(env.provider.calls())-calls, env.kinds())
	}
}
