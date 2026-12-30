//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// showsUpRitualEnv is the conversation env with the morning ritual on, the group named "Facility 7" in the chats table,
// the Shows Up clock and the group's zone settable, a fresh ritual cursor and queued set, and every presence read
// counted. Its clock starts inside the group's morning window.
type showsUpRitualEnv struct {
	*chatEnv
	mu    sync.Mutex
	now   time.Time
	zone  string
	reads atomic.Int64
}

func newShowsUpRitualEnv(t *testing.T) *showsUpRitualEnv {
	t.Helper()
	base := newChatEnv(t)
	env := &showsUpRitualEnv{chatEnv: base, zone: "Europe/Kyiv"}
	env.now = showsUpRitualMorningAt(t, base.chatID, "Europe/Kyiv", 2026, time.December, 2, 2*time.Minute)
	chatSwap(t, &showsUpNow, env.clock)
	mreqSwap(t, &chatTimezoneLookup, func(context.Context, int64) (string, error) {
		env.mu.Lock()
		defer env.mu.Unlock()
		return env.zone, nil
	})
	origGet := presenceSettingsGet
	chatSwap(t, &presenceSettingsGet, func(ctx context.Context, id int64) (presence.Settings, error) {
		env.reads.Add(1)
		return origGet(ctx, id)
	})
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })
	chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, nil })
	showsUpRitualMu.Lock()
	cursor, queued := showsUpRitualCursor, showsUpRitualQueued
	showsUpRitualCursor, showsUpRitualQueued = presence.RitualCursorStart, map[string]struct{}{}
	showsUpRitualMu.Unlock()
	t.Cleanup(func() {
		showsUpRitualMu.Lock()
		showsUpRitualCursor, showsUpRitualQueued = cursor, queued
		showsUpRitualMu.Unlock()
	})
	ctx := context.Background()
	if err := presence.SetRitualMorning(ctx, base.chatID, true, 1); err != nil {
		t.Fatalf("SetRitualMorning: %v", err)
	}
	if err := chats.EnsureChatInDb(base.chatID, "Facility 7"); err != nil {
		t.Fatalf("EnsureChatInDb: %v", err)
	}
	t.Cleanup(func() {
		_ = grouplore.DeleteChat(context.Background(), base.chatID)
		db.DB.Where("chat_id = ?", base.chatID).Delete(&models.ChatPresence{})
		cache.DeleteCache(presence.CacheKey(base.chatID))
		db.DB.Where("chat_id = ?", base.chatID).Delete(&models.Chat{})
		cache.DeleteCache(cache.CacheKey("chat", base.chatID))
	})
	return env
}

// showsUpRitualMorningAt is the group's morning slot on the given local day plus after.
func showsUpRitualMorningAt(t *testing.T, chatID int64, zone string, year int, month time.Month, day int, after time.Duration) time.Time {
	t.Helper()
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(year, month, day, showsUpRitualMorningHour, showsUpRitualOffset(chatID), 0, 0, loc).Add(after)
}

func (e *showsUpRitualEnv) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *showsUpRitualEnv) at(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = now
}

// heard notes a member's message at the env's clock, as the conversation watcher does.
func (e *showsUpRitualEnv) heard() { showsUpNoteSeen(context.Background(), e.rc, e.chatID) }

// cycle runs one ritual cycle of the loop and waits for the jobs it handed to the lane.
func (e *showsUpRitualEnv) cycle() int {
	e.t.Helper()
	n := runShowsUpRitualCycle(chatContext(), e.bot)
	chatJobs.wait()
	return n
}

// lines is the ritual lines sent to the group: plain messages with no reply target.
func (e *showsUpRitualEnv) lines() []map[string]any {
	var out []map[string]any
	for _, call := range e.client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == fmt.Sprint(e.chatID) && call.Params["reply_parameters"] == nil {
			out = append(out, call.Params)
		}
	}
	return out
}

func (e *showsUpRitualEnv) claimKey(kind string) string {
	return showsUpRitualClaimKey(e.chatID, kind, e.clock().In(chatClockOf(e.chatID)).Format("20060102"))
}

func (e *showsUpRitualEnv) tries(kind string) string {
	value, _ := e.mr.Get(showsUpRitualTryKey(e.chatID, kind, e.clock().In(chatClockOf(e.chatID)).Format("20060102")))
	return value
}

// TestShowsUpRitual: a morning and a night line are sent at most once a day, inside a 15 minute window from 09:00 and
// 22:00 plus the group's offset in its own zone, quietly and only when a member spoke (P39-13 to P39-17); a skipped
// group takes no claim, a failure gives the claim back up to three tries, an unknown send keeps it, and a missed window
// is never caught up.
func TestShowsUpRitual(t *testing.T) {
	t.Run("the offset, the slot and the window", func(t *testing.T) {
		for _, id := range []int64{-1001234567890, -1001234567891, -100, -30, -29, -1} {
			got := showsUpRitualOffset(id)
			if got < 0 || got > 29 || int64(got) != ((id%30)+30)%30 {
				t.Errorf("showsUpRitualOffset(%d) = %d, want the chat ID modulo 30 in 0..29", id, got)
			}
		}
		const chatID int64 = -1001234567890 // offset 0? computed below
		loc, _ := time.LoadLocation("Europe/Kyiv")
		offset := showsUpRitualOffset(chatID)
		slot := time.Date(2026, time.December, 2, 9, offset, 0, 0, loc)
		cases := []struct {
			name string
			at   time.Time
			kind string
			due  bool
		}{
			{"one second before the morning slot", slot.Add(-time.Second), chatprompt.RitualMorning, false},
			{"at the morning slot", slot, chatprompt.RitualMorning, true},
			{"the window's last second", slot.Add(showsUpRitualWindow - time.Second), chatprompt.RitualMorning, true},
			{"the window's end", slot.Add(showsUpRitualWindow), chatprompt.RitualMorning, false},
			{"the night slot", slot.Add(13 * time.Hour), chatprompt.RitualNight, true},
			{"the night kind in the morning", slot, chatprompt.RitualNight, false},
		}
		for _, tc := range cases {
			day, due := showsUpRitualDue(tc.at, loc, tc.kind, chatID)
			if due != tc.due || (due && day != "20261202") {
				t.Errorf("%s: due %v day %q, want %v and 20261202", tc.name, due, day, tc.due)
			}
		}
	})

	t.Run("a spring-forward gap skips the night on Easter Island, and Kyiv's DST days keep the morning", func(t *testing.T) {
		easter, _ := time.LoadLocation("Pacific/Easter")
		const chatID int64 = -1001234567890
		// On 2026-09-05 Easter Island jumps from 22:00 to 23:00: the night slot does not exist that day, so no minute of
		// the evening is inside a window (time.Date would move 22:mm to 21:mm, which must not count).
		start := time.Date(2026, time.September, 5, 20, 0, 0, 0, easter)
		for at := start; at.Before(start.Add(5 * time.Hour)); at = at.Add(time.Minute) {
			if _, due := showsUpRitualDue(at, easter, chatprompt.RitualNight, chatID); due {
				t.Fatalf("the night ritual is due at %s on the spring-forward night", at.Format(time.RFC3339))
			}
		}
		next := time.Date(2026, time.September, 6, 22, showsUpRitualOffset(chatID), 0, 0, easter)
		if _, due := showsUpRitualDue(next, easter, chatprompt.RitualNight, chatID); !due {
			t.Fatal("the night ritual is not due the next evening")
		}
		kyiv, _ := time.LoadLocation("Europe/Kyiv")
		for _, day := range []time.Time{time.Date(2026, time.March, 29, 0, 0, 0, 0, kyiv), time.Date(2026, time.October, 25, 0, 0, 0, 0, kyiv)} {
			slot := time.Date(day.Year(), day.Month(), day.Day(), 9, showsUpRitualOffset(chatID), 0, 0, kyiv)
			if _, due := showsUpRitualDue(slot.Add(time.Minute), kyiv, chatprompt.RitualMorning, chatID); !due {
				t.Errorf("the morning ritual is not due on Kyiv's DST day %s", day.Format(time.DateOnly))
			}
		}
	})

	t.Run("a morning line after a member spoke: quiet, in the main chat, once a day", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		env.provider.script(chatAnswerText("Good morning, Facility 7. Systems nominal ☀️"))
		env.heard()
		sentBefore := showsUpRitualSentCount.Load()
		if got := env.cycle(); got != 1 {
			t.Fatalf("handed %d rituals, want 1", got)
		}
		lines := env.lines()
		if len(lines) != 1 || lines[0]["text"] != "Good morning, Facility 7. Systems nominal ☀️" {
			t.Fatalf("ritual lines = %+v, want the one filtered line", lines)
		}
		if lines[0]["disable_notification"] != true || lines[0]["message_thread_id"] != nil {
			t.Fatalf("the line was sent with %+v, want no notification in the main chat", lines[0])
		}
		calls := env.provider.calls()
		if len(calls) != 1 {
			t.Fatalf("provider calls = %d, want 1", len(calls))
		}
		code, language := chatLanguageName(context.Background(), env.chatID)
		wantUser := chatprompt.RitualUser(chatprompt.RitualMorning) + "\n\n" + chatprompt.ReplyLanguageReminder(chatprompt.ReplyLanguageName(code, language))
		if calls[0].Static != chatprompt.StaticFor(code) || calls[0].User != wantUser || calls[0].MaxTokens != chatprompt.RitualMaxTokens {
			t.Fatalf("the ritual request differs: %+v", calls[0])
		}
		if !strings.Contains(calls[0].Dynamic, "Facility 7") || !strings.Contains(calls[0].Dynamic, "2026-12-02 (Wednesday)") {
			t.Fatalf("the dynamic block lacks the title or the weekday: %q", calls[0].Dynamic)
		}
		if !env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) {
			t.Fatal("the day's claim is not kept after a sent line")
		}
		if last, _ := env.mr.Get(showsUpRitualLastKey(env.chatID)); last != strconv.FormatInt(env.clock().Unix(), 10) {
			t.Fatalf("rit:last = %q, want the time of the line", last)
		}
		if !chatIsOwnMessage(env.rc, env.chatID, 9001) {
			t.Fatal("the ritual line is not among the feature's own messages")
		}
		entries := chatReadHistoryEntriesThread(context.Background(), env.rc, env.chatID, 0)
		if len(entries) != 1 || entries[0].Role != "b" || entries[0].MessageID != 9001 || entries[0].Text != "Good morning, Facility 7. Systems nominal ☀️" {
			t.Fatalf("ritual transcript = %+v, want one bot turn with ritual text", entries)
		}
		if got := showsUpRitualSentCount.Load() - sentBefore; got != 1 {
			t.Fatalf("sent counter moved by %d, want 1", got)
		}
		// The same window, a member speaking again: the claim holds for the day.
		env.at(env.clock().Add(5 * time.Minute))
		env.heard()
		if got := env.cycle(); got != 0 || len(env.lines()) != 1 {
			t.Fatalf("a second cycle handed %d and sent %d lines, want 0 and still 1", got, len(env.lines()))
		}
	})

	t.Run("two replicas claim once", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		env.heard()
		day := env.clock().In(chatClockOf(env.chatID)).Format("20060102")
		task := chatRitualTask{bot: env.bot, chatID: env.chatID, kind: chatprompt.RitualMorning, day: day}
		var wg sync.WaitGroup
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				chatRitualProcess(task)
			}()
		}
		wg.Wait()
		if got := len(env.lines()); got != 1 {
			t.Fatalf("two concurrent jobs sent %d lines, want 1", got)
		}
		if got := len(env.provider.calls()); got != 1 {
			t.Fatalf("two concurrent jobs made %d provider calls, want 1", got)
		}
	})

	t.Run("a silent group takes no claim and no try, and is looked at again next minute", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		silentBefore := showsUpRitualSilentCount.Load()
		if got := env.cycle(); got != 0 || len(env.lines()) != 0 {
			t.Fatalf("a group nobody spoke in: handed %d, lines %d", got, len(env.lines()))
		}
		if env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) || env.tries(chatprompt.RitualMorning) != "" {
			t.Fatal("a silent skip took the claim or counted a try")
		}
		if got := showsUpRitualSilentCount.Load() - silentBefore; got != 1 {
			t.Fatalf("silent counter moved by %d, want 1", got)
		}
		// A message older than a day, or older than the last ritual line, is still silence.
		env.heard()
		env.at(env.clock().Add(showsUpRitualSeenWithin + time.Second))
		if got := env.cycle(); got != 0 {
			t.Fatalf("a message older than a day handed %d", got)
		}
		env.at(showsUpRitualMorningAt(t, env.chatID, "Europe/Kyiv", 2026, time.December, 3, time.Minute))
		env.heard()
		if err := env.rc.Set(context.Background(), showsUpRitualLastKey(env.chatID), env.clock().Unix()+1, time.Hour).Err(); err != nil {
			t.Fatal(err)
		}
		if got := env.cycle(); got != 0 {
			t.Fatalf("a message before the last ritual line handed %d", got)
		}
		// A member speaks inside the window: the next minute's cycle sends.
		env.at(env.clock().Add(time.Minute))
		env.heard()
		if got := env.cycle(); got != 1 || len(env.lines()) != 1 {
			t.Fatalf("after a member spoke inside the window: handed %d, lines %d; want 1 and 1", got, len(env.lines()))
		}
	})

	t.Run("outside the window and after an outage nothing is sent or caught up", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		env.heard()
		for _, at := range []time.Time{
			showsUpRitualMorningAt(t, env.chatID, "Europe/Kyiv", 2026, time.December, 2, -time.Minute),
			showsUpRitualMorningAt(t, env.chatID, "Europe/Kyiv", 2026, time.December, 2, showsUpRitualWindow),
			showsUpRitualMorningAt(t, env.chatID, "Europe/Kyiv", 2026, time.December, 2, 3*time.Hour),
		} {
			env.at(at)
			if got := env.cycle(); got != 0 {
				t.Fatalf("at %s the cycle handed %d", at.Format(time.Kitchen), got)
			}
		}
		if len(env.lines()) != 0 || env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) {
			t.Fatal("a ritual outside its window was sent or claimed")
		}
		// The group's own zone decides: at the same instant in Tokyo the morning is long past.
		env.at(showsUpRitualMorningAt(t, env.chatID, "Europe/Kyiv", 2026, time.December, 2, time.Minute))
		env.mu.Lock()
		env.zone = "Asia/Tokyo"
		env.mu.Unlock()
		if got := env.cycle(); got != 0 {
			t.Fatalf("Kyiv's morning in a Tokyo group handed %d", got)
		}
	})

	// minutes runs the loop once a minute for n minutes, Redis keys ageing with the clock, and returns the minutes
	// in which the provider was called.
	minutes := func(env *showsUpRitualEnv, n int) []int {
		var at []int
		for m := range n {
			before := len(env.provider.calls())
			env.cycle()
			if len(env.provider.calls()) > before {
				at = append(at, m)
			}
			env.mr.FastForward(time.Minute)
			env.at(env.clock().Add(time.Minute))
		}
		return at
	}
	// slot puts the clock, the breaker's one too, at the start of the group's window.
	slot := func(t *testing.T) *showsUpRitualEnv {
		env := newShowsUpRitualEnv(t)
		env.at(showsUpRitualMorningAt(t, env.chatID, "Europe/Kyiv", 2026, time.December, 2, 0))
		chatSwap(t, &raidNow, env.clock)
		env.heard()
		return env
	}

	t.Run("three failed tries, four minutes apart, then the day is given up", func(t *testing.T) {
		env := slot(t)
		failedBefore := showsUpRitualFailedCount.Load()
		boom := errors.New("provider down")
		env.provider.script(chatAnswerErr(boom), chatAnswerText(" "), chatAnswerErr(boom), chatAnswerText("Too late."))
		at := minutes(env, 15)
		if len(at) != 3 || at[1]-at[0] < 4 || at[2]-at[1] < 4 || len(env.lines()) != 0 {
			t.Fatalf("calls in minutes %v, lines %d; want 3 tries at least 4 minutes apart", at, len(env.lines()))
		}
		if !env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) {
			t.Fatal("the day's claim is not kept once the tries are used up")
		}
		if got := showsUpRitualFailedCount.Load() - failedBefore; got != 3 {
			t.Fatalf("failed counter moved by %d, want 3", got)
		}
	})

	t.Run("a five minute pause at the slot costs no try, the line goes in the same window", func(t *testing.T) {
		env := slot(t)
		chatBreaker(chatconv.ProviderAnthropic).pauseProvider(env.clock(), 5*time.Minute)
		env.provider.script(chatAnswerText("Good morning."))
		at := minutes(env, 15)
		if len(at) != 1 || at[0] < 5 || len(env.lines()) != 1 || env.tries(chatprompt.RitualMorning) != "1" {
			t.Fatalf("calls in minutes %v, lines %d, tries %q", at, len(env.lines()), env.tries(chatprompt.RitualMorning))
		}
	})

	t.Run("a spent budget costs no try and gives the claim back", func(t *testing.T) {
		env := slot(t)
		prev := chatRitualChatHourlyBudget
		chatSwap(t, &chatRitualChatHourlyBudget, 0)
		minutes(env, 5)
		if env.tries(chatprompt.RitualMorning) != "" || env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) || len(env.provider.calls()) != 0 {
			t.Fatalf("tries %q, claim held %v", env.tries(chatprompt.RitualMorning), env.mr.Exists(env.claimKey(chatprompt.RitualMorning)))
		}
		chatRitualChatHourlyBudget = prev
		for _, key := range env.mr.Keys() { // The next hour: the refused looks are counted too.
			if strings.HasPrefix(key, chatKeyPrefix+chatRitualBudgetFamily) {
				env.mr.Del(key)
			}
		}
		env.cycle()
		showsUpRitualMu.Lock()
		showsUpRitualQueued = map[string]struct{}{} // A second replica.
		showsUpRitualMu.Unlock()
		env.cycle()
		if len(env.lines()) != 1 {
			t.Fatalf("lines = %d, want one", len(env.lines()))
		}
	})

	t.Run("an hour's budget holds all three tries", func(t *testing.T) {
		if chatRitualChatHourlyBudget < int64(showsUpRitualMaxTries)+1 {
			t.Fatalf("budget %d, tries %d: a digest and a line of one hour need more", chatRitualChatHourlyBudget, showsUpRitualMaxTries)
		}
	})

	t.Run("an unknown send keeps the claim, a rate limit gives it back", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		env.heard()
		env.client.mu.Lock()
		env.client.errors["sendMessage"] = &gotgbot.TelegramError{Method: "sendMessage", Code: 429, Description: "Too Many Requests: retry after 1"}
		env.client.mu.Unlock()
		env.cycle()
		if env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) {
			t.Fatal("a rate-limited send kept the claim")
		}
		env.client.mu.Lock()
		env.client.errors["sendMessage"] = &gotgbot.TelegramError{Method: "sendMessage", Code: 500, Description: "Internal Server Error"}
		env.client.mu.Unlock()
		env.at(env.clock().Add(time.Minute))
		env.cycle()
		if !env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) {
			t.Fatal("a send whose outcome is unknown gave the claim back")
		}
		env.client.mu.Lock()
		delete(env.client.errors, "sendMessage")
		env.client.mu.Unlock()
		env.at(env.clock().Add(time.Minute))
		env.cycle()
		if got := len(env.provider.calls()); got != 2 {
			t.Fatalf("provider calls = %d, want 2 (no try after the unknown send)", got)
		}
	})

	t.Run("a send deadline inside pacer wait gives the claim back", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		env.heard()
		env.provider.script(func(ctx context.Context, req chatRequest) (chatAnswer, error) {
			showsUpBlockPacerOnce(t)
			return chatAnswerText("<reply>Good morning.</reply>")(ctx, req)
		})
		day := env.clock().In(chatClockOf(env.chatID)).Format("20060102")
		task := chatRitualTask{bot: env.bot, chatID: env.chatID, kind: chatprompt.RitualMorning, day: day}
		ctx, cancel := context.WithTimeout(chatContext(), 150*time.Millisecond)
		defer cancel()
		end, why := chatRitualRun(ctx, chatContext(), env.rc, task)
		if end != showsUpRitualGiveBack {
			t.Fatalf("chatRitualRun = (%v, %q), want showsUpRitualGiveBack after never-issued pacer deadline", end, why)
		}
		if len(env.lines()) != 0 {
			t.Fatalf("ritual lines = %d, want 0", len(env.lines()))
		}
	})

	t.Run("nothing in a Staff Group, during a lockdown, with the switch or Conversations off", func(t *testing.T) {
		for name, setup := range map[string]func(t *testing.T, e *showsUpRitualEnv){
			"staff group": func(t *testing.T, e *showsUpRitualEnv) {
				chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: e.chatID} })
			},
			"lockdown": func(t *testing.T, e *showsUpRitualEnv) {
				chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, errors.New("db down") })
			},
			"conversations off": func(t *testing.T, e *showsUpRitualEnv) {
				if err := chatconv.SetEnabled(context.Background(), e.chatID, false, 1); err != nil {
					t.Fatal(err)
				}
			},
			"switch read fails": func(t *testing.T, e *showsUpRitualEnv) {
				chatSwap(t, &showsUpRitualSwitch, func(context.Context, int64) (presence.Settings, error) {
					return presence.Settings{}, errors.New("db down")
				})
			},
		} {
			env := newShowsUpRitualEnv(t)
			setup(t, env)
			env.heard()
			env.cycle()
			if len(env.lines()) != 0 || len(env.provider.calls()) != 0 || env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) || env.tries(chatprompt.RitualMorning) != "" {
				t.Fatalf("%s: lines %d, provider calls %d, claim %v, tries %q; want nothing", name, len(env.lines()), len(env.provider.calls()),
					env.mr.Exists(env.claimKey(chatprompt.RitualMorning)), env.tries(chatprompt.RitualMorning))
			}
		}
	})

	t.Run("a queued ritual whose window closed or local day changed before it ran is skipped without claiming", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		env.heard()
		day := env.clock().In(chatClockOf(env.chatID)).Format("20060102")
		env.at(env.clock().Add(showsUpRitualWindow + time.Minute))
		skippedBefore := showsUpRitualSkippedCount.Load()
		chatRitualProcess(chatRitualTask{bot: env.bot, chatID: env.chatID, kind: chatprompt.RitualMorning, day: day})
		if len(env.lines()) != 0 || len(env.provider.calls()) != 0 || env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) || env.tries(chatprompt.RitualMorning) != "" {
			t.Fatalf("stale window ran: lines %d, provider %d, claim %v, tries %q",
				len(env.lines()), len(env.provider.calls()), env.mr.Exists(env.claimKey(chatprompt.RitualMorning)), env.tries(chatprompt.RitualMorning))
		}
		if got := showsUpRitualSkippedCount.Load() - skippedBefore; got != 1 {
			t.Fatalf("skipped counter moved by %d, want 1", got)
		}
	})

	t.Run("exact-multiple page wraps in the same tick without returning empty", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		chatSwap(t, &showsUpRitualPage, 1)
		first := showsUpRitualNextPage(chatContext())
		if len(first) != 1 || first[0].ChatID != env.chatID {
			t.Fatalf("first page = %+v, want [%d]", first, env.chatID)
		}
		second := showsUpRitualNextPage(chatContext())
		if len(second) != 1 || second[0].ChatID != env.chatID {
			t.Fatalf("wrapped page = %+v, want [%d] in the same tick", second, env.chatID)
		}
	})

	t.Run("a ritual reserves only group and global budgets without a user slot", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		env.heard()
		env.cycle()
		if len(env.lines()) != 1 {
			t.Fatalf("ritual lines = %d, want 1", len(env.lines()))
		}
		userPrefix := chatKeyPrefix + chatRitualBudgetFamily + ":u:"
		chatPrefix := chatKeyPrefix + chatRitualBudgetFamily + ":c:"
		globalPrefix := chatKeyPrefix + chatRitualBudgetFamily + ":g:"
		var sawChat, sawGlobal bool
		for _, k := range env.mr.Keys() {
			if strings.HasPrefix(k, userPrefix) {
				t.Fatalf("unexpected ritual user budget key %s", k)
			}
			if strings.HasPrefix(k, chatPrefix) {
				sawChat = true
			}
			if strings.HasPrefix(k, globalPrefix) {
				sawGlobal = true
			}
		}
		if !sawChat || !sawGlobal {
			t.Fatalf("missing ritual budget keys: chat=%v global=%v", sawChat, sawGlobal)
		}
	})
}

// TestShowsUpSeenWatch: the conversation watcher notes a member's message for the rituals only through the update's
// memo and only while a ritual is on (P39-16), and an addressed reply to a ritual line is noted by the conversation job
// with no read of its own.
func TestShowsUpSeenWatch(t *testing.T) {
	t.Run("rituals off: no read of its own and no Redis call", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		if err := presence.SetRitualMorning(context.Background(), env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		alice := env.member("Alice")
		if err := env.rc.Ping(context.Background()).Err(); err != nil { // open the connection before counting
			t.Fatal(err)
		}
		env.reads.Store(0)
		before := env.mr.CommandCount()
		env.deliver(env.message(alice, "just chatting"))
		if got := env.reads.Load(); got != 1 {
			t.Fatalf("presence settings reads = %d, want the reaction watcher's 1", got)
		}
		if got := env.mr.CommandCount() - before; got != 0 {
			t.Fatalf("Redis commands = %d, want 0 with rituals off", got)
		}
	})

	t.Run("a ritual on: one SET, and still the one read", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		alice := env.member("Alice")
		if err := env.rc.Ping(context.Background()).Err(); err != nil { // open the connection before counting
			t.Fatal(err)
		}
		env.reads.Store(0)
		before := env.mr.CommandCount()
		env.deliver(env.message(alice, "just chatting"))
		if got := env.reads.Load(); got != 1 {
			t.Fatalf("presence settings reads = %d, want 1", got)
		}
		if got := env.mr.CommandCount() - before; got != 1 {
			t.Fatalf("Redis commands = %d, want the one SET", got)
		}
		if seen, _ := env.mr.Get(showsUpSeenKey(env.chatID)); seen != strconv.FormatInt(env.clock().Unix(), 10) {
			t.Fatalf("seen = %q, want the clock's unix time", seen)
		}
		if ttl := env.mr.TTL(showsUpSeenKey(env.chatID)); ttl != showsUpRitualSeenTTL {
			t.Fatalf("seen TTL = %v, want %v", ttl, showsUpRitualSeenTTL)
		}
	})

	t.Run("an addressed reply to the morning line is noted by the conversation job", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		if err := chatRememberOwn(env.rc, env.chatID, 400); err != nil {
			t.Fatal(err)
		}
		alice := env.member("Alice")
		msg := env.message(alice, "morning to you too")
		msg.ReplyToMessage = &gotgbot.Message{MessageId: 400, Date: msg.Date, Chat: msg.Chat, Text: "Good morning.",
			From: &gotgbot.User{Id: env.bot.Id, IsBot: true, FirstName: "Xenobot-72"}}
		env.reads.Store(0)
		env.deliver(msg)
		if got := len(env.sends()); got != 1 {
			t.Fatalf("conversation replies = %d, want 1", got)
		}
		if got := env.reads.Load(); got != 1 {
			t.Fatalf("presence settings reads = %d, want the reply's one", got)
		}
		if seen, _ := env.mr.Get(showsUpSeenKey(env.chatID)); seen != strconv.FormatInt(env.clock().Unix(), 10) {
			t.Fatalf("seen = %q after an addressed reply, want the clock's unix time", seen)
		}
	})
}

// TestShutdownEndsChatRitual: the ritual lane is one of the lanes StopChat drains: a ritual inside its provider call is
// ended by StopChat inside its wait, sends nothing and gives the day's claim back, and a ritual offered while the pool
// drains is not queued.
func TestShutdownEndsChatRitual(t *testing.T) {
	env := newShowsUpRitualEnv(t)
	chatSwap(t, &chatStopWait, 2*time.Second)
	started := make(chan struct{})
	env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
		close(started)
		<-ctx.Done()
		return chatAnswer{}, ctx.Err()
	})
	restoreChatPool(t)
	env.heard()
	day := env.clock().In(chatClockOf(env.chatID)).Format("20060102")
	task := chatRitualTask{bot: env.bot, chatID: env.chatID, kind: chatprompt.RitualMorning, day: day}
	if !chatRitualEnqueue(task) {
		t.Fatal("the ritual job was not queued")
	}
	<-started
	if !StopChat() {
		t.Fatal("StopChat timed out")
	}
	if got := len(env.lines()); got != 0 {
		t.Fatalf("a cut-off ritual sent %d lines", got)
	}
	if env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) {
		t.Fatal("a cut-off ritual kept the day's claim")
	}
	skipped := showsUpRitualSkippedCount.Load()
	if chatRitualEnqueue(task) {
		t.Fatal("a ritual was queued while draining")
	}
	if showsUpRitualSkippedCount.Load() != skipped+1 {
		t.Fatal("the late ritual was not counted as skipped")
	}
	if got := runShowsUpRitualCycle(chatContext(), env.bot); got != 0 {
		t.Fatalf("a cycle while draining handed %d rituals", got)
	}
}

func TestShowsUpRitualCustomHoursAndContext(t *testing.T) {
	t.Run("custom morning and night hours honor configured slots", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		ctx := context.Background()
		if err := presence.SetRitualMorningHour(ctx, env.chatID, 7, 1); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetRitualNight(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetRitualNightHour(ctx, env.chatID, 19, 1); err != nil {
			t.Fatal(err)
		}

		// Default 09:xx must not fire when MorningHour=7.
		env.heard()
		if got := env.cycle(); got != 0 {
			t.Fatalf("default 09:xx handed %d when MorningHour=7", got)
		}

		// Configured 07:xx fires.
		loc, _ := time.LoadLocation("Europe/Kyiv")
		env.at(time.Date(2026, time.December, 2, 7, showsUpRitualOffset(env.chatID)+1, 0, 0, loc))
		env.heard()
		env.provider.script(chatAnswerText("Early shift check-in."))
		if got := env.cycle(); got != 1 || len(env.lines()) != 1 {
			t.Fatalf("07:xx handed %d, lines %d; want 1 and 1", got, len(env.lines()))
		}

		// Configured 19:xx fires.
		env.at(time.Date(2026, time.December, 2, 19, showsUpRitualOffset(env.chatID)+1, 0, 0, loc))
		env.heard()
		env.provider.script(chatAnswerText("Evening shift wrap-up."))
		if got := env.cycle(); got != 1 || len(env.lines()) != 2 {
			t.Fatalf("19:xx handed %d, lines %d; want 1 and 2", got, len(env.lines()))
		}
	})

	t.Run("lore requires both LogEnabled and LoreEnabled; topics are injected cleanly", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		ctx := context.Background()
		if _, err := grouplore.ReplaceIf(ctx, env.chatID, grouplore.Lore{}, []string{"Fridays are pizza day", "nigger"}, 10); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetLoreEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetChimeTopics(ctx, env.chatID, "telemetry, coffee", 1); err != nil {
			t.Fatal(err)
		}
		// LogEnabled=false -> lore MUST NOT be read or injected.
		if err := chatconv.SetLogEnabled(ctx, env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		env.heard()
		env.provider.script(chatAnswerText("Morning crew."), chatAnswerText("Morning crew with lore."))
		if got := env.cycle(); got != 1 {
			t.Fatalf("cycle without log = %d, want 1", got)
		}
		calls := env.provider.calls()
		if len(calls) != 1 || strings.Contains(calls[0].User, "Fridays are pizza day") || !strings.Contains(calls[0].User, "telemetry, coffee") {
			t.Fatalf("prompt with LogEnabled=false unexpected:\n%s", calls[0].User)
		}

		// Next day with LogEnabled=true -> clean lore injected, blocked item scrubbed.
		env.at(showsUpRitualMorningAt(t, env.chatID, "Europe/Kyiv", 2026, time.December, 3, 2*time.Minute))
		if err := chatconv.SetLogEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		env.heard()
		if got := env.cycle(); got != 1 {
			t.Fatalf("cycle with log = %d, want 1", got)
		}
		calls = env.provider.calls()
		if len(calls) != 2 || !strings.Contains(calls[1].User, "Fridays are pizza day") || strings.Contains(calls[1].User, "nigger") {
			t.Fatalf("prompt with LogEnabled=true unexpected:\n%s", calls[1].User)
		}
	})
}

func TestShowsUpRitualThreadDeliveryAndSelfHeal(t *testing.T) {
	t.Run("posts to RitualThreadID, records bot turn in topic, and self-heals on 400 thread not found", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		chatSwap(t, &chatRitualChatHourlyBudget, int64(5))
		ctx := context.Background()
		const topicID int64 = 77
		if err := presence.SetRitualThreadID(ctx, env.chatID, topicID, 1); err != nil {
			t.Fatal(err)
		}
		env.heard()
		env.provider.script(chatAnswerText("Topic check-in."))
		if got := env.cycle(); got != 1 {
			t.Fatalf("topic cycle = %d, want 1", got)
		}
		lines := env.lines()
		if len(lines) != 1 || fmt.Sprint(lines[0]["message_thread_id"]) != "77" {
			t.Fatalf("topic ritual lines = %+v, want message_thread_id=77", lines)
		}
		entries := chatReadHistoryEntriesThread(ctx, env.rc, env.chatID, topicID)
		if len(entries) != 1 || entries[0].Text != "Topic check-in." {
			t.Fatalf("topic bot turn = %+v, want Topic check-in.", entries)
		}

		// Next day with deleted topic returning 400 -> self-heals RitualThreadID to 0 without failing breaker.
		env.at(showsUpRitualMorningAt(t, env.chatID, "Europe/Kyiv", 2026, time.December, 3, 2*time.Minute))
		env.heard()
		failedBefore := showsUpRitualFailedCount.Load()
		env.client.mu.Lock()
		env.client.errors["sendMessage"] = &gotgbot.TelegramError{Method: "sendMessage", Code: 400, Description: "Bad Request: message thread not found"}
		env.client.mu.Unlock()
		env.provider.script(chatAnswerText("Fallback morning."), chatAnswerText("Fallback morning."))
		env.cycle()

		if showsUpRitualFailedCount.Load() != failedBefore {
			t.Fatalf("400 thread-not-found incremented failed count: %d -> %d", failedBefore, showsUpRitualFailedCount.Load())
		}
		fresh, err := presence.GetFresh(ctx, env.chatID)
		if err != nil || fresh.RitualThreadID != 0 {
			t.Fatalf("self-heal RitualThreadID = %d (err=%v), want 0", fresh.RitualThreadID, err)
		}

		// Clear mock error, next minute retries in General (thread 0).
		env.client.mu.Lock()
		delete(env.client.errors, "sendMessage")
		env.client.mu.Unlock()
		env.at(env.clock().Add(time.Minute))
		env.cycle()
		lines = env.lines()
		if len(lines) != 3 || lines[2]["message_thread_id"] != nil {
			t.Fatalf("healed General lines = %+v, want 3 calls with last in General", lines)
		}
	})

	t.Run("chatIsThreadNotFound matches Telegram TOPIC_CLOSED", func(t *testing.T) {
		for _, desc := range []string{"Bad Request: TOPIC_CLOSED", "Bad Request: TOPIC_DELETED", "Bad Request: message thread not found"} {
			if !chatIsThreadNotFound(&gotgbot.TelegramError{Code: 400, Description: desc}) {
				t.Errorf("chatIsThreadNotFound(%q) = false, want true", desc)
			}
		}
	})
}

func TestShowsUpWeeklyDigest(t *testing.T) {
	t.Run("deduplicates per ISO week, gates on LogEnabled, scrubs PII/lexguard, and runs chatGuardEnforce", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		ctx := context.Background()
		if err := presence.SetRitualMorning(ctx, env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetWeeklyDigest(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetDigestWeekday(ctx, env.chatID, int(time.Sunday), 1); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetDigestHour(ctx, env.chatID, 20, 1); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetRitualThreadID(ctx, env.chatID, 88, 1); err != nil {
			t.Fatal(err)
		}

		loc, _ := time.LoadLocation("Europe/Kyiv")
		sunday := time.Date(2026, time.December, 6, 20, showsUpRitualOffset(env.chatID)+1, 0, 0, loc)
		env.at(sunday)

		// Seed 19 logged messages (below showsUpDigestMinMessages = 20): including PII and one lexguard-blocked line.
		seed := []struct {
			uid  int64
			name string
			text string
		}{
			{999111, "Alice", "Checking @bob_handle and https://example.com lift schedule"},
			{999222, "Bob", "East corridor coffee machine is fixed"},
			{999333, "Cara", "nigger"},
		}
		for i := len(seed); i < 19; i++ {
			seed = append(seed, struct {
				uid  int64
				name string
				text string
			}{int64(999400 + i), "Member", fmt.Sprintf("Routine deck inspection %d", i)})
		}
		for i, item := range seed {
			if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{
				MessageID: int64(500 + i),
				UserID:    item.uid,
				Name:      item.name,
				Text:      item.text,
				At:        sunday.Add(-time.Duration(i+1) * time.Minute).Unix(),
			}); err != nil {
				t.Fatal(err)
			}
		}

		// With 19 messages (< 20) and LogEnabled=true -> stays silent without calling provider.
		if err := chatconv.SetLogEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		env.cycle()
		if len(env.provider.calls()) != 0 || len(env.lines()) != 0 {
			t.Fatalf("digest ran with 19 messages (< 20): %d calls, %d lines", len(env.provider.calls()), len(env.lines()))
		}

		// Add 20th logged message to meet showsUpDigestMinMessages = 20.
		if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{
			MessageID: 520,
			UserID:    999444,
			Name:      "Dan",
			Text:      "Telemetry calibration passed",
			At:        sunday.Add(-time.Hour).Unix(),
		}); err != nil {
			t.Fatal(err)
		}

		// With LogEnabled=false -> skipped without calling provider.
		if err := chatconv.SetLogEnabled(ctx, env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		env.cycle()
		if len(env.provider.calls()) != 0 {
			t.Fatalf("digest called provider when LogEnabled=false: %d calls", len(env.provider.calls()))
		}

		// Enable LogEnabled -> digest runs, passes chatGuardEnforce, posts to thread 88, sets ISO week latch.
		if err := chatconv.SetLogEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		env.provider.script(
			chatAnswerText("Weekly Facility Digest:\n- nigger"),
			chatAnswerText("Weekly Facility Digest:\n- Lift schedule checked.\n- Coffee machine repaired.\n- Telemetry calibrated."),
		)
		if got := env.cycle(); got != 1 {
			t.Fatalf("digest cycle handed %d, want 1", got)
		}
		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("expected 1 initial + 1 guard retry provider calls, got %d", len(calls))
		}
		for _, forbidden := range []string{"999111", "999222", "@bob_handle", "https://example.com", "nigger"} {
			if strings.Contains(calls[0].User, forbidden) {
				t.Fatalf("digest prompt leaked %q:\n%s", forbidden, calls[0].User)
			}
		}
		if !strings.Contains(calls[0].User, "Alice:") || !strings.Contains(calls[0].User, "Dan:") {
			t.Fatalf("digest prompt missing anonymized first names:\n%s", calls[0].User)
		}
		lines := env.lines()
		if len(lines) != 1 || fmt.Sprint(lines[0]["message_thread_id"]) != "88" {
			t.Fatalf("digest lines = %+v, want 1 post in thread 88", lines)
		}
		isoYear, isoWeek := sunday.ISOWeek()
		if !env.mr.Exists(presenceDigestDoneKey(env.chatID, isoYear, isoWeek)) {
			t.Fatal("ISO-week digest done key not set after send")
		}

		// Second tick in the same ISO week -> deduplicated.
		env.at(sunday.Add(time.Minute))
		if got := env.cycle(); got != 0 || len(env.lines()) != 1 {
			t.Fatalf("duplicate digest tick handed %d, lines %d; want 0 and 1", got, len(env.lines()))
		}
	})
}

func TestShutdownEndsShowsUpDigest(t *testing.T) {
	env := newShowsUpRitualEnv(t)
	ctx := context.Background()
	if err := presence.SetRitualMorning(ctx, env.chatID, false, 1); err != nil {
		t.Fatal(err)
	}
	if err := presence.SetWeeklyDigest(ctx, env.chatID, true, 1); err != nil {
		t.Fatal(err)
	}
	if err := chatconv.SetLogEnabled(ctx, env.chatID, true, 1); err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Europe/Kyiv")
	sunday := time.Date(2026, time.December, 6, 20, showsUpRitualOffset(env.chatID)+1, 0, 0, loc)
	env.at(sunday)
	for i := range 20 {
		if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{
			MessageID: int64(600 + i), UserID: int64(10 + i), Name: "Member", Text: "Routine status report", At: sunday.Add(-time.Hour).Unix(),
		}); err != nil {
			t.Fatal(err)
		}
	}

	chatSwap(t, &chatStopWait, 2*time.Second)
	started := make(chan struct{})
	env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
		close(started)
		<-ctx.Done()
		return chatAnswer{}, ctx.Err()
	})
	restoreChatPool(t)
	if got := runShowsUpRitualCycle(chatContext(), env.bot); got != 1 {
		t.Fatalf("digest cycle handed %d, want 1", got)
	}
	<-started
	if !StopChat() {
		t.Fatal("StopChat timed out waiting for weekly digest")
	}
	if got := len(env.lines()); got != 0 {
		t.Fatalf("cut-off digest sent %d lines", got)
	}
	isoYear, isoWeek := sunday.ISOWeek()
	if env.mr.Exists(presenceDigestDoneKey(env.chatID, isoYear, isoWeek)) {
		t.Fatal("cut-off digest set ISO-week done key")
	}
}

