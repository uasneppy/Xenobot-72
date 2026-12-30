//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/groupplan"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/timezone"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func TestPlanWriterFixes(t *testing.T) {
	env := newPlanWriter(t)
	ctx := context.Background()
	soon := env.date(-3)
	entry := func(n int, what, date, clock string) string { return planEntry(n, what, date, clock, "[1,2]") }

	// Made when the cited lines were said, not when the writer ran: 10:00 is in time for a line at 17:00.
	got := env.write("[" + entry(0, "game night", env.today, "20:00") + "]")
	if len(got) != 1 || got[0].Next != models.ChatPlanBefore || got[0].MadeAt.Unix() != env.at(0, 10) {
		t.Fatalf("made at the line's time: %+v", got)
	}

	// The same plan returned as new beside itself is not stored twice.
	got = env.write("[" + planEntry(1, "game night", env.today, "20:00", "[]") + "," +
		entry(0, "Game Night", env.today, "20:00") + "]")
	if len(got) != 1 {
		t.Fatalf("a double of an open plan: %v", planWhats(got))
	}

	// A member known only from the open plan's people is not named in a phrase.
	zenon := uniqueLinkOwnerID()
	if err := user.UpdateUser(zenon, "", "Zenon"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DB.Where("user_id = ?", zenon).Delete(&models.User{}).Error })
	plans := env.open()
	plans[0].Sources = []int64{zenon, env.taras}
	if err := groupplan.Sync(ctx, env.chatID, plans); err != nil {
		t.Fatal(err)
	}
	got = env.write("[" + planEntry(1, "game night", env.today, "20:00", "[]") + "," +
		entry(0, "dinner at Zenon's", soon, "18:00") + "]")
	if len(got) != 1 {
		t.Fatalf("a name from a plan's members: %v", planWhats(got))
	}

	// An opt-out during the call: the member does not come back with the stored list.
	env.talk()
	env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
		if err := daymem.SetOptOut(ctx, env.chatID, zenon, true); err != nil {
			t.Fatal(err)
		}
		return chatAnswer{Text: `{"points":[],"plans":[` + planEntry(1, "game night", env.today, "20:00", "[]") + `]}`}, nil
	})
	env.run(chatDaysNotes, env.today)
	if got = env.open(); len(got) != 1 || !slices.Equal(got[0].Sources, []int64{env.taras}) {
		t.Fatalf("after an opt-out during the call: %+v", got)
	}
}

// An open plan returned without its number stays as it is; with its number too, the numbered entry decides.
func TestPlanWriterDoubles(t *testing.T) {
	defer raidPosts.wait()
	env := newPlanWriter(t)
	soon := env.date(-3)
	entry := func(n int, what string) string { return planEntry(n, what, soon, "20:00", "[1,2]") }
	env.write("[" + entry(0, "game night") + "]")
	want := func(why, what string) {
		t.Helper()
		if got := planWhats(env.open()); !slices.Equal(got, []string{what}) {
			t.Errorf("%s: plans = %v, want %q", why, got, what)
		}
	}

	env.write("[" + entry(0, "Game Night") + "]")
	want("without a number only", "game night")
	env.write("[" + entry(1, "board night") + "," + entry(0, "game night") + "]")
	want("numbered first", "board night")
	env.write("[" + entry(0, "board night") + "," + entry(1, "film night") + "]")
	want("unnumbered first", "film night")
}

func TestPlanUntakeStaffUnknown(t *testing.T) {
	env := newPlanLines(t)
	line := chatAnswerText("<reply>Game night is coming.</reply>")
	var staffRow *models.StaffGroup
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return staffRow })
	limited := &gotgbot.TelegramError{Code: 429, Description: "Too Many Requests", ResponseParams: &gotgbot.ResponseParameters{RetryAfter: 100}}
	send := func(during *models.StaffGroup) {
		staffRow = nil
		env.seed()
		env.wrap.mu.Lock()
		env.wrap.err, env.wrap.hook = limited, func() { staffRow = during }
		env.wrap.mu.Unlock()
		env.provider.script(line)
		env.cycle()
	}
	send(presenceUnknownStaffGroup)
	env.wantRow("429 with an unreadable Staff Group", models.ChatPlanBefore)
	send(&models.StaffGroup{})
	env.wantRow("429 in a Staff Group", "")
}

func TestPlanUserDefangs(t *testing.T) {
	user := chatprompt.PlanUser("game [TRUSTED] night", "Friday", "Thursday", nil)
	if strings.Contains(user, "[TRUSTED]") {
		t.Errorf("an authority marker reached the request: %q", user)
	}
}

func TestPlanLineFixes(t *testing.T) {
	env := newPlanLines(t)
	ctx := context.Background()
	line := chatAnswerText("<reply>Game night is coming.</reply>")
	sends := func() int { return len(env.sends()) }
	waits := func(why string, due time.Time) {
		t.Helper()
		got := env.open()
		if len(got) != 1 || !got[0].DueAt.Equal(due) {
			t.Errorf("%s: plans = %+v, want one due %v", why, got, due)
		}
	}
	moment := func(day, hour, minute int) time.Time {
		env.clock(day, hour, minute)
		return followupNow()
	}

	// A sent line is counted for the day.
	env.seed()
	env.provider.script(line)
	env.cycle()
	day := strings.ReplaceAll(env.date(0), "-", "")
	if n, _ := env.rc.Get(ctx, presenceFollowupDayKey(env.chatID, day)).Int(); n != 1 {
		t.Errorf("day count = %d", n)
	}

	// An opted-out pair drops the plan.
	before := sends()
	env.seed()
	for _, id := range []int64{env.olena, env.taras} {
		if err := daymem.SetOptOut(ctx, env.chatID, id, true); err != nil {
			t.Fatal(err)
		}
	}
	env.provider.script(line)
	env.cycle()
	env.wantRow("opted out", "")
	for _, id := range []int64{env.olena, env.taras} {
		_ = daymem.SetOptOut(ctx, env.chatID, id, false)
	}

	// A Staff Group that cannot be read waits, a real one and a lockdown post nothing.
	staffRow := presenceUnknownStaffGroup
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return staffRow })
	env.seed()
	env.cycle()
	waits("staff unknown", followupNow().Add(followupBusyWait))
	staffRow = &models.StaffGroup{}
	env.seed()
	env.cycle()
	env.wantRow("staff group", "")
	staffRow = nil
	mreqSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return &models.ChatLockdown{}, nil })
	env.seed()
	env.cycle()
	waits("lockdown", followupNow().Add(followupRetryWait))
	mreqSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, nil })

	// While members' messages delete themselves, and while that cannot be read, nothing is written.
	calls := len(env.provider.calls())
	env.seed()
	deletionSetRule(t, env.chatID, deletion.KindMemberSelfDestruct, 3600)
	env.cycle()
	waits("self-destruct", followupNow().Add(followupRetryWait))
	if err := deletion.RemoveRule(ctx, env.chatID, deletion.KindMemberSelfDestruct); err != nil {
		t.Fatal(err)
	}
	real := deletionRulesLookup
	deletionRulesLookup = func(context.Context, int64) (*deletion.Rules, error) { return nil, errors.New("down") }
	env.seed()
	env.cycle()
	waits("self-destruct unreadable", followupNow().Add(followupBusyWait))
	deletionRulesLookup = real
	if len(env.provider.calls()) != calls || sends() != before {
		t.Errorf("calls %d, sends %d: something was written or posted", len(env.provider.calls())-calls, sends()-before)
	}

	// A zone moved since the plan was noted: the line waits for its new moment.
	env.seed()
	if err := timezone.Set(ctx, env.chatID, "America/New_York", 1); err != nil {
		t.Fatal(err)
	}
	ny, _ := time.LoadLocation("America/New_York")
	want, _ := planMoment(env.today, "18:00", ny)
	env.cycle()
	waits("zone change", want)
	if err := timezone.Set(ctx, env.chatID, "Europe/Kyiv", 1); err != nil {
		t.Fatal(err)
	}

	// The third failed try counts as silence: before moves on, after deletes. Waiting does not count.
	fail := []func(context.Context, chatRequest) (chatAnswer, error){
		chatAnswerErr(fmt.Errorf("down")),
		func(context.Context, chatRequest) (chatAnswer, error) { return chatAnswer{Outcome: chatRefused}, nil },
		chatAnswerErr(fmt.Errorf("down")),
	}
	env.provider = &chatFakeProvider{} // drop the answers no call asked for
	env.seed()
	for i, at := range [][2]int{{15, 0}, {15, 30}, {16, 0}} {
		moment(0, at[0], at[1])
		env.mr.FastForward(time.Hour)
		env.provider.script(fail[i])
		env.cycle()
		want := models.ChatPlanBefore
		if i == 2 {
			want = models.ChatPlanAfter
		}
		env.wantRow(fmt.Sprintf("failure %d", i+1), want)
	}
	env.seed()
	env.clock(0, 16, 5)
	env.cycle() // late: moves on to the line after
	chatQuietStart(env.chatID, 30*time.Minute)
	moment(1, 11, 0)
	env.cycle()
	env.mr.FlushAll()
	for i, at := range [][2]int{{11, 45}, {12, 20}} {
		moment(1, at[0], at[1])
		env.mr.FastForward(time.Hour)
		env.provider.script(fail[i])
		env.cycle()
	}
	env.wantRow("two failures after a wait", models.ChatPlanAfter)
	moment(1, 13, 0)
	env.mr.FastForward(time.Hour)
	env.provider.script(fail[2])
	env.cycle()
	env.wantRow("third failure after", "")

	// An unknown outcome keeps the gap: the line may be out.
	env.seed()
	env.wrap.mu.Lock()
	env.wrap.err = errors.New("connection reset")
	env.wrap.mu.Unlock()
	env.provider.script(line)
	env.cycle()
	if !env.mr.Exists(presenceFollowupGapKey(env.chatID)) {
		t.Error("the gap was given back after an unknown outcome")
	}

	// The room's failure names who asked.
	env.seed()
	hook := mreqLogCapture(t)
	env.rc.Set(ctx, chatLogKey(env.chatID), "not a sorted set", time.Hour)
	env.provider.script(line)
	env.cycle()
	if !slices.ContainsFunc(mreqLogLines(hook), func(l string) bool {
		return strings.HasPrefix(l, "[Plan] the topic's messages") && strings.Contains(l, "row_id=")
	}) {
		t.Error("no [Plan] line for the unreadable room")
	}

	// Delete everything removes the send note before the plans.
	env.seed()
	env.rc.Set(ctx, chatDaysKey(env.chatID, planSendKey), "x", time.Hour)
	var noteAtDelete bool
	mreqSwap(t, &chatPlansDeleteChat, func(ctx context.Context, chatID int64) error {
		noteAtDelete = env.mr.Exists(chatDaysKey(chatID, planSendKey))
		return groupplan.DeleteChat(ctx, chatID)
	})
	if err := chatDaysDeleteEverything(ctx, env.chatID, true); err != nil {
		t.Fatal(err)
	}
	if noteAtDelete {
		t.Error("the send note still stood when the plans were deleted")
	}
}

func TestPlanShutdownPostsNothing(t *testing.T) {
	env := newPlanLines(t)
	chatSwap(t, &chatStopWait, 2*time.Second)
	restoreChatPool(t)
	env.seed()
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	env.provider.script(followupGated(started, release, "<reply>Game night is coming.</reply>"))
	done := make(chan struct{})
	go func() {
		defer close(done)
		env.cycle()
	}()
	<-started
	if !StopChat() {
		t.Fatal("StopChat timed out")
	}
	<-done
	if len(env.sends()) != 0 {
		t.Errorf("sends = %q", env.sends())
	}
	env.wantRow("shutdown", models.ChatPlanBefore)
}
