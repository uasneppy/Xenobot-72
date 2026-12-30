//go:build testtools

package modules

import (
	"context"
	"testing"
	"time"
)

// A day's call gets more time than the clients give a reply, or a slow provider never finishes a long day.
func TestDaysCallAsksForLonger(t *testing.T) {
	env := newChatDaysEnv(t)
	var asked, left time.Duration
	chatSwap(t, &chatProviderOf, func(string) chatProvider {
		return chatFuncProvider(func(ctx context.Context, req chatRequest) (chatAnswer, error) {
			asked = req.Timeout
			deadline, _ := ctx.Deadline()
			left = time.Until(deadline)
			return chatAnswer{Text: dayReply(dayDefaultPoint)}, nil
		})
	})
	env.chatter(12, env.member("Alice").Id, env.at(1, 12))
	env.cycle()
	if asked != 2*time.Minute || left < 115*time.Second {
		t.Fatalf("the call asked for %v and had %v, want 2 minutes", asked, left)
	}
}
