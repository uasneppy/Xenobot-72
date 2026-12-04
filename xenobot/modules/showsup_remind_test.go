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
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reminder"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// showsUpRemindClient sits between the bot and the chat environment's Telegram fake: it answers getChat with the
// group's protected-content flag or a scripted error, fails every send to a private chat (a positive chat ID) with a
// scripted error, and counts the getChat calls and the private sends that reached it.
type showsUpRemindClient struct {
	gotgbot.BotClient
	mu         sync.Mutex
	chatID     int64
	protected  bool
	getChatErr error
	privateErr error
	getChats   int
	private    int
}

func (c *showsUpRemindClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	c.mu.Lock()
	switch method {
	case "getChat":
		c.getChats++
		err, protected := c.getChatErr, c.protected
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return json.RawMessage(fmt.Sprintf(`{"id":%d,"type":"supergroup","title":"Facility 7","has_protected_content":%t}`, c.chatID, protected)), nil
	case "sendMessage":
		if id, _ := strconv.ParseInt(fmt.Sprint(params["chat_id"]), 10, 64); id > 0 {
			c.private++
			if err := c.privateErr; err != nil {
				c.mu.Unlock()
				return nil, err
			}
		}
	}
	c.mu.Unlock()
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

func (c *showsUpRemindClient) set(protected bool, getChatErr, privateErr error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.protected, c.getChatErr, c.privateErr = protected, getChatErr, privateErr
}

func (c *showsUpRemindClient) counts() (getChats, private int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.getChats, c.private
}

// showsUpRemindEnv is the conversation environment with the reaction handler loaded, the admins' Remind switch on,
// the clock and the group's zone settable, and a Telegram client that can protect the chat and refuse private sends.
type showsUpRemindEnv struct {
	*chatEnv
	remind *showsUpRemindClient
	mu     sync.Mutex
	now    time.Time
	zone   string
}

// showsUpRemindDefaultNow is 08:00 on Tuesday 2026-12-01 in Europe/Kyiv (UTC+2): the next 10:00 at least six hours
// away is Wednesday's.
func showsUpRemindDefaultNow(t *testing.T) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	return time.Date(2026, 12, 1, 8, 0, 0, 0, loc)
}

func (e *showsUpRemindEnv) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *showsUpRemindEnv) at(now time.Time, zone string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now, e.zone = now, zone
}

func newShowsUpRemindEnv(t *testing.T) *showsUpRemindEnv {
	t.Helper()
	base := newChatEnv(t)
	LoadPresence(base.dispatcher)
	env := &showsUpRemindEnv{chatEnv: base, now: showsUpRemindDefaultNow(t), zone: "Europe/Kyiv"}
	env.remind = &showsUpRemindClient{BotClient: base.fake, chatID: base.chatID}
	base.bot.BotClient = env.remind
	chatSwap(t, &showsUpNow, env.clock)
	mreqSwap(t, &chatTimezoneLookup, func(context.Context, int64) (string, error) {
		env.mu.Lock()
		defer env.mu.Unlock()
		return env.zone, nil
	})
	ctx := context.Background()
	if err := presence.SetReactRemind(ctx, base.chatID, true, 1); err != nil {
		t.Fatalf("SetReactRemind: %v", err)
	}
	t.Cleanup(func() {
		_ = reminder.DeleteChat(context.Background(), base.chatID)
		db.DB.Where("chat_id = ?", base.chatID).Delete(&models.ChatPresence{})
		cache.DeleteCache(presence.CacheKey(base.chatID))
	})
	return env
}

// reaction builds one reaction update of user (nil: an anonymous admin of the group) on msgID with the next update ID.
func (e *showsUpRemindEnv) reaction(user *gotgbot.User, msgID int64, oldEmojis, newEmojis []string) *gotgbot.Update {
	e.nextUpdate++
	mru := &gotgbot.MessageReactionUpdated{
		Chat:        gotgbot.Chat{Id: e.chatID, Type: "supergroup", Title: "Facility 7"},
		MessageId:   msgID,
		User:        user,
		Date:        time.Now().Unix(),
		OldReaction: emojiReactions(oldEmojis...),
		NewReaction: emojiReactions(newEmojis...),
	}
	if user == nil {
		mru.ActorChat = &gotgbot.Chat{Id: e.chatID, Type: "supergroup"}
	}
	return &gotgbot.Update{UpdateId: e.nextUpdate, MessageReaction: mru}
}

// process runs one update through the dispatcher. The remind work runs inside the reaction handler and starts no
// job, so the call returns once it is done; it never waits for chatJobs, so a seam may call it while the handler of
// another update is still running.
func (e *showsUpRemindEnv) process(u *gotgbot.Update) {
	e.t.Helper()
	if err := e.dispatcher.ProcessUpdate(e.bot, u, nil); err != nil {
		e.t.Fatalf("ProcessUpdate: %v", err)
	}
}

func (e *showsUpRemindEnv) tap(user *gotgbot.User, msgID int64) {
	e.t.Helper()
	e.process(e.reaction(user, msgID, nil, []string{showsUpCmdRemind}))
}

func (e *showsUpRemindEnv) untap(user *gotgbot.User, msgID int64) {
	e.t.Helper()
	e.process(e.reaction(user, msgID, []string{showsUpCmdRemind}, nil))
}

// showsUpRemindRows reads a chat's reminders, oldest first.
func showsUpRemindRows(t *testing.T, chatID int64) []models.ChatReminder {
	t.Helper()
	var rows []models.ChatReminder
	if err := db.DB.Where("chat_id = ?", chatID).Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("read reminders: %v", err)
	}
	return rows
}

// memberRows is the reminders of one member in the env's group.
func (e *showsUpRemindEnv) memberRows(userID int64) []models.ChatReminder {
	e.t.Helper()
	var out []models.ChatReminder
	for _, row := range showsUpRemindRows(e.t, e.chatID) {
		if row.UserID == userID {
			out = append(out, row)
		}
	}
	return out
}

// privateSends is the parameters of every send the fake delivered to userID's private chat.
func (e *showsUpRemindEnv) privateSends(userID int64) []map[string]any {
	var out []map[string]any
	for _, call := range e.client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(userID, 10) {
			out = append(out, call.Params)
		}
	}
	return out
}

// showsUpRemindConfirmText is the confirmation the group's language gives for the literal values.
func showsUpRemindConfirmText(t *testing.T, group, date, clock, zone string) string {
	t.Helper()
	text, err := i18n.MustNewTranslator("uk").GetString("showsup_remind_confirm", i18n.TranslationParams{
		"group": group, "date": date, "time": clock, "zone": zone,
	})
	if err != nil || text == "" {
		t.Fatalf("showsup_remind_confirm: %q, %v", text, err)
	}
	return text
}

// showsUpRemindButtons reads the inline keyboard of a send.
func showsUpRemindButtons(t *testing.T, params map[string]any) [][]gotgbot.InlineKeyboardButton {
	t.Helper()
	raw, ok := params["reply_markup"]
	if !ok || raw == nil {
		return nil
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal reply_markup: %v", err)
	}
	var markup gotgbot.InlineKeyboardMarkup
	if err := json.Unmarshal(encoded, &markup); err != nil {
		t.Fatalf("reply_markup %s: %v", encoded, err)
	}
	return markup.InlineKeyboard
}

// showsUpBlockPacerOnce swaps chatPacer to a pacer with a 500 ms interval and takes one slot, so the very next
// chatPaced call sleeps 500 ms inside wait() and hits a 150 ms caller deadline before invoking Telegram.
func showsUpBlockPacerOnce(t *testing.T) {
	t.Helper()
	p := ratelimit.NewTelegramPacer(ratelimit.TelegramPacerOptions{
		NextKey: "xenobot:chat:pace:test:next", BlockKey: "xenobot:chat:pace:test:block",
		Interval: 500 * time.Millisecond, MaxRetries: 1, MaxWait: time.Second, RetryAfterUnit: 5 * time.Millisecond,
	})
	chatSwap(t, &chatPacer, p)
	_ = p.Do(context.Background(), func(context.Context) error { return nil })
}

func TestShowsUpRemindCreate(t *testing.T) {
	t.Run("a tap stores one reminder and confirms it in private, with the jump button", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		alice := env.member("Alice")
		made := showsUpRemindMadeCount.Load()

		env.tap(alice, 501)
		rows := env.memberRows(alice.Id)
		if len(rows) != 1 {
			t.Fatalf("reminders = %+v, want one", rows)
		}
		want := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
		if row := rows[0]; row.MessageID != 501 || row.ThreadID != 0 || row.State != models.ChatReminderPending || !row.DueAt.Equal(want) {
			t.Fatalf("reminder = %+v, want message 501, thread 0, pending, due %s", row, want)
		}
		if getChats, _ := env.remind.counts(); getChats != 1 {
			t.Fatalf("getChat calls = %d, want 1", getChats)
		}
		sends := env.privateSends(alice.Id)
		if len(sends) != 1 {
			t.Fatalf("private sends = %d, want 1", len(sends))
		}
		if got, wantText := fmt.Sprint(sends[0]["text"]), showsUpRemindConfirmText(t, "Facility 7", "2026-12-02", "10:00", "UTC+2"); got != wantText {
			t.Fatalf("confirmation = %q, want %q", got, wantText)
		}
		if _, set := sends[0]["parse_mode"]; set {
			t.Fatal("the confirmation was sent with a parse mode")
		}
		buttons := showsUpRemindButtons(t, sends[0])
		wantURL := "https://t.me/c/" + strconv.FormatInt(-1000000000000-env.chatID, 10) + "/501"
		if len(buttons) != 1 || len(buttons[0]) != 1 || buttons[0][0].Url != wantURL || buttons[0][0].Text != chatCanned(t, "showsup_remind_button") {
			t.Fatalf("keyboard = %+v, want one button to %s", buttons, wantURL)
		}
		if got := env.sends(); len(got) != 0 {
			t.Fatalf("the group got messages: %q", got)
		}
		if got := showsUpRemindMadeCount.Load() - made; got != 1 {
			t.Errorf("made counter moved by %d, want 1", got)
		}

		// The group's own zone decides: at 03:00 in Tokyo the next 10:00 six hours away is today's.
		tokyo, err := time.LoadLocation("Asia/Tokyo")
		if err != nil {
			t.Fatal(err)
		}
		env.at(time.Date(2026, 12, 1, 3, 0, 0, 0, tokyo), "Asia/Tokyo")
		bob := env.member("Bob")
		env.tap(bob, 502)
		if rows := env.memberRows(bob.Id); len(rows) != 1 || !rows[0].DueAt.Equal(time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)) {
			t.Fatalf("Bob's reminder = %+v, want one due at 10:00 in Tokyo", rows)
		}
		bobSends := env.privateSends(bob.Id)
		if len(bobSends) != 1 || fmt.Sprint(bobSends[0]["text"]) != showsUpRemindConfirmText(t, "Facility 7", "2026-12-01", "10:00", "UTC+9") {
			t.Fatalf("Bob's confirmation = %+v", bobSends)
		}
	})

	t.Run("the due time is the next 10:00 at least six hours away, and only a supergroup has a jump link", func(t *testing.T) {
		kyiv, err := time.LoadLocation("Europe/Kyiv")
		if err != nil {
			t.Fatal(err)
		}
		tokyo, err := time.LoadLocation("Asia/Tokyo")
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name string
			now  time.Time
			want time.Time
		}{
			{"08:00 is due tomorrow", time.Date(2026, 12, 1, 8, 0, 0, 0, kyiv), time.Date(2026, 12, 2, 10, 0, 0, 0, kyiv)},
			{"03:00 is due today", time.Date(2026, 12, 1, 3, 0, 0, 0, kyiv), time.Date(2026, 12, 1, 10, 0, 0, 0, kyiv)},
			{"04:00 is exactly six hours", time.Date(2026, 12, 1, 4, 0, 0, 0, kyiv), time.Date(2026, 12, 1, 10, 0, 0, 0, kyiv)},
			{"04:01 is due tomorrow", time.Date(2026, 12, 1, 4, 1, 0, 0, kyiv), time.Date(2026, 12, 2, 10, 0, 0, 0, kyiv)},
			{"23:00 is due tomorrow", time.Date(2026, 12, 1, 23, 0, 0, 0, kyiv), time.Date(2026, 12, 2, 10, 0, 0, 0, kyiv)},
			{"the night before summer time keeps 10:00 local", time.Date(2026, 3, 28, 23, 30, 0, 0, kyiv), time.Date(2026, 3, 29, 10, 0, 0, 0, kyiv)},
			{"the last day of a month", time.Date(2026, 12, 31, 12, 0, 0, 0, tokyo), time.Date(2027, 1, 1, 10, 0, 0, 0, tokyo)},
		} {
			if got := showsUpRemindDue(tc.now, tc.now.Location()); !got.Equal(tc.want) || got.In(tc.now.Location()).Hour() != 10 {
				t.Errorf("%s: due %s, want %s", tc.name, got, tc.want)
			}
		}
		for _, tc := range []struct {
			chatID, msgID int64
			want          string
		}{
			{-1001234567890, 77, "https://t.me/c/1234567890/77"},
			{-123456789, 77, ""},
			{42, 77, ""},
			{-1001234567890, 0, ""},
		} {
			if got := showsUpJumpURL(tc.chatID, tc.msgID); got != tc.want {
				t.Errorf("showsUpJumpURL(%d, %d) = %q, want %q", tc.chatID, tc.msgID, got, tc.want)
			}
		}
	})

	t.Run("a member who never started the bot, a rate limit and a pacer refusal leave no reminder", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		for i, tc := range []struct {
			name     string
			set      func(userID int64)
			attempts int
		}{
			{"never started (403)", func(userID int64) { env.fake.refuse(userID) }, 1},
			{"a 429 with no retry delay", func(int64) {
				env.remind.set(false, nil, &gotgbot.TelegramError{Method: "sendMessage", Code: 429, Description: "Too Many Requests"})
			}, 1},
			{"a 429 the pacer gives up on", func(int64) {
				env.remind.set(false, nil, &gotgbot.TelegramError{Method: "sendMessage", Code: 429, Description: "Too Many Requests: retry after 1",
					ResponseParams: &gotgbot.ResponseParameters{RetryAfter: 1}})
			}, 2},
		} {
			member := env.member(fmt.Sprintf("Member%d", i))
			tc.set(member.Id)
			dropped := showsUpRemindDroppedCount.Load()
			_, before := env.remind.counts()
			env.tap(member, int64(510+i))
			if rows := env.memberRows(member.Id); len(rows) != 0 {
				t.Errorf("%s: the reminder was kept: %+v", tc.name, rows)
			}
			if _, after := env.remind.counts(); after-before != tc.attempts {
				t.Errorf("%s: private send attempts = %d, want %d", tc.name, after-before, tc.attempts)
			}
			if got := showsUpRemindDroppedCount.Load() - dropped; got != 1 {
				t.Errorf("%s: dropped counter moved by %d, want 1", tc.name, got)
			}
			env.remind.set(false, nil, nil)
		}
	})

	t.Run("an unknown answer keeps the reminder", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		for i, sendErr := range []error{
			&gotgbot.TelegramError{Method: "sendMessage", Code: 500, Description: "Internal Server Error"},
			errors.New("connection reset by peer"),
		} {
			member := env.member(fmt.Sprintf("Member%d", i))
			env.remind.set(false, nil, sendErr)
			env.tap(member, int64(520+i))
			if rows := env.memberRows(member.Id); len(rows) != 1 {
				t.Errorf("case %d: reminders = %+v, want the one kept", i, rows)
			}
		}
	})

	t.Run("a confirmation deadline inside pacer wait deletes the unconfirmed row", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		chatSwap(t, &showsUpRemindCreateTimeout, 150*time.Millisecond)
		chatSwap(t, &showsUpRemindAdd, func(ctx context.Context, e reminder.Entry) (reminder.AddResult, error) {
			res, err := reminder.Add(ctx, e)
			showsUpBlockPacerOnce(t)
			return res, err
		})
		member := env.member("PacerTimeout")
		dropped := showsUpRemindDroppedCount.Load()
		_, before := env.remind.counts()
		env.tap(member, 529)
		if rows := env.memberRows(member.Id); len(rows) != 0 {
			t.Fatalf("the unconfirmed row was kept after a never-issued pacer deadline: %+v", rows)
		}
		if _, after := env.remind.counts(); after != before {
			t.Fatalf("sendMessage was invoked %d times despite never-issued deadline", after-before)
		}
		if got := showsUpRemindDroppedCount.Load() - dropped; got != 1 {
			t.Fatalf("dropped counter moved by %d, want 1", got)
		}
	})

	t.Run("a protected chat or a getChat that fails stores nothing and sends nothing", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		for i, tc := range []struct {
			name      string
			protected bool
			err       error
		}{
			{"protected", true, nil},
			{"getChat failed", false, &gotgbot.TelegramError{Method: "getChat", Code: 500, Description: "Internal Server Error"}},
		} {
			member := env.member(fmt.Sprintf("Member%d", i))
			env.remind.set(tc.protected, tc.err, nil)
			_, before := env.remind.counts()
			env.tap(member, int64(530+i))
			if rows := env.memberRows(member.Id); len(rows) != 0 {
				t.Errorf("%s: a reminder was stored: %+v", tc.name, rows)
			}
			if _, after := env.remind.counts(); after != before {
				t.Errorf("%s: a confirmation was attempted", tc.name)
			}
		}
	})

	t.Run("the member cap and a repeat send nothing more", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		ctx := context.Background()
		bob := env.member("Bob")
		for msg := int64(601); msg <= 605; msg++ {
			if res, err := reminder.Add(ctx, reminder.Entry{ChatID: env.chatID, UserID: bob.Id, MessageID: msg, DueAt: env.clock().Add(48 * time.Hour)}); err != nil || res != reminder.Added {
				t.Fatalf("seed reminder %d: %v, %v", msg, res, err)
			}
		}
		carol := env.member("Carol")
		if res, err := reminder.Add(ctx, reminder.Entry{ChatID: env.chatID, UserID: carol.Id, MessageID: 702, DueAt: env.clock().Add(48 * time.Hour)}); err != nil || res != reminder.Added {
			t.Fatalf("seed Carol's reminder: %v, %v", res, err)
		}
		_, before := env.remind.counts()
		env.tap(bob, 606)
		env.tap(carol, 702)
		if rows := env.memberRows(bob.Id); len(rows) != 5 {
			t.Errorf("Bob's reminders = %d, want the 5 of the cap", len(rows))
		}
		if rows := env.memberRows(carol.Id); len(rows) != 1 {
			t.Errorf("Carol's reminders = %d, want her one", len(rows))
		}
		if _, after := env.remind.counts(); after != before {
			t.Errorf("a capped or repeated tap sent %d confirmations", after-before)
		}
	})

	t.Run("nothing without the switch, a member, a free chat, the audience or Redis", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		ctx := context.Background()
		for i, tc := range []struct {
			name  string
			user  func() *gotgbot.User
			setup func(t *testing.T)
		}{
			{"Remind off", nil, func(t *testing.T) {
				if err := presence.SetReactRemind(ctx, env.chatID, false, 1); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = presence.SetReactRemind(ctx, env.chatID, true, 1) })
			}},
			{"an anonymous admin", func() *gotgbot.User { return nil }, func(*testing.T) {}},
			{"a bot", func() *gotgbot.User { return &gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Robot", IsBot: true} }, func(*testing.T) {}},
			{"a lockdown", nil, func(t *testing.T) {
				chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return &models.ChatLockdown{ChatID: env.chatID}, nil })
			}},
			{"an unreadable lockdown", nil, func(t *testing.T) {
				chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, errors.New("pg down") })
			}},
			{"the audience", nil, func(t *testing.T) {
				if err := chatconv.SetAudience(ctx, env.chatID, chatconv.AudienceAdminsApproved, 1); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = chatconv.SetAudience(ctx, env.chatID, chatconv.AudienceEveryone, 1) })
				chatSwap(t, &chatLiveMemberRole, func(context.Context, *gotgbot.Bot, int64, int64) (chatMemberRole, error) { return chatRoleMember, nil })
			}},
			{"no Redis", nil, func(t *testing.T) {
				chatSwap(t, &chatRedisClient, func() *redis.Client { return nil })
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tc.setup(t)
				member := env.member(fmt.Sprintf("Member%d", i))
				if tc.user != nil {
					member = tc.user()
				}
				getChats, private := env.remind.counts()
				env.tap(member, int64(540+i))
				if rows := showsUpRemindRows(t, env.chatID); len(rows) != 0 {
					t.Errorf("a reminder was stored: %+v", rows)
				}
				if g, p := env.remind.counts(); g != getChats || p != private {
					t.Errorf("Telegram was asked: getChat %d -> %d, private sends %d -> %d", getChats, g, private, p)
				}
			})
		}
	})
}

func TestShowsUpRemindCancel(t *testing.T) {
	t.Run("removing the reaction deletes the reminder with no message", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		alice := env.member("Alice")
		env.tap(alice, 801)
		if rows := env.memberRows(alice.Id); len(rows) != 1 {
			t.Fatalf("reminders after the tap = %d, want 1", len(rows))
		}
		cancelled := showsUpRemindCancelledCount.Load()
		env.untap(alice, 801)
		if rows := env.memberRows(alice.Id); len(rows) != 0 {
			t.Fatalf("the removal left the reminder: %+v", rows)
		}
		if got := len(env.privateSends(alice.Id)); got != 1 {
			t.Errorf("private sends = %d, want only the confirmation", got)
		}
		if got := showsUpRemindCancelledCount.Load() - cancelled; got != 1 {
			t.Errorf("cancelled counter moved by %d, want 1", got)
		}
		env.untap(alice, 802)
		if got := showsUpRemindCancelledCount.Load() - cancelled; got != 1 {
			t.Errorf("a removal with no reminder counted as a cancel: %d", got)
		}
	})

	t.Run("a removal that lands before the insert or before the re-check leaves no reminder and no confirmation", func(t *testing.T) {
		for _, order := range []string{"before the insert", "after the insert"} {
			t.Run(order, func(t *testing.T) {
				env := newShowsUpRemindEnv(t)
				alice := env.member("Alice")
				// The removal runs once: the flag is set first, so a removal mistaken for an add cannot recurse.
				removed := false
				removal := func() {
					if !removed {
						removed = true
						env.untap(alice, 811)
					}
				}
				chatSwap(t, &showsUpRemindAdd, func(ctx context.Context, e reminder.Entry) (reminder.AddResult, error) {
					if order == "before the insert" {
						removal()
						return reminder.Add(ctx, e)
					}
					result, err := reminder.Add(ctx, e)
					removal()
					return result, err
				})
				env.tap(alice, 811)
				if rows := env.memberRows(alice.Id); len(rows) != 0 {
					t.Fatalf("the newer removal lost: %+v", rows)
				}
				if got := len(env.privateSends(alice.Id)); got != 0 {
					t.Fatalf("a confirmation was sent for a cancelled reminder: %d", got)
				}
			})
		}
	})

	t.Run("updates that arrive out of order: the newest wins, and a redelivered add is stale", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		alice := env.member("Alice")
		add := env.reaction(alice, 821, nil, []string{showsUpCmdRemind})
		removal := env.reaction(alice, 821, []string{showsUpCmdRemind}, nil)
		env.process(removal)
		env.process(add)
		if rows := env.memberRows(alice.Id); len(rows) != 0 {
			t.Fatalf("the older add made a reminder: %+v", rows)
		}
		if getChats, private := env.remind.counts(); getChats != 0 || private != 0 {
			t.Fatalf("the stale add asked Telegram: getChat %d, private sends %d", getChats, private)
		}

		bob := env.member("Bob")
		staleRemoval := env.reaction(bob, 823, []string{showsUpCmdRemind}, nil)
		newerAdd := env.reaction(bob, 823, nil, []string{showsUpCmdRemind})
		env.process(newerAdd)
		env.process(staleRemoval)
		if rows := env.memberRows(bob.Id); len(rows) != 1 {
			t.Fatalf("an older removal deleted a newer reminder: %+v", rows)
		}

		again := env.reaction(alice, 822, nil, []string{showsUpCmdRemind})
		env.process(again)
		env.process(again)
		if rows := env.memberRows(alice.Id); len(rows) != 1 {
			t.Fatalf("reminders = %d, want the one", len(rows))
		}
		if getChats, private := env.remind.counts(); getChats != 1 || private != 2 {
			// newerAdd cached rmd:pc, so again sends the 2nd private confirmation without a 2nd getChat.
			t.Fatalf("a redelivered add reached Telegram again: getChat %d, private sends %d, want 1 and 2", getChats, private)
		}
	})

	t.Run("cancel then re-add within seconds makes a reminder again with a second confirmation", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		alice := env.member("Alice")
		env.tap(alice, 831)
		env.untap(alice, 831)
		env.tap(alice, 831)
		if rows := env.memberRows(alice.Id); len(rows) != 1 {
			t.Fatalf("reminders = %d, want one again", len(rows))
		}
		if got := len(env.privateSends(alice.Id)); got != 2 {
			t.Fatalf("private sends = %d, want two confirmations", got)
		}
	})

	t.Run("a removal is honoured without Redis", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		alice := env.member("Alice")
		env.tap(alice, 841)
		chatSwap(t, &chatRedisClient, func() *redis.Client { return nil })
		env.untap(alice, 841)
		if rows := env.memberRows(alice.Id); len(rows) != 0 {
			t.Fatalf("the removal without Redis left the reminder: %+v", rows)
		}
	})
}

// TestShowsUpRemindBudgetAndProtectedCache holds WR-04: HasProtectedContent is cached per group for 10 minutes so
// repeated adds skip getChat, and an hourly per-member add budget (10) sheds repeated add/remove cycles without
// blocking removals.
func TestShowsUpRemindBudgetAndProtectedCache(t *testing.T) {
	t.Run("protected-content flag is cached for both unprotected and protected chats", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		alice, bob := env.member("Alice"), env.member("Bob")
		env.tap(alice, 591)
		env.tap(bob, 592)
		if getChats, private := env.remind.counts(); getChats != 1 || private != 2 {
			t.Fatalf("unprotected cache: getChats %d, private %d; want 1 and 2", getChats, private)
		}

		prot := newShowsUpRemindEnv(t)
		prot.remind.set(true, nil, nil)
		prot.tap(prot.member("Carol"), 593)
		prot.tap(prot.member("Dan"), 594)
		if getChats, private := prot.remind.counts(); getChats != 1 || private != 0 {
			t.Fatalf("protected cache: getChats %d, private %d; want 1 and 0", getChats, private)
		}
		if rows := showsUpRemindRows(t, prot.chatID); len(rows) != 0 {
			t.Fatalf("protected cache stored %+v", rows)
		}
	})

	t.Run("hourly per-member add budget sheds the 11th add without blocking cancel", func(t *testing.T) {
		env := newShowsUpRemindEnv(t)
		alice := env.member("Alice")
		for i := range 9 {
			msgID := int64(850 + i)
			env.tap(alice, msgID)
			env.untap(alice, msgID)
		}
		env.tap(alice, 860) // 10th add, kept
		if len(env.memberRows(alice.Id)) != 1 || len(env.privateSends(alice.Id)) != 10 {
			t.Fatalf("first 10 adds: rows %d, sends %d; want 1 and 10", len(env.memberRows(alice.Id)), len(env.privateSends(alice.Id)))
		}
		env.tap(alice, 861) // 11th add: shed silently
		if rows := env.memberRows(alice.Id); len(rows) != 1 || rows[0].MessageID != 860 {
			t.Fatalf("11th add was not shed: %+v", rows)
		}
		if got := len(env.privateSends(alice.Id)); got != 10 {
			t.Fatalf("11th add sent a confirmation: %d", got)
		}
		env.untap(alice, 860) // cancel still deletes even when add budget is exhausted
		if rows := env.memberRows(alice.Id); len(rows) != 0 {
			t.Fatalf("removal over add budget left the reminder: %+v", rows)
		}
	})
}
