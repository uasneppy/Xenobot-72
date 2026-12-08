//go:build testtools

package modules

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberreq"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestModerationHold (Phase 46 review WR-01, second pass): the hand-off between the AI spam judge and the
// ambient capture runs the parked offer once, only after a Release, whichever side comes first, never after a
// Drop, and every method is safe on a nil hold.
func TestModerationHold(t *testing.T) {
	counted := func() (func(), *atomic.Int32) {
		var n atomic.Int32
		return func() { n.Add(1) }, &n
	}
	t.Run("offer parked, then released runs once", func(t *testing.T) {
		h := newModerationHold()
		offer, n := counted()
		h.Defer(offer)
		if n.Load() != 0 {
			t.Fatal("a parked offer ran before the verdict")
		}
		h.Release()
		h.Release()
		h.Drop()
		if n.Load() != 1 {
			t.Errorf("the offer ran %d times, want 1", n.Load())
		}
	})
	t.Run("released first runs the offer at once", func(t *testing.T) {
		h := newModerationHold()
		h.Release()
		offer, n := counted()
		h.Defer(offer)
		if n.Load() != 1 {
			t.Errorf("an offer deferred after the release ran %d times, want 1", n.Load())
		}
	})
	t.Run("dropped never runs the offer", func(t *testing.T) {
		h := newModerationHold()
		offer, n := counted()
		h.Defer(offer)
		h.Drop()
		h.Release()
		late, lateN := counted()
		h.Defer(late)
		if n.Load() != 0 || lateN.Load() != 0 {
			t.Errorf("a dropped hold ran an offer (%d, %d)", n.Load(), lateN.Load())
		}
	})
	t.Run("a deferred drop after a release changes nothing", func(t *testing.T) {
		h := newModerationHold()
		h.Release()
		h.Drop()
		offer, n := counted()
		h.Defer(offer)
		if n.Load() != 1 {
			t.Error("Drop after Release withdrew the release")
		}
	})
	t.Run("a panicking offer is contained", func(t *testing.T) {
		h := newModerationHold()
		h.Defer(func() { panic("boom") })
		h.Release()
	})
	t.Run("nil hold", func(t *testing.T) {
		var h *moderationHold
		h.Defer(func() { t.Error("a nil hold ran an offer") })
		h.Release()
		h.Drop()
	})
}

// TestRoomMemoryWaitsForTheAISpamVerdict (Phase 46 review WR-01, second pass): a message the AI spam filter
// accepted for judgement reaches the memory provider only after the verdict kept it, because the verdict (which
// lands long after the update) is the only thing that can delete it. A delete verdict means the provider never
// sees the text and no note exists; a failed check acts on nothing, so the capture goes ahead; a message the
// filter never judged is captured at once.
func TestRoomMemoryWaitsForTheAISpamVerdict(t *testing.T) {
	type tc struct {
		name string
		// answer is the TypeSafe stand-in's delete probability; a negative one is a 400, which the client does not retry.
		answer  float64
		judged  bool
		deleted bool
		// calls and want are the provider calls and the notes once the verdict is in.
		calls int
		want  string
	}
	cases := []tc{
		{name: "kept", answer: 0.05, judged: true, calls: 1, want: "Keeps bees"},
		{name: "deleted", answer: 0.95, judged: true, deleted: true},
		{name: "check failed", answer: -1, judged: true, calls: 1, want: "Keeps bees"},
		{name: "not judged", judged: false, calls: 1, want: "Keeps bees"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newRoomMemoryEnv(t)
			resetAISpamRuntime()
			t.Cleanup(resetAISpamRuntime)
			withAISpamTestConfig(t, "typesafe-test-key", true, 0)
			mreqSwap(t, &raidSettingsLookup, func(context.Context, int64) (*models.ChatRaidDetection, error) {
				return &models.ChatRaidDetection{AIEnabled: false, AIThreshold: 5}, nil
			})
			verdicts := make(chan float64, 1)
			withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
				select {
				case p := <-verdicts:
					if p < 0 {
						http.Error(w, "boom", http.StatusBadRequest)
						return
					}
					_, _ = fmt.Fprint(w, aispamDecisionBody(p, "scam"))
				case <-time.After(10 * time.Second):
					http.Error(w, "no verdict", http.StatusBadRequest)
				}
			})
			if c.judged {
				if err := aispam.SetAISpamEnabled(env.chatID, true); err != nil {
					t.Fatalf("SetAISpamEnabled: %v", err)
				}
				t.Cleanup(func() { _ = aispam.SetAISpamEnabled(env.chatID, false) })
			}
			LoadAISpam(env.dispatcher)
			alice := env.member("Alice")
			msg := env.message(alice, roomTalk)
			env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
				return chatAnswer{Text: `{"notes":["Keeps bees"]}`}, nil
			})

			env.deliver(msg)
			if c.judged {
				// The verdict is still on its way: the text must not have reached the provider.
				if got := len(env.provider.calls()); got != 0 {
					t.Fatalf("the provider saw %d requests before the AI spam verdict", got)
				}
				verdicts <- c.answer
				waitAISpamChecks()
				chatJobs.wait()
			}
			if got := len(env.provider.calls()); got != c.calls {
				t.Errorf("provider calls = %d, want %d", got, c.calls)
			}
			if got := roomNotes(t, env, alice); got != c.want {
				t.Errorf("notes = %q, want %q", got, c.want)
			}
			if got := len(env.client.callsFor("deleteMessage")) == 1; got != c.deleted {
				t.Errorf("message deleted = %v, want %v", got, c.deleted)
			}
		})
	}
}

// TestRoomMemorySkipsMessagesTheRequirementsMayDelete (Phase 46 review WR-01, second pass): in a group whose
// Delete messages switch is on, a message the member requirements hand to an enforcement job can be deleted by
// that job long after the update, so the ambient capture never sends it to the provider. With the switch off the
// job deletes nothing and the message is captured as before; a member who breaks no rule starts no job.
func TestRoomMemorySkipsMessagesTheRequirementsMayDelete(t *testing.T) {
	cases := []struct {
		name   string
		delete bool
		// lastName is the member's last name: with the rule on, a member with none breaks it.
		lastName string
		calls    int
		want     string
	}{
		{name: "rule broken and delete on", delete: true, calls: 0},
		{name: "rule broken and delete off", delete: false, calls: 1, want: "Keeps bees"},
		{name: "no rule broken and delete on", delete: true, lastName: "Smith", calls: 1, want: "Keeps bees"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newRoomMemoryEnv(t)
			memberReqCleanup(t, []int64{env.chatID}, nil)
			LoadMemberRequirements(env.dispatcher)
			ctx := context.Background()
			if err := memberreq.SetRuleAction(ctx, env.chatID, memberreq.RuleLastName, models.RequirementActionKick); err != nil {
				t.Fatalf("SetRuleAction: %v", err)
			}
			if err := memberreq.SetDeleteMessages(ctx, env.chatID, c.delete); err != nil {
				t.Fatalf("SetDeleteMessages: %v", err)
			}
			t.Cleanup(memberReqJobs.wait)
			alice := env.member("Alice")
			alice.LastName = c.lastName
			env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
				return chatAnswer{Text: `{"notes":["Keeps bees"]}`}, nil
			})
			env.deliver(env.message(alice, roomTalk))
			memberReqJobs.wait()
			if got := len(env.provider.calls()); got != c.calls {
				t.Errorf("provider calls = %d, want %d", got, c.calls)
			}
			if got := roomNotes(t, env, alice); got != c.want {
				t.Errorf("notes = %q, want %q", got, c.want)
			}
		})
	}
}
