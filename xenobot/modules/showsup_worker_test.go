//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reminder"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// showsUpWorkerClient sits over the remind toolkit's client: it answers forwardMessage itself (the module fake answers
// true, which is no message) with a scripted error or a forwarded copy, fails getChatMember with a scripted error,
// runs a hook once at the next getChatMember before it answers, and records the forwards.
type showsUpWorkerClient struct {
	gotgbot.BotClient
	mu         sync.Mutex
	memberErr  error
	forwardErr error
	onMember   func(ctx context.Context)
	onForward  func(ctx context.Context)
	forwards   []map[string]any
}

func (c *showsUpWorkerClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	switch method {
	case "getChatMember":
		c.mu.Lock()
		hook, err := c.onMember, c.memberErr
		c.onMember = nil
		c.mu.Unlock()
		if hook != nil {
			hook(ctx)
		}
		if err != nil {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	case "forwardMessage":
		c.mu.Lock()
		hook := c.onForward
		c.onForward = nil
		copied := make(map[string]any, len(params))
		for key, value := range params {
			copied[key] = value
		}
		c.forwards = append(c.forwards, copied)
		err := c.forwardErr
		c.mu.Unlock()
		if hook != nil {
			hook(ctx)
		}
		if err != nil {
			return nil, err
		}
		return json.RawMessage(fmt.Sprintf(`{"message_id":%d,"date":1,"chat":{"id":%v,"type":"private"}}`, 7000+len(c.forwards), params["chat_id"])), nil
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

func (c *showsUpWorkerClient) set(memberErr, forwardErr error, onMember func(ctx context.Context)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.memberErr, c.forwardErr, c.onMember = memberErr, forwardErr, onMember
}

func (c *showsUpWorkerClient) forwardCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.forwards)
}

func (c *showsUpWorkerClient) lastForward() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.forwards) == 0 {
		return nil
	}
	return c.forwards[len(c.forwards)-1]
}

// showsUpWorkerEnv is the remind environment with the delivery's client on top, the group named in the chats table and
// the clock at 11:00 on Wednesday 2026-12-02 in Kyiv, inside the delivery window.
type showsUpWorkerEnv struct {
	*showsUpRemindEnv
	worker *showsUpWorkerClient
}

func showsUpWorkerDefaultNow(t *testing.T) time.Time {
	t.Helper()
	return showsUpRemindDefaultNow(t).Add(27 * time.Hour)
}

func newShowsUpWorkerEnv(t *testing.T) *showsUpWorkerEnv {
	t.Helper()
	base := newShowsUpRemindEnv(t)
	env := &showsUpWorkerEnv{showsUpRemindEnv: base}
	env.worker = &showsUpWorkerClient{BotClient: base.bot.BotClient}
	base.bot.BotClient = env.worker
	base.at(showsUpWorkerDefaultNow(t), "Europe/Kyiv")
	if err := chats.EnsureChatInDb(base.chatID, "Facility 7"); err != nil {
		t.Fatalf("EnsureChatInDb: %v", err)
	}
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", base.chatID).Delete(&models.Chat{})
		cache.DeleteCache(cache.CacheKey("chat", base.chatID))
	})
	return env
}

// seed stores one reminder of userID on msgID, due an hour before the env's clock, makes the fake answer that the
// member is in the group, and returns the stored row.
func (e *showsUpWorkerEnv) seed(userID, msgID int64) models.ChatReminder {
	e.t.Helper()
	return e.seedIn(e.chatID, userID, msgID, e.clock().Add(-time.Hour))
}

func (e *showsUpWorkerEnv) seedIn(chatID, userID, msgID int64, due time.Time) models.ChatReminder {
	e.t.Helper()
	result, err := reminder.Add(context.Background(), reminder.Entry{ChatID: chatID, UserID: userID, MessageID: msgID, DueAt: due})
	if err != nil || result != reminder.Added {
		e.t.Fatalf("reminder.Add = %v, %v", result, err)
	}
	e.fake.setStatus(userID, "member")
	for _, row := range showsUpRemindRows(e.t, chatID) {
		if row.UserID == userID && row.MessageID == msgID {
			return row
		}
	}
	e.t.Fatalf("the seeded reminder is missing")
	return models.ChatReminder{}
}

func (e *showsUpWorkerEnv) cycle() int {
	e.t.Helper()
	return runShowsUpRemindCycle(context.Background(), e.bot)
}

// wantNothingSent asserts no forward was made since the count before and no private line reached the member.
func (e *showsUpWorkerEnv) wantNothingSent(t *testing.T, userID int64, before int, why string) {
	t.Helper()
	if n := e.worker.forwardCount() - before; n != 0 {
		t.Errorf("%s: %d forwards", why, n)
	}
	if sends := e.privateSends(userID); len(sends) != 0 {
		t.Errorf("%s: %d private sends", why, len(sends))
	}
}

// wantPending asserts the member's one reminder is pending, unclaimed and due at want.
func (e *showsUpWorkerEnv) wantPending(t *testing.T, userID int64, want time.Time, why string) {
	t.Helper()
	rows := e.memberRows(userID)
	if len(rows) != 1 {
		t.Fatalf("%s: reminders = %+v, want one", why, rows)
	}
	if rows[0].State != models.ChatReminderPending || rows[0].ClaimToken != "" || !rows[0].DueAt.Equal(want) {
		t.Fatalf("%s: reminder = %+v, want pending, unclaimed, due %s", why, rows[0], want.UTC())
	}
}

// showsUpRemindLineText is the delivery line the group's language gives for a group name.
func showsUpRemindLineText(t *testing.T, group string) string {
	t.Helper()
	text, err := i18n.MustNewTranslator("uk").GetString("showsup_remind_line", i18n.TranslationParams{"group": group})
	if err != nil || text == "" {
		t.Fatalf("showsup_remind_line: %q, %v", text, err)
	}
	return text
}

// TestShowsUpWorkerSends: a due reminder is forwarded once to the member's private chat, then one line in reply to
// the forwarded copy names the group, with the jump button only for a supergroup, and the row is gone.
func TestShowsUpWorkerSends(t *testing.T) {
	env := newShowsUpWorkerEnv(t)
	alice := env.member("Alice")
	env.seed(alice.Id, 901)
	sent := showsUpRemindSentCount.Load()

	if claimed := env.cycle(); claimed != 1 {
		t.Fatalf("claimed = %d, want 1", claimed)
	}
	forward := env.worker.lastForward()
	if env.worker.forwardCount() != 1 || fmt.Sprint(forward["chat_id"]) != strconv.FormatInt(alice.Id, 10) ||
		fmt.Sprint(forward["from_chat_id"]) != strconv.FormatInt(env.chatID, 10) || fmt.Sprint(forward["message_id"]) != "901" {
		t.Fatalf("forwards = %d, last %v, want one of message 901 to Alice", env.worker.forwardCount(), forward)
	}
	sends := env.privateSends(alice.Id)
	if len(sends) != 1 || fmt.Sprint(sends[0]["text"]) != showsUpRemindLineText(t, "Facility 7") {
		t.Fatalf("private sends = %+v, want the one line", sends)
	}
	if reply := chatReplyTo(t, sends[0]); reply.MessageId != 7001 {
		t.Errorf("the line replies to %d, want the forwarded copy 7001", reply.MessageId)
	}
	buttons := showsUpRemindButtons(t, sends[0])
	wantURL := "https://t.me/c/" + strconv.FormatInt(-1000000000000-env.chatID, 10) + "/901"
	if len(buttons) != 1 || len(buttons[0]) != 1 || buttons[0][0].Url != wantURL {
		t.Fatalf("keyboard = %+v, want the jump button to %s", buttons, wantURL)
	}
	if rows := env.memberRows(alice.Id); len(rows) != 0 {
		t.Fatalf("the delivered reminder was kept: %+v", rows)
	}
	if got := showsUpRemindSentCount.Load() - sent; got != 1 {
		t.Errorf("sent counter moved by %d, want 1", got)
	}
	if env.cycle() != 0 || env.worker.forwardCount() != 1 {
		t.Fatal("a second cycle forwarded again")
	}

	// A basic group has no link: the line carries no button.
	basic := -100000000 - uniqueLinkOwnerID()%100000000
	ctx := context.Background()
	if err := presence.SetReactRemind(ctx, basic, true, 1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = reminder.DeleteChat(ctx, basic)
		db.DB.Where("chat_id = ?", basic).Delete(&models.ChatPresence{})
		cache.DeleteCache(presence.CacheKey(basic))
	})
	bob := env.member("Bob")
	env.seedIn(basic, bob.Id, 902, env.clock().Add(-time.Hour))
	env.cycle()
	bobSends := env.privateSends(bob.Id)
	if env.worker.forwardCount() != 2 || len(bobSends) != 1 || showsUpRemindButtons(t, bobSends[0]) != nil {
		t.Fatalf("basic group: forwards %d, line %+v, want one forward and a line with no button", env.worker.forwardCount(), bobSends)
	}
}

// TestShowsUpWorkerWindow: a reminder is delivered between 09:00 and 21:00 of the group's zone, given back to the next
// 10:00 outside it, and delivered up to two days after its due day, never later.
func TestShowsUpWorkerWindow(t *testing.T) {
	env := newShowsUpWorkerEnv(t)
	kyiv := env.clock().Location()
	day := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, kyiv) }
	due := day(2, 10, 0)
	for i, tc := range []struct {
		name string
		now  time.Time
		sent bool
		next time.Time // the due time a given-back row gets; zero when the row is gone
	}{
		{"08:59 waits for 10:00 today", day(3, 8, 59), false, day(3, 10, 0)},
		{"09:00 sends", day(3, 9, 0), true, time.Time{}},
		{"20:59 sends", day(3, 20, 59), true, time.Time{}},
		{"21:00 waits for 10:00 tomorrow", day(3, 21, 0), false, day(4, 10, 0)},
		{"two days after the due day still sends", day(4, 11, 0), true, time.Time{}},
		{"three days after the due day drops", day(5, 11, 0), false, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			member := env.member(fmt.Sprintf("Member%d", i))
			t.Cleanup(func() { _, _ = reminder.DeleteMember(context.Background(), env.chatID, member.Id) })
			env.seedIn(env.chatID, member.Id, int64(910+i), due)
			env.at(tc.now, "Europe/Kyiv")
			before := env.worker.forwardCount()
			env.cycle()
			if got := env.worker.forwardCount() - before; (got == 1) != tc.sent {
				t.Fatalf("forwards = %d, want sent %v", got, tc.sent)
			}
			switch {
			case !tc.next.IsZero():
				env.wantPending(t, member.Id, tc.next, tc.name)
			case len(env.memberRows(member.Id)) != 0:
				t.Fatalf("the reminder was kept: %+v", env.memberRows(member.Id))
			}
		})
	}
}

// TestShowsUpWorkerDrops: a reminder of a member who left, was kicked or is restricted out, whose read is a 4xx, of a
// group whose switch is off or that is a Staff Group, of a forgotten member, and one whose forward is refused (400,
// 403) or ends with an unknown outcome is deleted and never sent again.
func TestShowsUpWorkerDrops(t *testing.T) {
	env := newShowsUpWorkerEnv(t)
	ctx := context.Background()
	for i, tc := range []struct {
		name  string
		setup func(t *testing.T, userID int64)
		// forwarded is whether the forward was attempted (and failed) before the drop.
		forwarded bool
	}{
		{"left", func(t *testing.T, userID int64) { env.fake.setStatus(userID, "left") }, false},
		{"kicked", func(t *testing.T, userID int64) { env.fake.setStatus(userID, "kicked") }, false},
		{"restricted out", func(t *testing.T, userID int64) { env.fake.setStatus(userID, "restricted") }, false},
		{"member read refused (400)", func(t *testing.T, _ int64) {
			env.worker.set(&gotgbot.TelegramError{Method: "getChatMember", Code: 400, Description: "Bad Request: user not found"}, nil, nil)
		}, false},
		{"Remind off", func(t *testing.T, _ int64) {
			if err := presence.SetReactRemind(ctx, env.chatID, false, 1); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = presence.SetReactRemind(ctx, env.chatID, true, 1) })
		}, false},
		{"a Staff Group", func(t *testing.T, _ int64) {
			chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: env.chatID} })
		}, false},
		{"forgotten", func(t *testing.T, userID int64) { chatMarkForgotten(ctx, env.chatID, userID, 0) }, false},
		{"forward refused (400)", func(t *testing.T, _ int64) {
			env.worker.set(nil, &gotgbot.TelegramError{Method: "forwardMessage", Code: 400, Description: "Bad Request: message to forward not found"}, nil)
		}, true},
		{"forward blocked (403)", func(t *testing.T, _ int64) {
			env.worker.set(nil, &gotgbot.TelegramError{Method: "forwardMessage", Code: 403, Description: "Forbidden: bot was blocked by the user"}, nil)
		}, true},
		{"forward outcome unknown", func(t *testing.T, _ int64) {
			env.worker.set(nil, errors.New("connection reset by peer"), nil)
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { env.worker.set(nil, nil, nil) })
			member := env.member(fmt.Sprintf("Member%d", i))
			env.seed(member.Id, int64(920+i))
			tc.setup(t, member.Id)
			dropped := showsUpRemindDroppedCount.Load()
			before := env.worker.forwardCount()
			env.cycle()
			if rows := env.memberRows(member.Id); len(rows) != 0 {
				t.Fatalf("the reminder was kept: %+v", rows)
			}
			if got := env.worker.forwardCount() - before; got != map[bool]int{true: 1, false: 0}[tc.forwarded] {
				t.Fatalf("forward attempts = %d, want forwarded %v", got, tc.forwarded)
			}
			if sends := env.privateSends(member.Id); len(sends) != 0 {
				t.Fatalf("a line was sent: %+v", sends)
			}
			if got := showsUpRemindDroppedCount.Load() - dropped; got != 1 {
				t.Errorf("dropped counter moved by %d, want 1", got)
			}
		})
	}
}

// TestShowsUpWorkerDefers: an answer that cannot be read gives the row back free, due in ten minutes; a rate-limited
// forward puts the taken row back with its ID, due in ten minutes; without Redis nothing is claimed or lost.
func TestShowsUpWorkerDefers(t *testing.T) {
	env := newShowsUpWorkerEnv(t)
	later := env.clock().Add(10 * time.Minute)
	for i, tc := range []struct {
		name  string
		setup func(t *testing.T)
		// forwarded is whether the forward was attempted before the row went back.
		forwarded bool
	}{
		{"member unreadable (5xx)", func(*testing.T) {
			env.worker.set(&gotgbot.TelegramError{Method: "getChatMember", Code: 502, Description: "Bad Gateway"}, nil, nil)
		}, false},
		{"switch unreadable", func(t *testing.T) {
			chatSwap(t, &showsUpRemindSwitch, func(context.Context, int64) (presence.Settings, error) {
				return presence.Settings{}, errors.New("db down")
			})
		}, false},
		{"staff group lookup unreadable", func(t *testing.T) {
			chatSwap(t, &presenceStaffChecked, func(int64) (*models.StaffGroup, error) {
				return nil, errors.New("db down")
			})
		}, false},
		{"forward rate limited (429)", func(*testing.T) {
			env.worker.set(nil, &gotgbot.TelegramError{Method: "forwardMessage", Code: 429, Description: "Too Many Requests"}, nil)
		}, true},
		{"forward deadline inside pacer wait", func(t *testing.T) {
			chatSwap(t, &showsUpRemindJobTimeout, 150*time.Millisecond)
			env.worker.set(nil, nil, func(context.Context) {
				showsUpBlockPacerOnce(t)
			})
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { env.worker.set(nil, nil, nil) })
			member := env.member(fmt.Sprintf("Member%d", i))
			row := env.seed(member.Id, int64(930+i))
			tc.setup(t)
			deferred := showsUpRemindDeferredCount.Load()
			before := env.worker.forwardCount()
			env.cycle()
			env.wantPending(t, member.Id, later, tc.name)
			if got := env.memberRows(member.Id)[0]; got.ID != row.ID || !got.CreatedAt.Equal(row.CreatedAt) {
				t.Errorf("the row came back as %+v, want ID %d and its created_at", got, row.ID)
			}
			if got := env.worker.forwardCount() - before; got != map[bool]int{true: 1, false: 0}[tc.forwarded] {
				t.Errorf("forward attempts = %d, want forwarded %v", got, tc.forwarded)
			}
			if sends := env.privateSends(member.Id); len(sends) != 0 {
				t.Errorf("a line was sent: %+v", sends)
			}
			if got := showsUpRemindDeferredCount.Load() - deferred; got != 1 {
				t.Errorf("deferred counter moved by %d, want 1", got)
			}
		})
	}

	t.Run("without Redis nothing is claimed", func(t *testing.T) {
		member := env.member("NoRedis")
		env.seed(member.Id, 939)
		chatSwap(t, &chatRedisClient, func() *redis.Client { return nil })
		before := env.worker.forwardCount()
		if claimed := env.cycle(); claimed != 0 {
			t.Fatalf("claimed = %d without Redis", claimed)
		}
		env.wantPending(t, member.Id, env.clock().Add(-time.Hour), "no Redis")
		env.wantNothingSent(t, member.Id, before, "no Redis")
	})
}

// TestShowsUpWorkerForgetDuringSend: a /forgetme that lands while the member is read, with its delete or with only
// its marker, and a take that fails send nothing.
func TestShowsUpWorkerForgetDuringSend(t *testing.T) {
	env := newShowsUpWorkerEnv(t)
	ctx := context.Background()

	t.Run("the delete wins the take", func(t *testing.T) {
		alice := env.member("Alice")
		env.seed(alice.Id, 941)
		env.worker.set(nil, nil, func(context.Context) {
			if _, err := reminder.DeleteMember(ctx, env.chatID, alice.Id); err != nil {
				t.Errorf("DeleteMember: %v", err)
			}
		})
		env.cycle()
		env.wantNothingSent(t, alice.Id, 0, "deleted during the member read")
	})

	t.Run("the marker alone is honoured right before the take", func(t *testing.T) {
		bob := env.member("Bob")
		env.seed(bob.Id, 942)
		env.worker.set(nil, nil, func(context.Context) { chatMarkForgotten(ctx, env.chatID, bob.Id, 0) })
		env.cycle()
		env.wantNothingSent(t, bob.Id, 0, "forgotten during the member read")
		if rows := env.memberRows(bob.Id); len(rows) != 0 {
			t.Fatalf("the forgotten member's reminder was kept: %+v", rows)
		}
	})

	t.Run("a take that fails gives the row back and sends nothing", func(t *testing.T) {
		carol := env.member("Carol")
		env.seed(carol.Id, 943)
		chatSwap(t, &showsUpRemindTake, func(context.Context, int64, string) (bool, error) { return false, errors.New("db down") })
		env.cycle()
		env.wantNothingSent(t, carol.Id, 0, "take failed")
		env.wantPending(t, carol.Id, env.clock().Add(10*time.Minute), "take failed")
	})
}

// TestShowsUpWorkerCancelDuringForward: a 🫡 removed while a rate-limited forward is in flight sets the cancel
// tombstone so Restore is skipped and nothing is sent later, a restored row with the tombstone drops before Take, and
// a newer 🫡 add clears the tombstone.
func TestShowsUpWorkerCancelDuringForward(t *testing.T) {
	t.Run("removal during a rate-limited forward prevents restore and later delivery", func(t *testing.T) {
		env := newShowsUpWorkerEnv(t)
		alice := env.member("Alice")
		env.seed(alice.Id, 981)
		env.worker.mu.Lock()
		env.worker.forwardErr = &gotgbot.TelegramError{Method: "forwardMessage", Code: 429, Description: "Too Many Requests"}
		env.worker.onForward = func(context.Context) {
			env.untap(alice, 981)
		}
		env.worker.mu.Unlock()
		env.cycle()
		if rows := env.memberRows(alice.Id); len(rows) != 0 {
			t.Fatalf("the cancelled reminder was restored: %+v", rows)
		}
		env.worker.set(nil, nil, nil)
		env.at(env.clock().Add(showsUpRemindBusyWait+time.Minute), "Europe/Kyiv")
		if claimed := env.cycle(); claimed != 0 || env.worker.forwardCount() != 1 {
			t.Fatalf("after cancel and 429: claimed %d, forwards %d, want 0 and 1", claimed, env.worker.forwardCount())
		}
	})

	t.Run("cancel tombstone drops a restored row and a newer add clears it", func(t *testing.T) {
		env := newShowsUpWorkerEnv(t)
		bob := env.member("Bob")
		env.untap(bob, 982)
		env.seed(bob.Id, 982)
		env.cycle()
		if rows := env.memberRows(bob.Id); len(rows) != 0 || env.worker.forwardCount() != 0 {
			t.Fatalf("restored row with cancel tombstone: rows %+v, forwards %d; want 0 and 0", rows, env.worker.forwardCount())
		}

		carol := env.member("Carol")
		env.at(showsUpRemindDefaultNow(t), "Europe/Kyiv")
		env.tap(carol, 983)
		env.untap(carol, 983)
		env.tap(carol, 983)
		env.fake.setStatus(carol.Id, "member")
		env.at(showsUpWorkerDefaultNow(t), "Europe/Kyiv")
		env.cycle()
		if env.worker.forwardCount() != 1 {
			t.Fatalf("after cancel then re-add: forwards = %d, want 1", env.worker.forwardCount())
		}
	})
}

// TestShowsUpWorkerTwoReplicas: while one cycle holds a row, a second cycle claims nothing, and the reminder is
// forwarded exactly once.
func TestShowsUpWorkerTwoReplicas(t *testing.T) {
	env := newShowsUpWorkerEnv(t)
	alice := env.member("Alice")
	env.seed(alice.Id, 951)
	started, release := make(chan struct{}), make(chan struct{})
	env.worker.set(nil, nil, func(context.Context) {
		close(started)
		<-release
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		env.cycle()
	}()
	<-started
	if claimed := env.cycle(); claimed != 0 {
		t.Fatalf("the second replica claimed %d rows while the first held one", claimed)
	}
	close(release)
	<-done
	if n := env.worker.forwardCount(); n != 1 {
		t.Fatalf("forwards = %d, want exactly one", n)
	}
}

// TestShowsUpWorkerStale: a claim older than ten minutes belongs to a worker that stopped; the next cycle releases it
// and delivers the reminder.
func TestShowsUpWorkerStale(t *testing.T) {
	env := newShowsUpWorkerEnv(t)
	alice := env.member("Alice")
	row := env.seed(alice.Id, 961)
	if err := db.DB.Model(&models.ChatReminder{}).Where("id = ?", row.ID).Updates(map[string]any{
		"state": models.ChatReminderActing, "claim_token": "deadbeefdeadbeefdeadbeefdeadbeef", "claimed_at": env.clock().Add(-11 * time.Minute).UTC(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if claimed := env.cycle(); claimed != 1 {
		t.Fatalf("claimed = %d, want the released row", claimed)
	}
	if n := env.worker.forwardCount(); n != 1 {
		t.Fatalf("forwards = %d, want 1", n)
	}
	if rows := env.memberRows(alice.Id); len(rows) != 0 {
		t.Fatalf("the delivered reminder was kept: %+v", rows)
	}
}

// TestShutdownEndsShowsUp: StopChat ends the loop and a member read in flight, forwards nothing, keeps the row, and a
// restored pool starts a new loop; a second start while one runs starts none.
func TestShutdownEndsShowsUp(t *testing.T) {
	env := newShowsUpWorkerEnv(t)
	chatSwap(t, &chatStopWait, 2*time.Second)
	chatSwap(t, &showsUpTick, 10*time.Millisecond)
	restoreChatPool(t)
	alice := env.member("Alice")
	env.seed(alice.Id, 971)
	started := make(chan struct{})
	env.worker.set(nil, nil, func(ctx context.Context) {
		close(started)
		<-ctx.Done()
	})

	// Registered after the swaps, so it runs before they are restored: no loop outlives the test.
	t.Cleanup(func() {
		chatCancel()
		showsUpWorkerMu.Lock()
		done := showsUpWorkerDone
		showsUpWorkerMu.Unlock()
		if done != nil {
			<-done
		}
	})
	StartShowsUpWorker(env.bot)
	showsUpWorkerMu.Lock()
	first := showsUpWorkerDone
	showsUpWorkerMu.Unlock()
	<-started
	if !StopChat() {
		t.Fatal("StopChat timed out")
	}
	select {
	case <-first:
	case <-time.After(time.Second):
		t.Fatal("the loop did not end after StopChat")
	}
	env.wantNothingSent(t, alice.Id, 0, "shutdown")
	if rows := env.memberRows(alice.Id); len(rows) != 1 {
		t.Fatalf("reminders after the shutdown = %d, want the one, acting or pending", len(rows))
	}

	// The restored pool starts a new loop, and a second start while it runs starts none.
	followupRestorePool()
	StartShowsUpWorker(env.bot)
	showsUpWorkerMu.Lock()
	second := showsUpWorkerDone
	showsUpWorkerMu.Unlock()
	if second == first {
		t.Fatal("no new loop started after the pool was restored")
	}
	StartShowsUpWorker(env.bot)
	showsUpWorkerMu.Lock()
	again := showsUpWorkerDone
	showsUpWorkerMu.Unlock()
	if again != second {
		t.Error("a second start while a loop runs started another loop")
	}
	deadline := time.Now().Add(2 * time.Second)
	for env.worker.forwardCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := env.worker.forwardCount(); n != 1 {
		t.Errorf("the restarted loop forwarded %d times, want 1", n)
	}
}
