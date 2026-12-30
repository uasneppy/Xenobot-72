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

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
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
		var removed modRemoval
		aispamRemoveRetrying(aispamContext(), &aispamInFlight, aispamTask{
			bot: e.bot, chatID: e.chat.Id, messageID: 501, userID: e.member.Id, itemKey: "g:grp",
		}, func(r modRemoval) { removed = r })
		waitAISpamChecks()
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

}

// limitedChatClient answers every deletion in one group with a 20 second rate limit.
type limitedChatClient struct {
	gotgbot.BotClient
	chatID int64
}

func (c limitedChatClient) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	answer, err := c.BotClient.RequestWithContext(ctx, token, method, params, opts)
	if method == "deleteMessage" && fmt.Sprint(params["chat_id"]) == fmt.Sprint(c.chatID) {
		return nil, tgFailure(429, "Too Many Requests", 20)
	}
	return answer, err
}

// holdRetryWaits keeps every pause between attempts open until release is called, at the latest when
// the test ends, or until its context ends.
func holdRetryWaits(t *testing.T) (release func()) {
	t.Helper()
	gate := make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	mreqSwap(t, &aispamRetryWait, func(ctx context.Context, _ time.Duration) bool {
		select {
		case <-gate:
			return true
		case <-ctx.Done():
			return false
		}
	})
	t.Cleanup(func() {
		release()
		raidAIJobs.wait()
		waitAISpamChecks()
	})
	return release
}

// send posts a message of the member without waiting for its check.
func (e *correctEnv) send(t *testing.T, chat gotgbot.Chat, text string) int64 {
	t.Helper()
	e.nextID++
	msg := &gotgbot.Message{MessageId: e.nextID, Chat: chat, Date: time.Now().Unix(), From: &e.member, Text: text}
	aispamProcessRawUpdate(t, e.dispatcher, e.bot, &gotgbot.Update{UpdateId: uniqueLinkOwnerID(), Message: msg})
	return e.nextID
}

func aispamPendingRetries() int {
	aispamRetrying.mu.Lock()
	defer aispamRetrying.mu.Unlock()
	return aispamRetrying.total
}

// TestAISpamDeleteRetryKeepsNoWorker: one group's rate limit must not keep the workers, which are
// shared by all groups, and the pending attempts are bounded and ended by the shutdown drain.
func TestAISpamDeleteRetryKeepsNoWorker(t *testing.T) {
	const text = "easy money for all, write me today "

	t.Run("another group is judged meanwhile", func(t *testing.T) {
		e := newReviewEnv(t)
		e.bot.BotClient = limitedChatClient{BotClient: e.bot.BotClient, chatID: e.chat.Id}
		other := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Other"}
		if err := aispam.SetAISpamEnabled(other.Id, true); err != nil {
			t.Fatalf("SetAISpamEnabled: %v", err)
		}
		t.Cleanup(func() {
			db.DB.Where("chat_id = ?", other.Id).Delete(&models.AISpamSettings{})
			db.DB.Where("chat_id = ?", other.Id).Delete(&models.ChatModRecord{})
			db.DB.Where("chat_id = ?", other.Id).Delete(&models.ChatModEvidence{})
		})
		holdRetryWaits(t)

		for i := range aispamWorkerCount {
			e.send(t, e.chat, text+fmt.Sprint(i))
		}
		waitUntil(t, 10*time.Second, "a pending attempt per worker", func() bool { return aispamPendingRetries() == aispamWorkerCount })
		e.send(t, other, text+"elsewhere")
		waitUntil(t, 10*time.Second, "the other group's deletion", func() bool { return len(e.callsTo("deleteMessage", other.Id)) == 1 })
		if got := aispamPendingRetries(); got != aispamWorkerCount {
			t.Errorf("pending attempts = %d, want still %d", got, aispamWorkerCount)
		}
	})

	t.Run("the shutdown drain ends them", func(t *testing.T) {
		e := newReviewEnv(t)
		restoreAISpamPool(t)
		e.bot.BotClient = limitedChatClient{BotClient: e.bot.BotClient, chatID: e.chat.Id}
		id := e.send(t, e.chat, text)
		waitUntil(t, 10*time.Second, "the pending attempt", func() bool { return aispamPendingRetries() == 1 })

		start := time.Now()
		DrainAISpamChecks()
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("the drain took %s", took)
		}
		select {
		case <-aispamInFlight.idleChan():
		default:
			t.Error("an attempt is still pending after the drain")
		}
		if got := len(e.callsTo("deleteMessage", e.chat.Id)); got != 1 {
			t.Errorf("deleteMessage calls = %d, want 1", got)
		}
		if e.redis.Exists(modViewKey(e.chat.Id, id)) || aispamPendingRetries() != 0 {
			t.Error("the dropped removal kept its view or its place")
		}
	})

	for name, limit := range map[string]*int{
		"beyond one group's bound": &aispamRetryChatLimit,
		"beyond the bound of all":  &aispamRetryLimit,
	} {
		t.Run(name, func(t *testing.T) {
			e := newReviewEnv(t)
			mreqSwap(t, limit, 1)
			e.bot.BotClient = limitedChatClient{BotClient: e.bot.BotClient, chatID: e.chat.Id}
			release := holdRetryWaits(t)

			first := e.send(t, e.chat, text+"first")
			waitUntil(t, 10*time.Second, "the pending attempt", func() bool { return aispamPendingRetries() == 1 })
			second := e.send(t, e.chat, text+"second")
			waitUntil(t, 10*time.Second, "the second to fail for good", func() bool {
				return !e.redis.Exists(modViewKey(e.chat.Id, second))
			})
			if !e.redis.Exists(modViewKey(e.chat.Id, first)) || aispamPendingRetries() != 1 {
				t.Error("the first removal is not the pending one")
			}
			release()
			waitAISpamChecks()
			if got := aispamPendingRetries(); got != 0 {
				t.Errorf("pending attempts after the end = %d", got)
			}
		})
	}

	t.Run("an album picture whose attempt is pending gives one record", func(t *testing.T) {
		env := newPictureEnv(t)
		pictureSwitches(t, env.chat.Id, true, true)
		raidAIOff(t, env.chat.Id)
		release := holdRetryWaits(t)
		down := tgFailure(500, "Internal Server Error", 0)
		env.bot.BotClient = &flakyClient{BotClient: env.bot.BotClient, script: map[string][]error{"deleteMessages": {down}}}
		member := env.newMembers(1, time.Hour)[0]
		records := func() (n int64) {
			db.DB.Model(&models.ChatModRecord{}).Where("chat_id = ?", env.chat.Id).Count(&n)
			return n
		}

		env.sendMedia(member, gotgbot.Message{MediaGroupId: "alb", Photo: photoNamed("pend-a")})
		waitUntil(t, 10*time.Second, "the pending attempt", func() bool { return aispamPendingRetries() == 1 })
		env.sendMedia(member, gotgbot.Message{MediaGroupId: "alb", Photo: photoNamed("pend-b")})
		release()
		env.settleAI()
		if got := records(); got != 1 {
			t.Errorf("records = %d, want 1", got)
		}
	})
}
