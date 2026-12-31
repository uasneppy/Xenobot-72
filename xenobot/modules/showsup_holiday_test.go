//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// holidayEnv is the ritual env with Holidays on for Ukraine, the clock around New Year 2027 in Kyiv, every
// member in the group and the send timer captured instead of armed.
type holidayEnv struct {
	*showsUpRitualEnv
	slot  time.Time
	waits []time.Duration
	fire  []func()
	msg   int64
}

func newHolidayEnv(t *testing.T) *holidayEnv {
	t.Helper()
	env := &holidayEnv{showsUpRitualEnv: newShowsUpRitualEnv(t), msg: 3000}
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	env.slot = time.Date(2027, time.January, 1, 0, 0, 0, 0, loc)
	chatSwap(t, &chatRitualChatHourlyBudget, int64(50))
	chatSwap(t, &showsUpHolidayAfter, func(wait time.Duration, run func()) {
		env.waits, env.fire = append(env.waits, wait), append(env.fire, run)
	})
	mreqSwap(t, &communityMemberLookup, func(_ context.Context, _ *gotgbot.Bot, _, userID int64) (gotgbot.ChatMember, error) {
		return gotgbot.ChatMemberMember{User: gotgbot.User{Id: userID}}, nil
	})
	chatSwap(t, &showsUpHolidayCursor, presence.RitualCursorStart)
	chatSwap(t, &showsUpHolidayArmed, map[string]struct{}{})
	ctx := context.Background()
	if err := presence.SetHolidayCountry(ctx, env.chatID, "ua", 1); err != nil {
		t.Fatal(err)
	}
	if err := presence.SetHolidaysEnabled(ctx, env.chatID, true, 1); err != nil {
		t.Fatal(err)
	}
	return env
}

func (e *holidayEnv) say(userID int64, name, text string) {
	e.t.Helper()
	e.msg++
	entry := chatLogEntry{MessageID: e.msg, UserID: userID, Name: name, Text: text, At: e.slot.Add(-time.Hour).Unix()}
	if err := chatLogRecord(e.rc, e.chatID, entry); err != nil {
		e.t.Fatal(err)
	}
}

// tick runs one holiday cycle at the slot plus after.
func (e *holidayEnv) tick(after time.Duration) {
	e.t.Helper()
	e.at(e.slot.Add(after))
	runShowsUpHolidayCycle(chatContext(), e.bot)
	chatJobs.wait()
}

func (e *holidayEnv) timer(after time.Duration) {
	e.t.Helper()
	e.at(e.slot.Add(after))
	e.fire[len(e.fire)-1]()
	chatJobs.wait()
}

func (e *holidayEnv) asked() string {
	e.t.Helper()
	calls := e.provider.calls()
	if len(calls) == 0 {
		e.t.Fatal("no provider call")
	}
	return calls[len(calls)-1].User
}

func (e *holidayEnv) logOn() {
	e.t.Helper()
	if err := chatconv.SetLogEnabled(context.Background(), e.chatID, true, 1); err != nil {
		e.t.Fatal(err)
	}
}

func TestShowsUpHolidayDue(t *testing.T) {
	at := func(zone string, year int, month time.Month, day, hour, minute int) (time.Time, *time.Location) {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		return time.Date(year, month, day, hour, minute, 0, 0, loc), loc
	}
	now, loc := at("America/New_York", 2026, time.December, 31, 23, 50)
	if _, slot, ok := holidayDue(now, loc, "us"); !ok || slot.Format("2006-01-02 15:04") != "2027-01-01 00:00" {
		t.Errorf("New Year behind UTC: %v %v", slot, ok)
	}
	if _, _, ok := holidayDue(now.Add(-time.Second), loc, "us"); ok {
		t.Error("due before the lead")
	}
	now, loc = at("Europe/London", 2027, time.March, 28, 9, 29) // Easter on a spring-forward day.
	if _, slot, ok := holidayDue(now, loc, "gb"); !ok || slot.Hour() != 9 {
		t.Errorf("Easter on a DST day: %v %v", slot, ok)
	}
	if _, _, ok := holidayDue(now.Add(time.Minute), loc, "gb"); ok {
		t.Error("due after the window")
	}
}

func TestShowsUpHoliday(t *testing.T) {
	t.Run("prepared early, sent at the slot by the timer, once, and kept as an own line", func(t *testing.T) {
		env := newHolidayEnv(t)
		ownDaysOn(t, env.chatID)
		ownSendDate(env.chatEnv)
		ctx := context.Background()
		t.Cleanup(func() { _ = daymem.DeleteChat(ctx, env.chatID) })
		if _, err := membermem.Replace(ctx, env.chatID, 7001, []string{"Keeps a secret ferret"}); err != nil {
			t.Fatal(err)
		}
		date := env.slot.AddDate(0, 0, -2).Format(chatDaysDateShape)
		basis, err := daymem.BasisOf(ctx, env.chatID, date)
		if err != nil {
			t.Fatal(err)
		}
		points := []daymem.Point{{Text: "Olena painted the kitchen", Fit: true, About: []int64{7001}}, {Text: "Two members quarrelled"}}
		if _, ok, err := daymem.Close(ctx, env.chatID, date, basis, basis.Covered+10, 20, "", points); err != nil || !ok {
			t.Fatal(ok, err)
		}
		env.say(7001, "Olena", "the tree is up")
		hook := logtest.NewGlobal()
		level := log.GetLevel()
		log.SetLevel(log.DebugLevel)
		t.Cleanup(func() { log.SetLevel(level); hook.Reset() })
		env.provider.script(chatAnswerText("Happy New Year, Olena. Facility doors remain open."))

		env.tick(-5 * time.Minute)
		if got := len(env.provider.calls()); got != 1 || len(env.lines()) != 0 || len(env.fire) != 0 {
			t.Fatalf("prep: %d calls, %d lines, %d timers", got, len(env.lines()), len(env.fire))
		}
		for _, want := range []string{"the year 2027", "Ukraine", "- Olena\n", "Olena: the tree is up", "- noted 2026-12-30: Olena painted the kitchen"} {
			if !strings.Contains(env.asked(), want) {
				t.Errorf("request lacks %q:\n%s", want, env.asked())
			}
		}
		for _, never := range []string{"ferret", "quarrelled"} {
			if strings.Contains(fmt.Sprint(env.provider.calls()), never) {
				t.Errorf("request holds %q", never)
			}
		}
		env.tick(-30 * time.Second)
		env.tick(-20 * time.Second)
		if len(env.waits) != 1 || env.waits[0] != 30*time.Second+showsUpHolidaySlack {
			t.Fatalf("timers: %v", env.waits)
		}
		env.timer(-time.Second)
		if len(env.lines()) != 0 {
			t.Fatal("sent before the slot")
		}
		env.timer(0)
		// A second replica and the fallback tick find the claim.
		env.tick(time.Minute)
		if len(env.lines()) != 1 || len(env.provider.calls()) != 1 {
			t.Fatalf("lines %d, calls %d", len(env.lines()), len(env.provider.calls()))
		}
		words, err := chatOwnWords(ctx, env.rc, env.chatID, 0)
		if err != nil || len(words) != 1 || len(words[0].About) != 1 || len(words[0].From) != 1 {
			t.Fatalf("own words %+v, %v", words, err)
		}
		for _, entry := range hook.AllEntries() {
			line, _ := entry.String()
			if strings.Contains(line, "Olena") || strings.Contains(line, "Facility doors") {
				t.Errorf("log line holds member text: %s", line)
			}
		}
	})

	t.Run("a forget after the prep writes the greeting again without the member", func(t *testing.T) {
		env := newHolidayEnv(t)
		env.logOn()
		env.say(7001, "Olena", "the tree is up")
		env.say(7002, "Taras", "I brought mandarins")
		env.say(7002, "Taras", "Olena lit the candles")
		env.tick(-5 * time.Minute)
		chatMarkForgotten(context.Background(), env.chatID, 7001, 0)
		env.provider.script(chatAnswerText("Happy New Year, Taras."))
		env.tick(time.Second)
		if len(env.provider.calls()) != 2 || strings.Contains(env.asked(), "Olena") || !strings.Contains(env.asked(), "Taras") {
			t.Fatalf("calls %d:\n%s", len(env.provider.calls()), env.asked())
		}
		if lines := env.lines(); len(lines) != 1 || lines[0]["text"] != "Happy New Year, Taras." {
			t.Fatalf("lines %v", lines)
		}
	})

	t.Run("another country after the prep does not use the stored text", func(t *testing.T) {
		env := newHolidayEnv(t)
		env.tick(-5 * time.Minute)
		if err := presence.SetHolidayCountry(context.Background(), env.chatID, "pl", 1); err != nil {
			t.Fatal(err)
		}
		env.tick(time.Second)
		if len(env.provider.calls()) != 2 || !strings.Contains(env.asked(), "Poland") || len(env.lines()) != 1 {
			t.Fatalf("calls %d, lines %d:\n%s", len(env.provider.calls()), len(env.lines()), env.asked())
		}
	})

	t.Run("after a restart the first tick greets once, plainly without the log", func(t *testing.T) {
		env := newHolidayEnv(t)
		env.say(7001, "Olena", "the tree is up")
		env.tick(20 * time.Second)
		env.tick(80 * time.Second)
		if len(env.lines()) != 1 || len(env.provider.calls()) != 1 {
			t.Fatalf("lines %d, calls %d", len(env.lines()), len(env.provider.calls()))
		}
		if !strings.Contains(env.asked(), "200 to 400") || strings.Contains(env.asked(), "Olena") {
			t.Fatalf("not a plain greeting:\n%s", env.asked())
		}
	})

	t.Run("lore switched off after the prep is not sent", func(t *testing.T) {
		env := newHolidayEnv(t)
		env.logOn()
		if err := presence.SetLoreEnabled(context.Background(), env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		mreqSwap(t, &chatLoreRead, func(context.Context, int64) (grouplore.Lore, error) {
			return grouplore.Lore{Items: []string{"the toaster is sacred"}}, nil
		})
		env.tick(-5 * time.Minute)
		if err := presence.SetLoreEnabled(context.Background(), env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		env.tick(time.Second)
		if len(env.provider.calls()) != 2 || strings.Contains(env.asked(), "toaster") || len(env.lines()) != 1 {
			t.Fatalf("calls %d, lines %d:\n%s", len(env.provider.calls()), len(env.lines()), env.asked())
		}
	})

	t.Run("a greeting written past the window is not sent", func(t *testing.T) {
		env := newHolidayEnv(t)
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
			env.at(env.slot.Add(showsUpHolidayWindow))
			return chatAnswer{Text: "Happy New Year."}, nil
		})
		env.tick(showsUpHolidayWindow - time.Minute)
		if len(env.lines()) != 0 || !env.mr.Exists(showsUpRitualClaimKey(env.chatID, chatHolidayKind, "20270101")) {
			t.Fatalf("lines %v", env.lines())
		}
	})

	t.Run("a timer that fires during shutdown does nothing", func(t *testing.T) {
		env := newHolidayEnv(t)
		env.tick(-30 * time.Second)
		calls := len(env.provider.calls())
		restoreChatPool(t)
		chatDraining.Store(true)
		env.timer(0)
		if len(env.lines()) != 0 || len(env.provider.calls()) != calls {
			t.Fatal("the timer worked during shutdown")
		}
	})
}
