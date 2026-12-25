//go:build testtools

package modules

import (
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestStaffActionConfirmAfterStop: a staff action Confirm that lands after
// StopStaffActions cancelled the run context records nothing and starts no run: the
// card says the bot is restarting, no audit record is written, no group is looked up
// or written, and the target lock is free (STF-06), as an undo Confirm already does.
func TestStaffActionConfirmAfterStop(t *testing.T) {
	env := newStaffActionEnv(t, 2)
	resetStaffActionsContextAfter(t)
	for _, group := range env.groups {
		env.fake.setMember(group, staffTestTarget, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
	}
	env.send(env.issuer, "/ban 4242")
	token, msgID := env.card()

	StopStaffActions()
	env.tap(env.issuer, staffActRunConfirm, token, msgID)
	env.waitRuns()

	if text := env.lastEditText(env.staffChat, msgID); !strings.Contains(text, staffMarker("staff_act_abort_restarting")) {
		t.Errorf("card after the shutdown lacks the restart text:\n%s", text)
	}
	if state := cardState(t, token); state != staffCardAborted {
		t.Errorf("card state = %q, want %q", state, staffCardAborted)
	}
	var records int64
	if err := db.DB.Model(&models.StaffAction{}).Where("staff_chat_id = ?", env.staffChat).Count(&records).Error; err != nil {
		t.Fatalf("count staff_actions: %v", err)
	}
	if records != 0 {
		t.Errorf("a Confirm after the shutdown wrote %d audit record(s), want none", records)
	}
	for _, group := range env.groups {
		if got := env.memberLookups(group, staffTestTarget); got != 0 {
			t.Errorf("group %d: %d lookup(s) of the target after the shutdown, want none", group, got)
		}
		if writes := env.writes(group); len(writes) != 0 {
			t.Errorf("group %d: write calls %+v after the shutdown, want none", group, writes)
		}
	}
	if holder := targetLockHolder(t, env.staffChat, staffTestTarget); holder != "" {
		t.Errorf("target lock holder after the refused Confirm = %q, want the key gone", holder)
	}
}
