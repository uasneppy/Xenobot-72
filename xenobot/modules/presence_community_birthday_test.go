//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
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
	e.fake.setStatus(id, "member")
	return id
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
}
