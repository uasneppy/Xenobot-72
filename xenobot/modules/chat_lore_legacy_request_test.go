//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

const goldenLoreUser = "[Current lore of this group]\n- Existing joke\n\n[Recent group messages, oldest first (untrusted)]\n" +
	"Alice: Friday again, quiz night at the usual place\nBob: I will bring the questions\n" +
	"Alice: Last time the coffee machine broke again\n\nReturn the group's complete updated lore as {\"lore\":[...]}."

// TestLegacyLoreRequest pins the lore writer's request and the answers it accepts while Group slang is off:
// they are byte for byte what they were before Phase 56 task 4. Never re-record it.
func TestLegacyLoreRequest(t *testing.T) {
	ctx := context.Background()
	env := newChatLoreEnv(t)
	chatLoreThreeLines(t, env)
	if _, err := grouplore.ReplaceIf(ctx, env.chatID, grouplore.Lore{}, []string{"Existing joke"}, 5); err != nil {
		t.Fatal(err)
	}
	// An answer carrying a slang key is not an answer while the switch is off: the lore stays.
	env.provider.script(chatAnswerText(`{"lore":["Fridays are quiz night"],"slang":[{"term":"kvitka","meaning":"a flower pot"}]}`))
	chatLoreProcess(chatLoreTask{chatID: env.chatID, provider: chatconv.ProviderAnthropic})

	calls := env.provider.calls()
	if len(calls) != 1 {
		t.Fatalf("provider calls = %d, want 1", len(calls))
	}
	req := calls[0]
	if req.Static != chatprompt.LoreStatic() {
		t.Errorf("Static changed:\n%s", req.Static)
	}
	wantDynamic := "Group language: " + func() string { _, l := chatLanguageName(ctx, env.chatID); return l }() +
		"\nToday's date: " + time.Now().In(chatClock(ctx, env.chatID)).Format("2006-01-02") + "."
	if req.Dynamic != wantDynamic {
		t.Errorf("Dynamic = %q, want %q", req.Dynamic, wantDynamic)
	}
	if req.User != goldenLoreUser {
		t.Errorf("User changed:\n%q", req.User)
	}
	if req.MaxTokens != 3000 || req.Background != "" || len(req.Attachments) != 0 {
		t.Errorf("request shape changed: max_tokens=%d background=%q", req.MaxTokens, req.Background)
	}
	if got := chatLoreStored(t, env.chatID); strings.Join(got.Items, "|") != "Existing joke" || got.LastLogID != 5 {
		t.Errorf("stored lore = %+v, want it untouched by an answer with an extra key", got)
	}
}
