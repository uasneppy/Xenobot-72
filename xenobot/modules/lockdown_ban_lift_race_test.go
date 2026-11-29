//go:build testtools

package modules

import (
	"context"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lockdown"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestLockdownBanOneSkipsALiftedLockdown proves that a joiner claimed while the
// lockdown was active is not banned once a lift has started before the paced ban call
// (LKR-04): the call reads the lockdown again, sends no banChatMember, and the row
// goes back to pending with no attempt counted, for the lift to cancel.
func TestLockdownBanOneSkipsALiftedLockdown(t *testing.T) {
	env := newLockdownEnv(t)
	res := env.startRow(env.chat)
	wantStartOutcome(t, res, lockdownStartStarted)

	raider := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Raider"}
	env.join(raider, raider, "")
	row := env.joinerRow(raider.Id)
	if row.State != models.JoinerStatePending {
		t.Fatalf("joiner state = %q, want pending", row.State)
	}
	won, err := lockdown.ClaimJoiner(row.ID, models.JoinerStatePending, models.JoinerStateActing)
	if err != nil || !won {
		t.Fatalf("ClaimJoiner = %v, %v", won, err)
	}
	if won, err := lockdown.BeginLift(row.LockdownID, env.admin.Id, "Admin", false); err != nil || !won {
		t.Fatalf("BeginLift = %v, %v", won, err)
	}

	bansBefore := len(env.calls("banChatMember"))
	lockdownBanOne(context.Background(), env.bot, row)

	if got := len(env.calls("banChatMember")); got != bansBefore {
		t.Fatalf("banChatMember calls = %d, want %d: a lifting lockdown must not ban", got, bansBefore)
	}
	after := env.joinerRow(raider.Id)
	if after.State != models.JoinerStatePending || after.Attempts != 0 {
		t.Fatalf("joiner = state %q attempts %d, want pending with 0 attempts", after.State, after.Attempts)
	}
}
