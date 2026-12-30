//go:build testtools

package modules

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/featherless"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/gemini"
)

// The Message log and Daily memory switched on in one evening: what the log holds of that day is written at
// 04:00. Only a log that was trimmed may have lost the day's beginning for good.
func TestDayFirstEvening(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines int
		hour  int
		ring  int
		want  bool
	}{
		{name: "switched on in the evening", lines: 30, hour: 19, want: true},
		{name: "too few lines of the day", lines: chatDaysQuiet - 1, hour: 19},
		{name: "a full log that starts at noon", lines: 30, hour: 12, ring: 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newChatDaysEnv(t)
			if tc.ring != 0 {
				chatSwap(t, &chatLogMax, tc.ring)
			}
			env.chatter(tc.lines, uniqueLinkOwnerID(), env.at(1, tc.hour))
			env.run(chatDaysClose, env.date(1))
			var want []string
			calls := 0
			if tc.want {
				want, calls = []string{"day " + env.date(1)}, 1
			}
			if got := env.kinds(); !slices.Equal(got, want) || len(env.provider.calls()) != calls {
				t.Fatalf("stored %v after %d calls, want %v", got, len(env.provider.calls()), want)
			}
		})
	}
}

// The writer is told the number of members the code asks of a new plan.
func TestPlanRuleMatchesTheCode(t *testing.T) {
	words := map[int]string{2: "two"}
	want := "at least " + words[dayPlanSources] + " different people"
	if static := chatprompt.DayCloseStatic(true); !strings.Contains(static, want) {
		t.Errorf("the prompt does not ask for %s members (%q)", strconv.Itoa(dayPlanSources), want)
	}
}

// Leaving a plan out changes nothing: only an entry marked off, with a line of the run that says so, calls a
// plan off.
func TestPlanCalledOffOnlyWhenSaid(t *testing.T) {
	env := newPlanWriter(t)
	soon, later := env.date(-3), env.date(-5)
	env.write("[" + planEntry(0, "game night", soon, "18:00", "[1,2]") + "]")
	off := func(lines string) string { return `[{"plan":1,"off":true,"lines":` + lines + `}]` }
	for name, answer := range map[string]string{
		"an empty list": "[]", "no list": "", "off with no line": off("[]"), "off with a line that is not there": off("[99]"),
		"a quoted flag":                   `[{"plan":1,"off":"true","lines":[1]}]`,
		"off for a plan that is not open": `[{"plan":7,"off":true,"lines":[1]}]`,
	} {
		if got := env.write(answer); !slices.Equal(planWhats(got), []string{"game night"}) {
			t.Fatalf("%s: plans = %v", name, planWhats(got))
		}
	}

	// Moved by its number and listed again without one, in either order: one plan.
	moved := planEntry(1, "game night", later, "18:00", "[1]")
	again := planEntry(0, "game night", later, "18:00", "[1,2]")
	for _, answer := range []string{moved + "," + again, again + "," + moved} {
		if got := env.write("[" + answer + "]"); len(got) != 1 || got[0].Date != later {
			t.Fatalf("a moved plan listed twice: %+v", got)
		}
	}
	if got := env.write("[" + again + "," + again + "," + planEntry(0, "picnic", soon, "", "[1,2]") + "," +
		planEntry(0, "Picnic", soon, "", "[1,2]") + "]"); len(got) != 2 {
		t.Fatalf("a new plan listed twice: %v", planWhats(got))
	}

	got := env.write(off("[1]"))
	if len(got) != 1 {
		t.Fatalf("a called-off plan stayed: %v", planWhats(got))
	}

	// A note of an earlier run, or the bot's own line, is not somebody calling it off.
	check := dayPlanCheck{j: &dayJob{}, r: dayRequest{lines: []dayLine{{note: true}, {own: true}, {}}}}
	for lines, want := range map[int]bool{1: false, 2: false, 3: true} {
		if got := check.calledOff([]int{lines}); got != want {
			t.Errorf("calledOff(line %d) = %v", lines, got)
		}
	}
}

// An answer that can never work, a definite refusal of the request, settles a day; an outage never does.
func TestDayDefiniteRefusalSettles(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		settles bool
	}{
		{name: "400", err: &claude.HTTPError{Status: 400, Type: "invalid_request_error"}, settles: true},
		{name: "an empty balance", err: &claude.HTTPError{Status: 400, Type: "invalid_request_error", Message: "Your credit balance is too low to access the Anthropic API."}},
		{name: "413", err: &gemini.HTTPError{Status: 413}, settles: true},
		{name: "a model that is gone", err: &claude.HTTPError{Status: 404, Type: "not_found_error"}},
		{name: "a rejected key", err: &gemini.HTTPError{Status: 400, Reason: "API_KEY_INVALID"}},
		{name: "rate limited", err: &featherless.HTTPError{Status: 429}},
		{name: "a timeout", err: &claude.HTTPError{Status: 408}},
		{name: "overloaded", err: &claude.HTTPError{Status: 529}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newChatDaysEnv(t)
			env.say(uniqueLinkOwnerID(), "Alice", "hello", env.at(2, 12))
			env.chatter(12, uniqueLinkOwnerID(), env.at(1, 12))
			hook := mreqLogCapture(t)
			for range chatDaysMaxTries + 1 {
				env.provider.script(chatAnswerErr(tc.err))
			}
			for range chatDaysMaxTries + 1 {
				env.run(chatDaysClose, env.date(1))
				env.mr.FastForward(chatDaysSlowWait + time.Second)
			}
			settled := slices.Contains(env.kinds(), "day "+env.date(1))
			if settled != tc.settles {
				t.Errorf("settled = %v after %d calls", settled, len(env.provider.calls()))
			}
			// The operator is told once, at the sixth failed try.
			warned := 0
			for _, e := range hook.AllEntries() {
				if e.Level == log.WarnLevel && strings.Contains(e.Message, "keeps failing") {
					warned++
					if e.Data["chat_id"] != env.chatID || strings.Contains(e.Message, "hello") {
						t.Errorf("warning = %q %v", e.Message, e.Data)
					}
				}
			}
			if warned != 1 {
				t.Errorf("warnings = %d, want 1", warned)
			}
		})
	}
}

// A Featherless writer has a small context: a long day reaches it in calls of at most 24,000 characters of
// lines.
func TestDayFeatherlessCalls(t *testing.T) {
	env := newChatDaysEnv(t)
	ctx := context.Background()
	chatSwap(t, &config.AppConfig.AnthropicAPIKey, "")
	for _, err := range []error{
		chatconv.SetProvider(ctx, env.chatID, chatconv.ProviderFeatherless, 1),
		chatconv.SetDays(ctx, env.chatID, true, chatconv.ProviderFeatherless, 1),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for range 100 { // 40,000 runes of text
		env.say(uniqueLinkOwnerID(), "Alice", strings.Repeat("ж", 400), env.at(1, 12))
	}
	env.run(chatDaysClose, env.date(1))
	calls := env.provider.calls()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	for _, req := range calls {
		if n := strings.Count(req.User, "ж"); n > 24000 {
			t.Errorf("a call holds %d characters of lines", n)
		}
	}
}

// A quiet day opens to why it holds nothing, not to what reads as a deletion.
func TestSettingsDaysQuietDay(t *testing.T) {
	env := newSettingsDaysEnv(t, true)
	env.daysOn(chatconv.ProviderAnthropic)
	quiet := env.day(env.chat.Id, models.ChatDayDay, "2026-12-26", 1)
	emptied := env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1)
	if err := db.DB.Model(&models.ChatDay{}).Where("id = ?", emptied).Update("messages", 40).Error; err != nil {
		t.Fatal(err)
	}
	m := env.open(env.owner)
	env.tapKey(m, "settings_btn_days_show")
	m.press("a", settingsDaysActOpenDay, "r", strconv.FormatInt(quiet, 10), "v", "1")
	env.has(m, "settings_days_quiet")
	m.press("a", settingsDaysActOpenDay, "r", strconv.FormatInt(emptied, 10), "v", "1")
	env.has(m, "settings_days_no_points")
}

// Days older than the 2,000 newest points are found by the date a question names.
func TestDaysNamedBehindTheNewest(t *testing.T) {
	env := newChatDaysEnv(t)
	seed := func(kind string, date string, points int) {
		row := models.ChatDay{ChatID: env.chatID, Kind: kind, Day: date, Days: 1, Messages: 40, LastLogID: 1}
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		rows := make([]models.ChatDayPoint, points)
		for i := range rows {
			rows[i] = models.ChatDayPoint{ChatID: env.chatID, DayID: row.ID, Pos: i, Text: "point of " + date}
		}
		if err := db.DB.CreateInBatches(rows, 100).Error; err != nil {
			t.Fatal(err)
		}
	}
	for back := 8; back < 180; back++ { // 2,064 newer points
		seed(models.ChatDayDay, env.date(back), 12)
	}
	old, month := env.date(400), env.date(500)[:7]+"-01"
	seed(models.ChatDayDay, old, 2)
	seed(models.ChatDayMonth, month, 3)
	on := func(date, layout string) string {
		d, err := time.Parse(chatDaysDateShape, date)
		if err != nil {
			t.Fatal(err)
		}
		return d.Format(layout)
	}
	for ask, want := range map[string]string{
		"what happened on " + on(old, "2 January 2006") + "?": old,
		"and in " + on(month, "January 2006") + "?":           month,
	} {
		got := daysOlder(env, chatconv.ProviderAnthropic, ask)
		if len(got) != 1 || got[0].Missing || got[0].Date.Format(chatDaysDateShape) != want || len(got[0].Points) == 0 {
			t.Errorf("%q found %v", ask, daysDatesOf(got))
		}
	}
	// A named day that is not stored is missing, however far back.
	gone := env.date(401)
	got := daysOlder(env, chatconv.ProviderAnthropic, "and "+on(gone, "2 January 2006")+"?")
	if len(got) != 1 || !got[0].Missing {
		t.Errorf("a day with no row: %+v", got)
	}
}
