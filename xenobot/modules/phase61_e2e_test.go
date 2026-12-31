//go:build testtools

package modules

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/groupplan"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// dayNumberIn is the number the writer's request gave the first line matching pattern, whose first group is the number.
func dayNumberIn(t *testing.T, user, pattern string) int {
	t.Helper()
	m := regexp.MustCompile(pattern).FindStringSubmatch(user)
	if m == nil {
		t.Fatalf("the writer was not shown %s:\n%s", pattern, user)
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func dayPersonNumber(t *testing.T, user, name string) int {
	t.Helper()
	return dayNumberIn(t, user, `(?m)^(\d+) = `+name+`$`)
}

func dayLineNumber(t *testing.T, user, text string) int {
	t.Helper()
	return dayNumberIn(t, user, `(?m)^(\d+) \(.*`+regexp.QuoteMeta(text))
}

// phase61Rows is how many rows the chat has in each table of the daily memory.
func phase61Rows(t *testing.T, chatID int64) (rows [4]int64) {
	t.Helper()
	for i, model := range []any{&models.ChatDay{}, &models.ChatDayPoint{}, &models.ChatDayLink{}, &models.ChatPlan{}} {
		if err := db.DB.Model(model).Where("chat_id = ?", chatID).Count(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	return rows
}

// phase61Keys is the chat's Redis keys of the daily memory (the kept lines and the days: keys), with their values.
func phase61Keys(t *testing.T, e *showsUpE2E) map[string]string {
	t.Helper()
	out := map[string]string{}
	ctx := context.Background()
	keys, err := e.rc.Keys(ctx, "*").Result()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		if key != chatOwnKey(e.chatID) && !strings.HasPrefix(key, chatDaysKey(e.chatID, "")) {
			continue
		}
		var value []string
		switch kind := e.rc.Type(ctx, key).Val(); kind {
		case "string":
			value = []string{e.rc.Get(ctx, key).Val()}
		case "list":
			value = e.rc.LRange(ctx, key, 0, -1).Val()
		case "set":
			value = e.rc.SMembers(ctx, key).Val()
		case "zset":
			value = e.rc.ZRange(ctx, key, 0, -1).Val()
		case "hash":
			value = []string{fmt.Sprint(e.rc.HGetAll(ctx, key).Val())}
		default:
			t.Fatalf("%s is a %s", key, kind)
		}
		out[key] = strings.Join(value, "\n")
	}
	return out
}

// TestPhase61EndToEnd: the owner turns the daily memory on from the private menu, three members have a day, and
// the bot writes it down, uses it in a reply and in the morning line, follows the plan made in it, folds it into
// its month, forgets a member who asks and deletes everything when the owner turns it off.
func TestPhase61EndToEnd(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	var offered []dayTask
	chatSwap(t, &chatDaysOffer, func(task dayTask) bool {
		mu.Lock()
		defer mu.Unlock()
		offered = append(offered, task)
		return true
	})
	chatSwap(t, &chatDaysCursor, presence.RitualCursorStart)
	showsUpRitualMu.Lock()
	cursor, queued := showsUpRitualCursor, showsUpRitualQueued
	showsUpRitualCursor, showsUpRitualQueued = presence.RitualCursorStart, map[string]struct{}{}
	showsUpRitualMu.Unlock()
	t.Cleanup(func() {
		showsUpRitualMu.Lock()
		showsUpRitualCursor, showsUpRitualQueued = cursor, queued
		showsUpRitualMu.Unlock()
	})

	// openChat opens the owner's menu anew and taps the Conversations cell of its main page.
	openChat := func(e *showsUpE2E) {
		e.settings.sendPrivate(e.owner, fmt.Sprintf("/start settings_%d", e.settings.chat.Id))
		sent := e.settings.fake.sentTo(e.owner.Id)
		e.menuMsg = sent[len(sent)-1].MessageID
		keyboard := staffKeyboardOf(sent[len(sent)-1].Params["reply_markup"])
		cell, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["p"] == settingsPageChat })
		if !ok {
			t.Fatalf("the main page has no Conversations cell: %+v", keyboard)
		}
		e.settings.pressRaw(settingsPrivateChat(e.owner), e.owner, e.menuMsg, cell.CallbackData)
	}
	// press taps the drawn button of an action; page, when set, is the page it must open. Buttons are found by
	// their data, because the group's environment switches to the real locales.
	press := func(e *showsUpE2E, action, page string) {
		t.Helper()
		e.tap(t, func(f map[string]string) bool { return f["a"] == action && (page == "" || f["p"] == page) }, action+" "+page)
	}
	// openDays goes from the Conversations page to the Days page.
	openDays := func(e *showsUpE2E) {
		press(e, settingsActOpen, settingsPagePresence)
		press(e, settingsActPresencePersonality, "")
		press(e, settingsActOpen, settingsPageDays)
	}

	// 1. Daily memory (the question, then Yes), Group plans and the morning option.
	var chatID int64
	e := newShowsUpE2E(t, func(e *showsUpE2E) {
		chatID = e.settings.chat.Id
		t.Cleanup(func() {
			_ = daymem.DeleteChat(ctx, chatID)
			_ = groupplan.DeleteChat(ctx, chatID)
		})
		openChat(e)
		e.controlTap(t, "tg", settingsChatControlMemory, "memories toggle")
		openDays(e)
		press(e, settingsDaysActMemory, "")
		press(e, settingsDaysActOnYes, "")
		press(e, settingsDaysActPlans, "")
		press(e, settingsDaysActMorning, "")
		stored := settingsPresenceStored(t, chatID)
		if !stored.AmbientContext || !stored.PlansEnabled || !stored.RitualMemory {
			t.Fatalf("after the Days page: %+v, want Room context, plans and the morning option on", stored)
		}
	}, settingsPresenceControlMorning)
	if len(offered) != 1 || offered[0].kind != chatDaysCatchup {
		t.Fatalf("turning Daily memory on offered %+v, want the catch-up", offered)
	}
	chatSwap(t, &chatDaysNow, e.clock)
	chatSwap(t, &followupNow, e.clock)
	chatDaysOffer = func(task dayTask) bool {
		if task.chatID == chatID {
			chatDaysProcessTask(task)
		}
		return true
	}
	ownSendDate(e.chatEnv)

	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, time.March, 10, 0, 0, 0, 0, loc)
	at := func(days, hour, minute int) {
		e.at(time.Date(day.Year(), day.Month(), day.Day()+days, hour, minute, 0, 0, loc))
	}
	date := func(days int) string { return day.AddDate(0, 0, days).Format(chatDaysDateShape) }
	olena, taras, ivan := e.member("Olena"), e.member("Taras"), e.member("Ivan")
	post := func(msg *gotgbot.Message) {
		t.Helper()
		msg.Date = e.clock().Unix()
		e.deliver(msg)
	}
	say := func(from *gotgbot.User, text string) { t.Helper(); post(e.message(from, text)) }
	// A ritual job runs on its own worker while the rest of the tick still writes. SQLite refuses the write of a
	// transaction that has read (daymem.OfferMorning) while another one writes, and the line then goes out
	// without its point, so the job waits for the tick to end.
	var ticking sync.RWMutex
	ritual := chatRitualProcess
	chatSwap(t, &chatRitualProcess, func(task chatRitualTask) {
		ticking.RLock()
		defer ticking.RUnlock()
		ritual(task)
	})
	tick := func() {
		chatDaysCursor = presence.RitualCursorStart
		func() {
			ticking.Lock()
			defer ticking.Unlock()
			showsUpTickOnce(ctx, e.bot)
		}()
		chatJobs.wait()
	}
	morning := func(days int) {
		t.Helper()
		d := day.AddDate(0, 0, days)
		e.at(showsUpRitualMorningAt(t, chatID, "Europe/Kyiv", d.Year(), d.Month(), d.Day(), 2*time.Minute))
		tick()
	}
	stored := func() []daymem.Day {
		t.Helper()
		days, err := daymem.Recent(ctx, chatID, "2000-01-01")
		if err != nil {
			t.Fatal(err)
		}
		return days
	}

	// everything is every stored row with its points: the recent ones are only notes and days.
	everything := func() []daymem.Day {
		t.Helper()
		days, err := daymem.Older(ctx, chatID, "2099-01-01", 2000)
		if err != nil {
			t.Fatal(err)
		}
		return days
	}

	// 2. A day of three members with a plan two days on; notes during it, the day closed after 04:00.
	const bike, quarrel = "Olena showed a new bicycle", "Taras and Ivan argued about the match"
	at(0, 10, 0)
	say(olena, "look at my new bicycle")
	say(taras, "board games on Thursday at six?")
	say(ivan, "I am in for the board games")
	for i := range 28 {
		say([]*gotgbot.User{olena, taras, ivan}[i%3], "chatter number "+strconv.Itoa(i))
	}
	if n := len(e.provider.calls()); n != 0 {
		t.Fatalf("%d provider calls before the notes were due", n)
	}
	e.provider.script(func(_ context.Context, req chatRequest) (chatAnswer, error) {
		o, ta := dayPersonNumber(t, req.User, "Olena"), dayPersonNumber(t, req.User, "Taras")
		bikeLine := dayLineNumber(t, req.User, "my new bicycle")
		asked, agreed := dayLineNumber(t, req.User, "on Thursday at six"), dayLineNumber(t, req.User, "I am in for")
		return chatAnswer{Text: fmt.Sprintf(`{"points":[{"text":%q,"people":[%d],"lines":[%d],"own":false,"fit":true},`+
			`{"text":%q,"people":[%d],"lines":[%d],"own":false,"fit":false}],`+
			`"plans":[{"plan":0,"what":"board game night","date":%q,"time":"18:00","lines":[%d,%d]}]}`,
			bike, o, bikeLine, quarrel, ta, asked, date(2), asked, agreed)}, nil
	})
	at(0, 15, 0)
	say(olena, "see you all later")
	if got := stored(); len(got) != 1 || got[0].Kind != models.ChatDayNotes || len(got[0].Points) != 2 {
		t.Fatalf("notes = %+v", got)
	}
	plans, err := groupplan.Open(ctx, chatID)
	if err != nil || len(plans) != 1 || plans[0].Date != date(2) || len(plans[0].Sources) != 2 {
		t.Fatalf("plans = %+v, %v", plans, err)
	}

	e.provider.script(func(_ context.Context, req chatRequest) (chatAnswer, error) {
		o, ta := dayPersonNumber(t, req.User, "Olena"), dayPersonNumber(t, req.User, "Taras")
		return chatAnswer{Text: fmt.Sprintf(`{"points":[{"text":%q,"people":[%d],"lines":[%d],"own":false,"fit":true},`+
			`{"text":%q,"people":[%d],"lines":[%d],"own":false,"fit":false}],"mood":"a lively evening"}`,
			bike, o, dayLineNumber(t, req.User, bike), quarrel, ta, dayLineNumber(t, req.User, quarrel))}, nil
	})
	at(1, 4, 30)
	tick()
	var closed []daymem.Day
	for _, d := range stored() {
		if d.Date == date(0) {
			closed = append(closed, d)
		}
	}
	if len(closed) != 1 || closed[0].Kind != models.ChatDayDay || len(closed[0].Points) != 2 || closed[0].Mood == "" {
		t.Fatalf("the closed day = %+v", closed)
	}

	// 3. A question about yesterday: the day is in the user text, behind its label.
	calls := len(e.provider.calls())
	e.provider.script(chatAnswerText("<reply>Olena showed a bicycle.</reply>"))
	at(1, 8, 0)
	post(e.mention(taras, "що було вчора?"))
	got := e.provider.calls()
	if len(got) != calls+1 {
		t.Fatalf("%d provider calls for the question, want 1", len(got)-calls)
	}
	req := got[calls]
	user := req.Background + req.User
	if label := strings.Index(user, "[Your memory of this group's past days"); label < 0 || label > strings.Index(user, bike) {
		t.Fatalf("the reply's user text lacks yesterday behind its label:\n%s", user)
	}
	if strings.Contains(req.Static+req.Dynamic, bike) {
		t.Fatalf("a point reached the system text:\n%s\n%s", req.Static, req.Dynamic)
	}

	// 4. The morning line holds the one point that fits; it is not offered again.
	calls = len(e.provider.calls())
	sends := len(e.sends())
	e.provider.script(chatAnswerText("<reply>Morning. How does the bicycle ride?</reply>"))
	morning(1)
	got = e.provider.calls()
	if len(got) != calls+1 || len(e.sends()) != sends+1 {
		t.Fatalf("morning: %d calls, %d sends, want one of each", len(got)-calls, len(e.sends())-sends)
	}
	if u := got[calls].User; !strings.Contains(u, bike) || strings.Contains(u, quarrel) {
		t.Fatalf("the morning request = %s", u)
	}
	at(2, 8, 0)
	say(ivan, "good morning everybody")
	calls, sends = len(e.provider.calls()), len(e.sends())
	e.provider.script(chatAnswerText("<reply>Morning. A new day.</reply>"))
	morning(2)
	got = e.provider.calls()
	if len(got) != calls+1 || len(e.sends()) != sends+1 || strings.Contains(got[len(got)-1].User, bike) {
		t.Fatalf("second morning: %d calls, last = %s", len(got)-calls, got[len(got)-1].User)
	}

	// 5. The plan's two lines, once each, with a second replica running the same cycle.
	replicas := func() {
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() { runPlanCycle(ctx, e.bot) })
		}
		wg.Wait()
		runPlanCycle(ctx, e.bot)
	}
	for _, step := range []struct {
		days, hour int
		line       string
	}{{2, 15, "Board games tonight."}, {3, 11, "How were the board games?"}} {
		at(step.days, step.hour, 5)
		e.mr.FastForward(time.Hour)
		calls, sends = len(e.provider.calls()), len(e.sends())
		e.provider.script(chatAnswerText("<reply>" + step.line + "</reply>"))
		replicas()
		if len(e.provider.calls()) != calls+1 || !slices.Equal(e.sends()[sends:], []string{step.line}) {
			t.Fatalf("plan line: %d calls, sends %q, want %q once", len(e.provider.calls())-calls, e.sends()[sends:], step.line)
		}
	}
	if plans, err = groupplan.Open(ctx, chatID); err != nil || len(plans) != 0 {
		t.Fatalf("the finished plan stayed: %+v, %v", plans, err)
	}

	// 6. Months later the month is one row.
	// Redis keeps real time, so its keys age with the jump.
	e.mr.FastForward(126 * 24 * time.Hour)
	at(130, 5, 0)
	for range 3 {
		tick()
	}
	var march []string
	for _, d := range everything() {
		if strings.HasPrefix(d.Date, "2026-03") {
			march = append(march, d.Kind)
			if len(d.Points) != 2 {
				t.Fatalf("the month holds %+v", d.Points)
			}
		}
	}
	if !slices.Equal(march, []string{models.ChatDayMonth}) {
		t.Fatalf("March is %v, want one month row", march)
	}

	// 7. /forgetme: nothing of the daily memory holds the member any more.
	if err := groupplan.Sync(ctx, chatID, []groupplan.Plan{{
		What: "a picnic", Date: date(140), Sources: []int64{olena.Id, taras.Id}, Messages: []int64{1},
		MadeAt: e.clock(), Next: models.ChatPlanBefore, DueAt: e.clock().AddDate(0, 0, 9),
	}}); err != nil {
		t.Fatal(err)
	}
	chatKeepOwnWord(ctx, e.rc, chatID, chatOwnWord{MessageID: 77, At: time.Now().Unix(), AnsweredID: olena.Id, Text: "Nice bicycle."})
	olenaRows := func() (links int64) {
		if err := db.DB.Model(&models.ChatDayLink{}).Where("chat_id = ? AND kind IN ('a','s') AND ref = ?", chatID, olena.Id).
			Count(&links).Error; err != nil {
			t.Fatal(err)
		}
		return links
	}
	if olenaRows() == 0 || !strings.Contains(fmt.Sprint(phase61Keys(t, e)), strconv.FormatInt(olena.Id, 10)) {
		t.Fatal("nothing of Olena's to forget")
	}
	post(e.commandMessage(olena, "/forgetme", nil))
	if n := olenaRows(); n != 0 {
		t.Errorf("%d links still name Olena", n)
	}
	for _, d := range everything() {
		for _, p := range d.Points {
			if strings.Contains(p.Text, "Olena") {
				t.Errorf("a point still names Olena: %q", p.Text)
			}
		}
	}
	if !slices.ContainsFunc(everything(), func(d daymem.Day) bool {
		return slices.ContainsFunc(d.Points, func(p daymem.Point) bool { return p.Text == quarrel })
	}) {
		t.Error("/forgetme of Olena took a point about others")
	}
	if plans, err = groupplan.Open(ctx, chatID); err != nil || len(plans) != 1 || !slices.Equal(plans[0].Sources, []int64{taras.Id}) {
		t.Errorf("plans after /forgetme = %+v, %v", plans, err)
	}
	for key, value := range phase61Keys(t, e) {
		if strings.Contains(value, strconv.FormatInt(olena.Id, 10)) {
			t.Errorf("%s still holds Olena's ID: %s", key, value)
		}
	}

	// 8. The owner turns Daily memory off (the question, then Yes): nothing is left.
	if rows := phase61Rows(t, chatID); rows[0] == 0 || rows[1] == 0 || rows[2] == 0 || rows[3] == 0 {
		t.Fatalf("rows before the switch = %v", rows)
	}
	openChat(e)
	openDays(e)
	press(e, settingsDaysActMemory, "")
	press(e, settingsDaysActWipeYes, "")
	if rows := phase61Rows(t, chatID); rows != [4]int64{} {
		t.Errorf("rows after the switch went off = %v", rows)
	}
	if keys := phase61Keys(t, e); len(keys) != 0 {
		t.Errorf("keys after the switch went off = %v", keys)
	}
}
