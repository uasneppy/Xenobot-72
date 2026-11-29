//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// burstUserIDs is the set of user IDs of the env's chat's burst rows.
func burstUserIDs(env *lockdownEnv) map[int64]bool {
	env.t.Helper()
	ids := make(map[int64]bool)
	for _, row := range env.burstRows() {
		ids[row.UserID] = true
	}
	return ids
}

// TestLockdownRecentAdminAdded holds LKR-07: a join an admin performed in the 10 minutes
// before a lock is noted in the recent-joins tracker and is never saved as a pre-lockdown
// burst row, so "Ban N recent joiners" can never ban it for good.
func TestLockdownRecentAdminAdded(t *testing.T) {
	t.Run("admin-added joins are not burst rows", func(t *testing.T) {
		env := newLockdownEnv(t)
		staffChat := lockdownBurstEnv(env)

		helper := env.newJoiner("Helper")
		env.join(helper, env.admin, "")

		helperBot := env.newJoiner("HelperBot")
		helperBot.IsBot = true
		env.serviceJoin(env.admin, nil, helperBot)

		anonAdded := env.newJoiner("AnonAdded")
		anonymous := gotgbot.User{Id: lockdownGroupAnonymousBot, FirstName: "Group", IsBot: true}
		env.serviceJoin(anonymous, &env.chat, anonAdded)

		raider := env.newJoiner("Raider")
		env.join(raider, raider, "")

		snapshot := env.recentSnapshot()
		for _, u := range []gotgbot.User{helper, helperBot, anonAdded} {
			if !snapshot[u.Id].AdminAdded {
				t.Errorf("tracker entry of %s = %+v, want it noted as added by an admin", u.FirstName, snapshot[u.Id])
			}
		}
		if snapshot[raider.Id].AdminAdded {
			t.Errorf("tracker entry of the self-joiner = %+v, want it not noted as admin-added", snapshot[raider.Id])
		}

		env.send(env.admin, "/lockdown raid")
		env.cycle()

		ids := burstUserIDs(env)
		if !ids[raider.Id] || len(ids) != 1 {
			t.Errorf("burst rows of users %v, want only the self-joiner %d", ids, raider.Id)
		}
		text := alertText(t, env, staffChat)
		for _, u := range []gotgbot.User{helper, helperBot, anonAdded} {
			if strings.Contains(text, fmt.Sprintf("<code>%d</code>", u.Id)) {
				t.Errorf("alert lists %s, whom an admin added: %q", u.FirstName, text)
			}
		}
		if want := staffMarker("lockdown_alert_counts") + " 1 0"; !strings.Contains(text, want) {
			t.Errorf("alert %q does not contain the counts %q", text, want)
		}
	})

	t.Run("non-admin performers stay burst rows", func(t *testing.T) {
		env := newLockdownEnv(t)
		lockdownBurstEnv(env)

		inviter := env.newJoiner("Inviter")
		env.fake.setMember(env.chat.Id, inviter.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		invited := env.newJoiner("Invited")
		env.join(invited, inviter, "")

		adminBot := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "OtherBot", IsBot: true}
		env.fake.setMember(env.chat.Id, adminBot.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator, CanRestrictMembers: true})
		botAdded := env.newJoiner("BotAdded")
		env.serviceJoin(adminBot, nil, botAdded)

		env.send(env.admin, "/lockdown raid")
		env.cycle()

		ids := burstUserIDs(env)
		if !ids[invited.Id] || !ids[botAdded.Id] {
			t.Errorf("burst rows of users %v, want the member-invited %d and the bot-added %d", ids, invited.Id, botAdded.Id)
		}
	})

	t.Run("either delivery's flag wins", func(t *testing.T) {
		env := newLockdownEnv(t)
		u := env.newJoiner("Both")
		trackLockdownRecentJoins(env.chat.Id, []lockdownRecentJoin{{UserID: u.Id, Name: "Both", At: time.Now().Add(-time.Minute)}})
		trackLockdownRecentJoins(env.chat.Id, []lockdownRecentJoin{{UserID: u.Id, Name: "Both", AdminAdded: true, At: time.Now()}})

		if got := env.recentSnapshot()[u.Id]; !got.AdminAdded {
			t.Errorf("merged entry = %+v, want AdminAdded from the second delivery", got)
		}
	})

	t.Run("an entry without the flag is not exempt", func(t *testing.T) {
		env := newLockdownEnv(t)
		lockdownBurstEnv(env)
		old := env.newJoiner("Old")

		// An entry an earlier build wrote, with no x field.
		if err := cache.GetRedisClient().ZAdd(context.Background(), lockdownRecentKey(env.chat.Id), redis.Z{
			Score:  float64(time.Now().Add(-time.Minute).UnixMilli()),
			Member: fmt.Sprintf(`{"i":%d,"n":"Old"}`, old.Id),
		}).Err(); err != nil {
			t.Fatalf("seed old entry: %v", err)
		}

		env.send(env.admin, "/lockdown raid")
		env.cycle()

		rows := env.burstRows()
		if len(rows) != 1 || rows[0].UserID != old.Id || rows[0].Source != models.BurstSourcePre {
			t.Errorf("burst rows = %+v, want the old entry saved as a pre row", rows)
		}
	})
}

func TestLockdownRecentAdminAddedRule(t *testing.T) {
	const botID, member, performer = 1, 2, 3
	base := lockdownJoinInput{Path: models.JoinPathMember, PerformerID: performer, MemberID: member, BotID: botID}
	with := func(edit func(*lockdownJoinInput)) lockdownJoinInput {
		in := base
		edit(&in)
		return in
	}
	cases := []struct {
		name string
		in   lockdownJoinInput
		want bool
	}{
		{"administrator", with(func(in *lockdownJoinInput) { in.PerformerStatus = gotgbot.ChatMemberStatusAdministrator }), true},
		{"creator", with(func(in *lockdownJoinInput) { in.PerformerStatus = gotgbot.ChatMemberStatusCreator }), true},
		{"bot account added by an admin", with(func(in *lockdownJoinInput) {
			in.MemberIsBot = true
			in.PerformerStatus = gotgbot.ChatMemberStatusAdministrator
		}), true},
		{"anonymous admin", with(func(in *lockdownJoinInput) { in.PerformerAnonymousAdmin = true }), true},
		{"unknown status", base, false},
		{"plain member", with(func(in *lockdownJoinInput) { in.PerformerStatus = gotgbot.ChatMemberStatusMember }), false},
		{"self join", with(func(in *lockdownJoinInput) {
			in.PerformerID = member
			in.PerformerStatus = gotgbot.ChatMemberStatusAdministrator
		}), false},
		{"bot administrator", with(func(in *lockdownJoinInput) {
			in.PerformerIsBot = true
			in.PerformerStatus = gotgbot.ChatMemberStatusAdministrator
		}), false},
		{"the bot itself performed", with(func(in *lockdownJoinInput) {
			in.PerformerID = botID
			in.PerformerStatus = gotgbot.ChatMemberStatusAdministrator
		}), false},
		{"no performer", with(func(in *lockdownJoinInput) {
			in.PerformerID = 0
			in.PerformerStatus = gotgbot.ChatMemberStatusAdministrator
		}), false},
		{"join request", with(func(in *lockdownJoinInput) {
			in.Path = models.JoinPathRequest
			in.PerformerStatus = gotgbot.ChatMemberStatusAdministrator
		}), false},
	}
	for _, tc := range cases {
		if got := lockdownRecentAdminAdded(tc.in); got != tc.want {
			t.Errorf("%s: lockdownRecentAdminAdded = %v, want %v", tc.name, got, tc.want)
		}
	}
}
