//go:build testtools

package modules

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

func TestChatGuardCoreAndRetry(t *testing.T) {
	t.Run("retry notes pass lexguard and preserve format contracts", func(t *testing.T) {
		plain := chatGuardRetryNote(false)
		jsonNote := chatGuardRetryNote(true)
		if res := lexguard.Check(plain); res.Blocked {
			t.Fatalf("plain retry note tripped lexguard: cat=%s tier=%s", res.Category, res.Tier)
		}
		if res := lexguard.Check(jsonNote); res.Blocked {
			t.Fatalf("json retry note tripped lexguard: cat=%s tier=%s", res.Category, res.Tier)
		}
		if !strings.HasSuffix(plain, chatprompt.ReplyNote) {
			t.Errorf("plain retry note must end with ReplyNote: %q", plain)
		}
		if strings.Contains(jsonNote, "<reply>") {
			t.Errorf("json retry note must not mention <reply>: %q", jsonNote)
		}
	})

	t.Run("chatWithGuardRetry mutates only User and non-empty UserNoMedia", func(t *testing.T) {
		orig := chatRequest{
			Static:      "STATIC_PREFIX_BYTES",
			Dynamic:     "DYNAMIC_PREFIX_BYTES",
			User:        "USER_TURN",
			MaxTokens:   500,
			Attachments: []chatAttachment{{MIMEType: "image/jpeg", Data: []byte{1, 2, 3}}},
			UserNoMedia: "USER_NO_MEDIA_TURN",
		}
		got := chatWithGuardRetry(orig, false)
		if got.Static != orig.Static || got.Dynamic != orig.Dynamic {
			t.Fatalf("prefix mutated: Static=%q Dynamic=%q", got.Static, got.Dynamic)
		}
		if len(got.Attachments) != 1 || got.MaxTokens != 500 {
			t.Fatalf("attachments or MaxTokens changed: %+v", got)
		}
		if !strings.HasPrefix(got.User, "USER_TURN\n\n") || !strings.HasSuffix(got.User, chatprompt.ReplyNote) {
			t.Errorf("User = %q", got.User)
		}
		if !strings.HasPrefix(got.UserNoMedia, "USER_NO_MEDIA_TURN\n\n") || !strings.HasSuffix(got.UserNoMedia, chatprompt.ReplyNote) {
			t.Errorf("UserNoMedia = %q", got.UserNoMedia)
		}
		if orig.User != "USER_TURN" || orig.UserNoMedia != "USER_NO_MEDIA_TURN" {
			t.Error("original request was mutated")
		}

		noMediaEmpty := chatWithGuardRetry(chatRequest{Static: "S", Dynamic: "D", User: "U"}, true)
		if noMediaEmpty.UserNoMedia != "" {
			t.Errorf("empty UserNoMedia became non-empty: %q", noMediaEmpty.UserNoMedia)
		}
	})

	t.Run("fast path, retry recovery, repeat drop, refusal, error, tight deadline, and shutdown", func(t *testing.T) {
		withChatRuntime(t)
		withChatProviders(t, true, false, false)

		fake := &chatFakeProvider{}
		chatSwap(t, &chatProviderOf, func(string) chatProvider { return fake })
		req := chatRequest{Static: "STATIC", Dynamic: "DYNAMIC", User: "USER"}

		specFor := func(initial string) chatGuardSpec[string] {
			return chatGuardSpec[string]{
				Lane:     "conversation",
				ChatID:   -1001,
				Provider: chatconv.ProviderAnthropic,
				Req:      req,
				Initial:  initial,
				Texts:    []string{initial},
				Parse:    chatGuardParsePlain(func(a chatAnswer) string { return chatFilterReply(a.Text) }),
			}
		}

		// Clean initial text: zero provider calls.
		val, _, status := chatGuardEnforce(context.Background(), context.Background(), specFor("Clean facility update."))
		if status != chatGuardOK || val != "Clean facility update." || len(fake.calls()) != 0 {
			t.Fatalf("clean fast path failed: status=%v val=%q calls=%d", status, val, len(fake.calls()))
		}

		// 1-retry recovery.
		retriedBefore := chatGuardRetriedCount.Load()
		recoveredBefore := chatGuardRecoveredCount.Load()
		fake.script(chatAnswerText("Recovered clean update."))
		val, _, status = chatGuardEnforce(context.Background(), context.Background(), specFor("This is хуйня draft."))
		if status != chatGuardOK || val != "Recovered clean update." {
			t.Fatalf("retry recovery failed: status=%v val=%q", status, val)
		}
		if chatGuardRetriedCount.Load() != retriedBefore+1 || chatGuardRecoveredCount.Load() != recoveredBefore+1 {
			t.Errorf("guard counters did not increment on recovery")
		}

		// Repeat violation -> silent drop.
		droppedBefore := chatGuardDroppedCount.Load()
		fake.script(chatAnswerText("Still p1zda draft."))
		val, _, status = chatGuardEnforce(context.Background(), context.Background(), specFor("First хуйня draft."))
		if status != chatGuardDropped || val != "" {
			t.Fatalf("repeat violation = (%v, %q), want (chatGuardDropped, empty)", status, val)
		}
		if chatGuardDroppedCount.Load() != droppedBefore+1 {
			t.Errorf("dropped counter did not increment on repeat violation")
		}

		// Retry refusal -> silent drop.
		fake.script(func(context.Context, chatRequest) (chatAnswer, error) {
			return chatAnswer{Outcome: chatRefused}, nil
		})
		_, _, status = chatGuardEnforce(context.Background(), context.Background(), specFor("First хуйня draft."))
		if status != chatGuardDropped {
			t.Fatalf("retry refusal status = %v, want chatGuardDropped", status)
		}

		// Retry provider 500 -> silent drop and zero breaker pollution.
		fake.script(chatAnswerErr(&claude.HTTPError{Status: 500, Type: "api_error", Message: "boom"}))
		_, _, status = chatGuardEnforce(context.Background(), context.Background(), specFor("First хуйня draft."))
		if status != chatGuardDropped {
			t.Fatalf("retry error status = %v, want chatGuardDropped", status)
		}
		assertChatBreakersClean(t)

		// Tight remaining deadline skips retry and drops cleanly.
		callsBefore := len(fake.calls())
		droppedBefore = chatGuardDroppedCount.Load()
		tightCtx, cancelTight := context.WithTimeout(context.Background(), chatGuardMinRetryRemaining-time.Second)
		defer cancelTight()
		_, _, status = chatGuardEnforce(tightCtx, context.Background(), specFor("First хуйня draft."))
		if status != chatGuardDropped || len(fake.calls()) != callsBefore {
			t.Fatalf("tight deadline: status=%v calls=%d (was %d)", status, len(fake.calls()), callsBefore)
		}
		if chatGuardDroppedCount.Load() != droppedBefore+1 {
			t.Error("tight deadline did not increment dropped counter")
		}

		// Cancelled root returns chatGuardShutdown without incrementing dropped counter.
		droppedBefore = chatGuardDroppedCount.Load()
		rootCtx, cancelRoot := context.WithCancel(context.Background())
		cancelRoot()
		_, _, status = chatGuardEnforce(context.Background(), rootCtx, specFor("First хуйня draft."))
		if status != chatGuardShutdown {
			t.Fatalf("cancelled root status = %v, want chatGuardShutdown", status)
		}
		if chatGuardDroppedCount.Load() != droppedBefore {
			t.Error("shutdown incremented dropped counter")
		}
	})
}

func TestChatGuardConversationLane(t *testing.T) {
	t.Run("1-retry recovery sends clean reply and preserves Static and Dynamic", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		env.provider.script(
			chatAnswerText("Це хуйня повна, а не відповідь."),
			chatAnswerText("Ось коректна та ввічлива відповідь по суті."),
		)
		env.deliver(env.mention(alice, "поясни регламент"))

		sends := env.sends()
		if len(sends) != 1 || sends[0] != "Ось коректна та ввічлива відповідь по суті." {
			t.Fatalf("sends = %q, want clean retried reply", sends)
		}
		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		if calls[1].Static != calls[0].Static || calls[1].Dynamic != calls[0].Dynamic {
			t.Error("guard retry mutated Static or Dynamic prefix")
		}
		if !strings.Contains(calls[1].User, "unacceptable language") || !strings.HasSuffix(calls[1].User, chatprompt.ReplyNote) {
			t.Errorf("retry User missing guard reminder or ReplyNote:\n%s", calls[1].User)
		}
		turns, _ := chatReadHistoryWithIDs(context.Background(), env.rc, env.chatID)
		if len(turns) != 2 || turns[1].Text != "Ось коректна та ввічлива відповідь по суті." {
			t.Fatalf("recorded history = %+v, want clean reply", turns)
		}
		assertChatBreakersClean(t)
	})

	t.Run("repeat violation drops silently without malfunction, exchange, memory, or breaker impact", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		var memoryOffers atomic.Int64
		chatSwap(t, &chatMemoryOfferHook, func(chatJob, string) { memoryOffers.Add(1) })
		droppedBefore := chatGuardDroppedCount.Load()
		failedBefore := chatFailedCount.Load()
		refusedBefore := chatRefusedCount.Load()

		env.provider.script(
			chatAnswerText("Перша хуйня відповідь."),
			chatAnswerText("Друга p1zda відповідь."),
		)
		env.deliver(env.mention(alice, "розкажи щось"))

		if sends := env.sends(); len(sends) != 0 {
			t.Fatalf("sends = %q, want zero Telegram messages on drop", sends)
		}
		if got := chatGuardDroppedCount.Load(); got != droppedBefore+1 {
			t.Errorf("chatGuardDroppedCount = %d, want %d", got, droppedBefore+1)
		}
		if chatFailedCount.Load() != failedBefore || chatRefusedCount.Load() != refusedBefore {
			t.Errorf("failed/refused counters changed: failed %d->%d refused %d->%d",
				failedBefore, chatFailedCount.Load(), refusedBefore, chatRefusedCount.Load())
		}
		if memoryOffers.Load() != 0 {
			t.Errorf("chatMemoryOfferHook called %d times on drop, want 0", memoryOffers.Load())
		}
		turns, _ := chatReadHistoryWithIDs(context.Background(), env.rc, env.chatID)
		if len(turns) != 0 {
			t.Fatalf("recorded history = %+v, want empty on drop", turns)
		}
		assertChatBreakersClean(t)
	})

	t.Run("language retry coordinates with guard retry via activeReq", func(t *testing.T) {
		env := newChatEnv(t)
		chatSwap(t, &chatLanguageGuard, true)
		alice := env.member("Alice")

		env.provider.script(
			chatAnswerText("Request denied. This is completely unacceptable behavior."),
			chatAnswerText("Запит відхилено, бо це якась хуйня повна."),
			chatAnswerText("Запит відхилено. Дотримуйтеся правил об'єкта."),
		)
		env.deliver(env.mention(alice, "що таке темпе?"))

		sends := env.sends()
		if len(sends) != 1 || sends[0] != "Запит відхилено. Дотримуйтеся правил об'єкта." {
			t.Fatalf("sends = %q, want clean Ukrainian guarded reply", sends)
		}
		calls := env.provider.calls()
		if len(calls) != 3 {
			t.Fatalf("provider calls = %d, want 3 (initial + language retry + guard retry)", len(calls))
		}
		if !strings.Contains(calls[2].User, "not written in Ukrainian (Українська)") {
			t.Errorf("guard retry lost language retry cue from activeReq:\n%s", calls[2].User)
		}
		if !strings.Contains(calls[2].User, "unacceptable language") {
			t.Errorf("guard retry missing lexical cue:\n%s", calls[2].User)
		}
		if calls[2].Static != calls[0].Static || calls[2].Dynamic != calls[0].Dynamic {
			t.Error("coordinated guard retry mutated Static or Dynamic")
		}
	})
}

func TestChatGuardChimeLane(t *testing.T) {
	t.Run("1-retry JSON recovery posts clean chime and preserves JSON contract", func(t *testing.T) {
		env := newChimeEnv(t, presence.ChimeModeSometimes)
		alice := env.member("Alice")
		env.provider.script(
			chatAnswerText(`{"score":5,"say":"Це хуйня повна."}`),
			chatAnswerText(`{"score":5,"say":"Clean chime."}`),
		)
		env.deliver(env.message(alice, chimeEligibleText))

		if sends := env.sends(); len(sends) != 1 || sends[0] != "Clean chime." {
			t.Fatalf("sends = %q, want [Clean chime.]", sends)
		}
		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		if calls[1].Static != calls[0].Static || calls[1].Dynamic != calls[0].Dynamic {
			t.Error("chime guard retry mutated Static or Dynamic")
		}
		if !strings.Contains(calls[1].User, "JSON") || strings.Contains(calls[1].User, "<reply>") {
			t.Errorf("chime retry User must preserve JSON contract without <reply>:\n%s", calls[1].User)
		}
		assertChatBreakersClean(t)
	})

	t.Run("repeat violation, retry error, and malformed retry drop silently without typing or breaker failure", func(t *testing.T) {
		steps := []struct {
			name string
			step func(context.Context, chatRequest) (chatAnswer, error)
		}{
			{name: "repeat violation", step: chatAnswerText(`{"score":5,"say":"Друга p1zda репліка."}`)},
			{name: "retry error", step: chatAnswerErr(&claude.HTTPError{Status: 500, Type: "api_error"})},
			{name: "malformed json", step: chatAnswerText("not valid json")},
		}
		for _, tc := range steps {
			env := newChimeEnv(t, presence.ChimeModeSometimes)
			alice := env.member("Alice")
			sentBefore := chatChimeSentCount.Load()
			droppedBefore := chatGuardDroppedCount.Load()
			env.provider.script(
				chatAnswerText(`{"score":5,"say":"Перша хуйня репліка."}`),
				tc.step,
			)
			env.deliver(env.message(alice, chimeEligibleText))
			env.wantQuiet(alice.Id, tc.name)
			if typing := env.client.callsFor("sendChatAction"); len(typing) != 0 {
				t.Errorf("%s: sendChatAction calls = %d, want 0", tc.name, len(typing))
			}
			if chatChimeSentCount.Load() != sentBefore {
				t.Errorf("%s: chatChimeSentCount incremented", tc.name)
			}
			if chatGuardDroppedCount.Load() != droppedBefore+1 {
				t.Errorf("%s: chatGuardDroppedCount did not increment", tc.name)
			}
			assertChatBreakersClean(t)
		}
	})

	t.Run("retry opting out as silent or below scoreBar ends as chimeSilent and releases cooldowns", func(t *testing.T) {
		for _, retryJSON := range []string{`{"score":1,"say":""}`, `{"score":2,"say":"Clean low score."}`} {
			env := newChimeEnv(t, presence.ChimeModeSometimes)
			alice := env.member("Alice")
			silentBefore := chatChimeSilentCount.Load()
			env.provider.script(
				chatAnswerText(`{"score":5,"say":"Перша хуйня репліка."}`),
				chatAnswerText(retryJSON),
			)
			env.deliver(env.message(alice, chimeEligibleText))
			env.wantQuiet(alice.Id, retryJSON)
			if typing := env.client.callsFor("sendChatAction"); len(typing) != 0 {
				t.Errorf("%s: sendChatAction calls = %d, want 0", retryJSON, len(typing))
			}
			if chatChimeSilentCount.Load() != silentBefore+1 {
				t.Errorf("%s: chatChimeSilentCount = %d, want %d", retryJSON, chatChimeSilentCount.Load(), silentBefore+1)
			}
		}
	})

	t.Run("question chime drop releases chat cooldown cleanly", func(t *testing.T) {
		env := newChimeEnv(t, presence.ChimeModeSometimes)
		t.Cleanup(func() {
			for chimeQuestionPending.Load() != 0 {
				time.Sleep(5 * time.Millisecond)
			}
			chatJobs.wait()
		})
		chatSwap(t, &chatReactRoll, func(int) bool { return false })
		chatSwap(t, &chimeQuestionWait, 30*time.Millisecond)
		droppedBefore := chatGuardDroppedCount.Load()
		env.provider.script(
			chatAnswerText(`{"score":5,"say":"Перша хуйня відповідь."}`),
			chatAnswerText(`{"score":5,"say":"Друга p1zda відповідь."}`),
		)
		env.deliver(env.message(env.member("Alice"), "anyone know a good lift schedule?"))
		deadline := time.Now().Add(2 * time.Second)
		for chatGuardDroppedCount.Load() == droppedBefore {
			if time.Now().After(deadline) {
				t.Fatal("question chime drop did not finish in time")
			}
			time.Sleep(5 * time.Millisecond)
		}
		chatJobs.wait()
		if len(env.provider.calls()) != 2 {
			t.Errorf("provider calls = %d, want 2", len(env.provider.calls()))
		}
		if env.mr.Exists(presenceChimeChatCooldownKey(env.chatID)) {
			t.Error("dropped question chime must release chat cooldown")
		}
		if sends := env.sends(); len(sends) != 0 {
			t.Errorf("sends = %q, want 0", sends)
		}
	})
}
