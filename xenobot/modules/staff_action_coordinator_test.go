//go:build testtools

package modules

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// TestStaffRunCoordinatorPanicKeepsTargetLock: a panic in the coordinator's progress
// loop (here a progress render) must not free the per-target lock while the fan-out
// is still writing in other groups, or a second staff action or undo on the same
// target could run at once (STF-07). The lock is freed only after the fan-out ended,
// and the run still finishes and delivers its final summary.
func TestStaffRunCoordinatorPanicKeepsTargetLock(t *testing.T) {
	env := newStaffActionEnv(t, 2)
	mreqSwap(t, &staffActionEditEvery, time.Millisecond)
	const token = "coordinator-panic-card"
	card := &staffActionCard{
		Token: token, Issuer: env.issuer.Id, StaffChat: env.staffChat, Kind: staffKindBan, Target: staffTestTarget,
	}
	if held, err := acquireStaffTargetLock(card.StaffChat, card.Target, token); err != nil || !held {
		t.Fatalf("acquireStaffTargetLock = %v, %v", held, err)
	}
	t.Cleanup(func() { releaseStaffTargetLock(card.StaffChat, card.Target, token) })

	links := []models.StaffGroupLink{{GroupChatID: env.groups[0]}, {GroupChatID: env.groups[1]}}
	release := make(chan struct{})
	panicked := make(chan struct{})
	var once sync.Once
	delivered := make(chan struct{})
	spec := staffRunSpec{
		Card:   card,
		Links:  links,
		ChatID: env.staffChat,
		MsgID:  1,
		Group: func(ctx context.Context, i int, _ *staffOwnerPass) staffGroupResult {
			if i == 1 {
				// The second group is still writing when the coordinator panics.
				<-release
			}
			return staffGroupResult{Link: links[i], Outcome: staffOutcomeDone, Reason: staffReasonBanned}
		},
		Render: func(_ *i18n.Translator, _ []staffGroupResult, final bool) (string, []string) {
			if !final {
				once.Do(func() { close(panicked) })
				panic("scripted progress render panic")
			}
			return "final", nil
		},
		Finish:    func([]staffGroupResult) gotgbot.InlineKeyboardMarkup { return gotgbot.InlineKeyboardMarkup{} },
		Delivered: func(int64) { close(delivered) },
	}

	startJoinedStaffRun(env.bot, joinStaffRuns(), spec)

	select {
	case <-panicked:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("the progress render never ran")
	}
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if holder := targetLockHolder(t, card.StaffChat, card.Target); holder != token {
			close(release)
			t.Fatalf("target lock holder = %q while the fan-out still runs, want %q", holder, token)
		}
		time.Sleep(10 * time.Millisecond)
	}

	close(release)
	env.waitRuns()

	select {
	case <-delivered:
	default:
		t.Fatal("the run did not deliver its final summary after the progress panic")
	}
	if holder := targetLockHolder(t, card.StaffChat, card.Target); holder != "" {
		t.Fatalf("target lock holder after the run = %q, want it freed", holder)
	}
}
