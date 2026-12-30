//go:build testtools

package modules

import (
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// A member named with a word the guard blocks gets a neutral label, so the brief names them without being
// blocked for it.
func TestChatBriefNamesABlockedNameNeutrally(t *testing.T) {
	env := newChatEnv(t)
	chatLogTurnOn(t, env)
	chatSwap(t, &chatBriefUserHourlyBudget, int64(100))
	if !lexguard.Check("Козел").Blocked {
		t.Fatal("fixture name is not blocked")
	}
	rude, bob, carol := env.member("Козел"), env.member("Bob"), env.member("Carol")
	msgs := briefTalk(env, rude, bob, carol)
	env.provider.script(chatAnswerText("Bob and Carol talked."))
	env.deliver(env.briefCommand(carol, msgs[0]))

	calls := env.provider.calls()
	if len(calls) != 1 {
		t.Fatalf("provider calls = %d, want 1", len(calls))
	}
	want := chatCanned(t, "brief_member_label") + " 1: before the story"
	if strings.Contains(calls[0].User, "Козел") || !strings.Contains(calls[0].User, want) {
		t.Errorf("transcript = %q, want the line %q and no blocked name", calls[0].User, want)
	}
}

// What is left of a verdict after the guard never reads as another person's entry.
func TestChatBriefSalvageDropsAWholeVerdictLine(t *testing.T) {
	got, ok := chatBriefSalvage(chatBriefJudge)([]string{"Bob: 2/10. Stayed calm.\nCarol: хуйня. Started it.\nAlice: 1/10."})
	if !ok || len(got) != 1 || got[0] != "Bob: 2/10. Stayed calm.\nAlice: 1/10." {
		t.Fatalf("salvaged = %q", got)
	}
}
