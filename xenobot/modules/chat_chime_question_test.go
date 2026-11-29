//go:build testtools

package modules

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func TestChimeIsQuestion(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"anyone know a good vet?", true},
		{"really?", false},
		{"what a day. why?", true},
		{"is this ok", false},
		{"is this really the right one？", true},
		{"wait... what is going on?!", true},
		{"how does the lift work? never mind.", false},
		{"  does anybody have the schedule?  ", true},
		{"does anybody have the schedule? (thanks)", false},
		{`he asked "anyone here know the schedule?"`, true},
		{"", false},
		{"Хтось знає, де тут ліфт?", true},
	}
	for _, c := range cases {
		if got := chimeIsQuestion(c.text); got != c.want {
			t.Errorf("chimeIsQuestion(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}

// chimeQuestionEnv is a chime environment whose chance roll always loses, so a message starts no job of
// its own and only the question timer can, with the question wait cut to a few milliseconds.
type chimeQuestionEnv struct {
	*chimeEnv
	mu   sync.Mutex
	jobs []chatChimeJob
}

func newChimeQuestionEnv(t *testing.T, wait time.Duration) *chimeQuestionEnv {
	t.Helper()
	env := &chimeQuestionEnv{chimeEnv: newChimeEnv(t, presence.ChimeModeSometimes)}
	chatSwap(t, &chatReactRoll, func(int) bool { return false })
	chatSwap(t, &chimeQuestionWait, wait)
	chatSwap(t, &chatChimeProcess, func(job chatChimeJob) {
		env.mu.Lock()
		env.jobs = append(env.jobs, job)
		env.mu.Unlock()
	})
	t.Cleanup(func() { env.settle(t) })
	return env
}

func (e *chimeQuestionEnv) jobsSeen() []chatChimeJob {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]chatChimeJob(nil), e.jobs...)
}

// settle waits until no question timer is pending and no job is running.
func (e *chimeQuestionEnv) settle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for chimeQuestionPending.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d question timers are still pending", chimeQuestionPending.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	chatJobs.wait()
}

func (e *chimeQuestionEnv) latchHeld() bool { return e.mr.Exists(presenceChimeQuestionKey(e.chatID)) }

func TestChimeQuestionFlow(t *testing.T) {
	const question = "anyone know a good lift schedule?"

	t.Run("an unanswered question yields one question job after the wait", func(t *testing.T) {
		env := newChimeQuestionEnv(t, 150*time.Millisecond)
		alice := env.member("Alice")
		msg := env.message(alice, question)
		msg.IsTopicMessage, msg.MessageThreadId = true, 55
		env.watch(msg, nil)
		if !env.latchHeld() {
			t.Fatal("scheduling a question must take the per-chat latch")
		}
		if got := chimeQuestionPending.Load(); got != 1 {
			t.Fatalf("pending timers = %d, want 1", got)
		}
		if len(env.jobsSeen()) != 0 {
			t.Fatal("the job must wait for the timer")
		}
		env.settle(t)
		jobs := env.jobsSeen()
		if len(jobs) != 1 {
			t.Fatalf("jobs = %d, want 1", len(jobs))
		}
		job := jobs[0]
		if job.kind != chatprompt.ChimeQuestion || !job.chatCooldownTaken || job.messageID != msg.MessageId || job.threadID != 55 ||
			job.userID != alice.Id || job.turn.Text != question || job.turn.Name != "Alice" || job.askedAt.IsZero() || job.mode != presence.ChimeModeSometimes {
			t.Errorf("job = %+v", job)
		}
		if env.latchHeld() {
			t.Error("the latch must be released when the timer fires, so the next question can be scheduled")
		}
		if !env.mr.Exists(presenceChimeChatCooldownKey(env.chatID)) {
			t.Error("the question job must hold the chat cooldown it took at fire time")
		}
		if env.mr.Exists(presenceChimeUserCooldownKey(env.chatID, alice.Id)) {
			t.Error("a question starts no sender cooldown")
		}
	})

	t.Run("a second question while the latch is held schedules nothing", func(t *testing.T) {
		env := newChimeQuestionEnv(t, 150*time.Millisecond)
		env.watch(env.message(env.member("Alice"), question), nil)
		env.watch(env.message(env.member("Bob"), "and does anyone know where the vet is?"), nil)
		if got := chimeQuestionPending.Load(); got != 1 {
			t.Fatalf("pending timers = %d, want 1", got)
		}
		env.settle(t)
		if got := len(env.jobsSeen()); got != 1 {
			t.Fatalf("jobs = %d, want only the first question's", got)
		}
	})

	t.Run("a chime-in that took the chat cooldown during the wait drops the question", func(t *testing.T) {
		env := newChimeQuestionEnv(t, 150*time.Millisecond)
		env.watch(env.message(env.member("Alice"), question), nil)
		if err := env.mr.Set(presenceChimeChatCooldownKey(env.chatID), "1"); err != nil {
			t.Fatal(err)
		}
		env.mr.SetTTL(presenceChimeChatCooldownKey(env.chatID), time.Hour)
		env.settle(t)
		if got := len(env.jobsSeen()); got != 0 {
			t.Fatalf("jobs = %d, want the question dropped: the bot never says two lines in a row", got)
		}
	})

	t.Run("chime-ins switched off during the wait drop the question", func(t *testing.T) {
		env := newChimeQuestionEnv(t, 150*time.Millisecond)
		env.watch(env.message(env.member("Alice"), question), nil)
		if err := presence.SetChimeMode(context.Background(), env.chatID, presence.ChimeModeOff, 1); err != nil {
			t.Fatal(err)
		}
		env.settle(t)
		if got := len(env.jobsSeen()); got != 0 {
			t.Fatalf("jobs = %d, want none", got)
		}
		if env.mr.Exists(presenceChimeChatCooldownKey(env.chatID)) {
			t.Error("a dropped question must not leave the chat cooldown behind")
		}
	})

	t.Run("the owner's log switched off during the wait drops the question", func(t *testing.T) {
		env := newChimeQuestionEnv(t, 150*time.Millisecond)
		env.watch(env.message(env.member("Alice"), question), nil)
		if err := chatconv.SetLogEnabled(context.Background(), env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		env.settle(t)
		if got := len(env.jobsSeen()); got != 0 {
			t.Fatalf("jobs = %d, want none", got)
		}
	})

	t.Run("the daily cap reached drops the question and gives the cooldown back", func(t *testing.T) {
		env := newChimeQuestionEnv(t, 150*time.Millisecond)
		env.watch(env.message(env.member("Alice"), question), nil)
		for i := 0; i < 8; i++ {
			chimeCountSent(context.Background(), env.rc, env.chatID, chimeDayOf(context.Background(), env.chatID))
		}
		capped := chatChimeCappedCount.Load()
		env.settle(t)
		if got := len(env.jobsSeen()); got != 0 {
			t.Fatalf("jobs = %d, want none", got)
		}
		if env.mr.Exists(presenceChimeChatCooldownKey(env.chatID)) {
			t.Error("a question dropped for the cap must give the chat cooldown back")
		}
		if chatChimeCappedCount.Load() != capped+1 {
			t.Error("the cap must be counted")
		}
	})

	t.Run("a draining process refuses to schedule", func(t *testing.T) {
		env := newChimeQuestionEnv(t, 30*time.Millisecond)
		restoreChatPool(t)
		chatDraining.Store(true)
		env.watch(env.message(env.member("Alice"), question), nil)
		if env.latchHeld() || chimeQuestionPending.Load() != 0 {
			t.Fatal("no timer and no latch while the process is draining")
		}
	})

	t.Run("a replica at its timer limit refuses the next question", func(t *testing.T) {
		env := newChimeQuestionEnv(t, 30*time.Millisecond)
		chimeQuestionPending.Store(chimeQuestionMax)
		t.Cleanup(func() { chimeQuestionPending.Store(0) })
		env.watch(env.message(env.member("Alice"), question), nil)
		if env.latchHeld() {
			t.Error("a refused question must not leave the latch held")
		}
		if got := chimeQuestionPending.Load(); got != chimeQuestionMax {
			t.Errorf("pending = %d, want it untouched at %d", got, chimeQuestionMax)
		}
	})

	t.Run("a group with chime-ins Off never schedules", func(t *testing.T) {
		env := newChimeQuestionEnv(t, 30*time.Millisecond)
		if err := presence.SetChimeMode(context.Background(), env.chatID, presence.ChimeModeOff, 1); err != nil {
			t.Fatal(err)
		}
		before := env.mr.CommandCount()
		env.watch(env.message(env.member("Alice"), question), nil)
		if env.mr.CommandCount() != before || chimeQuestionPending.Load() != 0 {
			t.Error("a group with chime-ins Off must make no Redis call and start no timer")
		}
	})
}

func TestChimeQuestionSilentAnswerGivesTheCooldownBack(t *testing.T) {
	env := newChimeEnv(t, presence.ChimeModeSometimes)
	chatSwap(t, &chatReactRoll, func(int) bool { return false })
	chatSwap(t, &chimeQuestionWait, 30*time.Millisecond)
	silent := chatChimeSilentCount.Load()
	env.provider.script(chatAnswerText(`{"score":5,"say":""}`))
	env.watch(env.message(env.member("Alice"), "anyone know a good lift schedule?"), nil)
	deadline := time.Now().Add(5 * time.Second)
	for chatChimeSilentCount.Load() == silent {
		if time.Now().After(deadline) {
			t.Fatal("the question job never answered silence")
		}
		time.Sleep(5 * time.Millisecond)
	}
	chatJobs.wait()
	if len(env.provider.calls()) != 1 {
		t.Errorf("provider calls = %d, want 1", len(env.provider.calls()))
	}
	if env.mr.Exists(presenceChimeChatCooldownKey(env.chatID)) {
		t.Error("a silent answer must give the chat cooldown back")
	}
	if sends := env.sends(); len(sends) != 0 {
		t.Errorf("posted %q", sends)
	}
}
