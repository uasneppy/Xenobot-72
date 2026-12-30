//go:build testtools

package modules

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	logrustest "github.com/sirupsen/logrus/hooks/test"
	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/groupplan"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
)

// What no log line of the daily memory may hold: names, what members wrote, what was written from it, and the
// error texts of the provider, Telegram and the database.
const (
	daysSecretName     = "Zzname"
	daysSecretMessage  = "zzmessage"
	daysSecretPoint    = "zzpoint"
	daysSecretMood     = "zzmood"
	daysSecretPlan     = "zzplan"
	daysSecretProvider = "zzprovider"
	daysSecretTelegram = "zztelegram"
	daysSecretDB       = "zzdatabase"
)

// daysFailDB makes every query, create or update of one table fail until the returned func is called, with an
// error that carries a secret.
func daysFailDB(t *testing.T, operation, table string) (mend func()) {
	t.Helper()
	const name = "daysFailDB"
	fail := func(tx *gorm.DB) {
		if tx.Statement.Table == table {
			_ = tx.AddError(errors.New(daysSecretDB))
		}
	}
	var err error
	switch operation {
	case "query":
		err = db.DB.Callback().Query().Before("gorm:query").Register(name, fail)
		mend = func() { _ = db.DB.Callback().Query().Remove(name) }
	case "create":
		err = db.DB.Callback().Create().Before("gorm:create").Register(name, fail)
		mend = func() { _ = db.DB.Callback().Create().Remove(name) }
	case "update":
		err = db.DB.Callback().Update().Before("gorm:update").Register(name, fail)
		mend = func() { _ = db.DB.Callback().Update().Remove(name) }
	default:
		t.Fatalf("no operation %q", operation)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mend)
	return mend
}

// daysLogged asserts that a line starting with prefix names the chat and that no captured line holds a secret.
func daysLogged(t *testing.T, hook *logrustest.Hook, chatID int64, prefix string) {
	t.Helper()
	lines := mreqLogLines(hook)
	id := strconv.FormatInt(chatID, 10)
	if !slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, prefix) && strings.Contains(l, id) }) {
		t.Errorf("no line %q naming the chat in %q", prefix, lines)
	}
	for _, line := range lines {
		for _, secret := range []string{
			daysSecretName, daysSecretMessage, daysSecretPoint, daysSecretMood, daysSecretPlan,
			daysSecretProvider, daysSecretTelegram, daysSecretDB,
		} {
			if strings.Contains(strings.ToLower(line), strings.ToLower(secret)) {
				t.Errorf("a log line holds %q: %s", secret, line)
			}
		}
	}
	hook.Reset()
}

// TestDaysLogsCarryIDsOnly drives each failure of the daily memory once.
func TestDaysLogsCarryIDsOnly(t *testing.T) {
	const unusable = daysSecretProvider + " is not JSON"
	providerDown := chatAnswerErr(errors.New(daysSecretProvider))

	t.Run("writing, plan lines and replies", func(t *testing.T) {
		env := newPlanLines(t)
		ctx := context.Background()
		hook := mreqLogCapture(t)
		member := uniqueLinkOwnerID()
		talk := func() {
			env.mr.FlushAll()
			env.say(member, daysSecretName, daysSecretMessage+" older", env.at(2, 10))
			for range 12 {
				env.say(member, daysSecretName, daysSecretMessage, env.at(1, 10))
				env.say(member, daysSecretName, daysSecretMessage, env.at(0, 10))
			}
		}
		good := chatAnswerText(`{"points":[{"text":"` + daysSecretPoint + ` happened","people":[],"lines":[1],"own":false,"fit":true}],` +
			`"mood":"` + daysSecretMood + `"}`)

		for _, run := range []struct{ kind, date string }{{chatDaysNotes, env.today}, {chatDaysClose, env.date(1)}} {
			talk()
			env.provider.script(providerDown)
			env.run(run.kind, run.date)
			daysLogged(t, hook, env.chatID, "[Chat] a day could not be written")

			talk()
			env.provider.script(chatAnswerText(unusable))
			env.run(run.kind, run.date)
			daysLogged(t, hook, env.chatID, "[Chat] a day's answer was refused or could not be read")

			talk()
			env.provider.script(good)
			mend := daysFailDB(t, "create", "chat_days")
			env.run(run.kind, run.date)
			mend()
			daysLogged(t, hook, env.chatID, "[Chat] a daily memory could not be written")
		}

		// A month of more notes than it may hold points, so that it is asked about.
		env.mr.FlushAll()
		old, err := time.Parse(chatDaysDateShape, env.date(150))
		if err != nil {
			t.Fatal(err)
		}
		for _, day := range []int{1, 9} {
			points := monthFillers(day, 9)
			for i := range points {
				points[i].Text = daysSecretPoint + " " + points[i].Text
			}
			env.chatDaysEnv.seed(time.Date(old.Year(), old.Month(), day, 0, 0, 0, 0, time.UTC).Format(chatDaysDateShape), points...)
		}
		hook.Reset()
		var few, enough []string
		few = []string{monthPoint(daysSecretPoint+" alone", 1)}
		for i := range chatDaysMonthLeast {
			enough = append(enough, monthPoint(daysSecretPoint+" kept "+strconv.Itoa(i), i+1))
		}
		for _, c := range []struct {
			answer func(context.Context, chatRequest) (chatAnswer, error)
			line   string
			write  bool
		}{
			{providerDown, "[Chat] a day could not be written", false},
			{chatAnswerText(unusable), "[Chat] a day's answer was refused or could not be read", false},
			{chatAnswerText(`{"points":[` + strings.Join(few, ",") + `]}`), "[Chat] a month's answer held too few usable points", false},
			{chatAnswerText(`{"points":[` + strings.Join(enough, ",") + `]}`), "[Chat] a month of the daily memory could not be written", true},
		} {
			env.mr.FlushAll()
			env.provider.script(c.answer)
			mend := func() {}
			if c.write {
				mend = daysFailDB(t, "create", "chat_days")
			}
			env.run(chatDaysMonth, env.today)
			mend()
			daysLogged(t, hook, env.chatID, c.line)
		}

		// A plan line Telegram refuses.
		env.seed()
		plans := env.open()
		plans[0].What = daysSecretPlan
		if err := groupplan.Sync(ctx, env.chatID, plans); err != nil {
			t.Fatal(err)
		}
		env.wrap.mu.Lock()
		env.wrap.err = &gotgbot.TelegramError{Code: 400, Description: daysSecretTelegram}
		env.wrap.mu.Unlock()
		env.provider.script(chatAnswerText("<reply>The " + daysSecretPlan + " is coming.</reply>"))
		env.cycle()
		daysLogged(t, hook, env.chatID, "[Plan] the send failed")

		// The days cannot be read for a reply.
		mend := daysFailDB(t, "query", "chat_days")
		env.deliver(env.mention(env.member(daysSecretName), daysSecretMessage))
		mend()
		daysLogged(t, hook, env.chatID, "[Chat] the daily memory could not be read for a reply")
	})

	t.Run("a morning point that cannot be given back", func(t *testing.T) {
		env := newShowsUpDayEnv(t)
		env.ritualMemory()
		env.day(1, daysSecretMood, daymem.Point{Text: daysSecretPoint, Fit: true})
		hook := mreqLogCapture(t)
		env.client.mu.Lock()
		env.client.errors["sendMessage"] = &gotgbot.TelegramError{Method: "sendMessage", Code: 429, Description: daysSecretTelegram}
		env.client.mu.Unlock()
		var mend func()
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
			// Only the give-back updates a point after this.
			mend = daysFailDB(t, "update", "chat_day_points")
			return chatAnswer{Text: "<reply>" + daysSecretPoint + "</reply>"}, nil
		})
		env.cycle()
		if mend == nil {
			t.Fatal("no morning line was asked for")
		}
		mend()
		daysLogged(t, hook, env.chatID, "[Chat] the point of an unsent morning line could not be given back")
	})

	t.Run("deletes on the Days page", func(t *testing.T) {
		env := newSettingsDaysEnv(t, true)
		env.day(env.chat.Id, models.ChatDayDay, "2026-12-27", 1, daysSecretPoint)
		hook := mreqLogCapture(t)
		mreqSwap(t, &settingsDaysDeletePoint, func(context.Context, int64, int64) (bool, error) {
			return false, errors.New(daysSecretDB)
		})
		mreqSwap(t, &chatDaysWipeStored, func(context.Context, int64, []string, int64) error {
			return errors.New(daysSecretDB)
		})
		env.daysOn("anthropic")
		m := env.open(env.owner)
		m.press("a", settingsDaysActPoint, "r", env.pointID(daysSecretPoint))
		daysLogged(t, hook, env.chat.Id, "[Settings] deleting a point of chat")

		m.press("a", settingsDaysActWipe)
		_, keyboard := m.last()
		yes, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == settingsDaysActWipeYes })
		if !ok {
			t.Fatalf("no Yes: %+v", keyboard)
		}
		m.tap(yes)
		daysLogged(t, hook, env.chat.Id, "[Settings] deleting the daily memory of chat")
	})
}

// TestDaysRequestsAreMinimal: what the real adapters send for every call of the daily memory holds no user,
// chat or message ID, no username and no key.
func TestDaysRequestsAreMinimal(t *testing.T) {
	standIn := &longMemoryStandIn{}
	server := httptest.NewServer(http.HandlerFunc(standIn.handler))
	t.Cleanup(server.Close)
	ctx := context.Background()

	for _, provider := range []string{chatconv.ProviderAnthropic, chatconv.ProviderGoogle, chatconv.ProviderFeatherless} {
		t.Run(provider, func(t *testing.T) {
			env := newPlanLines(t)
			// The other keys are taken away, so that this provider also writes the memory.
			switch provider {
			case chatconv.ProviderGoogle:
				withChatProviders(t, true, false, true)
			case chatconv.ProviderFeatherless:
				withChatProviders(t, true, false, false)
				withChatFeatherless(t, "chat-test-featherless-value", "Qwen/Qwen3-32B")
			}
			if err := chatconv.SetProvider(ctx, env.chatID, provider, 1); err != nil {
				t.Fatal(err)
			}
			if err := chatconv.SetDays(ctx, env.chatID, true, provider, 1); err != nil {
				t.Fatal(err)
			}
			chatSwap(t, &chatProviderOf, chatProviderFor)
			chatSwap(t, &chatAnthropicEndpoint, server.URL)
			chatSwap(t, &chatGeminiEndpoint, server.URL)
			chatSwap(t, &chatFeatherlessEndpoint, server.URL)
			chatSwap(t, &chatProviderHTTP, server.Client())
			chatSwap(t, &config.AppConfig.ChatGeminiModel, "gemini-4-hydrogen")
			chatSwap(t, &config.AppConfig.ChatAnthropicModel, "claude-haiku-5-5")
			for _, set := range []func(context.Context, int64, bool, int64) error{
				presence.SetRitualMorning, presence.SetRitualMemory,
			} {
				if err := set(ctx, env.chatID, true, 1); err != nil {
					t.Fatal(err)
				}
			}
			if err := chats.EnsureChatInDb(env.chatID, "Facility 7"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				db.DB.Where("chat_id = ?", env.chatID).Delete(&models.Chat{})
				cache.DeleteCache(cache.CacheKey("chat", env.chatID))
			})

			alice, bob := env.member("Alice"), env.member("Bob")
			alice.Username, bob.Username = "alice_handle_days", "bob_handle_days"
			for _, u := range []*gotgbot.User{alice, bob} {
				if err := user.EnsureUserInDb(u.Id, u.Username, u.FirstName); err != nil {
					t.Fatal(err)
				}
			}
			env.msg, env.nextMsg = 771000, 882000
			const older, yesterday, today = "an old hello", "the bunker tour", "a morning hello"
			env.say(alice.Id, "Alice", older, env.at(2, 10))
			for _, line := range []struct {
				back int
				text string
			}{{1, yesterday}, {0, today}} {
				for range 6 {
					env.say(alice.Id, "Alice", line.text, env.at(line.back, 10))
					env.say(bob.Id, "Bob", line.text, env.at(line.back, 11))
				}
			}
			cfg := config.AppConfig
			forbidden := []string{
				strconv.FormatInt(alice.Id, 10), strconv.FormatInt(bob.Id, 10), strconv.FormatInt(env.chatID, 10),
				"alice_handle_days", "bob_handle_days", "@" + env.bot.Username, "771", "882",
				cfg.AnthropicAPIKey, cfg.GeminiAPIKey, cfg.FeatherlessAPIKey,
			}

			// asked runs one call of the daily memory and checks every body it sent; wants says it was that call.
			asked := func(what, reply string, run func(), wants ...string) {
				t.Helper()
				hook := mreqLogCapture(t)
				standIn.mu.Lock()
				standIn.reply, standIn.bodies = reply, nil
				standIn.mu.Unlock()
				run()
				standIn.mu.Lock()
				bodies := slices.Clone(standIn.bodies)
				standIn.mu.Unlock()
				if !slices.ContainsFunc(bodies, func(body string) bool {
					return !slices.ContainsFunc(wants, func(want string) bool { return !strings.Contains(body, want) })
				}) {
					t.Fatalf("%s: no body holds %q: %q %q", what, wants, mreqLogLines(hook), bodies)
				}
				for _, body := range bodies {
					for _, bad := range forbidden {
						if bad != "" && bad != "@" && strings.Contains(body, bad) {
							t.Errorf("%s: the body holds %q: %s", what, bad, body)
						}
					}
				}
			}
			point := `{"points":[{"text":"Alice led the bunker tour","people":[1],"lines":[1],"own":false,"fit":true}],"mood":"calm"}`
			asked("notes", point, func() { env.run(chatDaysNotes, env.today) }, "The day is still running", today)
			env.mr.Del(chatDaysKey(env.chatID, "run"))
			// The notes closed yesterday on the way; the close is asked for again on a clean store.
			if err := daymem.DeleteChat(ctx, env.chatID); err != nil {
				t.Fatal(err)
			}
			env.mr.Del(chatDaysKey(env.chatID, "done:"+env.date(1)))
			asked("close", point, func() { env.run(chatDaysClose, env.date(1)) }, "The day is over", yesterday)

			old, err := time.Parse(chatDaysDateShape, env.date(150))
			if err != nil {
				t.Fatal(err)
			}
			for _, day := range []int{1, 9} {
				points := monthFillers(day, 9)
				for i := range points {
					points[i].About, points[i].Sources = []int64{alice.Id}, []int64{bob.Id}
					points[i].Messages = []int64{771001}
				}
				env.chatDaysEnv.seed(time.Date(old.Year(), old.Month(), day, 0, 0, 0, 0, time.UTC).Format(chatDaysDateShape), points...)
			}
			asked("month", point, func() { env.run(chatDaysMonth, env.today) }, "one month's daily memories", "bicycle")

			env.seed()
			plans := env.open()
			plans[0].Sources, plans[0].Messages = []int64{alice.Id, bob.Id}, []int64{771001}
			if err := groupplan.Sync(ctx, env.chatID, plans); err != nil {
				t.Fatal(err)
			}
			asked("plan line", "<reply>Game night is coming.</reply>", func() { env.cycle() }, "game night")

			// The morning after the closed day.
			morning := showsUpRitualMorningAt(t, env.chatID, "Europe/Kyiv", env.chatDaysEnv.now.Year(), env.chatDaysEnv.now.Month(),
				env.chatDaysEnv.now.Day(), 2*time.Minute)
			chatSwap(t, &showsUpNow, func() time.Time { return morning })
			showsUpRitualMu.Lock()
			cursor, queued := showsUpRitualCursor, showsUpRitualQueued
			showsUpRitualCursor, showsUpRitualQueued = presence.RitualCursorStart, map[string]struct{}{}
			showsUpRitualMu.Unlock()
			t.Cleanup(func() {
				showsUpRitualMu.Lock()
				showsUpRitualCursor, showsUpRitualQueued = cursor, queued
				showsUpRitualMu.Unlock()
			})
			showsUpNoteSeen(ctx, env.rc, env.chatID)
			asked("morning line", "<reply>Good morning.</reply>", func() {
				runShowsUpRitualCycle(chatContext(), env.bot)
				chatJobs.wait()
			}, "led the bunker tour")

			question := env.mention(alice, "what happened yesterday?")
			question.Date = env.chatDaysEnv.now.Unix()
			asked("reply", "<reply>The bunker.</reply>", func() { env.deliver(question) }, "Your memory of this group")
		})
	}
}
