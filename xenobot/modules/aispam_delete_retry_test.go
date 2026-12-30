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
	log "github.com/sirupsen/logrus"
)

// flakyClient answers the next calls of a method with the errors a test lists, then as usual.
type flakyClient struct {
	gotgbot.BotClient
	mu     sync.Mutex
	script map[string][]error
}

func (c *flakyClient) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	answer, err := c.BotClient.RequestWithContext(ctx, token, method, params, opts)
	c.mu.Lock()
	defer c.mu.Unlock()
	if next := c.script[method]; len(next) > 0 {
		c.script[method] = next[1:]
		if next[0] != nil {
			return nil, next[0]
		}
	}
	return answer, err
}

func tgFailure(code int, description string, retryAfter int64) error {
	e := &gotgbot.TelegramError{Method: "deleteMessage", Code: code, Description: description}
	if retryAfter > 0 {
		e.ResponseParams = &gotgbot.ResponseParameters{RetryAfter: retryAfter}
	}
	return e
}

// recordRetryWaits replaces the pause between attempts with a note of its length.
func recordRetryWaits(t *testing.T) *[]time.Duration {
	t.Helper()
	var waits []time.Duration
	var mu sync.Mutex
	mreqSwap(t, &aispamRetryWait, func(_ context.Context, d time.Duration) bool {
		mu.Lock()
		defer mu.Unlock()
		waits = append(waits, d)
		return true
	})
	return &waits
}

// TestAISpamDeleteIsTriedAgain: a rate limit, a server error or a lost answer does not leave found spam
// in the group after one attempt; a refusal is final.
func TestAISpamDeleteIsTriedAgain(t *testing.T) {
	limited := func(s int64) error { return tgFailure(429, "Too Many Requests", s) }
	down := tgFailure(500, "Internal Server Error", 0)
	gone := tgFailure(400, "Bad Request: message to delete not found", 0)
	lost := errors.New("context deadline exceeded")
	cases := []struct {
		name          string
		script        []error
		calls, record int
		waits         string
	}{
		{"rate limit, server error, then deleted", []error{limited(5), down, nil}, 3, 1, "[5s 3s]"},
		{"lost answer, then already gone", []error{lost, gone}, 2, 1, "[1s]"},
		{"rate limit, then gone by another hand", []error{limited(2), gone}, 2, 0, "[2s]"},
		{"three failures", []error{down, down, down}, 3, 0, "[1s 3s]"},
		{"a refusal", []error{tgFailure(400, "Bad Request: message can't be deleted", 0)}, 1, 0, "[]"},
		{"a rate limit over 30 seconds", []error{limited(31)}, 1, 0, "[]"},
		{"a second long rate limit is past the budget", []error{limited(30), limited(30), nil}, 2, 0, "[30s]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newReviewEnv(t)
			waits := recordRetryWaits(t)
			e.bot.BotClient = &flakyClient{BotClient: e.bot.BotClient, script: map[string][]error{"deleteMessage": c.script}}
			hook := captureLogs(t, log.WarnLevel)

			const text = "easy money for all, write me today"
			id := e.post(t, gotgbot.Message{Text: text}, false)

			if got := len(e.callsTo("deleteMessage", e.chat.Id)); got != c.calls {
				t.Errorf("deleteMessage calls = %d, want %d", got, c.calls)
			}
			if got := fmt.Sprint(*waits); got != c.waits {
				t.Errorf("waits = %s, want %s", got, c.waits)
			}
			if got := len(e.records(t)); got != c.record {
				t.Errorf("records = %d, want %d", got, c.record)
			}
			failed := 0
			for _, entry := range hook.AllEntries() {
				line, _ := entry.String()
				if strings.Contains(line, text) {
					t.Errorf("a log line holds the message: %s", line)
				}
				if strings.Contains(entry.Message, "failed to delete a message flagged as spam") {
					failed++
				}
			}
			// Deleted now or before: nothing to say, and the view stays. Otherwise the next edit is judged.
			deleted := c.record == 1 || c.name == "rate limit, then gone by another hand"
			if want := map[bool]int{true: 0, false: 1}[deleted]; failed != want {
				t.Errorf("failure warnings = %d, want %d", failed, want)
			}
			if got := e.redis.Exists(modViewKey(e.chat.Id, id)); got != deleted {
				t.Errorf("judged view stored = %t, want %t", got, deleted)
			}
		})
	}

	t.Run("an album", func(t *testing.T) {
		e := newReviewEnv(t)
		recordRetryWaits(t)
		e.bot.BotClient = &flakyClient{BotClient: e.bot.BotClient, script: map[string][]error{"deleteMessages": {down, nil}}}
		modAlbumAdd(e.chat.Id, "grp", 501, e.member.Id)
		modAlbumAdd(e.chat.Id, "grp", 502, e.member.Id)
		removed := aispamRemoveRetrying(aispamContext(), aispamTask{
			bot: e.bot, chatID: e.chat.Id, messageID: 501, userID: e.member.Id, itemKey: "g:grp",
		})
		if got := len(e.callsTo("deleteMessages", e.chat.Id)); got != 2 {
			t.Errorf("deleteMessages calls = %d, want 2", got)
		}
		if got := len(e.callsTo("deleteMessage", e.chat.Id)); got != 0 {
			t.Errorf("deleteMessage calls = %d, want none", got)
		}
		if !removed.confirmed || len(removed.others) != 1 {
			t.Errorf("removal = %+v, want both deleted", removed)
		}
	})

	t.Run("a picture", func(t *testing.T) {
		env := newPictureEnv(t)
		pictureSwitches(t, env.chat.Id, true, true)
		raidAIOff(t, env.chat.Id)
		recordRetryWaits(t)
		env.bot.BotClient = &flakyClient{BotClient: env.bot.BotClient, script: map[string][]error{"deleteMessage": {down, nil}}}
		env.sendMedia(env.newMembers(1, time.Hour)[0], gotgbot.Message{Photo: photoNamed("retry")})
		env.settleAI()
		if got := len(env.deletedIDs()); got != 2 {
			t.Errorf("delete calls = %d, want 2", got)
		}
	})

	t.Run("a shutdown ends the wait at once", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		calls, start := 0, time.Now()
		del := &aispamDeletion{ctx: ctx}
		if err := del.try(func() error { calls++; return limited(30) }); err == nil || calls != 1 {
			t.Errorf("calls = %d, err = %v, want the one failed attempt", calls, err)
		}
		if time.Since(start) > 5*time.Second {
			t.Error("the wait did not end with the context")
		}
	})
}
