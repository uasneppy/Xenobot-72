//go:build testtools

package modules

import (
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/memberreq"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestMemberReqJoinNoWelcomeAfterUnconfirmedRemoval holds MRD-03: a kick or ban at join whose
// answer was unknown may have removed the member, so the join entry posts no welcome; a definite
// refusal leaves the member in the group and the welcome follows as before.
func TestMemberReqJoinNoWelcomeAfterUnconfirmedRemoval(t *testing.T) {
	cases := []struct {
		name        string
		action      int
		method      string
		code        int
		wantWelcome bool
	}{
		{"a kick answered 502", models.RequirementActionKick, "unbanChatMember", 502, false},
		{"a ban answered 502", models.RequirementActionBan, "banChatMember", 502, false},
		{"a ban refused 400", models.RequirementActionBan, "banChatMember", 400, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := mreqJoinEnv(t, map[memberreq.Rule]int{memberreq.RuleLastName: c.action}, true)
			member := env.mreqMember("Alex", "", "alex")
			env.fake.script(c.method, env.chat.Id, staffFakeError(c.code, "Telegram trouble"))

			env.mreqJoin(member)

			welcomes := mreqCountText(env.mreqSentTexts(), mreqWelcomeWord)
			if c.wantWelcome && welcomes != 1 {
				t.Fatalf("welcomes = %d, want 1 after a definite refusal", welcomes)
			}
			if !c.wantWelcome && welcomes != 0 {
				t.Fatalf("welcomes = %d, want none after a removal whose answer was unknown", welcomes)
			}
		})
	}
}
