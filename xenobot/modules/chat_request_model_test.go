//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	log "github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
)

// TestChatRequestModel: a request's own Model reaches the Anthropic request and the log line; without
// one, and for the other providers, the configured model is asked.
func TestChatRequestModel(t *testing.T) {
	standIn := &chatProviderStandIn{}
	server := httptest.NewServer(http.HandlerFunc(standIn.handler))
	t.Cleanup(server.Close)
	withChatProviders(t, true, true, true)
	withChatFeatherless(t, "chat-test-featherless-value", "Qwen/Qwen3-32B")
	chatSwap(t, &chatProviderOf, chatProviderFor)
	chatSwap(t, &chatAnthropicEndpoint, server.URL)
	chatSwap(t, &chatGeminiEndpoint, server.URL)
	chatSwap(t, &chatFeatherlessEndpoint, server.URL)
	chatSwap(t, &chatProviderHTTP, server.Client())
	cfg := config.AppConfig
	chatSwap(t, &cfg.ChatAnthropicModel, "claude-haiku-5-5")
	chatSwap(t, &cfg.ChatGeminiModel, "gemini-4-hydrogen")

	hook := logrustest.NewGlobal()
	t.Cleanup(hook.Reset)
	level := log.GetLevel()
	log.SetLevel(log.DebugLevel)
	t.Cleanup(func() { log.SetLevel(level) })

	chatID := uniqueModuleChatID()
	aiUsageReset(t, chatID)
	ask := func(provider, model string) (sent, logged string) {
		t.Helper()
		hook.Reset()
		req := chatRequest{Static: "s", Dynamic: "d", User: "u", Model: model}
		call := chatCall{Lane: aiusage.LaneDays, ChatID: chatID}
		if _, err := chatConverse(context.Background(), context.Background(), call, provider, req); err != nil {
			t.Fatalf("%s: %v", provider, err)
		}
		body := standIn.bodies[len(standIn.bodies)-1]
		for _, entry := range hook.AllEntries() {
			if entry.Message == "[Chat] provider call" {
				logged, _ = entry.Data["model"].(string)
			}
		}
		if provider == chatconv.ProviderGoogle {
			// Gemini names the model in the URL.
			path := standIn.paths[len(standIn.paths)-1]
			_, named, _ := strings.Cut(path, "/models/")
			return strings.TrimSuffix(named, ":generateContent"), logged
		}
		var parsed struct {
			Model string `json:"model"`
		}
		if err := json.Unmarshal([]byte(body), &parsed); err != nil {
			t.Fatalf("%s body: %v", provider, err)
		}
		return parsed.Model, logged
	}

	for _, tc := range []struct{ provider, model, sent, logged string }{
		{chatconv.ProviderAnthropic, "test-memory-model", "test-memory-model", "test-memory-model"},
		{chatconv.ProviderAnthropic, "", "claude-haiku-5-5", "claude-haiku-5-5"},
		{chatconv.ProviderGoogle, "test-memory-model", "gemini-4-hydrogen", "gemini-4-hydrogen"},
		{chatconv.ProviderFeatherless, "test-memory-model", "Qwen/Qwen3-32B", "Qwen/Qwen3-32B"},
	} {
		sent, logged := ask(tc.provider, tc.model)
		if sent != tc.sent || logged != tc.logged {
			t.Errorf("%s model %q: sent %q logged %q", tc.provider, tc.model, sent, logged)
		}
	}
}
