//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/timezone"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// TestChatClockInPrompts holds that a reply and a chime-in are told the group's own time, in the part no
// provider caches.
func TestChatClockInPrompts(t *testing.T) {
	const zone = "UTC+13:00"
	check := func(t *testing.T, chatID int64, ask func() chatRequest) {
		t.Helper()
		if err := timezone.Set(context.Background(), chatID, zone, 1); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = timezone.Remove(context.Background(), chatID) })
		line := func() string {
			return chatprompt.ClockLine(time.Now().In(time.FixedZone("", 13*3600)))
		}
		before := line()
		req := ask()
		if !strings.HasPrefix(req.User, before) && !strings.HasPrefix(req.User, line()) {
			t.Errorf("the user text does not start with the group's time %q:\n%.200s", before, req.User)
		}
		if strings.Contains(req.Static+req.Dynamic+req.Background, "[Now: ") {
			t.Error("the time is in a cached part")
		}
	}
	t.Run("reply", func(t *testing.T) {
		env := newChatEnv(t)
		check(t, env.chatID, func() chatRequest {
			env.deliver(env.mention(env.member("Alice"), "hi"))
			return env.provider.calls()[0]
		})
	})
	t.Run("chime-in", func(t *testing.T) {
		env := newChimeEnv(t, presence.ChimeModeSometimes)
		check(t, env.chatID, func() chatRequest {
			env.provider.script(chatAnswerText(chimeSayGood))
			env.deliver(env.message(env.member("Alice"), chimeEligibleText))
			return env.provider.calls()[0]
		})
	})
}
