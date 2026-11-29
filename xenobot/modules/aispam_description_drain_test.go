//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// blockingChatClient answers getChat only when its context ends, as a Telegram that
// never answers would.
type blockingChatClient struct{}

func (blockingChatClient) RequestWithContext(ctx context.Context, _ string, _ string, _ map[string]any, _ *gotgbot.RequestOpts) (json.RawMessage, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (blockingChatClient) GetAPIURL(*gotgbot.RequestOpts) string               { return "" }
func (blockingChatClient) FileURL(string, string, *gotgbot.RequestOpts) string { return "" }

// TestAISpamDescriptionEndsWithTheDrain holds the second half of LKR-08: the getChat
// that reads a chat's description derives from the /aispam pool's context, so the
// shutdown drain cuts it short, and a lookup cut off that way caches nothing.
func TestAISpamDescriptionEndsWithTheDrain(t *testing.T) {
	restoreAISpamPool(t)
	chatID := uniqueModuleChatID()
	bot := &gotgbot.Bot{Token: "test", User: gotgbot.User{Id: staffTestBotID}, BotClient: blockingChatClient{}}

	done := make(chan string, 1)
	go func() { done <- aispamChatDescription(bot, chatID) }()
	time.Sleep(20 * time.Millisecond)
	aispamCancel()

	select {
	case got := <-done:
		if got != "" {
			t.Fatalf("description = %q, want empty", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the description lookup was not cut short by the pool's cancellation")
	}
	aispamDescriptions.mu.Lock()
	_, cached := aispamDescriptions.entries[chatID]
	aispamDescriptions.mu.Unlock()
	if cached {
		t.Fatal("a lookup cut off by the shutdown was cached")
	}
}
