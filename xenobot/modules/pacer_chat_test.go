//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// One group under a Telegram limit of its own must not stop the lockdown bans of another.
func TestLockdownBansPassOverLimitedChat(t *testing.T) {
	env := newLockdownEnv(t)
	env.lockAsAdmin("raid")
	victim := env.addChat()
	limited := env.newJoiner("Lim")
	env.join(limited, limited, "https://t.me/+abc")
	first := env.chat
	env.chat = victim
	env.lockAsAdmin("raid")
	raider := env.newJoiner("Rai")
	env.join(raider, raider, "https://t.me/+abc")
	// 20000 of the fast pacer's 5 ms units: 100 s, longer than any call waits.
	env.fake.script("banChatMember", first.Id, staffFake429(20000))

	env.cycle()

	if row := env.joinerRow(raider.Id); row.State != models.JoinerStateBanned {
		t.Errorf("the other group's joiner = %q, want banned", row.State)
	}
	env.chat = first
	if row := env.joinerRow(limited.Id); row.State != models.JoinerStatePending || row.Attempts != 0 || row.ClaimedAt != nil {
		t.Errorf("the limited group's joiner = %+v, want pending and free", row)
	}
}

// A federation fan-out leaves a limited group for the end, and then still bans there.
func TestFedEachChatLeavesLimitedForTheEnd(t *testing.T) {
	withMiniredisServer(t)
	mreqSwap(t, &fedPacer, ratelimit.NewTelegramPacer(ratelimit.TelegramPacerOptions{
		NextKey: "xenobot:fed:pace:next", BlockKey: "xenobot:fed:pace:block", Interval: 1,
	}))
	var order []int64
	limited := false
	failed, total := fedEachChat("fban", 7, []int64{-1, -2, -3}, func(_ context.Context, chatID int64) error {
		order = append(order, chatID)
		if chatID == -1 && !limited {
			limited = true
			return staffFake429(2)
		}
		if chatID == -3 {
			return errors.New("no")
		}
		return nil
	}, func(int64) {})
	if want := []int64{-1, -2, -3, -1}; !slices.Equal(order, want) || failed != 1 || total != 3 {
		t.Errorf("order = %v, failed %d of %d, want %v and 1 of 3", order, failed, total, want)
	}
}
