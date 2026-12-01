//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// followupSendHook runs before once, ahead of the first sendMessage it forwards: the moment between a
// worker's last check and its request reaching Telegram.
type followupSendHook struct {
	gotgbot.BotClient
	fired  atomic.Bool
	before func()
}

func (h *followupSendHook) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method == "sendMessage" && h.fired.CompareAndSwap(false, true) {
		h.before()
	}
	return h.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// TestFollowupWorkerNeverTwice: whatever happens after the line is sent, it is never sent again (review
// WR-02): a failed write after the send, and a stale release between the worker's last check and its send. A
// rate limit, which sends nothing, keeps the same row for a later cycle, and that cycle sends it once. Each
// subtest has its own env: the env's helpers fail through the t the env was built with, and its send log is
// never reset.
func TestFollowupWorkerNeverTwice(t *testing.T) {
	again := func(env *followupEnv, d time.Duration) {
		env.at(env.clock().Add(d), "Europe/Kyiv")
		env.mr.FlushAll()
		env.cycle()
	}

	t.Run("a failed write after the send", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice := env.member("Alice")
		chatSwap(t, &followupComplete, func(context.Context, int64, string) error {
			return errors.New("db down")
		})
		followupSeed(t, env, alice.Id, 790, "2026-11-30")
		env.script(chatAnswerText(followupTestReply), chatAnswerText(followupTestReply))
		env.cycle()
		again(env, followupStaleClaim+time.Minute)
		if sends := env.sends(); len(sends) != 1 {
			t.Fatalf("sends = %d after a failed write and a stale release, want exactly one", len(sends))
		}
	})
	t.Run("a stale release between the last check and the send", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice := env.member("Alice")
		followupSeed(t, env, alice.Id, 791, "2026-11-30")
		env.script(chatAnswerText(followupTestReply), chatAnswerText(followupTestReply))
		hook := &followupSendHook{BotClient: env.wrap}
		hook.before = func() {
			// The worker passed its last check; its claim now looks abandoned and another replica's cycle
			// releases it before the request reaches Telegram.
			env.at(env.clock().Add(followupStaleClaim+time.Minute), "Europe/Kyiv")
			if _, err := followup.ReleaseStale(context.Background(), env.clock().Add(-followupStaleClaim)); err != nil {
				t.Errorf("ReleaseStale: %v", err)
			}
		}
		env.bot.BotClient = hook
		t.Cleanup(func() { env.bot.BotClient = env.wrap })
		env.cycle()
		again(env, time.Minute)
		if sends := env.sends(); len(sends) != 1 {
			t.Fatalf("sends = %d, want exactly one", len(sends))
		}
		env.wantGone("after the line")
	})
	t.Run("a rate limit keeps the same row and the next cycle sends it once", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice := env.member("Alice")
		seeded := followupSeed(t, env, alice.Id, 792, "2026-11-30")
		env.script(chatAnswerText(followupTestReply), chatAnswerText(followupTestReply))
		env.wrap.set(nil, &gotgbot.TelegramError{
			Method: "sendMessage", Code: 429, Description: "Too Many Requests",
			ResponseParams: &gotgbot.ResponseParameters{RetryAfter: 1},
		})
		env.cycle()
		row := env.only()
		if row.ID != seeded.ID || !row.CreatedAt.Equal(seeded.CreatedAt) || row.State != models.ChatFollowupPending {
			t.Fatalf("row after a 429 = %+v, want the same row (ID %d, created %v) pending", row, seeded.ID, seeded.CreatedAt)
		}
		env.wrap.set(nil, nil)
		again(env, followupBusyWait)
		if sends := env.sends(); len(sends) != 1 {
			t.Fatalf("sends after the retry = %d, want one", len(sends))
		}
		env.wantGone("after the retried line")
	})
}

// TestFollowupWorkerTakeFails: a take that fails sends nothing and gives the row back free, due after the
// busy wait; a taken row that cannot be put back after a rate limit is dropped, never sent. Each subtest has
// its own env.
func TestFollowupWorkerTakeFails(t *testing.T) {
	t.Run("the take fails", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice := env.member("Alice")
		chatSwap(t, &followupTake, func(context.Context, int64, string) (bool, error) {
			return false, errors.New("db down")
		})
		followupSeed(t, env, alice.Id, 793, "2026-11-30")
		env.script(chatAnswerText(followupTestReply))
		env.cycle()
		env.wantNoSend("a failed take")
		env.wantPending("a failed take", 0, env.clock().Add(followupBusyWait))
	})
	t.Run("a taken row that cannot be put back", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice := env.member("Alice")
		chatSwap(t, &followupRestore, func(context.Context, models.ChatFollowup, time.Time) (bool, error) {
			return false, nil
		})
		followupSeed(t, env, alice.Id, 794, "2026-11-30")
		env.script(chatAnswerText(followupTestReply))
		env.wrap.set(nil, &gotgbot.TelegramError{
			Method: "sendMessage", Code: 429, Description: "Too Many Requests",
			ResponseParams: &gotgbot.ResponseParameters{RetryAfter: 1},
		})
		env.cycle()
		if sends := env.sends(); len(sends) != 0 {
			t.Fatalf("sends = %q, want none", sends)
		}
		env.wantGone("a row that could not be put back")
	})
}
