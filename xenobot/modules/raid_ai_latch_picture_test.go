//go:build testtools

package modules

import (
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// The raid fire latch is about counting toward a lockdown: it must not stop "Delete spam pictures".
func TestAISpamPicturesDuringRaidFireLatch(t *testing.T) {
	env := newPictureEnv(t)
	pictureSwitches(t, env.chat.Id, true, true)
	if err := env.redis.Set(raidKey(env.chat.Id, raidPartFire), "1"); err != nil {
		t.Fatalf("set the fire latch: %v", err)
	}

	member := env.newMembers(1, 2*time.Hour)[0]
	env.sendMedia(member, gotgbot.Message{Photo: photoNamed("latched")})
	env.settleAI()

	if got := env.claudeRequests(); got != 1 {
		t.Errorf("provider requests = %d, want 1", got)
	}
	if got := len(env.deletedIDs()); got != 1 {
		t.Errorf("deleted = %d, want 1", got)
	}
	env.wantVerdictItems(0)
}
