//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// workerLimitedClient answers the first times calls of method with a 429 and counts that method's calls.
type workerLimitedClient struct {
	gotgbot.BotClient
	mu           sync.Mutex
	method       string
	times, calls int
}

func (c *workerLimitedClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	c.mu.Lock()
	refuse := false
	if method == c.method {
		c.calls++
		refuse = c.calls <= c.times
	}
	c.mu.Unlock()
	if refuse {
		return nil, &gotgbot.TelegramError{
			Method: method, Code: 429, Description: "Too Many Requests",
			ResponseParams: &gotgbot.ResponseParameters{RetryAfter: 2},
		}
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

func (c *workerLimitedClient) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// limitChat puts a two second 429 in front of bot's method, under a pacer that would wait it out.
func limitChat(t *testing.T, bot *gotgbot.Bot, method string, times int) *workerLimitedClient {
	t.Helper()
	chatSwap(t, &chatPacer, ratelimit.NewTelegramPacer(ratelimit.TelegramPacerOptions{
		NextKey: "xenobot:chat:pace:limit:next", BlockKey: "xenobot:chat:pace:limit:block",
		Interval: time.Millisecond, MaxRetries: 1, MaxWait: time.Minute, RetryAfterUnit: time.Second,
	}))
	client := &workerLimitedClient{BotClient: bot.BotClient, method: method, times: times}
	bot.BotClient = client
	t.Cleanup(func() { bot.BotClient = client.BotClient })
	return client
}

// The loops serve many groups one row after another, so a row of a rate limited group is put back at once
// and not waited for.
func TestWorkersDoNotWaitOutOneChatLimit(t *testing.T) {
	t.Run("follow-up", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice, bob := env.member("Alice"), env.member("Bob")
		env.reset()
		const eventOn = "2026-11-30"
		followupSeed(t, env, alice.Id, 901, eventOn)
		followupSeed(t, env, bob.Id, 902, eventOn)
		env.script(chatAnswerText(followupTestReply), chatAnswerText(followupTestReply))
		client := limitChat(t, env.bot, "sendMessage", 100)
		env.cycle()
		if n := client.count(); n != 1 {
			t.Errorf("sends = %d, want 1", n)
		}
		rows := chatFollowupRows(t, env.chatID)
		if len(rows) != 2 {
			t.Fatalf("rows = %+v, want both kept", rows)
		}
		for _, row := range rows {
			if row.State != models.ChatFollowupPending || row.Attempts != 0 {
				t.Errorf("row = %+v, want pending with no attempt", row)
			}
		}
	})
	t.Run("plan", func(t *testing.T) {
		env := newPlanLines(t)
		env.seed()
		env.provider.script(chatAnswerText("<reply>Game night is coming.</reply>"))
		client := limitChat(t, env.bot, "sendMessage", 100)
		env.cycle()
		if n := client.count(); n != 1 {
			t.Errorf("sends = %d, want 1", n)
		}
		env.wantRow("rate limited", models.ChatPlanBefore)
	})
	t.Run("reminder", func(t *testing.T) {
		env := newShowsUpWorkerEnv(t)
		alice, bob := env.member("Alice"), env.member("Bob")
		env.seed(alice.Id, 901)
		env.seed(bob.Id, 902)
		client := limitChat(t, env.bot, "getChatMember", 100)
		env.cycle()
		if n := client.count(); n != 1 {
			t.Errorf("member reads = %d, want 1", n)
		}
		for _, id := range []int64{alice.Id, bob.Id} {
			env.wantPending(t, id, env.clock().Add(showsUpRemindBusyWait), "rate limited group")
		}
	})
	// The line after a forward has no second chance, so a short limit of the member's own chat is still waited out.
	t.Run("reminder line", func(t *testing.T) {
		env := newShowsUpWorkerEnv(t)
		alice := env.member("Alice")
		env.seed(alice.Id, 903)
		client := limitChat(t, env.bot, "sendMessage", 1)
		env.cycle()
		if n := client.count(); n != 2 {
			t.Errorf("line sends = %d, want a retry", n)
		}
	})
}
