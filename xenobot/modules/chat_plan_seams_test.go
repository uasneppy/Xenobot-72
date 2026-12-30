//go:build testtools

package modules

import (
	"context"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/backup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// A line that is being sent while the group's plans are deleted must not bring its plan back when
// Telegram refuses it, also when Group plans is on again by then. The line after is the one that would:
// its row is deleted before the send and put back by a send that never happened.
func TestPlanSendDuringADelete(t *testing.T) {
	env := newPlanLines(t)
	ctx := context.Background()
	limited := &gotgbot.TelegramError{Code: 429, Description: "Too Many Requests", ResponseParams: &gotgbot.ResponseParameters{RetryAfter: 1}}
	on := func() {
		if err := presence.SetPlansEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Error(err)
		}
	}
	off := func() {
		if res := applyPresencePlansEnabled(ctx, env.chatID, false, 1); res.Outcome != presenceApplied {
			t.Errorf("off: %+v", res)
		}
	}
	for why, during := range map[string]func(){
		"switched off":        off,
		"switched off and on": func() { off(); on() },
		"reset, then on": func() {
			if err := applyBackupReset(env.chatID, []string{backup.BackupModulePresence}); err != nil {
				t.Error(err)
			}
			on()
		},
	} {
		on()
		env.seed()
		env.clock(0, 16, 5)
		env.cycle() // the line before is late: the plan moves on to the line after
		env.wantRow(why+": before the send", models.ChatPlanAfter)
		env.clock(1, 11, 5)
		ran := false
		env.wrap.mu.Lock()
		env.wrap.err, env.wrap.hook = limited, func() { ran = true; during() }
		env.wrap.mu.Unlock()
		env.provider.script(chatAnswerText("<reply>How was game night?</reply>"))
		env.cycle()
		env.wantRow(why, "")
		if !ran {
			t.Errorf("%s: nothing was sent", why)
		}
	}
}

// Every delete of a chat's plans takes the send note first.
func TestPlansAreDeletedAfterTheSendNote(t *testing.T) {
	env := newPlanLines(t)
	ctx := context.Background()
	var noted []bool
	real := chatPlansDeleteChat
	mreqSwap(t, &chatPlansDeleteChat, func(ctx context.Context, chatID int64) error {
		noted = append(noted, env.mr.Exists(chatDaysKey(chatID, planSendKey)))
		return real(ctx, chatID)
	})
	job := &dayJob{ctx: ctx, chatID: env.chatID, client: env.rc}
	for _, c := range []struct {
		why     string
		deletes func()
	}{
		{"switched off", func() { applyPresencePlansEnabled(ctx, env.chatID, false, 1) }},
		{"written plans", func() { _ = job.dropTakenBackPlans(ctx, nil, nil, 0) }},
		{"owner off", func() { _ = chatDaysSwitchedOff(ctx, env.chatID, 1) }},
		{"never on", func() { _ = chatDaysSwitchedOff(ctx, env.chatID, 1) }},
		{"moved", func() { chatDaysMoveChat(env.chatID, uniqueModuleChatID()) }},
	} {
		why, deletes := c.why, c.deletes
		noted = nil
		env.rc.Set(ctx, chatDaysKey(env.chatID, planSendKey), "x", 0)
		deletes()
		if len(noted) == 0 || noted[0] {
			t.Errorf("%s: deletes = %v, want one with the note gone", why, noted)
		}
	}
}
