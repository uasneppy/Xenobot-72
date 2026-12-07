//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

const (
	followupTestThread = 42
	followupTestReply  = "<reply>How did the exam go?</reply>"
)

// followupClient sits between the bot and the Telegram fake and refuses getChatMember and sendMessage
// with a scripted error, counting how many sends were attempted.
type followupClient struct {
	gotgbot.BotClient
	mu       sync.Mutex
	memberEr error
	sendEr   error
	attempts int
}

func (c *followupClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	c.mu.Lock()
	var err error
	switch method {
	case "getChatMember":
		err = c.memberEr
	case "sendMessage":
		c.attempts++
		err = c.sendEr
	}
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

func (c *followupClient) set(member, send error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.memberEr, c.sendEr, c.attempts = member, send, 0
}

func (c *followupClient) sendAttempts() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.attempts
}

// followupEnv is the memories environment with follow-ups and the message log on, the worker's clock and
// the group's zone settable, and a Telegram client that can refuse getChatMember and sendMessage.
type followupEnv struct {
	*chatEnv
	wrap *followupClient
	mu   sync.Mutex
	now  time.Time
	zone string
}

// followupDefaultNow is 11:00 on Tuesday 2026-12-01 in Europe/Kyiv.
func followupDefaultNow(t *testing.T) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	return time.Date(2026, 12, 1, 11, 0, 0, 0, loc)
}

func (e *followupEnv) at(now time.Time, zone string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now, e.zone = now, zone
}

func (e *followupEnv) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

// reset puts the group, Redis, the rows, the provider script and the client back to the state every case starts from.
func (e *followupEnv) reset() {
	e.t.Helper()
	ctx := context.Background()
	e.mr.FlushAll()
	_ = followup.DeleteChat(ctx, e.chatID)
	e.wrap.set(nil, nil)
	e.provider = &chatFakeProvider{}
	e.at(followupDefaultNow(e.t), "Europe/Kyiv")
	for name, err := range map[string]error{
		"enabled":   chatconv.SetEnabled(ctx, e.chatID, true, 1),
		"memories":  chatconv.SetMemoriesEnabled(ctx, e.chatID, true, 1),
		"log":       chatconv.SetLogEnabled(ctx, e.chatID, true, 1),
		"audience":  chatconv.SetAudience(ctx, e.chatID, chatconv.AudienceEveryone, 1),
		"followups": presence.SetFollowupsEnabled(ctx, e.chatID, true, 1),
	} {
		if err != nil {
			e.t.Fatalf("reset %s: %v", name, err)
		}
	}
}

func newFollowupEnv(t *testing.T) *followupEnv {
	t.Helper()
	base := newChatMemoryEnv(t)
	env := &followupEnv{chatEnv: base}
	env.wrap = &followupClient{BotClient: base.fake}
	base.bot.BotClient = env.wrap
	chatSwap(t, &followupNow, env.clock)
	mreqSwap(t, &chatTimezoneLookup, func(context.Context, int64) (string, error) {
		env.mu.Lock()
		defer env.mu.Unlock()
		return env.zone, nil
	})
	chatSwap(t, &followupUserHourlyBudget, followupUserHourlyBudget)
	chatSwap(t, &followupTick, followupTick)
	env.reset()
	t.Cleanup(func() {
		_ = followup.DeleteChat(context.Background(), env.chatID)
		db.DB.Where("chat_id = ?", env.chatID).Delete(&models.ChatPresence{})
		cache.DeleteCache(presence.CacheKey(env.chatID))
	})
	return env
}

// followupSeed stores one due follow-up of a member (in topic followupTestThread) and makes the fake answer
// that the member is in the group.
func followupSeed(t *testing.T, env *followupEnv, userID, msgID int64, eventOn string) models.ChatFollowup {
	t.Helper()
	result, err := followup.Add(context.Background(), followup.Entry{
		ChatID: env.chatID, UserID: userID, MessageID: msgID, ThreadID: followupTestThread,
		What: "has an exam", EventOn: eventOn, DueAt: env.clock().Add(-time.Hour),
	})
	if err != nil || result != followup.Added {
		t.Fatalf("followup.Add = %v, %v", result, err)
	}
	env.fake.setStatus(userID, "member")
	rows := chatFollowupRows(t, env.chatID)
	for _, row := range rows {
		if row.UserID == userID && row.MessageID == msgID {
			return row
		}
	}
	t.Fatalf("the seeded row is missing: %+v", rows)
	return models.ChatFollowup{}
}

func (e *followupEnv) cycle() int {
	e.t.Helper()
	return runFollowupCycle(context.Background(), e.bot)
}

// only returns the one row left, failing when there is none or more.
func (e *followupEnv) only() models.ChatFollowup {
	e.t.Helper()
	rows := chatFollowupRows(e.t, e.chatID)
	if len(rows) != 1 {
		e.t.Fatalf("follow-up rows = %d, want 1: %+v", len(rows), rows)
	}
	return rows[0]
}

func (e *followupEnv) wantGone(why string) {
	e.t.Helper()
	if rows := chatFollowupRows(e.t, e.chatID); len(rows) != 0 {
		e.t.Fatalf("%s: the row was not deleted: %+v", why, rows)
	}
}

func (e *followupEnv) wantNoSend(why string) {
	e.t.Helper()
	if sends := e.sends(); len(sends) != 0 || e.wrap.sendAttempts() != 0 {
		e.t.Fatalf("%s: sends = %q, attempts = %d", why, sends, e.wrap.sendAttempts())
	}
}

// wantPending asserts the one row is pending, unclaimed, has the attempts and is due at want.
func (e *followupEnv) wantPending(why string, attempts int16, want time.Time) {
	e.t.Helper()
	row := e.only()
	if row.State != models.ChatFollowupPending || row.ClaimToken != "" {
		e.t.Fatalf("%s: row = %+v, want pending and unclaimed", why, row)
	}
	if row.Attempts != attempts {
		e.t.Errorf("%s: attempts = %d, want %d", why, row.Attempts, attempts)
	}
	if !row.DueAt.Equal(want) {
		e.t.Errorf("%s: due_at = %s, want %s", why, row.DueAt.UTC(), want.UTC())
	}
}

func (e *followupEnv) gapKeyExists() bool {
	return e.rc.Exists(context.Background(), presenceFollowupGapKey(e.chatID)).Val() == 1
}

func (e *followupEnv) script(steps ...func(context.Context, chatRequest) (chatAnswer, error)) {
	e.provider.script(steps...)
}

func followupGated(started, release chan struct{}, text string) func(context.Context, chatRequest) (chatAnswer, error) {
	return func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
		close(started)
		select {
		case <-release:
			return chatAnswer{Text: text}, nil
		case <-ctx.Done():
			return chatAnswer{}, ctx.Err()
		}
	}
}

func followupRestorePool() {
	chatJobs.wait()
	chatDraining.Store(false)
	chatPoolContext.mu.Lock()
	chatPoolContext.ctx, chatPoolContext.cancel = context.WithCancel(context.Background())
	chatPoolContext.mu.Unlock()
}

// TestFollowupWorkerSends: a due follow-up asks the model for one line and posts it once, as a reply to the
// member's own message in its topic, with no @, then the row is gone and the day is counted.
func TestFollowupWorkerSends(t *testing.T) {
	env := newFollowupEnv(t)
	alice := env.member("Alice")
	row := followupSeed(t, env, alice.Id, 777, "2026-11-30")
	env.script(chatAnswerText(followupTestReply))

	if claimed := env.cycle(); claimed != 1 {
		t.Fatalf("claimed = %d, want 1", claimed)
	}
	calls := env.provider.calls()
	if len(calls) != 1 {
		t.Fatalf("provider calls = %d, want 1", len(calls))
	}
	call := calls[0]
	instruction := chatprompt.FollowupDynamic(chatprompt.Chat{})
	instruction = instruction[strings.LastIndex(instruction, "\n\n"):]
	code, own := chatLanguageName(context.Background(), row.ChatID)
	replyLanguage := chatprompt.ReplyLanguageName(code, own)
	switch {
	case call.Static != chatprompt.StaticFor(code):
		t.Error("the static text is not the shared persona text of the group's language")
	case !strings.Contains(call.Dynamic, chatprompt.ReplyLanguageLine(replyLanguage)):
		t.Errorf("the dynamic text lacks the reply language instruction:\n%s", call.Dynamic)
	case !strings.HasSuffix(call.User, chatprompt.ReplyLanguageReminder(replyLanguage)):
		t.Errorf("the user text does not end with the reply language reminder:\n%s", call.User)
	case !strings.HasSuffix(call.Dynamic, instruction):
		t.Errorf("the dynamic text does not end with the follow-up instruction:\n%s", call.Dynamic)
	case !strings.Contains(call.User, row.What) || !strings.Contains(call.User, chatprompt.ReplyNote):
		t.Errorf("the user text lacks the plan or the reply note:\n%s", call.User)
	case call.MaxTokens != chatprompt.FollowupMaxTokens:
		t.Errorf("max tokens = %d", call.MaxTokens)
	}
	for _, forbidden := range []string{"Alice", fmt.Sprint(alice.Id)} {
		if strings.Contains(call.Static+call.Dynamic+call.User, forbidden) {
			t.Errorf("the request names %q", forbidden)
		}
	}

	sends := env.client.callsFor("sendMessage")
	if len(sends) != 1 {
		t.Fatalf("sends = %d, want 1", len(sends))
	}
	params := sends[0].Params
	if text := fmt.Sprint(params["text"]); text != "How did the exam go?" || strings.Contains(text, "@") {
		t.Errorf("text = %q", text)
	}
	reply := chatReplyTo(t, params)
	if reply.MessageId != 777 || reply.AllowSendingWithoutReply {
		t.Errorf("reply parameters = %+v, want message 777 and no send without reply", reply)
	}
	if fmt.Sprint(params["message_thread_id"]) != fmt.Sprint(followupTestThread) {
		t.Errorf("thread = %v, want %d", params["message_thread_id"], followupTestThread)
	}
	env.wantGone("after the send")

	ctx := context.Background()
	if _, err := env.rc.ZScore(ctx, chatMineKey(env.chatID), "9001").Result(); err != nil {
		t.Errorf("the sent line is not in the mine set: %v", err)
	}
	turns := chatReadHistoryThread(ctx, env.rc, env.chatID, followupTestThread)
	if len(turns) != 1 || !turns[0].Bot || turns[0].Text != "How did the exam go?" {
		t.Errorf("topic %d transcript = %+v, want one bot turn with follow-up text", followupTestThread, turns)
	}
	if n := env.rc.LLen(ctx, chatHistoryKey(env.chatID)).Val(); n != 0 {
		t.Errorf("General transcript holds %d entries, want none", n)
	}
	if got := env.rc.Get(ctx, presenceFollowupDayKey(env.chatID, "20261201")).Val(); got != "1" {
		t.Errorf("day key = %q, want 1", got)
	}
	if followupSentCount.Load() == 0 {
		t.Error("the sent counter did not move")
	}
}

// TestFollowupWorkerWindow: a line goes out only between 09:00 and 21:00 in the group's zone; outside it the
// row waits for the next 10:00 there. The day-after due time keeps the group's own hour across a DST change.
func TestFollowupWorkerWindow(t *testing.T) {
	env := newFollowupEnv(t)
	auckland, err := time.LoadLocation("Pacific/Auckland")
	if err != nil {
		t.Fatal(err)
	}
	alice := env.member("Alice")

	t.Run("evening waits for tomorrow morning", func(t *testing.T) {
		env.reset()
		env.at(time.Date(2026, 12, 1, 22, 30, 0, 0, auckland), "Pacific/Auckland")
		followupSeed(t, env, alice.Id, 701, "2026-11-30")
		env.cycle()
		if len(env.provider.calls()) != 0 {
			t.Fatal("a provider call outside the window")
		}
		env.wantNoSend("outside the window")
		env.wantPending("22:30", 0, time.Date(2026, 12, 2, 10, 0, 0, 0, auckland))
	})
	t.Run("early morning waits for ten", func(t *testing.T) {
		env.reset()
		env.at(time.Date(2026, 12, 1, 8, 0, 0, 0, auckland), "Pacific/Auckland")
		followupSeed(t, env, alice.Id, 702, "2026-11-30")
		env.cycle()
		if len(env.provider.calls()) != 0 {
			t.Fatal("a provider call outside the window")
		}
		env.wantPending("08:00", 0, time.Date(2026, 12, 1, 10, 0, 0, 0, auckland))
	})
	t.Run("due time keeps the local hour across a DST change", func(t *testing.T) {
		newYork, err := time.LoadLocation("America/New_York")
		if err != nil {
			t.Fatal(err)
		}
		eventOn, err := time.ParseInLocation("2006-01-02", "2027-03-13", newYork)
		if err != nil {
			t.Fatal(err)
		}
		due := chatFollowupDue(eventOn, newYork)
		if due.In(newYork).Hour() != 10 || due.UTC().Hour() != 14 {
			t.Errorf("due = %s (UTC %s), want 10:00 EDT = 14:00 UTC", due.In(newYork), due.UTC())
		}
	})
	t.Run("crossing 21:00 during the provider call defers to tomorrow morning", func(t *testing.T) {
		env.reset()
		env.at(time.Date(2026, 12, 1, 20, 59, 50, 0, auckland), "Pacific/Auckland")
		followupSeed(t, env, alice.Id, 703, "2026-11-30")
		env.provider.script(func(ctx context.Context, req chatRequest) (chatAnswer, error) {
			env.at(time.Date(2026, 12, 1, 21, 0, 15, 0, auckland), "Pacific/Auckland")
			return chatAnswerText("<reply>How did it go?</reply>")(ctx, req)
		})
		env.cycle()
		if len(env.provider.calls()) != 1 {
			t.Fatalf("provider calls = %d, want 1", len(env.provider.calls()))
		}
		env.wantNoSend("window closed during provider call")
		env.wantPending("after 21:00", 0, time.Date(2026, 12, 2, 10, 0, 0, 0, auckland))
	})
}

// TestFollowupWorkerDrops: every reason a follow-up must not be asked deletes the row and sends nothing.
func TestFollowupWorkerDrops(t *testing.T) {
	env := newFollowupEnv(t)
	alice := env.member("Alice")
	drop := func(name string, setup func(t *testing.T), eventOn string, script ...func(context.Context, chatRequest) (chatAnswer, error)) {
		attempted := name == "send fails with an unknown outcome" || name == "source deleted after the provider call"
		t.Run(name, func(t *testing.T) {
			env.reset()
			if setup != nil {
				setup(t)
			}
			followupSeed(t, env, alice.Id, 710, eventOn)
			env.script(script...)
			env.cycle()
			env.wantGone(name)
			if attempted {
				// The send was tried once and refused: nothing was delivered and nothing is tried again.
				if sends := env.sends(); len(sends) != 0 || env.wrap.sendAttempts() != 1 {
					t.Fatalf("%s: delivered = %q, attempts = %d, want none delivered and one attempt", name, sends, env.wrap.sendAttempts())
				}
				return
			}
			env.wantNoSend(name)
		})
	}
	const stale, fresh = "2026-11-20", "2026-11-30"
	drop("overdue", nil, stale)
	drop("staff group", func(t *testing.T) {
		chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{} })
	}, fresh)
	drop("follow-ups off", func(t *testing.T) {
		if err := presence.SetFollowupsEnabled(context.Background(), env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
	}, fresh)
	drop("memories off", func(t *testing.T) {
		if err := chatconv.SetMemoriesEnabled(context.Background(), env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
	}, fresh)
	drop("getChatMember 400", func(t *testing.T) {
		env.wrap.set(&gotgbot.TelegramError{Method: "getChatMember", Code: 400, Description: "Bad Request: user not found"}, nil)
	}, fresh)
	drop("audience refuses", func(t *testing.T) {
		if err := chatconv.SetAudience(context.Background(), env.chatID, chatconv.AudienceAdminsApproved, 1); err != nil {
			t.Fatal(err)
		}
	}, fresh)
	drop("empty reply", nil, fresh, chatAnswerText("<reply></reply>"))
	drop("source deleted after the provider call", nil, fresh, func(context.Context, chatRequest) (chatAnswer, error) {
		env.markDeleted(710)
		return chatAnswer{Text: followupTestReply}, nil
	})
	drop("send fails with an unknown outcome", func(t *testing.T) {
		env.wrap.set(nil, &gotgbot.TelegramError{Method: "sendMessage", Code: 500, Description: "Internal Server Error"})
	}, fresh, chatAnswerText(followupTestReply))

	// The live status is answered by the Telegram fake per user, so these cases set it after the seed.
	for _, status := range []string{"left", "kicked", "restricted"} {
		t.Run("member "+status, func(t *testing.T) {
			env.reset()
			followupSeed(t, env, alice.Id, 711, fresh)
			env.fake.setStatus(alice.Id, status)
			env.cycle()
			env.wantGone(status)
			env.wantNoSend(status)
			if len(env.provider.calls()) != 0 {
				t.Errorf("%s: the provider was asked for a member who is not here", status)
			}
		})
	}
}

// TestFollowupWorkerDefers: what can pass keeps the row pending, with its attempts and next due time as the
// design says, and gives the gap back when nothing was said.
func TestFollowupWorkerDefers(t *testing.T) {
	env := newFollowupEnv(t)
	alice := env.member("Alice")
	ctx := context.Background()
	const eventOn = "2026-11-30"
	plus := func(d time.Duration) time.Time { return env.clock().Add(d) }
	kyiv := func() *time.Location { return env.clock().Location() }

	t.Run("lockdown", func(t *testing.T) {
		env.reset()
		chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return &models.ChatLockdown{}, nil })
		followupSeed(t, env, alice.Id, 720, eventOn)
		env.cycle()
		env.wantNoSend("lockdown")
		env.wantPending("lockdown", 0, plus(followupRetryWait))
	})
	t.Run("getChatMember 500", func(t *testing.T) {
		env.reset()
		followupSeed(t, env, alice.Id, 721, eventOn)
		env.wrap.set(&gotgbot.TelegramError{Method: "getChatMember", Code: 500, Description: "Internal Server Error"}, nil)
		env.cycle()
		env.wantNoSend("member 500")
		env.wantPending("member 500", 0, plus(followupBusyWait))
	})
	t.Run("approvals unreadable", func(t *testing.T) {
		env.reset()
		if err := chatconv.SetAudience(ctx, env.chatID, chatconv.AudienceAdminsApproved, 1); err != nil {
			t.Fatal(err)
		}
		chatSwap(t, &chatAudienceApproved, func(context.Context, int64, int64) (bool, error) { return false, errors.New("db down") })
		followupSeed(t, env, alice.Id, 728, eventOn)
		env.cycle()
		env.wantNoSend("approvals unreadable")
		env.wantPending("approvals unreadable", 0, plus(followupBusyWait))
	})
	t.Run("day cap reached", func(t *testing.T) {
		env.reset()
		followupSeed(t, env, alice.Id, 722, eventOn)
		env.rc.Set(ctx, presenceFollowupDayKey(env.chatID, "20261201"), "3", time.Hour)
		env.cycle()
		env.wantNoSend("day cap")
		env.wantPending("day cap", 0, time.Date(2026, 12, 2, 10, 0, 0, 0, kyiv()))
		if len(env.provider.calls()) != 0 {
			t.Error("a provider call after the cap")
		}
	})
	t.Run("gap held", func(t *testing.T) {
		env.reset()
		followupSeed(t, env, alice.Id, 723, eventOn)
		env.rc.Set(ctx, presenceFollowupGapKey(env.chatID), "1", time.Hour)
		env.cycle()
		env.wantNoSend("gap held")
		env.wantPending("gap held", 0, plus(followupGap))
		if !env.gapKeyExists() {
			t.Error("the gap another line holds was deleted")
		}
	})
	t.Run("budget capped", func(t *testing.T) {
		env.reset()
		chatSwap(t, &followupUserHourlyBudget, int64(0))
		followupSeed(t, env, alice.Id, 724, eventOn)
		env.cycle()
		env.wantNoSend("budget")
		env.wantPending("budget", 0, plus(followupRetryWait))
		if env.gapKeyExists() {
			t.Error("the gap was not given back")
		}
	})
	t.Run("provider error", func(t *testing.T) {
		env.reset()
		followupSeed(t, env, alice.Id, 725, eventOn)
		env.script(chatAnswerErr(errors.New("boom")))
		env.cycle()
		env.wantNoSend("provider error")
		env.wantPending("provider error", 1, plus(followupRetryWait))
		if env.gapKeyExists() {
			t.Error("the gap was not given back")
		}
		if failures := chatLoreFailures(chatconv.ProviderAnthropic, env.chatID); failures != 0 {
			t.Errorf("breaker failures = %d, a follow-up never counts one", failures)
		}
		if followupFailedCount.Load() == 0 {
			t.Error("the failed counter did not move")
		}
	})
	t.Run("third provider error deletes the row", func(t *testing.T) {
		env.reset()
		followupSeed(t, env, alice.Id, 726, eventOn)
		env.script(chatAnswerErr(errors.New("one")), chatAnswerErr(errors.New("two")), chatAnswerErr(errors.New("three")))
		for range followupMaxAttempts {
			env.at(env.clock().Add(time.Hour), "Europe/Kyiv")
			env.mr.FlushAll()
			env.cycle()
		}
		env.wantGone("three provider errors")
		env.wantNoSend("three provider errors")
	})
	t.Run("send 429", func(t *testing.T) {
		env.reset()
		followupSeed(t, env, alice.Id, 727, eventOn)
		env.script(chatAnswerText(followupTestReply))
		env.wrap.set(nil, &gotgbot.TelegramError{
			Method: "sendMessage", Code: 429, Description: "Too Many Requests",
			ResponseParams: &gotgbot.ResponseParameters{RetryAfter: 1},
		})
		env.cycle()
		row := env.only()
		if row.State != models.ChatFollowupPending || row.Attempts != 0 || !row.DueAt.Equal(plus(followupBusyWait)) {
			t.Errorf("row after a 429 = %+v, want pending, no attempt, due +10 min", row)
		}
		if env.gapKeyExists() {
			t.Error("the gap was not given back")
		}
	})
	t.Run("breaker paused", func(t *testing.T) {
		env.reset()
		chatSwap(t, &chatBreakers, map[string]*memberReqAIBreaker{
			chatconv.ProviderAnthropic:   newMemberReqAIBreaker(),
			chatconv.ProviderGoogle:      newMemberReqAIBreaker(),
			chatconv.ProviderFeatherless: newMemberReqAIBreaker(),
		})
		chatBreaker(chatconv.ProviderAnthropic).pauseProvider(raidNow(), time.Hour)
		followupSeed(t, env, alice.Id, 728, eventOn)
		env.cycle()
		env.wantNoSend("paused breaker")
		env.wantPending("paused breaker", 0, plus(followupRetryWait))
		if len(env.provider.calls()) != 0 {
			t.Error("a provider call while paused")
		}
		if failures := chatLoreFailures(chatconv.ProviderAnthropic, env.chatID); failures != 0 {
			t.Errorf("breaker failures = %d", failures)
		}
	})
	// Last: it delivers a line, which the cases above would count.
	t.Run("a restricted audience judges the member record the worker already read", func(t *testing.T) {
		env.reset()
		if err := chatconv.SetAudience(ctx, env.chatID, chatconv.AudienceAdminsOnly, 1); err != nil {
			t.Fatal(err)
		}
		// A second, separate lookup that fails must not cost an administrator their follow-up.
		chatSwap(t, &chatLiveMemberRole, func(context.Context, *gotgbot.Bot, int64, int64) (chatMemberRole, error) {
			return chatRoleNone, errors.New("telegram down")
		})
		followupSeed(t, env, alice.Id, 729, eventOn)
		env.fake.setStatus(alice.Id, "administrator")
		env.script(chatAnswerText(followupTestReply))
		env.cycle()
		env.wantGone("administrator under Admins only")
		if sends := env.sends(); len(sends) != 1 {
			t.Fatalf("delivered = %q, want the follow-up", sends)
		}
	})
}

// TestFollowupWorkerForgetDuringCall: a /forgetme or a leave that lands while the provider is thinking
// deletes the row, and the line is never sent.
func TestFollowupWorkerForgetDuringCall(t *testing.T) {
	env := newFollowupEnv(t)
	alice := env.member("Alice")
	followupSeed(t, env, alice.Id, 730, "2026-11-30")
	started, release := make(chan struct{}), make(chan struct{})
	env.script(followupGated(started, release, followupTestReply))

	done := make(chan struct{})
	go func() {
		defer close(done)
		env.cycle()
	}()
	<-started
	if _, err := followup.DeleteMember(context.Background(), env.chatID, alice.Id); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-done
	env.wantNoSend("after a forget during the call")
	env.wantGone("after a forget during the call")
}

// TestFollowupWorkerTwoReplicas: while one replica holds the claim inside its provider call a second cycle
// claims and sends nothing, and the line goes out exactly once.
func TestFollowupWorkerTwoReplicas(t *testing.T) {
	env := newFollowupEnv(t)
	alice := env.member("Alice")
	followupSeed(t, env, alice.Id, 740, "2026-11-30")
	started, release := make(chan struct{}), make(chan struct{})
	env.script(followupGated(started, release, followupTestReply))

	done := make(chan struct{})
	go func() {
		defer close(done)
		env.cycle()
	}()
	<-started
	if claimed := env.cycle(); claimed != 0 {
		t.Fatalf("the second replica claimed %d rows while the first held one", claimed)
	}
	env.wantNoSend("second replica")
	close(release)
	<-done
	if sends := env.sends(); len(sends) != 1 {
		t.Fatalf("sends = %d, want exactly one", len(sends))
	}
	env.wantGone("after the line")
}

// TestFollowupWorkerNoRedis: without Redis nothing is claimed or lost, an overdue row included.
func TestFollowupWorkerNoRedis(t *testing.T) {
	env := newFollowupEnv(t)
	alice := env.member("Alice")
	chatSwap(t, &chatRedisClient, func() *redis.Client { return nil })
	followupSeed(t, env, alice.Id, 750, "2026-11-30")
	if claimed := env.cycle(); claimed != 0 {
		t.Fatalf("claimed = %d without Redis", claimed)
	}
	row := env.only()
	if row.State != models.ChatFollowupPending || row.ClaimToken != "" {
		t.Errorf("row = %+v, want pending and unclaimed", row)
	}
	env.wantNoSend("no Redis")

	// An overdue row is dropped only when Redis is back.
	_ = followup.DeleteChat(context.Background(), env.chatID)
	followupSeed(t, env, alice.Id, 751, "2026-11-01")
	env.cycle()
	if row := env.only(); row.State != models.ChatFollowupPending {
		t.Errorf("an overdue row changed without Redis: %+v", row)
	}
}

// TestFollowupWorkerStale: a claim older than ten minutes belongs to a worker that stopped; the next cycle
// releases it and handles the row at once.
func TestFollowupWorkerStale(t *testing.T) {
	env := newFollowupEnv(t)
	alice := env.member("Alice")
	row := followupSeed(t, env, alice.Id, 760, "2026-11-30")
	claimedAt := env.clock().Add(-11 * time.Minute).UTC()
	if err := db.DB.Model(&models.ChatFollowup{}).Where("id = ?", row.ID).Updates(map[string]any{
		"state": models.ChatFollowupActing, "claim_token": "deadbeefdeadbeefdeadbeefdeadbeef", "claimed_at": claimedAt,
	}).Error; err != nil {
		t.Fatal(err)
	}
	env.script(chatAnswerText(followupTestReply))
	if claimed := env.cycle(); claimed != 1 {
		t.Fatalf("claimed = %d, want the released row", claimed)
	}
	if sends := env.sends(); len(sends) != 1 {
		t.Fatalf("sends = %d, want 1", len(sends))
	}
	env.wantGone("after the stale row was handled")
}

// TestShutdownEndsFollowups: StopChat ends the loop and a call in flight, sends nothing, never deletes the
// row, and a restarted pool can start a new loop; a second start while one runs starts no second.
func TestShutdownEndsFollowups(t *testing.T) {
	env := newFollowupEnv(t)
	chatSwap(t, &chatStopWait, 2*time.Second)
	chatSwap(t, &followupTick, 10*time.Millisecond)
	restoreChatPool(t)
	alice := env.member("Alice")
	followupSeed(t, env, alice.Id, 770, "2026-11-30")
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	env.script(followupGated(started, release, followupTestReply))

	// Registered after the swaps, so it runs before they are restored: no loop outlives the test.
	t.Cleanup(func() {
		chatCancel()
		followupWorkerMu.Lock()
		done := followupWorkerDone
		followupWorkerMu.Unlock()
		if done != nil {
			<-done
		}
	})
	StartFollowupWorker(env.bot)
	followupWorkerMu.Lock()
	first := followupWorkerDone
	followupWorkerMu.Unlock()
	<-started
	if !StopChat() {
		t.Fatal("StopChat timed out")
	}
	select {
	case <-first:
	case <-time.After(time.Second):
		t.Fatal("the loop did not end after StopChat")
	}
	env.wantNoSend("shutdown")
	if rows := chatFollowupRows(t, env.chatID); len(rows) != 1 {
		t.Fatalf("rows after the shutdown = %d, want the one, acting or pending", len(rows))
	}

	// The restored pool starts a new loop, and a second start while it runs starts none.
	followupRestorePool()
	env.provider = &chatFakeProvider{}
	env.mr.FlushAll() // the cut-off call spent the member's hourly unit; a later hour has a fresh one
	StartFollowupWorker(env.bot)
	followupWorkerMu.Lock()
	second := followupWorkerDone
	followupWorkerMu.Unlock()
	if second == first {
		t.Fatal("no new loop started after the pool was restored")
	}
	StartFollowupWorker(env.bot)
	followupWorkerMu.Lock()
	again := followupWorkerDone
	followupWorkerMu.Unlock()
	if again != second {
		t.Error("a second start while a loop runs started another loop")
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(env.client.callsFor("sendMessage")) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(env.client.callsFor("sendMessage")) != 1 {
		t.Errorf("the restarted loop sent %d lines, want 1", len(env.client.callsFor("sendMessage")))
	}
}
