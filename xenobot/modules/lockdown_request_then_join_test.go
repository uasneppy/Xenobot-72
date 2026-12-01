//go:build testtools

package modules

import (
	"context"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lockdown"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestLockdownRequestThenLinkJoinIsBanned holds LKR-01: a person who sends a join
// request during a lockdown and then joins through an ordinary invite link while the
// request is still open is banned, never let in as a duplicate of the request. The join
// turns the request row into a join row; a row whose decline was in flight goes back to
// pending when the decline ends, and the next worker pass bans it.
func TestLockdownRequestThenLinkJoinIsBanned(t *testing.T) {
	cases := []struct {
		name          string
		declineFlying bool
	}{
		{name: "request still pending", declineFlying: false},
		{name: "request decline in flight", declineFlying: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newLockdownEnv(t)
			wantStartOutcome(t, env.startRow(env.chat), lockdownStartStarted)

			raider := env.newJoiner("Raider")
			env.joinRequest(raider, "")
			row := env.joinerRow(raider.Id)
			if row.JoinPath != models.JoinPathRequest || row.State != models.JoinerStatePending {
				t.Fatalf("request row = path %q state %q, want request pending", row.JoinPath, row.State)
			}
			if c.declineFlying {
				won, err := lockdown.ClaimJoiner(row.ID, models.JoinerStatePending, models.JoinerStateActing)
				if err != nil || !won {
					t.Fatalf("ClaimJoiner = %v, %v", won, err)
				}
			}

			env.join(raider, raider, "https://t.me/+plainlink")
			joined := env.joinerRow(raider.Id)
			if joined.JoinPath == models.JoinPathRequest {
				t.Fatalf("after the link join the row is still a join request")
			}

			if c.declineFlying {
				row.State = models.JoinerStateActing
				lockdownDeclineOne(context.Background(), env.bot, row)
				if got := env.joinerRow(raider.Id); got.State != models.JoinerStatePending {
					t.Fatalf("after the in-flight decline the row is %q, want pending", got.State)
				}
			}

			env.cycleUntilIdle()
			if got := env.joinerRow(raider.Id); got.State != models.JoinerStateBanned {
				t.Fatalf("joiner state = %q, want banned", got.State)
			}
			if bans := env.calls("banChatMember"); len(bans) == 0 {
				t.Fatal("no banChatMember was sent for the joiner")
			}
		})
	}
}
