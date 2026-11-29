package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
)

// chatLeakStandIn answers every provider's conversation call with one scripted text in that provider's
// wire shape, preceded by the provider's own hidden thinking, so the adapters' skipping of it is
// exercised in the same run.
type chatLeakStandIn struct {
	mu     sync.Mutex
	answer string
	bodies []string
}

func (s *chatLeakStandIn) handler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.bodies = append(s.bodies, string(body))
	answer := s.answer
	s.mu.Unlock()
	quoted, _ := json.Marshal(answer)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, ":generateContent"):
		_, _ = fmt.Fprintf(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hidden thoughts","thought":true},{"text":%s}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":4}}`, quoted)
	case strings.HasSuffix(r.URL.Path, "/v1/chat/completions"):
		withThink, _ := json.Marshal("<think>hidden thoughts</think>\n\n" + answer)
		_, _ = fmt.Fprintf(w, `{"model":"Qwen/Qwen3-32B","choices":[{"message":{"role":"assistant","content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":4}}`, withThink)
	default:
		_, _ = fmt.Fprintf(w, `{"model":"claude-haiku-5-5","stop_reason":"end_turn","content":[{"type":"thinking","thinking":"hidden thoughts"},{"type":"text","text":%s}],"usage":{"input_tokens":10,"output_tokens":4}}`, quoted)
	}
}

// TestChatReasoningNeverReachesTheGroup drives all three real adapters through the watcher with a
// model that wrote its plan into the visible answer. Whether it used the reply tags or ignored them,
// the group sees the answer alone, and every request asked for the tags.
func TestChatReasoningNeverReachesTheGroup(t *testing.T) {
	const final = "Посвідчення котячого статусу не перевіряю. Фото схоже на правду"
	scenarios := []struct{ name, answer string }{
		{"the model puts its answer in the reply tags", styleLinePlan + "\n\n<reply>" + final + "</reply>"},
		{"the model answers in the tags after two drafts", "Draft: " + styleLinePlan + "\n<reply>Чернетка.</reply>\n" + styleLinePlan + "\n\n<reply>" + final + "</reply>\n\nDone."},
		{"the model ignores the tags", styleLinePlan + "\n\n" + final},
		{"the model closes a tag it never opened", styleLinePlan + "\n\n" + final + "</reply>"},
		{"the model opens a tag it never closes", styleLinePlan + "\n\n<reply>" + final},
	}
	providers := []string{chatconv.ProviderAnthropic, chatconv.ProviderGoogle, chatconv.ProviderFeatherless}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			standIn := &chatLeakStandIn{answer: sc.answer}
			server := httptest.NewServer(http.HandlerFunc(standIn.handler))
			t.Cleanup(server.Close)

			envs := make(map[string]*chatEnv, len(providers))
			for _, provider := range providers {
				env := newChatEnv(t)
				if provider != chatconv.ProviderAnthropic {
					if err := chatconv.SetProvider(context.Background(), env.chatID, provider, 1); err != nil {
						t.Fatalf("SetProvider %s: %v", provider, err)
					}
				}
				envs[provider] = env
			}
			chatSwap(t, &chatProviderOf, chatProviderFor)
			chatSwap(t, &chatAnthropicEndpoint, server.URL)
			chatSwap(t, &chatGeminiEndpoint, server.URL)
			chatSwap(t, &chatFeatherlessEndpoint, server.URL)
			chatSwap(t, &chatProviderHTTP, server.Client())
			cfg := config.AppConfig
			chatSwap(t, &cfg.ChatAnthropicModel, "claude-haiku-5-5")
			chatSwap(t, &cfg.ChatGeminiModel, "gemini-4-hydrogen")
			chatSwap(t, &cfg.ChatFeatherlessModel, "Qwen/Qwen3-32B")

			for _, provider := range providers {
				env := envs[provider]
				env.deliver(env.mention(env.member("Huntress"), "is that true?"))
				if got := env.sends(); len(got) != 1 || got[0] != final {
					t.Errorf("%s: the group saw %q, want only %q", provider, got, final)
				} else if strings.ContainsAny(got[0], "<>") {
					t.Errorf("%s: the group saw a tag in %q", provider, got[0])
				}
			}
			if len(standIn.bodies) != len(providers) {
				t.Fatalf("provider bodies = %d, want %d", len(standIn.bodies), len(providers))
			}
			for i, body := range standIn.bodies {
				if !strings.Contains(body, "anything outside the tags is discarded") {
					t.Errorf("request %d (%s) does not ask for the reply tags", i, providers[i])
				}
			}
		})
	}
}

// chatScriptedProvider answers every call with one text.
type chatScriptedProvider struct{ text string }

func (p chatScriptedProvider) converse(context.Context, chatRequest) (chatAnswer, error) {
	return chatAnswer{Text: p.text, Outcome: chatAnswered}, nil
}

// TestChatConverseKeepsOnlyTheReplyChannel: every lane's provider call goes through chatConverse, so a
// brief, a verdict, a ruling or a chime-in that came back wrapped in tags is cut to the tagged answer
// in one place, and an answer with no tags, such as a JSON object, is left as it was.
func TestChatConverseKeepsOnlyTheReplyChannel(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"tagged answer", "Plan: summarise in eight lines.\n<reply>Alex asked about rules.</reply>", "Alex asked about rules."},
		{"tags the model never closed", "plan <reply>Alex asked about rules.", "Alex asked about rules."},
		{"an empty tagged answer is empty", "plan <reply></reply>", ""},
		{"a closing tag it never opened", "Alex asked about rules.</reply>", "Alex asked about rules."},
		{"a self-closing tag", "Alex asked <reply/> about rules.", "Alex asked  about rules."},
		{"no tags", "Alex asked about rules.", "Alex asked about rules."},
		{"a JSON answer", `{"score":3,"say":"hello"}`, `{"score":3,"say":"hello"}`},
	}
	for _, lane := range []string{"conversation", "brief", "judge", "tiebreaker", "chime"} {
		for _, tc := range cases {
			chatSwap(t, &chatProviderOf, func(string) chatProvider { return chatScriptedProvider{text: tc.text} })
			ctx := context.Background()
			got, err := chatConverse(ctx, ctx, chatCall{Lane: lane, ChatID: -100}, chatconv.ProviderAnthropic, chatRequest{})
			if err != nil {
				t.Fatalf("%s/%s: %v", lane, tc.name, err)
			}
			if got.Text != tc.want {
				t.Errorf("%s/%s: text %q, want %q", lane, tc.name, got.Text, tc.want)
			}
		}
	}
}

// TestChatBriefRequestAsksForTheReplyChannel: a brief and a verdict are plain text the group reads,
// so their requests tell the model where its final message goes.
func TestChatBriefRequestAsksForTheReplyChannel(t *testing.T) {
	for _, kind := range []chatBriefKind{chatBriefShort, chatBriefLong, chatBriefJudge} {
		req := chatBriefRequest(kind, nil, "Facility 7", "Ukrainian", "2026-11-29")
		if !strings.Contains(req.User, "anything outside the tags is discarded") {
			t.Errorf("brief kind %d: the request does not ask for the reply tags:\n%s", kind, req.User)
		}
	}
}
