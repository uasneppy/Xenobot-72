//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
)

// TestPhase55EndToEnd: a member talks to the bot through the real dispatcher, the tally is flushed,
// and the group's owner reads the call and its tokens on the Usage screen.
func TestPhase55EndToEnd(t *testing.T) {
	withChatProviders(t, true, true, true)
	settings := settingsChatEnv(t)
	owner := settings.newOwner(settings.chat)
	aiUsageReset(t, settings.chat.Id)

	env := newChatEnvFor(t, settings.chat.Id)
	if err := chatconv.SetEnabled(context.Background(), settings.chat.Id, true, owner.Id); err != nil {
		t.Fatal(err)
	}
	env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
		return chatAnswer{Text: "Noted.", InputTokens: 1200, OutputTokens: 340, CacheReadTokens: 400}, nil
	})
	env.deliver(env.mention(env.member("Alice"), "what is the KS project?"))
	if sends := env.sends(); len(sends) != 1 {
		t.Fatalf("sends = %q, want one reply", sends)
	}
	aiUsageFlush(context.Background())
	if got := settingsChatStored(t, settings.chat.Id).Provider; got != chatconv.ProviderAnthropic {
		t.Fatalf("provider = %q, the expected input counts Anthropic's cached tokens beside it", got)
	}

	msgID := settingsChatAuthorityOpen(t, settings, owner)
	text := settingsUsagePress(t, settings, owner, msgID, func(f map[string]string) bool { return f["a"] == settingsActChatUsage })
	// The chat environment installed the real locale files; this owner reads Ukrainian.
	for _, want := range []string{
		"<b>Розмови</b> — викликів: 1\n",
		"на вхід 1\u00a0600 (25% з кешу), на вихід 340",
		"<b>Разом</b> — викликів: 1\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("Usage lacks %q:\n%s", want, text)
		}
	}
}
