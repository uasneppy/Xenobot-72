//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// birthdayGreetingEnv is the conversation env with Birthdays on, a settable Shows Up clock in the group's zone, free
// Staff Group and lockdown answers, and a fresh birthday cursor and queued set. Its clock starts one minute inside the
// group's greeting window on 2 December 2026.
type birthdayGreetingEnv struct {
	*chatEnv
	mu  sync.Mutex
	now time.Time
}

func newBirthdayGreetingEnv(t *testing.T) *birthdayGreetingEnv {
	t.Helper()
	base := newChatEnv(t)
	env := &birthdayGreetingEnv{chatEnv: base}
	env.now = birthdayGreetingSlot(t, base.chatID, 2026, time.December, 2, time.Minute)
	chatSwap(t, &showsUpNow, env.clock)
	mreqSwap(t, &chatTimezoneLookup, func(context.Context, int64) (string, error) { return "Europe/Kyiv", nil })
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })
	chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, nil })
	showsUpRitualMu.Lock()
	cursor, queued := showsUpBirthdayCursor, showsUpRitualQueued
	showsUpBirthdayCursor, showsUpRitualQueued = presence.RitualCursorStart, map[string]struct{}{}
	showsUpRitualMu.Unlock()
	t.Cleanup(func() {
		showsUpRitualMu.Lock()
		showsUpBirthdayCursor, showsUpRitualQueued = cursor, queued
		showsUpRitualMu.Unlock()
	})
	if err := presence.SetBirthdaysEnabled(context.Background(), base.chatID, true, 1); err != nil {
		t.Fatalf("SetBirthdaysEnabled: %v", err)
	}
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", base.chatID).Delete(&models.ChatMemberBirthday{})
		db.DB.Where("chat_id = ?", base.chatID).Delete(&models.ChatPresence{})
		cache.DeleteCache(presence.CacheKey(base.chatID))
	})
	return env
}

// birthdayGreetingSlot is the group's greeting slot (the default hour plus the chat's offset) on the given local day in
// Kyiv, plus after.
func birthdayGreetingSlot(t *testing.T, chatID int64, year int, month time.Month, day int, after time.Duration) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(year, month, day, presence.DefaultBirthdayHour, showsUpRitualOffset(chatID), 0, 0, loc).Add(after)
}

func (e *birthdayGreetingEnv) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *birthdayGreetingEnv) at(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = now
}

// celebrant stores a birthday for a fresh member of the group on the month and day and makes their live record a member.
func (e *birthdayGreetingEnv) celebrant(month, day int) int64 {
	e.t.Helper()
	id := uniqueLinkOwnerID()
	memberReqCleanup(e.t, nil, []int64{id})
	if err := birthdays.Set(context.Background(), e.chatID, id, month, day); err != nil {
		e.t.Fatalf("birthdays.Set: %v", err)
	}
	e.savedAt(id, e.clock().Add(-24*time.Hour).Unix())
	e.fake.setStatus(id, "member")
	return id
}

// savedAt makes a member's birthday read as saved at the unix time, so a forget marker can fall before or after it.
func (e *birthdayGreetingEnv) savedAt(id, at int64) {
	e.t.Helper()
	if err := db.DB.Model(&models.ChatMemberBirthday{}).Where("chat_id = ? AND user_id = ?", e.chatID, id).Update("set_unix", at).Error; err != nil {
		e.t.Fatalf("set_unix: %v", err)
	}
}

// tick runs one tick of the Shows Up loop and waits for the jobs it handed to the lane.
func (e *birthdayGreetingEnv) tick() {
	e.t.Helper()
	showsUpTickOnce(chatContext(), e.bot)
	chatJobs.wait()
}

// greetings is the quiet messages sent to the group: plain sends with no reply target.
func (e *birthdayGreetingEnv) greetings() []map[string]any {
	var out []map[string]any
	for _, call := range e.client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == fmt.Sprint(e.chatID) && call.Params["reply_parameters"] == nil {
			out = append(out, call.Params)
		}
	}
	return out
}

// dayClaimKey is the Redis day claim of the env's local day.
func (e *birthdayGreetingEnv) dayClaimKey() string {
	return showsUpRitualClaimKey(e.chatID, chatCommunityBirthday, e.clock().In(chatClockOf(e.chatID)).Format("20060102"))
}

// year is the last greeted year stored for a member.
func (e *birthdayGreetingEnv) year(id int64) int {
	e.t.Helper()
	row, found, err := birthdays.Get(context.Background(), e.chatID, id)
	if err != nil || !found {
		e.t.Fatalf("birthdays.Get(%d): found %v, err %v", id, found, err)
	}
	return row.LastGreetedYear
}

// job is the greeting job of the env's local day, as the cycle would hand it.
func (e *birthdayGreetingEnv) job() chatRitualTask {
	return chatRitualTask{
		bot: e.bot, chatID: e.chatID, kind: chatCommunityBirthday,
		day:          e.clock().In(chatClockOf(e.chatID)).Format("20060102"),
		birthdayHour: presence.DefaultBirthdayHour,
	}
}

// sendError makes every sendMessage of the env's bot fail with err; nil clears it.
func (e *birthdayGreetingEnv) sendError(err error) {
	e.client.mu.Lock()
	defer e.client.mu.Unlock()
	if err == nil {
		delete(e.client.errors, "sendMessage")
		return
	}
	e.client.errors["sendMessage"] = err
}

// mentions counts the member mentions of a greeting.
func birthdayMentions(text string) int { return strings.Count(text, "tg://user?id=") }

// replica is a second bot process over the same database and Redis, whose members are live in the group.
func (e *birthdayGreetingEnv) replica(ids ...int64) (*gotgbot.Bot, *moduleBotClient) {
	client := newModuleBotClient()
	fake := &chatTelegramFake{moduleBotClient: client, deleted: map[int64]bool{}}
	for _, id := range ids {
		fake.setStatus(id, "member")
	}
	bot := newModuleTestBot(client)
	bot.BotClient = fake
	return bot, client
}

// birthdayHangClient blocks every sendMessage until its context ends, as a send cut off by a shutdown is.
type birthdayHangClient struct {
	gotgbot.BotClient
	started chan struct{}
	once    sync.Once
}

func (c *birthdayHangClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method == "sendMessage" {
		c.once.Do(func() { close(c.started) })
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// birthdayNamedClient answers getChatMember of the given members as members with the given names, and of the failing
// members with err.
type birthdayNamedClient struct {
	gotgbot.BotClient
	names map[int64][2]string
	fail  map[int64]error
}

func (c *birthdayNamedClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method == "getChatMember" {
		id, _ := strconv.ParseInt(fmt.Sprint(params["user_id"]), 10, 64)
		if err, ok := c.fail[id]; ok {
			return nil, err
		}
		if name, ok := c.names[id]; ok {
			return json.RawMessage(fmt.Sprintf(`{"status":"member","user":{"id":%d,"is_bot":false,"first_name":%q,"last_name":%q}}`, id, name[0], name[1])), nil
		}
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// TestBirthdayGreeting: one consolidated, quiet greeting per group-local day at the group's waking hour, with no
// provider, behind the Redis day claim and the PostgreSQL year claims and every safety gate (MIL-01).
func TestBirthdayGreeting(t *testing.T) {
	t.Run("one birthday is greeted once, quietly, from the tick through the lane", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		const topicID int64 = 91
		if err := presence.SetRitualThreadID(context.Background(), env.chatID, topicID, 1); err != nil {
			t.Fatal(err)
		}
		id := env.celebrant(12, 2)
		env.tick()
		lines := env.greetings()
		if len(lines) != 1 {
			t.Fatalf("greetings sent = %d, want 1", len(lines))
		}
		line := lines[0]
		if line["disable_notification"] != true || line["parse_mode"] != "HTML" || fmt.Sprint(line["message_thread_id"]) != strconv.FormatInt(topicID, 10) {
			t.Fatalf("greeting params = %+v, want quiet HTML in topic %d", line, topicID)
		}
		text := fmt.Sprint(line["text"])
		if want := "tg://user?id=" + strconv.FormatInt(id, 10); !strings.Contains(text, want) || !strings.Contains(text, "🎂") {
			t.Fatalf("greeting = %q, want the celebrant's mention %q", text, want)
		}
		if env.year(id) != 2026 {
			t.Fatalf("last greeted year = %d, want 2026", env.year(id))
		}
		if !env.mr.Exists(env.dayClaimKey()) {
			t.Fatal("the day claim is not held after the greeting")
		}
		if got := len(env.provider.calls()); got != 0 {
			t.Fatalf("the greeting made %d provider calls, want 0", got)
		}
	})

	t.Run("a second tick in the window and a tick outside it send nothing", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		env.celebrant(12, 2)
		env.tick()
		env.at(env.clock().Add(5 * time.Minute))
		env.tick()
		if got := len(env.greetings()); got != 1 {
			t.Fatalf("greetings after a second tick = %d, want 1", got)
		}
		other := newBirthdayGreetingEnv(t)
		other.celebrant(12, 2)
		other.at(birthdayGreetingSlot(t, other.chatID, 2026, time.December, 2, -time.Minute))
		other.tick()
		other.at(birthdayGreetingSlot(t, other.chatID, 2026, time.December, 2, showsUpBirthdayWindow))
		other.tick()
		if got := len(other.greetings()); got != 0 {
			t.Fatalf("greetings outside the window = %d, want 0", got)
		}
	})

	t.Run("it needs no provider", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		withChatProviders(t, false, false, false)
		if chatAnyProviderConfigured() {
			t.Fatal("the test setup still has a provider configured")
		}
		env.celebrant(12, 2)
		env.tick()
		if got := len(env.greetings()); got != 1 {
			t.Fatalf("greetings with no provider = %d, want 1", got)
		}
		if got := len(env.provider.calls()); got != 0 {
			t.Fatalf("provider calls = %d, want 0", got)
		}
	})

	t.Run("no celebrant today keeps the day claim and posts nothing", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		id := env.celebrant(3, 14)
		env.tick()
		if got := len(env.greetings()); got != 0 {
			t.Fatalf("greetings with nobody due = %d, want 0", got)
		}
		if !env.mr.Exists(env.dayClaimKey()) {
			t.Fatal("a day with no celebrant gave the day claim back")
		}
		if env.year(id) != 0 {
			t.Fatalf("an off-day member's year changed to %d", env.year(id))
		}
	})

	t.Run("29 February is greeted on 28 February in a common year and on 29 February in a leap year", func(t *testing.T) {
		cases := []struct {
			name       string
			year       int
			day        int
			wantMentns int
		}{
			{"28 February 2027, not a leap year: both", 2027, 28, 2},
			{"29 February 2028, a leap year: the 29th member only", 2028, 29, 1},
			{"28 February 2028, a leap year: the 28th member only", 2028, 28, 1},
		}
		for _, tc := range cases {
			env := newBirthdayGreetingEnv(t)
			feb28, feb29 := env.celebrant(2, 28), env.celebrant(2, 29)
			env.at(birthdayGreetingSlot(t, env.chatID, tc.year, time.February, tc.day, time.Minute))
			env.tick()
			lines := env.greetings()
			if len(lines) != 1 || birthdayMentions(fmt.Sprint(lines[0]["text"])) != tc.wantMentns {
				t.Fatalf("%s: greetings %+v, want one naming %d", tc.name, lines, tc.wantMentns)
			}
			text := fmt.Sprint(lines[0]["text"])
			wantFeb29 := tc.day == 29 || tc.year == 2027
			wantFeb28 := tc.day == 28
			if got := strings.Contains(text, "id="+strconv.FormatInt(feb29, 10)+`"`); got != wantFeb29 {
				t.Fatalf("%s: the 29 February member named = %v, want %v", tc.name, got, wantFeb29)
			}
			if got := strings.Contains(text, "id="+strconv.FormatInt(feb28, 10)+`"`); got != wantFeb28 {
				t.Fatalf("%s: the 28 February member named = %v, want %v", tc.name, got, wantFeb28)
			}
		}
	})

	t.Run("a Staff Group, a lockdown and an unreadable lockdown post nothing and give the day claim back", func(t *testing.T) {
		staff := func(t *testing.T) {
			chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{} })
		}
		locked := func(t *testing.T) {
			chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return &models.ChatLockdown{}, nil })
		}
		unreadable := func(t *testing.T) {
			chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, context.DeadlineExceeded })
		}
		for name, install := range map[string]func(*testing.T){"staff group": staff, "lockdown": locked, "unreadable lockdown": unreadable} {
			// At the offer: nothing is handed and no claim is taken.
			env := newBirthdayGreetingEnv(t)
			id := env.celebrant(12, 2)
			install(t)
			env.tick()
			if len(env.greetings()) != 0 || env.mr.Exists(env.dayClaimKey()) {
				t.Fatalf("%s: the offer posted or took the claim", name)
			}
			// In the job, after the claim: nothing is posted and the claim goes back.
			chatRitualProcess(env.job())
			if len(env.greetings()) != 0 || env.mr.Exists(env.dayClaimKey()) || env.year(id) != 0 {
				t.Fatalf("%s: the job posted (%d), kept the claim or claimed the year (%d)", name, len(env.greetings()), env.year(id))
			}
		}
	})

	t.Run("the switch read fresh as off posts nothing", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		id := env.celebrant(12, 2)
		if err := presence.SetBirthdaysEnabled(context.Background(), env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		chatRitualProcess(env.job())
		if len(env.greetings()) != 0 || env.mr.Exists(env.dayClaimKey()) || env.year(id) != 0 {
			t.Fatal("a job whose switch was turned off posted, kept the day claim or claimed a year")
		}
	})

	t.Run("a member with a forget marker at or after the listing is not named or claimed", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		forgotten, kept := env.celebrant(12, 2), env.celebrant(12, 2)
		if err := env.rc.Set(context.Background(), chatBirthdayForgetKey(env.chatID, forgotten), env.clock().Unix(), time.Hour).Err(); err != nil {
			t.Fatal(err)
		}
		env.tick()
		lines := env.greetings()
		if len(lines) != 1 || birthdayMentions(fmt.Sprint(lines[0]["text"])) != 1 || !strings.Contains(fmt.Sprint(lines[0]["text"]), "id="+strconv.FormatInt(kept, 10)+`"`) {
			t.Fatalf("greetings = %+v, want one naming only the member who was not forgotten", lines)
		}
		if env.year(forgotten) != 0 || env.year(kept) != 2026 {
			t.Fatalf("years = %d and %d, want 0 and 2026", env.year(forgotten), env.year(kept))
		}
	})

	t.Run("a member who left or was kicked has the row deleted, an unreadable one is not named", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		left, kicked, unknown, present := env.celebrant(12, 2), env.celebrant(12, 2), env.celebrant(12, 2), env.celebrant(12, 2)
		env.fake.setStatus(left, "left")
		env.fake.setStatus(kicked, "kicked")
		env.fake.setStatus(unknown, "weird")
		env.tick()
		lines := env.greetings()
		if len(lines) != 1 || birthdayMentions(fmt.Sprint(lines[0]["text"])) != 1 || !strings.Contains(fmt.Sprint(lines[0]["text"]), "id="+strconv.FormatInt(present, 10)+`"`) {
			t.Fatalf("greetings = %+v, want one naming only the member who is present", lines)
		}
		for _, id := range []int64{left, kicked} {
			if _, found, _ := birthdays.Get(context.Background(), env.chatID, id); found {
				t.Fatalf("the row of the member %d who left was kept", id)
			}
		}
		if env.year(unknown) != 0 {
			t.Fatalf("an unreadable member was claimed (year %d)", env.year(unknown))
		}

		// Nobody else to name: the unreadable member alone gives the day claim back, so the next minute can try again.
		alone := newBirthdayGreetingEnv(t)
		only := alone.celebrant(12, 2)
		alone.fake.setStatus(only, "weird")
		alone.tick()
		if len(alone.greetings()) != 0 || alone.mr.Exists(alone.dayClaimKey()) || alone.year(only) != 0 {
			t.Fatal("an unreadable member alone posted, kept the day claim or was claimed")
		}
		alone.fake.setStatus(only, "member")
		alone.at(alone.clock().Add(time.Minute))
		alone.tick()
		if len(alone.greetings()) != 1 {
			t.Fatalf("the next minute posted %d greetings once the member was readable, want 1", len(alone.greetings()))
		}
	})

	t.Run("a send that was not issued or was rate limited gives every claim back, an unknown one keeps them", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		a, b := env.celebrant(12, 2), env.celebrant(12, 2)
		env.sendError(&gotgbot.TelegramError{Method: "sendMessage", Code: 429, Description: "Too Many Requests: retry after 1"})
		env.tick()
		if env.mr.Exists(env.dayClaimKey()) || env.year(a) != 0 || env.year(b) != 0 {
			t.Fatal("a rate-limited send kept the day claim or a year claim")
		}
		env.sendError(&gotgbot.TelegramError{Method: "sendMessage", Code: 500, Description: "Internal Server Error"})
		env.at(env.clock().Add(time.Minute))
		env.tick()
		if !env.mr.Exists(env.dayClaimKey()) || env.year(a) != 2026 || env.year(b) != 2026 {
			t.Fatal("a send of unknown outcome gave a claim back")
		}
		env.sendError(nil)
		env.at(env.clock().Add(time.Minute))
		env.tick()
		if got := len(env.greetings()); got != 2 {
			t.Fatalf("send attempts = %d, want 2 (none after the unknown outcome)", got)
		}
	})

	t.Run("a deleted ritual topic heals to General and gives the claims back", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		if err := presence.SetRitualThreadID(context.Background(), env.chatID, 77, 1); err != nil {
			t.Fatal(err)
		}
		id := env.celebrant(12, 2)
		env.sendError(&gotgbot.TelegramError{Method: "sendMessage", Code: 400, Description: "Bad Request: message thread not found"})
		env.tick()
		fresh, err := presence.GetFresh(context.Background(), env.chatID)
		if err != nil || fresh.RitualThreadID != 0 {
			t.Fatalf("RitualThreadID = %d (err %v), want 0", fresh.RitualThreadID, err)
		}
		if env.mr.Exists(env.dayClaimKey()) || env.year(id) != 0 {
			t.Fatal("a deleted topic kept the day claim or the year claim")
		}
		env.sendError(nil)
		env.at(env.clock().Add(time.Minute))
		env.tick()
		lines := env.greetings()
		if len(lines) != 2 || lines[1]["message_thread_id"] != nil || env.year(id) != 2026 {
			t.Fatalf("the retry in General: lines %+v, year %d", lines, env.year(id))
		}
	})

	t.Run("two replicas post one greeting, and none again after a Redis flush", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		id := env.celebrant(12, 2)
		second, secondClient := env.replica(id)
		var wg sync.WaitGroup
		for _, bot := range []*gotgbot.Bot{env.bot, second} {
			task := env.job()
			task.bot = bot
			wg.Add(1)
			go func() {
				defer wg.Done()
				chatRitualProcess(task)
			}()
		}
		wg.Wait()
		posted := len(env.greetings()) + len(secondClient.callsFor("sendMessage"))
		if posted != 1 {
			t.Fatalf("two concurrent replicas posted %d greetings, want 1", posted)
		}
		if err := env.rc.Del(context.Background(), env.dayClaimKey()).Err(); err != nil {
			t.Fatal(err)
		}
		env.at(env.clock().Add(time.Minute))
		env.tick()
		if got := len(env.greetings()) + len(secondClient.callsFor("sendMessage")); got != 1 {
			t.Fatalf("a tick after the day claim was lost posted again: %d greetings", got)
		}
	})

	t.Run("eleven celebrants name ten and count one more", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		for range 11 {
			env.celebrant(12, 2)
		}
		env.tick()
		lines := env.greetings()
		if len(lines) != 1 {
			t.Fatalf("greetings = %d, want 1", len(lines))
		}
		text := fmt.Sprint(lines[0]["text"])
		if birthdayMentions(text) != birthdayGreetingMaxNames || !strings.Contains(text, "та ще 1!") {
			t.Fatalf("greeting = %q, want ten mentions and the \"and 1 more\" form", text)
		}
	})
}

// TestShutdownEndsBirthdayGreeting: a greeting job inside a hung send is ended by StopChat's cancel, posts nothing, gives
// the day claim and the year claims back, a late job is refused and a cycle while draining hands none.
func TestShutdownEndsBirthdayGreeting(t *testing.T) {
	env := newBirthdayGreetingEnv(t)
	chatSwap(t, &chatStopWait, 2*time.Second)
	id := env.celebrant(12, 2)
	hang := &birthdayHangClient{BotClient: env.fake, started: make(chan struct{})}
	env.bot.BotClient = hang
	restoreChatPool(t)
	task := env.job()
	if !chatCommunityEnqueue(task) {
		t.Fatal("the greeting job was not queued")
	}
	<-hang.started
	if !StopChat() {
		t.Fatal("StopChat timed out")
	}
	if got := len(env.greetings()); got != 0 {
		t.Fatalf("a cut-off greeting posted %d messages", got)
	}
	if env.mr.Exists(env.dayClaimKey()) {
		t.Fatal("a cut-off greeting kept the day claim")
	}
	if env.year(id) != 0 {
		t.Fatalf("a cut-off greeting kept the year claim (%d)", env.year(id))
	}
	skipped := showsUpBirthdaySkippedCount.Load()
	if chatCommunityEnqueue(task) {
		t.Fatal("a greeting job was queued while draining")
	}
	if showsUpBirthdaySkippedCount.Load() != skipped+1 {
		t.Fatal("the late greeting job was not counted as skipped")
	}
	if got := runShowsUpBirthdayCycle(chatContext(), env.bot); got != 0 {
		t.Fatalf("a cycle while draining handed %d jobs", got)
	}
}

// TestBirthdayGreetingLogsCarryIDsOnly: every failure line of the greeting names the chat and carries no name, no stored
// date and no error text.
func TestBirthdayGreetingLogsCarryIDsOnly(t *testing.T) {
	env := newBirthdayGreetingEnv(t)
	lines := showsUpLogLines(t)
	named, failing := env.celebrant(12, 2), env.celebrant(12, 2)
	env.bot.BotClient = &birthdayNamedClient{
		BotClient: env.fake,
		names:     map[int64][2]string{named: {showsUpSentinelName, "Heron-last-x7"}},
		fail:      map[int64]error{failing: &gotgbot.TelegramError{Method: "getChatMember", Code: 500, Description: "Internal " + showsUpSentinelError}},
	}
	env.sendError(&gotgbot.TelegramError{Method: "sendMessage", Code: 500, Description: "Internal " + showsUpSentinelError})
	env.tick()
	if got := len(env.greetings()); got != 1 {
		t.Fatalf("send attempts = %d, want 1", got)
	}
	showsUpWantLines(t, *lines, "a birthday member could not be read", "the community post could not be sent")
	for _, line := range *lines {
		for _, forbidden := range []string{"Heron-last-x7", "12-02"} {
			if strings.Contains(line, forbidden) {
				t.Errorf("a log line carries %q: %s", forbidden, line)
			}
		}
	}
}

// TestBirthdayGreetingFitsEveryLocale: the greeting for eleven celebrants whose names are 64 runes of markup and a
// right-to-left override fits one Telegram message in all 8 languages, names are escaped and isolated, and no
// placeholder is left unfilled.
func TestBirthdayGreetingFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	chatID := uniqueModuleChatID()
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{})
		for _, key := range []string{"chat_lang", "chat_settings", "chat"} {
			cache.DeleteCache(cache.CacheKey(key, chatID))
		}
	})
	head := "<script>&amp;\u202e"
	name := head + strings.Repeat("é", 64-len([]rune(head)))
	users := make([]gotgbot.User, 0, birthdayGreetingMaxNames+1)
	for i := 0; i <= birthdayGreetingMaxNames; i++ {
		users = append(users, gotgbot.User{Id: int64(7000 + i), FirstName: name})
	}
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		if err := lang.ChangeGroupLanguage(chatID, code); err != nil {
			t.Fatalf("ChangeGroupLanguage(%s): %v", code, err)
		}
		for label, group := range map[string][]gotgbot.User{"one": users[:1], "eleven": users} {
			text := communityBirthdayText(chatID, group)
			switch {
			case text == "":
				t.Errorf("%s/%s: no greeting text", code, label)
			case panelUTF16Len(text) > 4096:
				t.Errorf("%s/%s: %d UTF-16 units, over Telegram's 4096", code, label, panelUTF16Len(text))
			case strings.Contains(text, "{"):
				t.Errorf("%s/%s: an unfilled placeholder in %q", code, label, text)
			case strings.Contains(text, "<script>") || !strings.Contains(text, "&lt;script&gt;"):
				t.Errorf("%s/%s: a name is not HTML-escaped: %q", code, label, text)
			case strings.Contains(text, "\u202e"):
				t.Errorf("%s/%s: a right-to-left override survived", code, label)
			case !strings.Contains(text, "\u2068") || !strings.Contains(text, "\u2069"):
				t.Errorf("%s/%s: a name is not isolated", code, label)
			}
		}
	}
}

// TestBirthdayGreetingRetriesRemaining: a greeting that named some celebrants but left one unconfirmed, or that stopped at
// the listing cap, gives the day claim back (never the year claims), so the next tick inside the window greets only the
// members still waiting and nobody is greeted twice or dropped for the year.
func TestBirthdayGreetingRetriesRemaining(t *testing.T) {
	t.Run("a member who could not be confirmed is greeted by the next tick, once", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		first, second := env.celebrant(12, 2), env.celebrant(12, 2)
		env.fake.setStatus(second, "weird")
		env.tick()
		lines := env.greetings()
		if len(lines) != 1 || !strings.Contains(fmt.Sprint(lines[0]["text"]), "id="+strconv.FormatInt(first, 10)+`"`) {
			t.Fatalf("greetings = %+v, want one naming only the confirmed member", lines)
		}
		if env.mr.Exists(env.dayClaimKey()) {
			t.Fatal("the day claim stayed held although a celebrant could not be confirmed")
		}
		if env.year(first) != 2026 || env.year(second) != 0 {
			t.Fatalf("years = %d and %d, want 2026 and 0", env.year(first), env.year(second))
		}
		env.fake.setStatus(second, "member")
		env.at(env.clock().Add(time.Minute))
		env.tick()
		lines = env.greetings()
		if len(lines) != 2 || birthdayMentions(fmt.Sprint(lines[1]["text"])) != 1 || !strings.Contains(fmt.Sprint(lines[1]["text"]), "id="+strconv.FormatInt(second, 10)+`"`) {
			t.Fatalf("greetings = %+v, want a second one naming only the member who was waiting", lines)
		}
		if !env.mr.Exists(env.dayClaimKey()) || env.year(first) != 2026 || env.year(second) != 2026 {
			t.Fatal("the day is not claimed or a year is missing after both were greeted")
		}
	})

	t.Run("celebrants past the listing cap are greeted by the next tick", func(t *testing.T) {
		env := newBirthdayGreetingEnv(t)
		chatSwap(t, &birthdayListLimit, 2)
		ids := []int64{env.celebrant(12, 2), env.celebrant(12, 2), env.celebrant(12, 2)}
		env.tick()
		if len(env.greetings()) != 1 || env.mr.Exists(env.dayClaimKey()) {
			t.Fatalf("after a full listing: %d greetings, day claim held %v, want one greeting and the day claim given back", len(env.greetings()), env.mr.Exists(env.dayClaimKey()))
		}
		env.at(env.clock().Add(time.Minute))
		env.tick()
		lines := env.greetings()
		if len(lines) != 2 || birthdayMentions(fmt.Sprint(lines[0]["text"]))+birthdayMentions(fmt.Sprint(lines[1]["text"])) != 3 {
			t.Fatalf("greetings = %+v, want every celebrant named exactly once over two greetings", lines)
		}
		for _, id := range ids {
			if env.year(id) != 2026 {
				t.Fatalf("member %d has year %d, want 2026", id, env.year(id))
			}
		}
		env.at(env.clock().Add(time.Minute))
		env.tick()
		if len(env.greetings()) != 2 || !env.mr.Exists(env.dayClaimKey()) {
			t.Fatal("a tick after everyone was greeted sent more or left the day unclaimed")
		}
	})
}

// TestBirthdayGreetingForgetMarkerAgainstSavedTime: a forget marker that is older than the listing but at or after the
// moment the date was saved still holds the greeting back (a /forgetme whose birthday delete failed), a date saved after
// the marker is greeted, and a row from an older build with no saved time yields to any marker.
func TestBirthdayGreetingForgetMarkerAgainstSavedTime(t *testing.T) {
	env := newBirthdayGreetingEnv(t)
	marked, resaved, legacy, plain := env.celebrant(12, 2), env.celebrant(12, 2), env.celebrant(12, 2), env.celebrant(12, 2)
	now := env.clock().Unix()
	env.savedAt(marked, now-10*86400)
	env.savedAt(resaved, now-86400)
	env.savedAt(legacy, 0)
	for id, at := range map[int64]int64{marked: now - 5*86400, resaved: now - 5*86400, legacy: now - 40*86400} {
		if err := env.rc.Set(context.Background(), chatBirthdayForgetKey(env.chatID, id), at, time.Hour).Err(); err != nil {
			t.Fatal(err)
		}
	}
	env.tick()
	lines := env.greetings()
	if len(lines) != 1 {
		t.Fatalf("greetings = %d, want 1", len(lines))
	}
	text := fmt.Sprint(lines[0]["text"])
	for id, want := range map[int64]bool{marked: false, resaved: true, legacy: false, plain: true} {
		if got := strings.Contains(text, "id="+strconv.FormatInt(id, 10)+`"`); got != want {
			t.Errorf("member %d named = %v, want %v", id, got, want)
		}
	}
	if env.year(marked) != 0 || env.year(legacy) != 0 || env.year(resaved) != 2026 || env.year(plain) != 2026 {
		t.Fatalf("years = %d, %d, %d, %d", env.year(marked), env.year(legacy), env.year(resaved), env.year(plain))
	}
}
