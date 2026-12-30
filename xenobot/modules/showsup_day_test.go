//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// showsUpDayEnv is the ritual env with Daily memory on and its clock on the real today, so that the bot's own
// lines, which live two real days, can be seeded around it.
type showsUpDayEnv struct {
	*showsUpRitualEnv
	loc *time.Location
}

func newShowsUpDayEnv(t *testing.T) *showsUpDayEnv {
	t.Helper()
	env := &showsUpDayEnv{showsUpRitualEnv: newShowsUpRitualEnv(t)}
	ownDaysOn(t, env.chatID)
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	env.loc = loc
	env.morning(0)
	ctx := context.Background()
	t.Cleanup(func() {
		_ = daymem.DeleteChat(ctx, env.chatID)
		_ = db.DB.Where("chat_id = ?", env.chatID).Delete(&models.ChatMemoryOptOut{}).Error
	})
	return env
}

// morning moves the clock into the window days after today and notes a member's message.
func (e *showsUpDayEnv) morning(days int) {
	today := time.Now().In(e.loc).AddDate(0, 0, days)
	e.at(showsUpRitualMorningAt(e.t, e.chatID, "Europe/Kyiv", today.Year(), today.Month(), today.Day(), 2*time.Minute))
	e.heard()
}

func (e *showsUpDayEnv) date(back int) string {
	return dayShift(dayDateOf(e.clock(), e.loc), -back)
}

// day stores a closed day.
func (e *showsUpDayEnv) day(back int, mood string, points ...daymem.Point) {
	e.t.Helper()
	ctx := context.Background()
	basis, err := daymem.BasisOf(ctx, e.chatID, e.date(back))
	if err != nil {
		e.t.Fatal(err)
	}
	if _, ok, err := daymem.Close(ctx, e.chatID, e.date(back), basis, basis.Covered+10, 20, mood, points); err != nil || !ok {
		e.t.Fatalf("Close: %v, %v", ok, err)
	}
}

func (e *showsUpDayEnv) ritualMemory() {
	e.t.Helper()
	if err := presence.SetRitualMemory(context.Background(), e.chatID, true, 1); err != nil {
		e.t.Fatalf("SetRitualMemory: %v", err)
	}
}

// asked is the user text of the last provider call.
func (e *showsUpDayEnv) asked() string {
	e.t.Helper()
	calls := e.provider.calls()
	if len(calls) == 0 {
		e.t.Fatal("no provider call")
	}
	return calls[len(calls)-1].User
}

func (e *showsUpDayEnv) offered(text string) bool {
	e.t.Helper()
	days, err := daymem.Recent(context.Background(), e.chatID, "2000-01-01")
	if err != nil {
		e.t.Fatal(err)
	}
	for _, d := range days {
		for _, p := range d.Points {
			if p.Text == text {
				return p.Offered
			}
		}
	}
	e.t.Fatalf("no point %q", text)
	return false
}

func TestRitualDayPoint(t *testing.T) {
	t.Run("used once over two mornings, with what the bot already said", func(t *testing.T) {
		env := newShowsUpDayEnv(t)
		env.ritualMemory()
		env.day(2, "", daymem.Point{Text: "Olena is repainting the kitchen", Fit: true})
		env.day(1, "", daymem.Point{Text: "Two members quarrelled"})
		chatKeepOwnWord(context.Background(), env.rc, env.chatID, chatOwnWord{
			MessageID: 41, At: time.Now().Unix(), Text: "How did the <reply>kitchen</reply> go?",
		})
		// Said before yesterday 04:00: not repeated to the writer.
		chatKeepOwnWord(context.Background(), env.rc, env.chatID, chatOwnWord{
			MessageID: 40, At: time.Now().Add(-47 * time.Hour).Unix(), Text: "An old remark",
		})
		env.cycle()
		user := env.asked()
		noted, err := time.Parse(time.DateOnly, env.date(2))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"Olena is repainting the kitchen", "do not ask or say this again", "kitchen", "write the plain line",
			"noted on " + noted.Format("Monday, 2 January 2006"),
		} {
			if !strings.Contains(user, want) {
				t.Errorf("the morning request lacks %q:\n%s", want, user)
			}
		}
		if strings.Contains(user, "quarrelled") || strings.Contains(user, "An old remark") || strings.Contains(user, "<reply>kitchen") {
			t.Errorf("the request holds what it must not:\n%s", user)
		}
		if !env.offered("Olena is repainting the kitchen") {
			t.Fatal("a point of a sent line is not marked offered")
		}
		env.morning(1)
		env.cycle()
		if got := env.asked(); len(env.provider.calls()) != 2 || strings.Contains(got, "repainting the kitchen\n") ||
			strings.Contains(got, "[One thing") {
			t.Fatalf("the second morning was offered a point:\n%s", got)
		}
	})

	t.Run("a point of somebody forgotten, opted out or taken back is passed over", func(t *testing.T) {
		env := newShowsUpDayEnv(t)
		env.ritualMemory()
		forgotten, opted := uniqueLinkOwnerID(), uniqueLinkOwnerID()
		env.day(2, "",
			daymem.Point{Text: "The garden is planted", Fit: true},
			daymem.Point{Text: "Ira has a new bike", Fit: true, Messages: []int64{77}})
		env.day(1, "",
			daymem.Point{Text: "Oleh moved house", Fit: true, About: []int64{opted}},
			daymem.Point{Text: "Nina passed the exam", Fit: true, Sources: []int64{forgotten}})
		ctx := context.Background()
		if err := daymem.SetOptOut(ctx, env.chatID, opted, true); err != nil {
			t.Fatal(err)
		}
		if err := env.rc.ZAdd(ctx, chatForgotSetKey(env.chatID), redis.Z{Score: float64(time.Now().Unix()), Member: forgotten}).Err(); err != nil {
			t.Fatal(err)
		}
		if err := env.rc.Set(ctx, chatAIForgetKey(env.chatID, 77), "1", time.Hour).Err(); err != nil {
			t.Fatal(err)
		}
		// Three are passed over; the fourth waits for the next morning.
		env.cycle()
		if user := env.asked(); strings.Contains(user, "Nina") || strings.Contains(user, "Oleh") || strings.Contains(user, "Ira") {
			t.Fatalf("a removed point reached the writer:\n%s", user)
		}
		env.morning(1)
		env.cycle()
		if user := env.asked(); !strings.Contains(user, "The garden is planted") {
			t.Fatalf("the point that stands was not offered:\n%s", user)
		}
	})

	t.Run("none while messages delete themselves, without the switch or from older days", func(t *testing.T) {
		env := newShowsUpDayEnv(t)
		env.day(4, "", daymem.Point{Text: "Long ago", Fit: true})
		env.day(1, "", daymem.Point{Text: "Fresh news", Fit: true})
		env.cycle()
		if user := env.asked(); strings.Contains(user, "Fresh news") || env.offered("Fresh news") {
			t.Fatalf("a point without the switch:\n%s", user)
		}
		env.ritualMemory()
		deletionSetRule(t, env.chatID, deletion.KindMemberSelfDestruct, 3600)
		env.morning(1)
		env.cycle()
		if user := env.asked(); strings.Contains(user, "Fresh news") || env.offered("Fresh news") {
			t.Fatalf("a point while messages delete themselves:\n%s", user)
		}
	})

	t.Run("removed during the call: nothing is sent and the next try is plain", func(t *testing.T) {
		env := newShowsUpDayEnv(t)
		env.ritualMemory()
		env.day(1, "", daymem.Point{Text: "Max sold the car", Fit: true, About: []int64{5}})
		env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
			_, err := daymem.DeleteMember(ctx, env.chatID, 5)
			return chatAnswer{Text: "Morning. Did the car sell, Max?"}, err
		})
		env.cycle()
		if lines := env.lines(); len(lines) != 0 {
			t.Fatalf("a line about a removed point was sent: %+v", lines)
		}
		env.cycle()
		if lines := env.lines(); len(lines) != 1 || strings.Contains(env.asked(), "Max sold") {
			t.Fatalf("lines = %+v, want the plain one after the removal", lines)
		}
	})

	t.Run("a rate-limited send offers it again", func(t *testing.T) {
		env := newShowsUpDayEnv(t)
		env.ritualMemory()
		env.day(1, "", daymem.Point{Text: "The choir sings on Friday", Fit: true})
		env.client.mu.Lock()
		env.client.errors["sendMessage"] = &gotgbot.TelegramError{Method: "sendMessage", Code: 429, Description: "Too Many Requests: retry after 1"}
		env.client.mu.Unlock()
		env.cycle()
		if env.offered("The choir sings on Friday") {
			t.Fatal("the point of an unsent line stayed offered")
		}
		env.client.mu.Lock()
		delete(env.client.errors, "sendMessage")
		env.client.mu.Unlock()
		env.at(env.clock().Add(time.Minute))
		env.cycle()
		if user := env.asked(); !strings.Contains(user, "The choir sings on Friday") || !env.offered("The choir sings on Friday") {
			t.Fatalf("the point was not offered again:\n%s", user)
		}
	})
}

func TestRitualMood(t *testing.T) {
	env := newShowsUpDayEnv(t)
	env.ritualMemory()
	if err := presence.SetRitualNight(context.Background(), env.chatID, true, 1); err != nil {
		t.Fatal(err)
	}
	env.day(2, "gloomy and tired", daymem.Point{Text: "Rain all day", Fit: true})
	env.day(1, "silly by midnight", daymem.Point{Text: "A fit point", Fit: true})
	night := env.clock().Add(13 * time.Hour)
	env.at(night)
	env.heard()
	env.cycle()
	user := env.asked()
	if !strings.Contains(user, "silly by midnight") || strings.Contains(user, "gloomy") {
		t.Errorf("the night line needs the last day's mood alone:\n%s", user)
	}
	if strings.Contains(user, "A fit point") || env.offered("A fit point") {
		t.Errorf("the night line got a point:\n%s", user)
	}
}

func TestRitualUnchanged(t *testing.T) {
	env := newShowsUpDayEnv(t)
	env.ritualMemory()
	// A quiet day, a day too old for its mood and nothing to offer.
	env.day(4, "stormy", daymem.Point{Text: "Old and unfit"})
	env.day(1, "")
	chatKeepOwnWord(context.Background(), env.rc, env.chatID, chatOwnWord{MessageID: 41, At: time.Now().Unix(), Text: "Said before"})
	env.cycle()
	code, language := chatLanguageName(context.Background(), env.chatID)
	want := chatprompt.RitualUser(chatprompt.RitualMorning) + "\n\n" +
		chatprompt.ReplyLanguageReminder(chatprompt.ReplyLanguageName(code, language))
	if got := env.asked(); got != want {
		t.Fatalf("the request differs from today's:\n%q\nwant\n%q", got, want)
	}
}
