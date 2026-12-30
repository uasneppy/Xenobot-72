//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
)

func TestLongMemoryLogsCarryIDsOnly(t *testing.T) {
	defer raidPosts.wait()
	hook := mreqLogCapture(t)

	const (
		sentinelMsg     = "SENTINEL-LM-MSG"
		sentinelName    = "SentinelAlice"
		sentinelSum     = "SENTINEL-LM-SUMMARY"
		sentinelLBTitle = "SENTINEL-LB-TITLE"
		sentinelLBKey   = "sentinel-lb-key"
		sentinelLBTxt   = "SENTINEL-LB-CONTENT"
		sentinelErr     = "SENTINEL-LM-ERR"
		sentinelKeyVal  = "chat-test-anthropic-value"
	)
	sentinels := []string{
		sentinelMsg, sentinelName, sentinelSum, sentinelLBTitle,
		sentinelLBKey, sentinelLBTxt, sentinelErr, sentinelKeyVal,
	}

	t.Run("summary lane", func(t *testing.T) {
		defer raidPosts.wait()
		env := newChatSummaryEnv(t)
		alice := env.member(sentinelName)
		chatSummarySeed(t, env, 101, 3, alice.Id, sentinelName, sentinelMsg+" one", 100)
		chatSummarySeed(t, env, 102, 3, alice.Id, sentinelName, sentinelMsg+" two", 101)
		task := chatSummaryTask{chatID: env.chatID, threadID: 3, provider: chatconv.ProviderAnthropic}

		// Provider failure.
		mark := len(mreqLogLines(hook))
		env.provider.script(chatAnswerErr(errors.New(sentinelErr + " " + sentinelKeyVal)))
		chatSummaryProcessTask(task)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "topic summary update failed")

		// Validation failure.
		mark = len(mreqLogLines(hook))
		env.provider.script(chatAnswerText(sentinelSum + " not json"))
		chatSummaryProcessTask(task)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "failed validation")

		// DB write failure via query callback during ReplaceIf transaction.
		mark = len(mreqLogLines(hook))
		failing := remembersFailTable(t, "query", "chat_topic_summaries")
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
			failing.Store(true)
			return chatAnswer{Text: `{"summary":"` + sentinelSum + `"}`}, nil
		})
		chatSummaryProcessTask(task)
		failing.Store(false)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "could not be written")

		// DB read failure on prepare & read path.
		mark = len(mreqLogLines(hook))
		origRead := chatSummaryRead
		chatSwap(t, &chatSummaryRead, func(context.Context, int64, int64) (topicsummary.Summary, error) {
			return topicsummary.Summary{}, errors.New(sentinelErr + " read")
		})
		chatSummaryProcessTask(task)
		_ = chatSummaryFor(context.Background(), env.chatID, 3)
		chatSwap(t, &chatSummaryRead, origRead)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "could not be read")

		// Redis failure at log read & gate.
		mark = len(mreqLogLines(hook))
		env.mr.SetError(sentinelErr + " redis")
		_ = chatSummaryGate(context.Background(), env.rc, env.chatID, 3)
		chatSummaryProcessTask(task)
		env.mr.SetError("")
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "summary gate failed")
	})

	t.Run("aiforget and forgetme", func(t *testing.T) {
		defer raidPosts.wait()
		env := newChatMemoryEnv(t)
		alice := env.member(sentinelName)
		target := env.message(alice, sentinelMsg)
		target.MessageId = 701
		target.Date = 1700000100

		// /aiforget Redis failure + summary delete failure.
		mark := len(mreqLogLines(hook))
		origSumDel := chatSummaryDeleteThreadRemoved
		chatSwap(t, &chatSummaryDeleteThreadRemoved, func(context.Context, int64, int64) (bool, error) {
			return false, errors.New(sentinelErr + " sumdel")
		})
		env.mr.SetError(sentinelErr + " redis")
		cmd := env.commandMessage(alice, "/aiforget", target)
		cmd.MessageId = 702
		cmd.Date = 1700000101
		env.deliver(cmd)
		env.mr.SetError("")
		chatSwap(t, &chatSummaryDeleteThreadRemoved, origSumDel)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "/aiforget tombstone write failed")
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "/aiforget topic summary delete failed")

		// /forgetme log delete & summary delete errors.
		mark = len(mreqLogLines(hook))
		origLogDel := chatLogDeleteUserFor
		origSumChatDel := chatSummariesDeleteChat
		chatSwap(t, &chatLogDeleteUserFor, func(context.Context, *redis.Client, int64, int64) (int, error) {
			return 0, errors.New(sentinelErr + " logdel")
		})
		env.deliver(env.commandMessage(alice, "/forgetme", nil))
		chatSwap(t, &chatLogDeleteUserFor, origLogDel)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "/forgetme could not delete everything")

		mark = len(mreqLogLines(hook))
		chatSwap(t, &chatSummariesDeleteChat, func(context.Context, int64) error {
			return errors.New(sentinelErr + " sumchat")
		})
		env.deliver(env.commandMessage(alice, "/forgetme", nil))
		chatSwap(t, &chatSummariesDeleteChat, origSumChatDel)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "/forgetme could not delete everything")
	})

	t.Run("lorebook read and timing", func(t *testing.T) {
		defer raidPosts.wait()
		env := newChatEnv(t)
		ctx := context.Background()
		t.Cleanup(func() { _ = lorebook.DeleteChat(ctx, env.chatID) })
		_, err := lorebook.Add(ctx, env.chatID, lorebook.Entry{
			Title: sentinelLBTitle, Keys: []string{sentinelLBKey},
			Content: sentinelLBTxt, Sticky: 2, ChancePct: 100, Enabled: true,
		}, 1)
		if err != nil {
			t.Fatal(err)
		}

		// DB error reading lorebook.
		mark := len(mreqLogLines(hook))
		origGet := lorebookGetFor
		chatSwap(t, &lorebookGetFor, func(context.Context, int64) (lorebook.Book, error) {
			return lorebook.Book{}, errors.New(sentinelErr + " lb")
		})
		lorebookCountMessage(ctx, env.rc, env.chatID, 0)
		lorebookFor(ctx, env.rc, env.chatID, 0, lorebookScan{Message: sentinelLBKey})
		chatSwap(t, &lorebookGetFor, origGet)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "[Lorebook] read failed")

		// Redis error in counter & timing.
		mark = len(mreqLogLines(hook))
		env.mr.SetError(sentinelErr + " redis")
		lorebookCountChatMessage(ctx, env.rc, env.chatID, 0)
		lorebookForChat(ctx, env.rc, env.chatID, 0, lorebookScan{Message: sentinelLBKey})
		env.mr.SetError("")
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "[Lorebook] counter increment failed")
	})

	t.Run("lorebook settings page", func(t *testing.T) {
		defer raidPosts.wait()
		env := newSettingsLorebookEnv(t)
		owner := settingsFiltersOwner(env, env.chat)
		t.Cleanup(func() { settingsLorebookClearWait(t, env, owner.Id) })

		if _, err := lorebook.Add(context.Background(), env.chat.Id, lorebook.Entry{
			Title: sentinelLBTitle, Keys: []string{sentinelLBKey},
			Content: sentinelLBTxt, ChancePct: 100, Enabled: true,
		}, owner.Id); err != nil {
			t.Fatal(err)
		}
		book, _ := lorebook.GetFresh(context.Background(), env.chat.Id)
		idStr := strconv.FormatInt(book.Entries[0].ID, 10)
		m := settingsListOpenMenuPage(env, env.chat, owner, settingsPageLorebook)

		// Read error on EntryByID.
		mark := len(mreqLogLines(hook))
		origByID := settingsLorebookEntryByID
		chatSwap(t, &settingsLorebookEntryByID, func(context.Context, int64, int64) (*lorebook.Entry, error) {
			return nil, errors.New(sentinelErr + " entry")
		})
		m.press("a", settingsLorebookActEntry, "r", idStr, "v", "1")
		chatSwap(t, &settingsLorebookEntryByID, origByID)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chat.Id, "could not be read")

		// Update error on us.
		mark = len(mreqLogLines(hook))
		origUpd := settingsLorebookUpdate
		chatSwap(t, &settingsLorebookUpdate, func(context.Context, int64, int64, int64, func(*lorebook.Entry) bool) (bool, error) {
			return false, errors.New(sentinelErr + " upd")
		})
		m.press("a", settingsLorebookActSet, "r", idStr, "t", "lg", "v", "1")
		chatSwap(t, &settingsLorebookUpdate, origUpd)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chat.Id, "updating lorebook entry")

		// Redis error on uk wait write.
		mark = len(mreqLogLines(hook))
		env.redis.SetError(sentinelErr + " waitredis")
		m.press("a", settingsLorebookActKeys, "r", idStr, "t", "k")
		env.redis.SetError("")
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chat.Id, "key wait")
	})

	lines := mreqLogLines(hook)
	if len(lines) == 0 {
		t.Fatal("no log lines captured")
	}
	for _, line := range lines {
		for _, s := range sentinels {
			if strings.Contains(line, s) {
				t.Fatalf("log line leaked sentinel %q: %s", s, line)
			}
		}
	}
}

type longMemoryStandIn struct {
	mu      sync.Mutex
	bodies  []string
	headers []http.Header
	reply   string
}

func (s *longMemoryStandIn) handler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.bodies = append(s.bodies, string(body))
	s.headers = append(s.headers, r.Header.Clone())
	text := s.reply
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, ":generateContent"):
		out, _ := json.Marshal(map[string]any{
			"candidates":    []map[string]any{{"content": map[string]any{"role": "model", "parts": []map[string]string{{"text": text}}}, "finishReason": "STOP"}},
			"usageMetadata": map[string]int{"promptTokenCount": 10, "candidatesTokenCount": 5},
		})
		_, _ = w.Write(out)
	case strings.HasSuffix(r.URL.Path, "/v1/chat/completions"):
		out, _ := json.Marshal(map[string]any{
			"model":   "Qwen/Qwen3-32B",
			"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": text}, "finish_reason": "stop"}},
			"usage":   map[string]int{"prompt_tokens": 10, "completion_tokens": 5},
		})
		_, _ = w.Write(out)
	default:
		out, _ := json.Marshal(map[string]any{
			"model": "test-model", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": text}},
			"usage":   map[string]int{"input_tokens": 10, "output_tokens": 5},
		})
		_, _ = w.Write(out)
	}
}

func TestLongMemoryRequestIsMinimal(t *testing.T) {
	standIn := &longMemoryStandIn{}
	server := httptest.NewServer(http.HandlerFunc(standIn.handler))
	t.Cleanup(server.Close)

	ctx := context.Background()

	for _, prov := range []string{chatconv.ProviderAnthropic, chatconv.ProviderGoogle, chatconv.ProviderFeatherless} {
		t.Run(prov, func(t *testing.T) {
			env := newChatSummaryEnv(t)
			chatSwap(t, &chatProviderOf, chatProviderFor)
			chatSwap(t, &chatAnthropicEndpoint, server.URL)
			chatSwap(t, &chatGeminiEndpoint, server.URL)
			chatSwap(t, &chatFeatherlessEndpoint, server.URL)
			chatSwap(t, &chatProviderHTTP, server.Client())
			chatSwap(t, &chatCooldown, time.Millisecond)
			withChatProviders(t, true, true, true)
			cfg := config.AppConfig
			chatSwap(t, &cfg.ChatAnthropicModel, "claude-haiku-5-5")
			chatSwap(t, &cfg.ChatGeminiModel, "gemini-4-hydrogen")
			withChatFeatherless(t, "chat-test-featherless-value", "Qwen/Qwen3-32B")
			t.Cleanup(func() { _ = lorebook.DeleteChat(ctx, env.chatID) })
			alice, bob := env.member("Alice"), env.member("Bob")
			alice.Username, bob.Username = "alice_handle_lm", "bob_handle_lm"
			chatSummarySeed(t, env, 991001, 3, alice.Id, "Alice", "Let us inspect the old bunker", 100)
			chatSummarySeed(t, env, 991002, 3, bob.Id, "Bob", "Sure, Friday works", 101)

			if _, err := lorebook.Add(ctx, env.chatID, lorebook.Entry{
				Title: "OldBunker", Keys: []string{"bunker"},
				Content: "Under the southern hatch", ChancePct: 100, Enabled: true,
			}, 1); err != nil {
				t.Fatal(err)
			}

			forbidden := []string{
				strconv.FormatInt(alice.Id, 10), strconv.FormatInt(bob.Id, 10),
				strconv.FormatInt(env.chatID, 10), "alice_handle_lm", "bob_handle_lm",
				"@" + env.bot.Username, "991001", "991002",
				cfg.AnthropicAPIKey, cfg.GeminiAPIKey, cfg.FeatherlessAPIKey,
			}

			// Summary request across each real adapter.
			standIn.mu.Lock()
			standIn.reply = `{"summary":"Members planned to inspect the bunker."}`
			standIn.bodies = nil
			standIn.mu.Unlock()
			_ = topicsummary.DeleteChat(ctx, env.chatID)
			chatSummaryProcessTask(chatSummaryTask{chatID: env.chatID, threadID: 3, provider: prov})
			if got := chatSummaryStored(t, env.chatID, 3); got.Text == "" {
				t.Fatalf("%s: summary was not stored via real adapter", prov)
			}

			// Reply with lorebook hit + summary across each real adapter.
			if err := chatconv.SetProvider(ctx, env.chatID, prov, 1); err != nil {
				t.Fatal(err)
			}
			env.mr.FastForward(time.Second)
			standIn.mu.Lock()
			standIn.reply = "From the " + prov + " notes: under the southern hatch."
			standIn.mu.Unlock()
			msg := env.mention(bob, "where is the bunker hatch?")
			msg.IsTopicMessage = true
			msg.MessageThreadId = 3
			env.deliver(msg)

			standIn.mu.Lock()
			bodies := append([]string(nil), standIn.bodies...)
			standIn.mu.Unlock()
			// summary + reply; a single style (repetition) retry of the reply is allowed.
			if len(bodies) < 2 || len(bodies) > 3 {
				t.Fatalf("%s: provider calls = %d, want 2 (summary + reply) or 3 with a style retry", prov, len(bodies))
			}
			if !strings.Contains(bodies[0], "inspect the old bunker") {
				t.Errorf("%s summary body missing log line: %s", prov, bodies[0])
			}
			if !strings.Contains(bodies[1], "Under the southern hatch") || !strings.Contains(bodies[1], "Members planned to inspect the bunker.") {
				t.Errorf("%s reply body missing lorebook/summary context: %s", prov, bodies[1])
			}
			for i, body := range bodies {
				for _, bad := range forbidden {
					if bad != "" && strings.Contains(body, bad) {
						t.Errorf("%s body[%d] carries %q: %s", prov, i, bad, body)
					}
				}
			}
		})
	}
}
