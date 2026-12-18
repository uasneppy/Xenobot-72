//go:build testtools

package modules

import (
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// lateDeliveryEnv is a locked chat whose one raider joined and was banned by the
// worker, with the joiner row moved 30 s into the past so the next delivery about the
// raider comes after the dedupe window.
func lateDeliveryEnv(t *testing.T) (*lockdownEnv, *models.ChatLockdown, gotgbot.User, models.LockdownJoiner) {
	t.Helper()
	env := newLockdownEnv(t)
	ld, users := env.lockAndBan("Raider")
	raider := users[0]
	row := env.joinerRow(raider.Id)
	live := env.fake.member(env.chat.Id, raider.Id)
	if live == nil || live.Status != gotgbot.ChatMemberStatusKicked || live.UntilDate != row.BanUntil {
		t.Fatalf("setup: live member = %+v, want kicked until the row's ban_until %d", live, row.BanUntil)
	}
	ageJoiner(t, row.ID, 30*time.Second)
	return env, ld, raider, row
}

// wantJoinerUntouched fails unless the raider's row is still the banned row first, with
// the end date the ban was placed under.
func wantJoinerUntouched(t *testing.T, env *lockdownEnv, raider gotgbot.User, first models.LockdownJoiner, after string) {
	t.Helper()
	got := env.joinerRow(raider.Id)
	if got.ID != first.ID || got.State != models.JoinerStateBanned || got.BanUntil != first.BanUntil ||
		got.JoinPath != first.JoinPath {
		t.Fatalf("after %s: row = %+v, want the banned row left as it was (path %q, ban_until %d)",
			after, got, first.JoinPath, first.BanUntil)
	}
}

// TestLockdownLateDeliveryKeepsBanLiftable holds the fix for review B12. A second
// delivery about a joiner that arrives more than 20 s after the worker banned them (the
// join's service message, a chat_member update an administrator performed, a join
// request) used to reclaim the banned row with a new ban_until or a new state; the
// worker then read the ban still in place as someone else's and the lift left the
// person banned for about 330 days. While the joiner is still kicked the row is left
// alone, so the lift finds the ban and removes it.
func TestLockdownLateDeliveryKeepsBanLiftable(t *testing.T) {
	t.Run("the row is left alone and the lift unbans", func(t *testing.T) {
		env, ld, raider, first := lateDeliveryEnv(t)

		env.serviceJoin(raider, nil, raider)
		wantJoinerUntouched(t, env, raider, first, "the late service message")
		env.cycle()
		wantJoinerUntouched(t, env, raider, first, "a worker cycle")

		env.join(raider, env.admin, "")
		wantJoinerUntouched(t, env, raider, first, "a late chat_member update performed by an administrator")

		env.joinRequest(raider, "")
		wantJoinerUntouched(t, env, raider, first, "a late join request")
		env.cycle()
		wantJoinerUntouched(t, env, raider, first, "a second worker cycle")

		if got := len(env.bansOf(raider.Id)); got != 1 {
			t.Errorf("banChatMember calls = %d, want 1: no delivery of the same join bans again", got)
		}
		if got := len(env.declinesOf(raider.Id)); got != 0 {
			t.Errorf("declineChatJoinRequest calls = %d, want none: the row is not turned into a request", got)
		}

		env.liftUntilDone(ld)

		if got := len(env.unbansOf(raider.Id)); got != 1 {
			t.Errorf("unbanChatMember calls = %d, want 1: the lift removes the lockdown's own ban", got)
		}
		if row := env.joinerRow(raider.Id); row.State != models.JoinerStateUnbanned {
			t.Errorf("row after the lift = %q, want unbanned", row.State)
		}
		if live := env.fake.member(env.chat.Id, raider.Id); live == nil || live.Status != gotgbot.ChatMemberStatusLeft {
			t.Errorf("live member after the lift = %+v, want left: the ban is gone", live)
		}
	})

	t.Run("an unreadable live status leaves the row alone", func(t *testing.T) {
		env, _, raider, first := lateDeliveryEnv(t)
		// A read that worked would show the raider gone and let the row be reclaimed, so
		// only the failed read can keep it.
		env.fake.setMember(env.chat.Id, raider.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusLeft})
		env.fake.script("getChatMember", env.chat.Id, staffFakeError(500, "Internal Server Error"))

		env.serviceJoin(raider, nil, raider)

		wantJoinerUntouched(t, env, raider, first, "a delivery whose live check failed")
	})
}
