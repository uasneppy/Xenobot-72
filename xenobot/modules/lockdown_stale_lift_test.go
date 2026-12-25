//go:build testtools

package modules

import (
	"context"
	"errors"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lockdown"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestLockdownLiftOfAStaleRowRestoresNothing holds the first half of LKR-05: a lift
// handed a row that another admin lifted meanwhile reads it again before the restore,
// sends no setChatPermissions and reports a lost lift, so it can never unlock a group
// under a newer lockdown with the old row's permissions.
func TestLockdownLiftOfAStaleRowRestoresNothing(t *testing.T) {
	env := newLockdownEnv(t)
	res := env.startRow(env.chat)
	wantStartOutcome(t, res, lockdownStartStarted)
	stale := *res.Row

	if won, err := lockdown.BeginLift(stale.ID, env.admin.Id, "Other admin", false); err != nil || !won {
		t.Fatalf("BeginLift = %v, %v", won, err)
	}
	restoresBefore := len(env.calls("setChatPermissions"))

	got := liftLockdownRow(context.Background(), env.bot, &stale, env.admin.Id, "Admin", logActor{User: &env.admin})
	if got.Outcome != lockdownLiftLost {
		t.Fatalf("Outcome = %d, want lockdownLiftLost", got.Outcome)
	}
	if n := len(env.calls("setChatPermissions")); n != restoresBefore {
		t.Fatalf("setChatPermissions calls = %d, want %d: a stale row must restore nothing", n, restoresBefore)
	}
}

// TestLockdownStartChecksLiftWhenConfirmFails holds the second half of LKR-05: when the
// confirmation write fails twice, the start still asks whether an /unlockdown lifted the
// row during the lock call, and puts the stored permissions back instead of leaving the
// group locked with no active lockdown.
func TestLockdownStartChecksLiftWhenConfirmFails(t *testing.T) {
	env := newLockdownEnv(t)
	previous := lockdownConfirmLocked
	t.Cleanup(func() { lockdownConfirmLocked = previous })
	lockdownConfirmLocked = func(id uint) (bool, error) {
		// An /unlockdown of the unconfirmed row lands while the lock call is on its way.
		if _, err := lockdown.BeginLift(id, env.admin.Id, "Admin", false); err != nil {
			t.Errorf("BeginLift: %v", err)
		}
		return false, errors.New("database unavailable")
	}

	res := env.startRow(env.chat)
	wantStartOutcome(t, res, lockdownStartLiftedMeanwhile)
	if res.Row == nil || res.Row.State == models.LockdownStateActive {
		t.Fatalf("returned row = %+v, want a lifting or lifted row", res.Row)
	}
}
