//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/groupplan"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func TestPlanBefore(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, loc) }
	made := at(1, 9)
	for _, c := range []struct {
		clock string
		want  time.Time
	}{
		{"18:00", at(10, 15)},
		{"09:00", at(9, 19)},
		{"00:30", at(9, 19)},
		{"12:00", at(9, 19)},
		{"13:00", at(10, 10)},
		{"23:59", time.Date(2026, 12, 10, 20, 59, 0, 0, loc)},
		{"", at(10, 11)},
	} {
		if due, ok := planBefore("2026-12-10", c.clock, made, loc); !ok || !due.Equal(c.want) {
			t.Errorf("planBefore(%q) = %v, %v; want %v", c.clock, due, ok, c.want)
		}
	}
	if due, ok := planBefore("2026-12-10", "18:00", at(10, 10), loc); ok {
		t.Errorf("a plan made 5 hours before was announced at %v", due)
	}
	if got := planAfter("2026-12-31", loc); !got.Equal(time.Date(2027, 1, 1, 11, 0, 0, 0, loc)) {
		t.Errorf("planAfter = %v", got)
	}
}

// planWriter is a days environment with Group plans on and two members who talked in topic 7.
type planWriter struct {
	*chatDaysEnv
	olena, taras int64
}

func newPlanWriter(t *testing.T) *planWriter {
	t.Helper()
	env := &planWriter{chatDaysEnv: newChatDaysEnv(t), olena: uniqueLinkOwnerID(), taras: uniqueLinkOwnerID()}
	ctx := context.Background()
	if err := presence.SetPlansEnabled(ctx, env.chatID, true, 1); err != nil {
		t.Fatalf("SetPlansEnabled: %v", err)
	}
	t.Cleanup(func() { _ = groupplan.DeleteChat(ctx, env.chatID) })
	return env
}

// talk logs ten lines in topic 7, the first by Olena and the second by Taras, so that they are lines 1 and 2
// of the next call.
func (e *planWriter) talk() {
	e.t.Helper()
	for i := range 10 {
		id, name := e.olena, "Olena"
		if i == 1 {
			id, name = e.taras, "Taras"
		}
		e.msg++
		entry := chatLogEntry{MessageID: e.msg, UserID: id, Name: name, Text: "line " + name, Thread: 7, At: e.at(0, 10)}
		if err := chatLogRecord(e.rc, e.chatID, entry); err != nil {
			e.t.Fatalf("chatLogRecord: %v", err)
		}
	}
}

// write runs a notes call that answers with the plans, after fresh talk, and returns what is open.
func (e *planWriter) write(plans string) []groupplan.Plan {
	e.t.Helper()
	e.talk()
	answer := `{"points":[]}`
	if plans != "" {
		answer = `{"points":[],"plans":` + plans + `}`
	}
	e.provider.script(chatAnswerText(answer))
	e.run(chatDaysNotes, e.today)
	return e.open()
}

func (e *planWriter) open() []groupplan.Plan {
	e.t.Helper()
	plans, err := groupplan.Open(context.Background(), e.chatID)
	if err != nil {
		e.t.Fatalf("Open: %v", err)
	}
	return plans
}

func planEntry(n int, what, date, clock, lines string) string {
	return fmt.Sprintf(`{"plan":%d,"what":%q,"date":%q,"time":%q,"lines":%s}`, n, what, date, clock, lines)
}

func planWhats(plans []groupplan.Plan) []string {
	var out []string
	for _, p := range plans {
		out = append(out, p.What)
	}
	slices.Sort(out)
	return out
}

func TestPlansFromWriter(t *testing.T) {
	env := newPlanWriter(t)
	soon, later := env.date(-3), env.date(-5)
	one := func(what, date, lines string) string { return "[" + planEntry(0, what, date, "18:00", lines) + "]" }

	if got := env.write(one("game night", soon, "[1]")); len(got) != 0 {
		t.Fatalf("a plan of one member was stored: %+v", got)
	}
	if req := env.provider.calls()[0]; !strings.Contains(req.Static, `"plans"`) {
		t.Fatal("the request did not ask for plans")
	}
	for name, entry := range map[string]string{
		"past":          one("game night", env.date(1), "[1,2]"),
		"too far":       one("game night", env.date(-61), "[1,2]"),
		"a member name": one("dinner at Taras", soon, "[1,2]"),
		"a link":        one("watch t.me/x", soon, "[1,2]"),
		"too short":     one("go", soon, "[1,2]"),
	} {
		if got := env.write(entry); len(got) != 0 {
			t.Errorf("%s: stored %+v", name, got)
		}
	}

	got := env.write(one("game night", soon, "[2,1]"))
	day, _ := time.ParseInLocation(chatDaysDateShape, soon, env.loc)
	if len(got) != 1 || got[0].ThreadID != 7 || got[0].Next != models.ChatPlanBefore || len(got[0].Sources) != 2 ||
		!got[0].DueAt.Equal(day.Add(15*time.Hour)) || got[0].Date != soon || got[0].Time != "18:00" {
		t.Fatalf("stored = %+v", got)
	}

	// No list, and an entry that cannot be read, change nothing.
	id := got[0].ID
	if got = env.write(""); len(got) != 1 {
		t.Fatalf("an answer with no list: %+v", got)
	}
	if got = env.write(`[{"plan":1,"what":"game night","date":"soon"}]`); len(got) != 1 {
		t.Fatalf("an unreadable entry: %+v", got)
	}

	// A move with no member's line behind it changes nothing, also to an allowed day.
	if got = env.write("[" + planEntry(1, "game night", later, "09:00", "[]") + "]"); len(got) != 1 || got[0].Date != soon {
		t.Fatalf("moved with no line = %+v", got)
	}

	moved := env.write("[" + planEntry(1, "game night", later, "09:00", "[1]") + "]")
	day, _ = time.ParseInLocation(chatDaysDateShape, later, env.loc)
	if len(moved) != 1 || moved[0].ID != id || moved[0].Date != later || !moved[0].DueAt.Equal(day.Add(-5*time.Hour)) ||
		len(moved[0].Sources) != 2 {
		t.Fatalf("moved = %+v", moved)
	}
	if got = env.write(`[{"plan":1,"off":true,"lines":[1]}]`); len(got) != 0 {
		t.Fatalf("a called-off plan stayed: %+v", got)
	}

	// Five at most, the open ones first; one whose day has passed stays although the answer leaves it out.
	gone := groupplan.Plan{
		What: "yesterday's hike", Date: env.date(1), Sources: []int64{env.olena}, MadeAt: env.now, Next: models.ChatPlanAfter,
		DueAt: env.now,
	}
	if err := groupplan.Sync(context.Background(), env.chatID, []groupplan.Plan{gone}); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	var entries []string
	for i := range 5 {
		entries = append(entries, planEntry(0, fmt.Sprintf("plan number %d", i), soon, "", "[1,2]"))
	}
	got = env.write("[" + strings.Join(entries, ",") + "]")
	want := []string{"plan number 0", "plan number 1", "plan number 2", "plan number 3", "yesterday's hike"}
	if !slices.Equal(planWhats(got), want) {
		t.Fatalf("plans = %v", planWhats(got))
	}

	// What is forgotten or removed during the call is taken out again.
	if err := groupplan.DeleteChat(context.Background(), env.chatID); err != nil {
		t.Fatal(err)
	}
	env.talk()
	removed := env.msg - 9
	env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
		if err := chatMarkAIForgotten(context.Background(), env.rc, env.chatID, removed); err != nil {
			t.Fatal(err)
		}
		return chatAnswer{Text: `{"points":[],"plans":` + one("game night", soon, "[1,2]") + `}`}, nil
	})
	env.run(chatDaysNotes, env.today)
	if got = env.open(); len(got) != 0 {
		t.Fatalf("a plan from a removed message = %+v", got)
	}

	if err := presence.SetPlansEnabled(context.Background(), env.chatID, false, 1); err != nil {
		t.Fatal(err)
	}
	before := len(env.provider.calls())
	if got = env.write(one("game night", soon, "[1,2]")); len(got) != 0 {
		t.Fatalf("stored with Group plans off: %+v", got)
	}
	if req := env.provider.calls()[before]; strings.Contains(req.Static, `"plans"`) {
		t.Fatal("asked for plans with Group plans off")
	}
}

// planClient runs hook and refuses sendMessage with err, when set.
type planClient struct {
	gotgbot.BotClient
	mu   sync.Mutex
	hook func()
	err  error
}

func (c *planClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	c.mu.Lock()
	hook, err := c.hook, c.err
	c.mu.Unlock()
	if method == "sendMessage" {
		if hook != nil {
			hook()
		}
		if err != nil {
			return nil, err
		}
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// planLines is a writer environment with a plan for "today" at 18:00 and the worker's clock at 15:30.
type planLines struct {
	*planWriter
	wrap *planClient
	now  time.Time
	mu   sync.Mutex
}

func newPlanLines(t *testing.T) *planLines {
	t.Helper()
	env := &planLines{planWriter: newPlanWriter(t)}
	env.wrap = &planClient{BotClient: env.bot.BotClient}
	env.bot.BotClient = env.wrap
	chatSwap(t, &followupNow, func() time.Time {
		env.mu.Lock()
		defer env.mu.Unlock()
		return env.now
	})
	ownSendDate(env.chatEnv)
	return env
}

func (e *planLines) clock(days, hour, minute int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	d := e.chatDaysEnv.now
	e.now = time.Date(d.Year(), d.Month(), d.Day()+days, hour, minute, 0, 0, e.loc)
}

// seed stores one plan of today in topic 7, due before it, and resets Redis, the clock and the client.
func (e *planLines) seed() {
	e.t.Helper()
	ctx := context.Background()
	e.mr.FlushAll()
	e.wrap.mu.Lock()
	e.wrap.hook, e.wrap.err = nil, nil
	e.wrap.mu.Unlock()
	e.clock(0, 15, 30)
	due, _ := planMoment(e.today, "18:00", e.loc)
	if err := groupplan.DeleteChat(ctx, e.chatID); err != nil {
		e.t.Fatal(err)
	}
	err := groupplan.Sync(ctx, e.chatID, []groupplan.Plan{{
		ThreadID: 7, What: "game night", Date: e.today, Time: "18:00", Sources: []int64{e.olena, e.taras},
		Messages: []int64{100, 101}, MadeAt: due.Add(-24 * time.Hour), Next: models.ChatPlanBefore, DueAt: due,
	}})
	if err != nil {
		e.t.Fatalf("Sync: %v", err)
	}
}

func (e *planLines) cycle() int { return runPlanCycle(context.Background(), e.bot) }

// wantRow asserts the one plan's next line, "" for no plan.
func (e *planLines) wantRow(why, next string) {
	e.t.Helper()
	got := e.open()
	switch {
	case next == "" && len(got) == 0:
	case next != "" && len(got) == 1 && got[0].Next == next:
	default:
		e.t.Errorf("%s: plans = %+v, want next %q", why, got, next)
	}
}

func TestPlanLines(t *testing.T) {
	env := newPlanLines(t)
	ctx := context.Background()
	line := chatAnswerText("<reply>Game night is coming.</reply>")
	sent := 0
	wantSends := func(why string, n int) {
		t.Helper()
		if got := len(env.sends()) - sent; got != n {
			t.Errorf("%s: %d sends, want %d", why, got, n)
		}
		sent = len(env.sends())
	}

	// Before and after, once each, with two replicas at it.
	env.seed()
	if err := chatKeepOwnScriptSeed(env, "I will bring snacks"); err != nil {
		t.Fatal(err)
	}
	env.provider.script(line)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { env.cycle() })
	}
	wg.Wait()
	wantSends("before", 1)
	env.wantRow("before", models.ChatPlanAfter)
	send := env.lastSend()
	if fmt.Sprint(send["message_thread_id"]) != "7" || fmt.Sprint(send["disable_notification"]) != "true" || send["reply_parameters"] != nil {
		t.Errorf("send = %v", send)
	}
	req := env.provider.calls()[0]
	if !strings.Contains(req.User, "game night") || !strings.Contains(req.User, "I will bring snacks") ||
		!strings.Contains(req.Dynamic, chatprompt.SilenceToken) || !strings.Contains(req.Dynamic, "coming up") {
		t.Errorf("request = %q / %q", req.Dynamic, req.User)
	}
	words, err := chatOwnWords(ctx, env.rc, env.chatID, 0)
	if err != nil || !slices.ContainsFunc(words, func(w chatOwnWord) bool { return w.Text == "Game night is coming." }) {
		t.Errorf("the line was not kept as the bot's own: %+v, %v", words, err)
	}
	env.mr.FastForward(time.Hour)
	env.cycle()
	wantSends("not due", 0)
	env.clock(1, 11, 5)
	env.provider.script(line)
	env.cycle()
	env.cycle()
	wantSends("after", 1)
	env.wantRow("after", "")

	// An hour late still goes out: the group's gap may have held it.
	env.seed()
	env.clock(0, 16, 5)
	env.provider.script(line)
	env.cycle()
	wantSends("an hour late", 1)
	env.wantRow("an hour late", models.ChatPlanAfter)

	// Two hours late: nothing is said before, the line after stays.
	env.seed()
	env.clock(0, 17, 5)
	calls := len(env.provider.calls())
	env.cycle()
	wantSends("late", 0)
	env.wantRow("late", models.ChatPlanAfter)
	if len(env.provider.calls()) != calls {
		t.Error("a late line asked the provider")
	}
	env.clock(4, 11, 5)
	env.cycle()
	env.wantRow("three days late", "")

	// Silence moves on and gives the gap back.
	env.seed()
	env.provider.script(chatAnswerText("<reply>[SILENCE]</reply>"))
	env.cycle()
	wantSends("silence", 0)
	env.wantRow("silence", models.ChatPlanAfter)
	if env.mr.Exists(presenceFollowupGapKey(env.chatID)) {
		t.Error("silence kept the gap")
	}

	// Quiet, the shared day cap, and the night.
	for why, block := range map[string]func(){
		"quiet": func() { chatQuietStart(env.chatID, time.Hour*24*7) },
		"day cap": func() {
			env.rc.Set(ctx, presenceFollowupDayKey(env.chatID, env.date(0)[:4]+env.date(0)[5:7]+env.date(0)[8:]), followupDayCap, time.Hour)
		},
		"night": func() { env.clock(0, 21, 30) },
	} {
		env.seed()
		if why == "night" {
			// Keep it from being merely late.
			plans := env.open()
			plans[0].Time = ""
			plans[0].Next, plans[0].DueAt = models.ChatPlanAfter, env.chatDaysEnv.now
			plans[0].Date = env.date(1)
			if err := groupplan.Sync(ctx, env.chatID, plans); err != nil {
				t.Fatal(err)
			}
		}
		block()
		env.cycle()
		wantSends(why, 0)
		if got := env.open(); len(got) != 1 || !got[0].DueAt.After(followupNow()) {
			t.Errorf("%s: the row did not wait: %+v", why, got)
		}
	}

	// A removed message, a forgotten pair and a switch off each drop the plan.
	for why, gone := range map[string]func(){
		"removed": func() { _ = chatMarkAIForgotten(ctx, env.rc, env.chatID, 101) },
		"forgotten": func() {
			env.forget(env.olena, env.chatDaysEnv.now.Unix())
			env.forget(env.taras, env.chatDaysEnv.now.Unix())
		},
		"plans off": func() { _ = presence.SetPlansEnabled(ctx, env.chatID, false, 1) },
	} {
		env.seed()
		gone()
		calls = len(env.provider.calls())
		env.cycle()
		wantSends(why, 0)
		env.wantRow(why, "")
		if len(env.provider.calls()) != calls {
			t.Errorf("%s: asked the provider", why)
		}
		_ = presence.SetPlansEnabled(ctx, env.chatID, true, 1)
	}

	// Removed while the provider was thinking.
	env.seed()
	env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
		_ = chatMarkAIForgotten(ctx, env.rc, env.chatID, 100)
		return chatAnswer{Text: "<reply>Game night is coming.</reply>"}, nil
	})
	env.cycle()
	wantSends("removed during the call", 0)
	env.wantRow("removed during the call", "")

	// Telegram: a closed topic drops the plan, a rate limit puts the line back, an unknown answer never repeats.
	refused := func(err error, hook func()) {
		env.seed()
		env.wrap.mu.Lock()
		env.wrap.err, env.wrap.hook = err, hook
		env.wrap.mu.Unlock()
		env.provider.script(line)
		env.cycle()
	}
	limited := &gotgbot.TelegramError{Code: 429, Description: "Too Many Requests", ResponseParams: &gotgbot.ResponseParameters{RetryAfter: 100}}
	refused(&gotgbot.TelegramError{Code: 400, Description: "Bad Request: message thread not found"}, nil)
	env.wantRow("deleted topic", "")
	refused(limited, nil)
	env.wantRow("rate limit", models.ChatPlanBefore)
	refused(limited, func() { _ = chatDaysDeleteEverything(ctx, env.chatID, true) })
	env.wantRow("wiped during a send that failed", "")
	env.clock(1, 11, 5)
	env.seed()
	env.clock(1, 11, 5)
	env.cycle() // late: moves on to the line after
	env.wrap.mu.Lock()
	env.wrap.err = limited
	env.wrap.mu.Unlock()
	env.provider.script(line)
	env.cycle()
	env.wantRow("a rate limited line after", models.ChatPlanAfter)
	env.seed()
	env.wrap.mu.Lock()
	env.wrap.err = limited
	env.wrap.hook = func() { _ = chatDaysDeleteEverything(ctx, env.chatID, true) }
	env.wrap.mu.Unlock()
	env.clock(1, 11, 5)
	env.cycle()
	env.provider.script(line)
	env.cycle()
	env.wantRow("a wiped line after is not brought back", "")
	refused(fmt.Errorf("connection reset"), nil)
	env.wantRow("unknown outcome", models.ChatPlanAfter)
}

// chatKeepOwnScriptSeed keeps one line of the bot in topic 7.
func chatKeepOwnScriptSeed(env *planLines, text string) error {
	ctx := context.Background()
	chatKeepOwnWord(ctx, env.rc, env.chatID, chatOwnWord{MessageID: 50, Thread: 7, At: time.Now().Unix(), Text: text})
	words, err := chatOwnWords(ctx, env.rc, env.chatID, 0)
	if err == nil && len(words) != 1 {
		err = fmt.Errorf("own words = %d", len(words))
	}
	return err
}

func TestPlanLogsCarryIDsOnly(t *testing.T) {
	env := newPlanLines(t)
	hook := mreqLogCapture(t)
	const secret = "zebra picnic"
	env.write("[" + planEntry(0, secret, env.date(-3), "18:00", "[1,2]") + "]")
	env.seed()
	plans := env.open()
	plans[0].What = secret
	plans[0].Date = env.today
	if err := groupplan.Sync(context.Background(), env.chatID, plans); err != nil {
		t.Fatal(err)
	}
	env.wrap.mu.Lock()
	env.wrap.err = fmt.Errorf("connection reset while sending")
	env.wrap.mu.Unlock()
	env.provider.script(chatAnswerText("<reply>The " + secret + " is coming.</reply>"))
	env.cycle()
	env.seed()
	env.provider.script(chatAnswerErr(fmt.Errorf("provider said %s", secret)))
	env.cycle()
	lines := mreqLogLines(hook)
	if len(lines) == 0 {
		t.Fatal("nothing was logged")
	}
	for _, l := range lines {
		for _, bad := range []string{secret, "game night", "Olena", "Taras"} {
			if strings.Contains(l, bad) {
				t.Errorf("a log line holds %q: %s", bad, l)
			}
		}
	}
}

// A line before a plan that is still sent late never goes once the plan has begun, whatever its time.
func TestPlanLateLineNeverAfterTheStart(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	for _, date := range []string{"2027-03-28", "2027-07-15", "2027-10-31"} {
		day, err := time.Parse(chatDaysDateShape, date)
		if err != nil {
			t.Fatal(err)
		}
		for minute := range 24 * 60 {
			clock := fmt.Sprintf("%02d:%02d", minute/60, minute%60)
			moment, ok := planMoment(date, clock, loc)
			start := time.Date(day.Year(), day.Month(), day.Day(), minute/60, minute%60, 0, 0, loc)
			if !ok || !moment.Add(planLate).Before(start) {
				t.Fatalf("%s %s: the latest send %v is not before the start %v", date, clock, moment.Add(planLate), start)
			}
		}
	}
}
