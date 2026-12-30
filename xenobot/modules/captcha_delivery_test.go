//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
)

// errCaptchaSendRefused is a definite refusal of the challenge message.
var errCaptchaSendRefused = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: not enough rights to send photos to the chat"}

// failingClient answers the first calls of a method with errors.
type failingClient struct {
	*moduleBotClient
	mu   sync.Mutex
	fail map[string][]error
}

func (f *failingClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	res, err := f.moduleBotClient.RequestWithContext(ctx, token, method, params, opts)
	f.mu.Lock()
	defer f.mu.Unlock()
	if left := f.fail[method]; len(left) > 0 {
		f.fail[method] = left[1:]
		return nil, left[0]
	}
	return res, err
}

func captchaDeliverySetup(t *testing.T, fail map[string][]error) *captchaReviewTimeoutEnv {
	t.Helper()
	// Registered first, so it runs after the lifecycle stopped: a timer it waits for still posts.
	t.Cleanup(raidPosts.wait)
	backoff := captchaDeliveryBackoff
	captchaDeliveryBackoff = 20 * time.Millisecond
	t.Cleanup(func() { captchaDeliveryBackoff = backoff })
	withCaptchaLifecycleForTest(t)
	env := newCaptchaReviewTimeoutEnv(t)
	if err := captcha.DeleteCaptchaAttempt(env.userID, env.chatID); err != nil {
		t.Fatal(err)
	}
	env.bot.BotClient = &failingClient{moduleBotClient: env.client, fail: fail}
	return env
}

func (e *captchaReviewTimeoutEnv) join() error {
	chat := gotgbot.Chat{Id: e.chatID, Type: "supergroup", Title: "Captcha Chat"}
	return SendCaptcha(e.bot, newModuleMessageContext(e.bot, chat, gotgbot.User{Id: 777000}, "join"), e.userID, "Member")
}

func (e *captchaReviewTimeoutEnv) waitDelivered(t *testing.T) *db.CaptchaAttempts {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if a, err := captcha.GetCaptchaAttempt(e.userID, e.chatID); err == nil && a != nil && a.MessageID != 0 {
			return a
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the challenge was never delivered")
	return nil
}

// A raid makes Telegram refuse the challenge. The joiner stays muted with the attempt open, and gets
// the challenge, with the whole time to answer, on a later try.
func TestCaptchaChallengeWaitsForTelegram(t *testing.T) {
	limited := &gotgbot.TelegramError{Code: 429, Description: "Too Many Requests: retry after 1", ResponseParams: &gotgbot.ResponseParameters{RetryAfter: 1}}
	broken := &gotgbot.TelegramError{Code: 502, Description: "Bad Gateway"}
	lost := errors.New("connection reset")
	for _, tc := range []struct {
		name  string
		fail  map[string][]error
		mutes int
		sends int
		slow  time.Duration
	}{
		{name: "rate limited", fail: map[string][]error{"sendPhoto": {limited}}, mutes: 1, sends: 2, slow: time.Second},
		{name: "server error twice", fail: map[string][]error{"sendPhoto": {broken, broken}}, mutes: 1, sends: 3},
		{name: "answer lost", fail: map[string][]error{"sendPhoto": {lost}}, mutes: 1, sends: 2},
		{name: "mute server error", fail: map[string][]error{"restrictChatMember": {broken}}, mutes: 2, sends: 1},
		{name: "member record unreadable", fail: map[string][]error{"getChatMember": {broken}}, mutes: 1, sends: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := captchaDeliverySetup(t, tc.fail)
			start := time.Now()
			if err := env.join(); err != nil {
				t.Fatalf("SendCaptcha() error = %v, want the challenge queued", err)
			}
			attempt := env.waitDelivered(t)
			if took := time.Since(start); took < tc.slow {
				t.Errorf("delivered after %v, before Telegram's retry_after of %v", took, tc.slow)
			}
			if left := time.Until(attempt.ExpiresAt); left < 110*time.Second {
				t.Errorf("time left at delivery = %v, want the group's 2 minutes", left)
			}
			if got := unmutesOf(t, env.client, env.userID); got != 0 {
				t.Errorf("unmutes = %d, want none", got)
			}
			if got := len(callsForUser(env.client, "restrictChatMember", env.userID)); got != tc.mutes {
				t.Errorf("mutes = %d, want %d", got, tc.mutes)
			}
			if got := len(env.client.callsFor("sendPhoto")); got != tc.sends {
				t.Errorf("sendPhoto calls = %d, want %d", got, tc.sends)
			}
		})
	}
}

// A joiner who could not be asked before the time was up gets the group's action, not an unmute.
func TestCaptchaChallengeNeverDeliveredEndsWithTheAction(t *testing.T) {
	env := captchaDeliverySetup(t, nil)
	env.client.errors["sendPhoto"] = &gotgbot.TelegramError{Code: 502, Description: "Bad Gateway"}
	if err := env.join(); err != nil {
		t.Fatalf("SendCaptcha() error = %v", err)
	}
	attempt, err := captcha.GetCaptchaAttempt(env.userID, env.chatID)
	if err != nil || attempt == nil {
		t.Fatalf("GetCaptchaAttempt() = %v, %v; want the attempt kept", attempt, err)
	}
	if _, err := expireCaptchaAttempt(env.bot, attempt); err != nil {
		t.Fatalf("expireCaptchaAttempt() error = %v", err)
	}
	if got := kicksOf(env.client, env.userID); got != 1 {
		t.Fatalf("kicks = %d, want 1", got)
	}
	if got := unmutesOf(t, env.client, env.userID); got != 0 {
		t.Fatalf("unmutes = %d, want none", got)
	}
}

// While the queue runs, later joiners are muted and wait their turn instead of adding to the refusals;
// one who is banned meanwhile stays banned, and a definite refusal on a retry still lets them in.
func TestCaptchaDeliveryQueue(t *testing.T) {
	defer raidPosts.wait()
	limited := &gotgbot.TelegramError{Code: 429, Description: "Too Many Requests", ResponseParams: &gotgbot.ResponseParameters{RetryAfter: 1}}
	env := captchaDeliverySetup(t, map[string][]error{"sendPhoto": {limited}})
	if err := env.join(); err != nil {
		t.Fatal(err)
	}
	first := env.userID
	env.userID = uniqueLinkOwnerID()
	memberReqCleanup(t, nil, []int64{env.userID})
	if err := env.join(); err != nil {
		t.Fatal(err)
	}
	if got := len(env.client.callsFor("sendPhoto")); got != 1 {
		t.Fatalf("sendPhoto calls while Telegram said to wait = %d, want 1", got)
	}
	if got := len(callsForUser(env.client, "restrictChatMember", env.userID)); got != 1 {
		t.Fatalf("mutes of the second joiner = %d, want 1", got)
	}
	env.waitDelivered(t)
	env.userID = first
	env.waitDelivered(t)

	t.Run("refused on the retry", func(t *testing.T) {
		defer raidPosts.wait()
		env := captchaDeliverySetup(t, map[string][]error{"sendPhoto": {errors.New("timeout"), errCaptchaSendRefused}})
		if err := env.join(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for unmutesOf(t, env.client, env.userID) == 0 {
			if time.Now().After(deadline) {
				t.Fatal("a joiner the bot can never ask stayed muted")
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	t.Run("banned before the mute", func(t *testing.T) {
		defer raidPosts.wait()
		env := captchaDeliverySetup(t, map[string][]error{"restrictChatMember": {errors.New("timeout")}})
		env.bot.BotClient = &flipBotClient{BotClient: env.bot.BotClient, method: "restrictChatMember", flip: func() {
			env.client.mu.Lock()
			defer env.client.mu.Unlock()
			env.liveStatus("kicked")
		}}
		if err := env.join(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			row, err := captcha.GetCaptchaAttemptIncludingExpired(env.userID, env.chatID)
			if err == nil && row == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the attempt of a banned joiner stayed open")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got := len(callsForUser(env.client, "restrictChatMember", env.userID)); got != 1 {
			t.Fatalf("restrictChatMember calls = %d, want no mute over the ban", got)
		}
	})
}

// flipBotClient runs flip after a call of method.
type flipBotClient struct {
	gotgbot.BotClient
	method string
	flip   func()
}

func (f *flipBotClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	res, err := f.BotClient.RequestWithContext(ctx, token, method, params, opts)
	if method == f.method {
		f.flip()
	}
	return res, err
}

// TestCaptchaQueueOfALaterWorkerStays: a worker that ends does not take the queue that a joiner started after it.
func TestCaptchaQueueOfALaterWorkerStays(t *testing.T) {
	chatID := uniqueModuleChatID()
	ended, later := &captchaQueue{}, &captchaQueue{waiting: []*captchaDelivery{{}}}
	captchaDeliveries.Lock()
	captchaDeliveries.queues[chatID] = later
	captchaDeliveries.Unlock()
	closeCaptchaQueue(chatID, ended)
	if !captchaDeliveryBusy(chatID) {
		t.Fatal("the ended worker removed a later queue")
	}
	closeCaptchaQueue(chatID, later)
	if captchaDeliveryBusy(chatID) {
		t.Fatal("a worker's own queue stayed")
	}
}
