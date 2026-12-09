//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func chatBackgroundJob(env *chatEnv, name string, lore []string) chatJob {
	return chatJob{
		chatID: env.chatID, chatTitle: "Lab", userID: 7, messageID: 99,
		turn: chatprompt.Turn{Name: name, Text: "hello bot"}, provider: chatconv.ProviderAnthropic,
		lore: lore,
	}
}

func TestChatBackgroundCarriesLore(t *testing.T) {
	ctx := context.Background()
	env := newChatEnv(t)
	items := []string{"Fridays are quiz night", "The kettle is called Boris"}

	req := chatBuildRequest(ctx, chatBackgroundJob(env, "Ann", items), "xeno_bot", nil, nil, chatDownloadedMedia{})
	want := chatprompt.LoreSection(items)
	if want == "" || req.Background != want {
		t.Fatalf("Background = %q, want the lore section %q", req.Background, want)
	}
	for _, item := range items {
		if !strings.Contains(req.Background, item) || strings.Contains(req.User, item) {
			t.Errorf("lore item %q must be in Background and not in User", item)
		}
	}
	if none := chatBuildRequest(ctx, chatBackgroundJob(env, "Ann", nil), "xeno_bot", nil, nil, chatDownloadedMedia{}); none.Background != "" {
		t.Errorf("a job without lore has Background %q, want empty", none.Background)
	}
}

func TestChatBackgroundSurvivesRetries(t *testing.T) {
	req := chatRequest{User: "u", UserNoMedia: "n", Background: "bg"}
	if got := chatWithLanguageRetry(req, "English"); got.Background != "bg" {
		t.Errorf("language retry Background = %q, want bg", got.Background)
	}
}

func TestChatBackgroundReachesAnthropic(t *testing.T) {
	standIn := &chatProviderStandIn{}
	server := httptest.NewServer(http.HandlerFunc(standIn.handler))
	t.Cleanup(server.Close)
	env := newChatEnv(t)
	chatSwap(t, &chatAnthropicEndpoint, server.URL)
	chatSwap(t, &chatProviderHTTP, server.Client())
	cfg := config.AppConfig
	chatSwap(t, &cfg.ChatAnthropicModel, "claude-haiku-5-5")

	ctx := context.Background()
	items := []string{"Fridays are quiz night"}
	provider := chatProviderFor(chatconv.ProviderAnthropic)
	for _, name := range []string{"Ann", "Bob"} {
		req := chatBuildRequest(ctx, chatBackgroundJob(env, name, items), "xeno_bot", nil, nil, chatDownloadedMedia{})
		if _, err := provider.converse(ctx, req); err != nil {
			t.Fatalf("converse: %v", err)
		}
	}
	if len(standIn.bodies) != 2 {
		t.Fatalf("bodies = %d, want 2", len(standIn.bodies))
	}
	var first [2]string
	for i, body := range standIn.bodies {
		var parsed struct {
			Messages []struct {
				Content []struct {
					Text         string          `json:"text"`
					CacheControl json.RawMessage `json:"cache_control"`
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal([]byte(body), &parsed); err != nil {
			t.Fatalf("body %d: %v", i, err)
		}
		blocks := parsed.Messages[0].Content
		if len(blocks) < 2 || len(blocks[0].CacheControl) == 0 || !strings.Contains(blocks[0].Text, items[0]) {
			t.Fatalf("body %d: first user block must be the cached background, got %+v", i, blocks)
		}
		first[i] = blocks[0].Text
	}
	if first[0] != first[1] {
		t.Errorf("first user blocks differ between turns:\n%q\n%q", first[0], first[1])
	}
}
