//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/featherless"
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

// TestChatCleanSentences holds the sentence trimmer: only blocked sentences go, list numbers and short
// abbreviations are no sentence ends, and a text that is still blocked when joined is nothing.
func TestChatCleanSentences(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"all clean", "Перше. Друге!", "Перше. Друге!"},
		{"middle", "Перше. Це хуйня. Третє.", "Перше. Третє."},
		{"lines", "Перше\nце хуйня\nтретє", "Перше\nтретє"},
		{"quote after the stop", "«Це хуйня!» Далі спокійно.", "Далі спокійно."},
		{"list number stays with its line", "Порядок:\n1. це хуйня\n2. вхід", "Порядок:\n2. вхід"},
		{"abbreviation", "Живе в м. Київ. Це хуйня.", "Живе в м. Київ."},
		{"nothing left", "Це хуйня.", ""},
		{"only marks left", "… Це хуйня. …", ""},
		{"blocked across sentences", "Ну f u. c k тут.", ""},
	} {
		if got := chatCleanSentences(tc.in); got != tc.want {
			t.Errorf("%s: chatCleanSentences(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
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

	t.Run("a blocked second answer loses only its blocked sentences", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		trimmedBefore := chatGuardTrimmedCount.Load()
		droppedBefore := chatGuardDroppedCount.Load()
		env.provider.script(
			chatAnswerText("Перша хуйня відповідь."),
			chatAnswerText("Регламент простий. Друга p1zda відповідь! Двері зачиняємо о десятій."),
		)
		env.deliver(env.mention(alice, "поясни регламент"))

		if sends := env.sends(); len(sends) != 1 || sends[0] != "Регламент простий. Двері зачиняємо о десятій." {
			t.Fatalf("sends = %q, want the clean sentences only", sends)
		}
		turns, _ := chatReadHistoryWithIDs(context.Background(), env.rc, env.chatID)
		if len(turns) != 2 || turns[1].Text != "Регламент простий. Двері зачиняємо о десятій." {
			t.Fatalf("recorded history = %+v, want the text that was sent", turns)
		}
		if chatGuardTrimmedCount.Load() != trimmedBefore+1 || chatGuardDroppedCount.Load() != droppedBefore {
			t.Error("a trimmed answer is counted as trimmed and not as dropped")
		}
		assertChatBreakersClean(t)
	})

	t.Run("a failed second answer falls back to the clean sentences of the first", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		env.provider.script(
			chatAnswerText("Двері зачиняємо о десятій. Це хуйня повна."),
			chatAnswerErr(&claude.HTTPError{Status: 500, Type: "api_error"}),
		)
		env.deliver(env.mention(alice, "коли зачиняєте?"))
		if sends := env.sends(); len(sends) != 1 || sends[0] != "Двері зачиняємо о десятій." {
			t.Fatalf("sends = %q, want the clean sentence of the first answer", sends)
		}
		assertChatBreakersClean(t)
	})

	t.Run("nothing clean left sends the canned line without malfunction, exchange, memory, or breaker impact", func(t *testing.T) {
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

		want := chatCanned(t, "chat_reply_held_back")
		if sends := env.sends(); len(sends) != 1 || sends[0] != want {
			t.Fatalf("sends = %q, want the canned line %q", sends, want)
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
		if own, err := env.rc.ZCard(context.Background(), chatMineKey(env.chatID)).Result(); err != nil || own != 1 {
			t.Errorf("a reply to the canned line must be an address (own messages %d, err %v)", own, err)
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

func TestChatGuardZeroPIIAndNoBreakerPollution(t *testing.T) {
	hook := mreqLogCapture(t)
	const (
		secretName   = "QuasimodoSentinel"
		secretPrompt = "zebra-secret-user-prompt-token"
		draft1       = "Перша хуйня відповідь."
		draft2       = "Друга p1zda відповідь."
		draftObf1    = "Ось ху\uE000йня обфускована."
		draftObf2    = "Spaced f u c k та хyй відповідь."
		draftChime1  = "Чим не хуйня репліка."
		draftChime2  = "Друга pi\uE000zda репліка."
	)

	// 1. Conversation retry recovery.
	env := newChatEnv(t)
	chatSwap(t, &chatCooldown, time.Millisecond)
	alice := env.member(secretName)
	env.provider.script(
		chatAnswerText(draft1),
		chatAnswerText("Ось чиста відповідь для учасника."),
	)
	env.deliver(env.mention(alice, secretPrompt))
	env.mr.FastForward(chatCooldown)

	// 2. Conversation repeat drop with obfuscated leetspeak/homoglyph/spaced inputs.
	env.provider.script(
		chatAnswerText(draftObf1),
		chatAnswerText(draftObf2),
	)
	env.deliver(env.mention(alice, secretPrompt))
	env.mr.FastForward(chatCooldown)

	// 3. Conversation guard retry HTTP 500 error (must never pollute chatBreakers).
	env.provider.script(
		chatAnswerText(draft2),
		chatAnswerErr(&claude.HTTPError{Status: 500, Type: "api_error", Message: "provider-secret-err"}),
	)
	env.deliver(env.mention(alice, secretPrompt))

	// 4. Chime repeat drop.
	cenv := newChimeEnv(t, presence.ChimeModeSometimes)
	calice := cenv.member(secretName)
	cenv.provider.script(
		chatAnswerText(`{"score":5,"say":"`+draftChime1+`"}`),
		chatAnswerText(`{"score":5,"say":"`+draftChime2+`"}`),
	)
	cenv.deliver(cenv.message(calice, chimeEligibleText+" "+secretPrompt))

	assertChatBreakersClean(t)

	var guardLines []string
	for _, line := range mreqLogLines(hook) {
		for _, forbidden := range []string{
			secretName, secretPrompt, draft1, draft2, draftObf1, draftObf2,
			draftChime1, draftChime2, "хуйня", "p1zda", "pi\uE000zda", "f u c k", "хyй",
		} {
			if strings.Contains(line, forbidden) {
				t.Fatalf("debug log leaked PII/draft %q: %s", forbidden, line)
			}
		}
		if strings.Contains(line, "[Chat] lexical output guard") {
			guardLines = append(guardLines, line)
		}
	}
	if len(guardLines) < 4 {
		t.Fatalf("captured %d guard log lines, want >= 4", len(guardLines))
	}
	for _, line := range guardLines {
		for _, key := range []string{"lane=", "chat_id=", "category=", "tier=", "outcome="} {
			if !strings.Contains(line, key) {
				t.Errorf("guard log line missing %q: %s", key, line)
			}
		}
	}
	if stats := chatStatsSection(); !strings.Contains(stats, "<b>Output guard:</b> retried ") {
		t.Errorf("chatStatsSection missing Output guard line:\n%s", stats)
	}
}

func TestChatGuardBudgetAndShutdown(t *testing.T) {
	defer raidPosts.wait()
	t.Run("UserNoMedia preserves lexical guard reminder on Featherless vision fallback", func(t *testing.T) {
		defer raidPosts.wait()
		withChatRuntime(t)
		withChatProviders(t, false, false, true)
		fake := &chatFakeProvider{}
		chatSwap(t, &chatProviderOf, func(string) chatProvider { return fake })

		req := chatRequest{
			Static:      "STATIC_BYTES",
			Dynamic:     "DYNAMIC_BYTES",
			User:        "USER_WITH_IMAGE",
			UserNoMedia: "USER_WITHOUT_IMAGE",
			Attachments: []chatAttachment{{MIMEType: "image/jpeg", Data: []byte{0xff, 0xd8, 0xff}}},
		}
		fake.script(
			chatAnswerErr(&featherless.HTTPError{Status: http.StatusBadRequest}),
			chatAnswerText("Clean no-media reply."),
		)
		ans := chatAnswer{Text: "Перша хуйня відповідь."}
		job := chatJob{chatID: -2001, provider: chatconv.ProviderFeatherless, turn: chatprompt.Turn{Text: "describe"}}
		text, outcome := chatRunPrepareReply(context.Background(), context.Background(), job, log.Fields{"chat_id": job.chatID}, "en", "English", req, &ans, nil)
		if outcome != chatRunSend || text != "Clean no-media reply." {
			t.Fatalf("outcome=%v text=%q, want (chatRunSend, Clean no-media reply.)", outcome, text)
		}
		calls := fake.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2 (vision reject + no-media fallback)", len(calls))
		}
		if len(calls[1].Attachments) != 0 {
			t.Errorf("fallback call kept attachments: %d", len(calls[1].Attachments))
		}
		if !strings.HasPrefix(calls[1].User, "USER_WITHOUT_IMAGE\n\n") || !strings.Contains(calls[1].User, "unacceptable language") {
			t.Errorf("fallback User lost UserNoMedia or guard reminder:\n%s", calls[1].User)
		}
		if calls[1].Static != req.Static || calls[1].Dynamic != req.Dynamic {
			t.Error("fallback mutated Static or Dynamic")
		}
	})

	t.Run("tight deadline inside chat_run skips retry and says the canned line", func(t *testing.T) {
		defer raidPosts.wait()
		env := newChatEnv(t)
		alice := env.member("Alice")
		chatSwap(t, &chatGuardMinRetryRemaining, 2*time.Minute)
		droppedBefore := chatGuardDroppedCount.Load()
		failedBefore := chatFailedCount.Load()

		env.provider.script(chatAnswerText("Перша хуйня відповідь."))
		env.deliver(env.mention(alice, "перевір бюджет"))

		if sends := env.sends(); len(sends) != 1 || sends[0] != chatCanned(t, "chat_reply_held_back") {
			t.Fatalf("sends = %q, want the canned line", sends)
		}
		if calls := env.provider.calls(); len(calls) != 1 {
			t.Fatalf("provider calls = %d, want 1 (retry skipped)", len(calls))
		}
		if chatGuardDroppedCount.Load() != droppedBefore+1 {
			t.Error("tight deadline in chat_run did not increment chatGuardDroppedCount")
		}
		if chatFailedCount.Load() != failedBefore {
			t.Error("tight deadline drop incremented chatFailedCount")
		}
		assertChatBreakersClean(t)
	})

	t.Run("StopChat cancels in-flight guard retry as shutdown without failed or drop count", func(t *testing.T) {
		defer raidPosts.wait()
		env := newChatEnv(t)
		restoreChatPool(t)
		alice := env.member("Alice")
		shedBefore := chatShedCount.Load()
		failedBefore := chatFailedCount.Load()
		droppedBefore := chatGuardDroppedCount.Load()
		retryStarted := make(chan struct{})

		env.provider.script(
			chatAnswerText("Перша хуйня відповідь."),
			func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
				close(retryStarted)
				<-ctx.Done()
				return chatAnswer{}, ctx.Err()
			},
		)

		env.nextUpdate++
		msg := env.mention(alice, "перевір зупинку")
		if err := env.dispatcher.ProcessUpdate(env.bot, &gotgbot.Update{UpdateId: env.nextUpdate, Message: msg}, nil); err != nil {
			t.Fatalf("ProcessUpdate: %v", err)
		}
		<-retryStarted
		if !StopChat() {
			t.Fatal("StopChat timed out")
		}

		if sends := env.sends(); len(sends) != 0 {
			t.Fatalf("sends = %q, want 0", sends)
		}
		if chatShedCount.Load() != shedBefore+1 {
			t.Errorf("chatShedCount = %d, want %d", chatShedCount.Load(), shedBefore+1)
		}
		if chatFailedCount.Load() != failedBefore {
			t.Errorf("chatFailedCount changed: %d -> %d", failedBefore, chatFailedCount.Load())
		}
		if chatGuardDroppedCount.Load() != droppedBefore {
			t.Errorf("chatGuardDroppedCount changed on shutdown: %d -> %d", droppedBefore, chatGuardDroppedCount.Load())
		}
		assertChatBreakersClean(t)
	})

	t.Run("StopChat cancels in-flight language retry as shutdown without failed or drop count", func(t *testing.T) {
		defer raidPosts.wait()
		env := newChatEnv(t)
		restoreChatPool(t)
		chatSwap(t, &chatLanguageGuard, true)
		alice := env.member("Alice")
		shedBefore := chatShedCount.Load()
		failedBefore := chatFailedCount.Load()
		droppedBefore := chatGuardDroppedCount.Load()
		retryStarted := make(chan struct{})

		env.provider.script(
			chatAnswerText("Request denied. This is a clean English reply."),
			func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
				close(retryStarted)
				<-ctx.Done()
				return chatAnswer{}, ctx.Err()
			},
		)

		env.nextUpdate++
		msg := env.mention(alice, "що таке темпе?")
		if err := env.dispatcher.ProcessUpdate(env.bot, &gotgbot.Update{UpdateId: env.nextUpdate, Message: msg}, nil); err != nil {
			t.Fatalf("ProcessUpdate: %v", err)
		}
		<-retryStarted
		if !StopChat() {
			t.Fatal("StopChat timed out")
		}

		if sends := env.sends(); len(sends) != 0 {
			t.Fatalf("sends = %q, want 0", sends)
		}
		if chatShedCount.Load() != shedBefore+1 {
			t.Errorf("chatShedCount = %d, want %d", chatShedCount.Load(), shedBefore+1)
		}
		if chatFailedCount.Load() != failedBefore {
			t.Errorf("chatFailedCount changed: %d -> %d", failedBefore, chatFailedCount.Load())
		}
		if chatGuardDroppedCount.Load() != droppedBefore {
			t.Errorf("chatGuardDroppedCount changed on shutdown: %d -> %d", droppedBefore, chatGuardDroppedCount.Load())
		}
		assertChatBreakersClean(t)
	})
}

func TestChatGuardASTSafety(t *testing.T) {
	raw, err := os.ReadFile("chat_guard.go")
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), "chat_guard.go", raw, 0)
	if err != nil {
		t.Fatalf("parse chat_guard.go: %v", err)
	}
	forbidden := map[string]bool{
		"chatRecordFailure": true,
		"chatSayGated":      true,
	}
	var violations []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.GoStmt:
			violations = append(violations, "go statement")
		case *ast.Ident:
			if forbidden[node.Name] {
				violations = append(violations, node.Name)
			}
		case *ast.SelectorExpr:
			if strings.HasPrefix(node.Sel.Name, "SendMessage") || strings.HasPrefix(node.Sel.Name, "SendPoll") {
				violations = append(violations, "."+node.Sel.Name)
			}
		}
		return true
	})
	if len(violations) > 0 {
		t.Fatalf("chat_guard.go contains forbidden AST constructs: %v", violations)
	}
}

func TestChatGuardBriefLane(t *testing.T) {
	t.Run("unrollshort 1-retry recovery escapes HTML and repeat violation says brief_malfunction", func(t *testing.T) {
		env := newChatEnv(t)
		chatLogTurnOn(t, env)
		chatSwap(t, &chatBriefUserHourlyBudget, int64(100))
		alice, bob, carol, dave := env.member("Alice"), env.member("Bob"), env.member("Carol"), env.member("Dave")
		msgs := briefTalk(env, alice, bob, carol)

		// 1. Violation -> 1 silent retry -> clean retry HTML-escaped and delivered.
		env.provider.script(
			chatAnswerText("Bob & Carol argued: це хуйня повна."),
			chatAnswerText("Bob & Carol discussed lift <maintenance>."),
		)
		env.deliver(env.briefCommand(dave, msgs[1]))
		env.mr.FastForward(chatBriefCooldown + time.Second)

		sends := env.sends()
		if len(sends) != 1 {
			t.Fatalf("sends = %q, want 1 recovered brief", sends)
		}
		if !strings.Contains(sends[0], "Bob &amp; Carol discussed lift &lt;maintenance&gt;.") {
			t.Errorf("recovered brief missing escaped body: %q", sends[0])
		}
		if !strings.Contains(sends[0], chatCanned(t, "brief_header_short")) {
			t.Errorf("recovered brief missing header: %q", sends[0])
		}
		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		if calls[1].Static != calls[0].Static || calls[1].Dynamic != calls[0].Dynamic {
			t.Error("brief guard retry mutated Static or Dynamic prefix")
		}
		if !strings.Contains(calls[1].User, "unacceptable language") || !strings.HasSuffix(calls[1].User, chatprompt.ReplyNote) {
			t.Errorf("brief retry User missing lexical cue or ReplyNote:\n%s", calls[1].User)
		}

		// 2. Repeat violation with nothing clean left -> the brief_malfunction line.
		droppedBefore := chatGuardDroppedCount.Load()
		failedBefore := chatBriefFailedCount.Load()
		env.provider.script(
			chatAnswerText("Перша хуйня відповідь."),
			chatAnswerText("Друга p1zda відповідь."),
		)
		env.deliver(env.briefCommand(dave, msgs[1]))
		if got := env.sends(); len(got) != 2 || got[1] != chatCanned(t, "brief_malfunction") {
			t.Fatalf("sends after repeat drop = %q, want the brief_malfunction line", got)
		}
		if chatGuardDroppedCount.Load() != droppedBefore+1 {
			t.Errorf("chatGuardDroppedCount = %d, want %d", chatGuardDroppedCount.Load(), droppedBefore+1)
		}
		if chatBriefFailedCount.Load() != failedBefore {
			t.Errorf("chatBriefFailedCount incremented on guard drop")
		}
		assertChatBreakersClean(t)
	})

	t.Run("unrolllong repeat violation in part 2 sends only the clean sentences", func(t *testing.T) {
		env := newChatEnv(t)
		chatLogTurnOn(t, env)
		alice, bob, carol, dave := env.member("Alice"), env.member("Bob"), env.member("Carol"), env.member("Dave")
		msgs := briefTalk(env, alice, bob, carol)

		cleanPart1 := strings.Repeat("Clean summary line for part one.\n", 100) // > 3000 units -> splits into 2 parts
		dirtyPart2 := cleanPart1 + "Part two leaks хуйня."
		stillDirtyPart2 := cleanPart1 + "Part two leaks p1zda."
		if parts := chatBriefParts(dirtyPart2, chatBriefPartUnits); len(parts) < 2 {
			t.Fatalf("test fixture did not split into >=2 parts: got %d", len(parts))
		}

		env.provider.script(
			chatAnswerText(dirtyPart2),
			chatAnswerText(stillDirtyPart2),
		)
		env.deliver(env.commandMessage(dave, "/unrolllong", msgs[1]))

		sends := env.sends()
		if len(sends) == 0 || !strings.Contains(sends[0], "Clean summary line for part one.") {
			t.Fatalf("unrolllong part-2 repeat violation = %q, want the clean sentences", sends)
		}
		if joined := strings.Join(sends, "\n"); strings.Contains(joined, "Part two leaks") {
			t.Fatalf("a blocked sentence was delivered: %q", joined)
		}
		if calls := env.provider.calls(); len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		assertChatBreakersClean(t)
	})

	t.Run("judge staff and judge pm repeat violations send no verdict and no note", func(t *testing.T) {
		env := newChatEnv(t)
		chatLogTurnOn(t, env)
		chatSwap(t, &chatBriefUserHourlyBudget, int64(100))
		alice, bob, carol := env.member("Alice"), env.member("Bob"), env.member("Carol")
		msgs := briefTalk(env, alice, bob, carol)
		admin := env.judgeAdmin("Ada")
		staffChat, _ := judgeLinkStaff(t, env, "Staff HQ")

		env.provider.script(
			chatAnswerText("Bob: 8/10, це хуйня."),
			chatAnswerText("Bob: 8/10, still p1zda."),
		)
		env.judge(admin, "/judge staff", msgs[1])

		if got := env.sendsTo(staffChat); len(got) != 0 {
			t.Fatalf("Staff Group received %q on drop", got)
		}
		if got := env.sendsTo(env.chatID); len(got) != 1 || got[0] != chatCanned(t, "brief_malfunction") {
			t.Fatalf("group received %q on /judge staff drop, want brief_malfunction and no judge_note_staff", got)
		}

		env.provider.script(
			chatAnswerText("Bob: 8/10, це хуйня."),
			chatAnswerText("Bob: 8/10, still blyat."),
		)
		env.judge(admin, "/judge pm", msgs[1])

		if got := env.sendsTo(admin.Id); len(got) != 0 {
			t.Fatalf("PM received %q on drop", got)
		}
		if got := env.sendsTo(env.chatID); len(got) != 1 {
			t.Fatalf("group received %q on /judge pm drop, want no judge_note_pm", got)
		}
		assertChatBreakersClean(t)
	})

	t.Run("silent PM brief recovers on clean retry and drops silently on repeat violation", func(t *testing.T) {
		env := newChatEnv(t)
		chatLogTurnOn(t, env)
		chatSwap(t, &chatBriefUserHourlyBudget, int64(100))
		alice, bob, carol := env.member("Alice"), env.member("Bob"), env.member("Carol")
		msgs := briefTalk(env, alice, bob, carol)
		reader := env.member("Reader")

		// 1. Clean retry -> PM delivered, zero group messages.
		env.provider.script(
			chatAnswerText("Перша хуйня відповідь."),
			chatAnswerText("Alice & Bob discussed the stuck lift."),
		)
		if !chatBriefEnqueue(chatBriefJob{
			bot: env.bot, chatID: env.chatID, chatTitle: "Room", userID: reader.Id,
			messageID: msgs[1].MessageId, fromID: msgs[1].MessageId,
			provider: chatconv.ProviderAnthropic, kind: chatBriefShort,
			dest: chatconv.JudgeToPrivate, silentPM: true,
		}) {
			t.Fatal("chatBriefEnqueue failed")
		}
		chatJobs.wait()

		if got := env.sendsTo(reader.Id); len(got) != 1 || !strings.Contains(got[0], "Alice &amp; Bob discussed the stuck lift.") {
			t.Fatalf("PM sends after recovery = %q", got)
		}
		if got := env.sendsTo(env.chatID); len(got) != 0 {
			t.Fatalf("group sends = %q, want 0 for silentPM", got)
		}

		// 2. Repeat violation -> zero PM sends, zero group sends.
		env.mr.FastForward(chatBriefCooldown + time.Second)
		env.provider.script(
			chatAnswerText("Перша хуйня відповідь."),
			chatAnswerText("Друга p1zda відповідь."),
		)
		if !chatBriefEnqueue(chatBriefJob{
			bot: env.bot, chatID: env.chatID, chatTitle: "Room", userID: reader.Id,
			messageID: msgs[1].MessageId, fromID: msgs[1].MessageId,
			provider: chatconv.ProviderAnthropic, kind: chatBriefShort,
			dest: chatconv.JudgeToPrivate, silentPM: true,
		}) {
			t.Fatal("chatBriefEnqueue failed")
		}
		chatJobs.wait()

		if got := env.sendsTo(reader.Id); len(got) != 1 {
			t.Fatalf("PM sends after repeat drop = %q, want still 1", got)
		}
		if got := env.sendsTo(env.chatID); len(got) != 0 {
			t.Fatalf("group sends = %q, want 0", got)
		}
		assertChatBreakersClean(t)
	})
}

func TestChatGuardPollLanes(t *testing.T) {
	t.Run("referendum dirty option recovers on 1 JSON retry and repeat violation says referendum_malfunction", func(t *testing.T) {
		env := newChatPollEnv(t)
		chatSwap(t, &chatToyChatCooldown, 0)
		chatSwap(t, &chatToyUserCooldown, 0)
		alice := env.member("Alice")

		// 1. Question is clean, Option #2 has obfuscated violation -> 1 JSON retry -> clean poll posted.
		env.provider.script(
			chatAnswerText(`{"question":"What should we serve for lunch?","options":["Tempe","Це ху\uE000йня"]}`),
			chatAnswerText(`{"question":"What should we serve for lunch?","options":["Tempe","Soup"]}`),
		)
		env.deliverMessage(env.referendumCmd(alice, 0, "lunch menu", nil))

		if got := len(env.callsFor("sendPoll")); got != 1 {
			t.Fatalf("sendPoll calls = %d, want 1", got)
		}
		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		if calls[1].Static != calls[0].Static || calls[1].Dynamic != calls[0].Dynamic {
			t.Error("referendum guard retry mutated Static or Dynamic prefix")
		}
		if !strings.Contains(calls[1].User, "JSON") || strings.Contains(calls[1].User, "<reply>") {
			t.Errorf("referendum retry User must preserve JSON contract without <reply>:\n%s", calls[1].User)
		}
		assertChatBreakersClean(t)

		// 2. Repeat violation in Question or Option -> 0 sendPoll, the malfunction line, 0 presencePollKey.
		for _, pair := range [][2]string{
			{`{"question":"Clean Q?","options":["Clean A","Перша хуйня"]}`, `{"question":"Clean Q?","options":["Clean A","Друга p1zda"]}`},
			{`{"question":"Це хуйня?","options":["Yes","No"]}`, `{"question":"Still blyat?","options":["Yes","No"]}`},
		} {
			for _, k := range env.mr.Keys() {
				if strings.HasPrefix(k, presencePollKey("")) {
					env.mr.Del(k)
				}
			}
			pollsBefore := len(env.callsFor("sendPoll"))
			msgsBefore := len(env.callsFor("sendMessage"))
			droppedBefore := chatGuardDroppedCount.Load()
			env.provider.script(chatAnswerText(pair[0]), chatAnswerText(pair[1]))
			env.mr.FastForward(chatMalfunctionGate + time.Second)
			env.deliverMessage(env.referendumCmd(alice, 0, "topic", nil))

			if len(env.callsFor("sendPoll")) != pollsBefore {
				t.Errorf("sendPoll called on repeat violation drop")
			}
			if msgs := env.callsFor("sendMessage"); len(msgs) != msgsBefore+1 ||
				unquoteWireParam(msgs[len(msgs)-1].Params["text"]) != chatCannedText(env.chatID, "referendum_malfunction") {
				t.Errorf("messages after repeat violation drop = %d, want the referendum_malfunction line", len(msgs)-msgsBefore)
			}
			for _, k := range env.mr.Keys() {
				if strings.HasPrefix(k, presencePollKey("")) {
					t.Errorf("presencePollKey %q written on drop", k)
				}
			}
			if chatGuardDroppedCount.Load() != droppedBefore+1 {
				t.Errorf("chatGuardDroppedCount did not increment on referendum drop")
			}
			assertChatBreakersClean(t)
		}
	})

	t.Run("tie-breaker recovers with HTML escaping and repeat drop suppresses fallback while keeping claim", func(t *testing.T) {
		env := newChatPollEnv(t)
		seedPollMeta := func(pollID string, msgID int64) {
			raw, err := json.Marshal(chatPollMeta{
				ChatID:    env.chatID,
				MessageID: msgID,
				ThreadID:  11,
				Lang:      "en",
				Question:  "Coffee or Tea?",
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := env.mr.Set(presencePollKey(pollID), string(raw)); err != nil {
				t.Fatal(err)
			}
		}

		// 1. Violation -> 1 plain-text retry -> clean escaped tie-breaker sent.
		seedPollMeta("poll-guard-recover", 901)
		env.provider.script(
			chatAnswerText("Перша хуйня постанова."),
			chatAnswerText("Tea wins <decisively> & cleanly."),
		)
		env.deliverPoll(&gotgbot.Poll{
			Id: "poll-guard-recover", IsClosed: true, TotalVoterCount: 4,
			Options: []gotgbot.PollOption{{Text: "Coffee", VoterCount: 2}, {Text: "Tea", VoterCount: 2}},
		})
		msgs := env.callsFor("sendMessage")
		if len(msgs) != 1 {
			t.Fatalf("sendMessage calls = %d, want 1", len(msgs))
		}
		if text := unquoteWireParam(msgs[0].Params["text"]); !strings.Contains(text, "Tea wins &lt;decisively&gt; &amp; cleanly.") {
			t.Errorf("tie-breaker body = %q", text)
		}
		calls := env.provider.calls()
		if len(calls) != 2 || !strings.HasSuffix(calls[1].User, chatprompt.ReplyNote) {
			t.Errorf("tie-breaker retry calls=%d missing ReplyNote", len(calls))
		}

		// 2. Repeat violation and retry error -> zero sendMessage (NO Deadlock recorded!), claim retained, duplicate ignored.
		for _, tc := range []struct {
			pollID string
			msgID  int64
			retry  func(context.Context, chatRequest) (chatAnswer, error)
		}{
			{pollID: "poll-guard-drop", msgID: 902, retry: chatAnswerText("Друга p1zda постанова.")},
			{pollID: "poll-guard-err", msgID: 903, retry: chatAnswerErr(&claude.HTTPError{Status: 500, Type: "api_error"})},
		} {
			seedPollMeta(tc.pollID, tc.msgID)
			msgsBefore := len(env.callsFor("sendMessage"))
			droppedBefore := chatGuardDroppedCount.Load()
			env.provider.script(chatAnswerText("Перша хуйня постанова."), tc.retry)

			poll := &gotgbot.Poll{
				Id: tc.pollID, IsClosed: true, TotalVoterCount: 4,
				Options: []gotgbot.PollOption{{Text: "Coffee", VoterCount: 2}, {Text: "Tea", VoterCount: 2}},
			}
			env.deliverPoll(poll)

			if len(env.callsFor("sendMessage")) != msgsBefore {
				t.Fatalf("%s: tie-breaker drop sent message (must suppress referendum_tiebreaker_fallback)", tc.pollID)
			}
			if !env.mr.Exists(presencePollTieKey(tc.pollID)) {
				t.Errorf("%s: presencePollTieKey must remain held on guard drop", tc.pollID)
			}
			if chatGuardDroppedCount.Load() != droppedBefore+1 {
				t.Errorf("%s: chatGuardDroppedCount did not increment", tc.pollID)
			}

			aiBefore := len(env.provider.calls())
			env.deliverPoll(poll)
			if len(env.provider.calls()) != aiBefore {
				t.Errorf("%s: duplicate poll update made %d extra AI calls, want 0", tc.pollID, len(env.provider.calls())-aiBefore)
			}
			assertChatBreakersClean(t)
		}
	})
}

func TestChatGuardInspectLane(t *testing.T) {
	t.Run("recovers on clean JSON retry keeping Attachments and says inspect_malfunction on TextOnly or repeat violation with zero reaction leak", func(t *testing.T) {
		env := newChatInspectEnv(t)
		chatSwap(t, &chatToyUserCooldown, 0)
		alice := env.member("Alice")
		bob := env.member("Bob")

		env.mu.Lock()
		env.files["files/p800"] = raidAITestJPEG("inspect-photo")
		env.mu.Unlock()

		photoTarget := env.message(bob, 0, "")
		photoTarget.Caption = "inspect this photo"
		photoTarget.Photo = photoSizes()

		// 1. 1st JSON verdict violates lexguard -> retry keeps Attachments and JSON contract -> clean verdict + 🔥 reaction posted.
		env.provider.script(
			chatAnswerText(`{"verdict":"Це хуйня повна.","emoji":"🔥"}`),
			chatAnswerText(`{"verdict":"Tape looks compliant.","emoji":"🔥"}`),
		)
		env.deliverMessage(env.inspectCmd(alice, 0, photoTarget))

		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		if len(calls[1].Attachments) != 1 || calls[1].Attachments[0].MIMEType != "image/jpeg" {
			t.Fatalf("inspect guard retry lost Attachments: %+v", calls[1].Attachments)
		}
		if calls[1].Static != calls[0].Static || calls[1].Dynamic != calls[0].Dynamic {
			t.Error("inspect guard retry mutated Static or Dynamic prefix")
		}
		if !strings.Contains(calls[1].User, "JSON") || strings.Contains(calls[1].User, "<reply>") {
			t.Errorf("inspect retry User must preserve JSON contract without <reply>:\n%s", calls[1].User)
		}
		if got := len(env.callsFor("sendMessage")); got != 1 {
			t.Fatalf("sendMessage calls = %d, want 1", got)
		}
		if got := len(env.callsFor("setMessageReaction")); got != 1 {
			t.Fatalf("setMessageReaction calls = %d, want 1", got)
		}
		if !env.mr.Exists(presenceBotReactKey(env.chatID, photoTarget.MessageId)) {
			t.Error("bot_react key missing after clean inspect recovery")
		}
		assertChatBreakersClean(t)

		// 2. 1st JSON verdict violates lexguard, retry returns TextOnly: true -> no verdict, only the malfunction line (no reaction, no bot_react).
		photoTarget2 := env.message(bob, 0, "")
		photoTarget2.Caption = "second photo"
		photoTarget2.Photo = photoSizes()
		droppedBefore := chatGuardDroppedCount.Load()
		failedBefore := chatToyFailedCount.Load()
		env.provider.script(
			chatAnswerText(`{"verdict":"Це хуйня повна.","emoji":"🔥"}`),
			func(context.Context, chatRequest) (chatAnswer, error) {
				return chatAnswer{Text: `{"verdict":"Clean blind verdict.","emoji":"🔥"}`, TextOnly: true}, nil
			},
		)
		env.deliverMessage(env.inspectCmd(alice, 0, photoTarget2))

		if got := env.callsFor("sendMessage"); len(got) != 2 ||
			unquoteWireParam(got[1].Params["text"]) != chatCannedText(env.chatID, "inspect_malfunction") {
			t.Fatalf("sendMessage after TextOnly drop = %v, want only the inspect_malfunction line", got)
		}
		if got := len(env.callsFor("setMessageReaction")); got != 1 {
			t.Fatalf("TextOnly retry leaked setMessageReaction (total=%d, want 1)", got)
		}
		if env.mr.Exists(presenceBotReactKey(env.chatID, photoTarget2.MessageId)) {
			t.Error("TextOnly retry wrote bot_react key")
		}
		if chatGuardDroppedCount.Load() != droppedBefore+1 {
			t.Errorf("chatGuardDroppedCount did not increment on TextOnly retry drop")
		}
		if chatToyFailedCount.Load() != failedBefore {
			t.Errorf("chatToyFailedCount incremented on TextOnly retry drop")
		}
		assertChatBreakersClean(t)

		// 3. Repeat violation with valid emoji -> the gated inspect_malfunction line again (no setMessageReaction, no bot_react).
		photoTarget3 := env.message(bob, 0, "")
		photoTarget3.Caption = "third photo"
		photoTarget3.Photo = photoSizes()
		droppedBefore = chatGuardDroppedCount.Load()
		env.provider.script(
			chatAnswerText(`{"verdict":"Перша хуйня відповідь.","emoji":"🔥"}`),
			chatAnswerText(`{"verdict":"Друга p1zda відповідь.","emoji":"🔥"}`),
		)
		env.mr.FastForward(chatMalfunctionGate + time.Second)
		env.deliverMessage(env.inspectCmd(alice, 0, photoTarget3))

		if got := env.callsFor("sendMessage"); len(got) != 3 ||
			unquoteWireParam(got[2].Params["text"]) != chatCannedText(env.chatID, "inspect_malfunction") {
			t.Fatalf("sendMessage after repeat violation = %v, want only the inspect_malfunction line", got)
		}
		if got := len(env.callsFor("setMessageReaction")); got != 1 {
			t.Fatalf("repeat violation leaked setMessageReaction (total=%d, want 1)", got)
		}
		if env.mr.Exists(presenceBotReactKey(env.chatID, photoTarget3.MessageId)) {
			t.Error("repeat violation wrote bot_react key")
		}
		if chatGuardDroppedCount.Load() != droppedBefore+1 {
			t.Errorf("chatGuardDroppedCount did not increment on repeat violation drop")
		}
		assertChatBreakersClean(t)
	})
}

func TestChatGuardFollowupLane(t *testing.T) {
	t.Run("1-retry recovery delivers clean follow-up preserving Static and Dynamic", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice := env.member("Alice")
		followupSeed(t, env, alice.Id, 777, "2026-11-30")
		env.script(
			chatAnswerText("<reply>Перша хуйня лінія.</reply>"),
			chatAnswerText("<reply>How did the exam go?</reply>"),
		)

		if claimed := env.cycle(); claimed != 1 {
			t.Fatalf("claimed = %d, want 1", claimed)
		}
		sends := env.sends()
		if len(sends) != 1 || sends[0] != "How did the exam go?" {
			t.Fatalf("sends = %q, want [How did the exam go?]", sends)
		}
		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		if calls[1].Static != calls[0].Static || calls[1].Dynamic != calls[0].Dynamic {
			t.Error("follow-up guard retry mutated Static or Dynamic prefix")
		}
		if !strings.Contains(calls[1].User, "unacceptable language") || !strings.HasSuffix(calls[1].User, chatprompt.ReplyNote) {
			t.Errorf("follow-up retry User missing guard cue or ReplyNote:\n%s", calls[1].User)
		}
		env.wantGone("after recovered follow-up")
		assertChatBreakersClean(t)
	})

	t.Run("repeat violation and retry error complete row cleanly, release gap key, and do not loop", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			msgID int64
			retry func(context.Context, chatRequest) (chatAnswer, error)
		}{
			{name: "repeat violation", msgID: 778, retry: chatAnswerText("<reply>Друга p1zda лінія.</reply>")},
			{name: "retry error", msgID: 779, retry: chatAnswerErr(&claude.HTTPError{Status: 500, Type: "api_error"})},
		} {
			t.Run(tc.name, func(t *testing.T) {
				env := newFollowupEnv(t)
				alice := env.member("Alice")
				followupSeed(t, env, alice.Id, tc.msgID, "2026-11-30")
				guardDroppedBefore := chatGuardDroppedCount.Load()
				followupDroppedBefore := followupDroppedCount.Load()
				followupFailedBefore := followupFailedCount.Load()

				env.script(chatAnswerText("<reply>Перша хуйня лінія.</reply>"), tc.retry)
				if claimed := env.cycle(); claimed != 1 {
					t.Fatalf("claimed = %d, want 1", claimed)
				}

				env.wantNoSend(tc.name)
				env.wantGone(tc.name)
				if env.gapKeyExists() {
					t.Errorf("%s: presenceFollowupGapKey remained set after drop", tc.name)
				}
				if chatGuardDroppedCount.Load() != guardDroppedBefore+1 {
					t.Errorf("%s: chatGuardDroppedCount did not increment", tc.name)
				}
				if followupDroppedCount.Load() != followupDroppedBefore+1 {
					t.Errorf("%s: followupDroppedCount did not increment", tc.name)
				}
				if followupFailedCount.Load() != followupFailedBefore {
					t.Errorf("%s: followupFailedCount incremented on guard drop", tc.name)
				}

				// Next cycle must find zero rows and make zero provider calls (no infinite retry loop).
				callsBefore := len(env.provider.calls())
				if claimed := env.cycle(); claimed != 0 || len(env.provider.calls()) != callsBefore {
					t.Fatalf("%s: second cycle claimed=%d calls=%d, want 0 and %d",
						tc.name, claimed, len(env.provider.calls()), callsBefore)
				}
				assertChatBreakersClean(t)
			})
		}
	})

	t.Run("StopChat during guard retry defers row cleanly and releases gap key", func(t *testing.T) {
		env := newFollowupEnv(t)
		chatSwap(t, &chatStopWait, 2*time.Second)
		restoreChatPool(t)
		alice := env.member("Alice")
		row := followupSeed(t, env, alice.Id, 780, "2026-11-30")
		retryStarted := make(chan struct{})
		env.script(
			chatAnswerText("<reply>Перша хуйня лінія.</reply>"),
			func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
				close(retryStarted)
				<-ctx.Done()
				return chatAnswer{}, ctx.Err()
			},
		)

		done := make(chan struct{})
		go func() {
			defer close(done)
			env.cycle()
		}()
		select {
		case <-retryStarted:
		case <-time.After(3 * time.Second):
			t.Fatal("follow-up guard retry did not start")
		}
		if !StopChat() {
			t.Fatal("StopChat timed out")
		}
		<-done

		env.wantNoSend("shutdown during follow-up guard retry")
		env.wantPending("shutdown during follow-up guard retry", 0, row.DueAt)
		if env.gapKeyExists() {
			t.Error("presenceFollowupGapKey remained set after shutdown during guard retry")
		}
		assertChatBreakersClean(t)
	})
}

func TestChatGuardRitualLane(t *testing.T) {
	t.Run("1-retry recovery sends clean ritual line preserving Static and Dynamic", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		env.heard()
		env.provider.script(
			chatAnswerText("<reply>Доброго ранку, це хуйня.</reply>"),
			chatAnswerText("<reply>Good morning, Facility 7.</reply>"),
		)
		if got := env.cycle(); got != 1 {
			t.Fatalf("handed %d rituals, want 1", got)
		}
		lines := env.lines()
		if len(lines) != 1 || lines[0]["text"] != "Good morning, Facility 7." {
			t.Fatalf("ritual lines = %+v, want [Good morning, Facility 7.]", lines)
		}
		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		if calls[1].Static != calls[0].Static || calls[1].Dynamic != calls[0].Dynamic {
			t.Error("ritual guard retry mutated Static or Dynamic prefix")
		}
		if !strings.Contains(calls[1].User, "unacceptable language") || !strings.HasSuffix(calls[1].User, chatprompt.ReplyNote) {
			t.Errorf("ritual retry User missing guard cue or ReplyNote:\n%s", calls[1].User)
		}
		if !env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) {
			t.Error("day claim missing after recovered ritual")
		}
		if !env.mr.Exists(showsUpRitualLastKey(env.chatID)) {
			t.Error("rit:last missing after recovered ritual")
		}
		assertChatBreakersClean(t)
	})

	t.Run("repeat violation keeps claim without rit:last and does not loop on next 1-minute ticks", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			retry func(context.Context, chatRequest) (chatAnswer, error)
		}{
			{name: "repeat violation", retry: chatAnswerText("<reply>Друга p1zda лінія.</reply>")},
			{name: "retry error", retry: chatAnswerErr(&claude.HTTPError{Status: 500, Type: "api_error"})},
		} {
			t.Run(tc.name, func(t *testing.T) {
				env := newShowsUpRitualEnv(t)
				env.heard()
				droppedBefore := chatGuardDroppedCount.Load()
				failedBefore := showsUpRitualFailedCount.Load()

				env.provider.script(chatAnswerText("<reply>Перша хуйня лінія.</reply>"), tc.retry)
				if got := env.cycle(); got != 1 {
					t.Fatalf("%s: handed %d rituals, want 1", tc.name, got)
				}
				if len(env.lines()) != 0 {
					t.Fatalf("%s: ritual lines = %+v, want 0", tc.name, env.lines())
				}
				if !env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) {
					t.Errorf("%s: claimKey must stay held (showsUpRitualKeep) to prevent 1-min tick spin", tc.name)
				}
				if env.mr.Exists(showsUpRitualLastKey(env.chatID)) {
					t.Errorf("%s: rit:last must remain unset on drop", tc.name)
				}
				if chatGuardDroppedCount.Load() != droppedBefore+1 {
					t.Errorf("%s: chatGuardDroppedCount did not increment", tc.name)
				}
				if showsUpRitualFailedCount.Load() != failedBefore+1 {
					t.Errorf("%s: showsUpRitualFailedCount did not increment", tc.name)
				}

				callsAfterDrop := len(env.provider.calls())
				env.at(env.clock().Add(time.Minute))
				if got := env.cycle(); got != 0 || len(env.provider.calls()) != callsAfterDrop {
					t.Fatalf("%s: next 1-min tick handed=%d calls=%d, want 0 and %d",
						tc.name, got, len(env.provider.calls()), callsAfterDrop)
				}
				assertChatBreakersClean(t)
			})
		}
	})

	t.Run("StopChat during ritual guard retry gives claim back cleanly", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		chatSwap(t, &chatStopWait, 2*time.Second)
		restoreChatPool(t)
		env.heard()
		day := env.clock().In(chatClockOf(env.chatID)).Format("20060102")
		task := chatRitualTask{bot: env.bot, chatID: env.chatID, kind: chatprompt.RitualMorning, day: day}
		retryStarted := make(chan struct{})
		env.provider.script(
			chatAnswerText("<reply>Перша хуйня лінія.</reply>"),
			func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
				close(retryStarted)
				<-ctx.Done()
				return chatAnswer{}, ctx.Err()
			},
		)

		if !chatRitualEnqueue(task) {
			t.Fatal("the ritual job was not queued")
		}
		select {
		case <-retryStarted:
		case <-time.After(3 * time.Second):
			t.Fatal("ritual guard retry did not start")
		}
		if !StopChat() {
			t.Fatal("StopChat timed out")
		}

		if got := len(env.lines()); got != 0 {
			t.Fatalf("cut-off ritual guard retry sent %d lines", got)
		}
		if env.mr.Exists(env.claimKey(chatprompt.RitualMorning)) {
			t.Fatal("shutdown during ritual guard retry kept the day's claim")
		}
		assertChatBreakersClean(t)
	})
}

func TestChatGuardTranslateLane(t *testing.T) {
	tap := []string{showsUpCmdTranslate}
	member := func(id int64) *gotgbot.User { return &gotgbot.User{Id: id, FirstName: "Member"} }

	t.Run("SAME initial response and clean initial translation bypass guard with 1 provider call", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		showsUpTranslateSeed(t, env, 601, "Привіт усім, як справи?")
		env.provider.script(chatAnswerText("<reply>SAME.</reply>"))
		showsUpTranslateReact(t, env, 601, member(101), nil, tap)

		if len(env.provider.calls()) != 1 {
			t.Fatalf("SAME provider calls = %d, want 1", len(env.provider.calls()))
		}
		if len(env.callsFor("sendMessage")) != 0 {
			t.Fatalf("SAME sent %d messages, want 0", len(env.callsFor("sendMessage")))
		}
		if !env.mr.Exists(showsUpTranslateLatchKey(env.chatID, 601)) {
			t.Error("SAME dropped latch")
		}

		showsUpTranslateSeed(t, env, 602, "Guten Morgen zusammen")
		env.provider.script(chatAnswerText("<reply>Good morning everyone</reply>"))
		showsUpTranslateReact(t, env, 602, member(102), nil, tap)

		if len(env.provider.calls()) != 2 {
			t.Fatalf("total provider calls = %d, want 2", len(env.provider.calls()))
		}
		sends := env.callsFor("sendMessage")
		want := showsUpTranslateHeader(t, env, "showsup_translate_header") + "\nGood morning everyone"
		if len(sends) != 1 || sends[0].Params["text"] != want {
			t.Fatalf("sends = %+v, want %q", sends, want)
		}
		assertChatBreakersClean(t)
	})

	t.Run("1-retry recovery sends framed clean translation and retry returning SAME keeps latch without send", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		showsUpTranslateSeed(t, env, 603, "Guten Morgen zusammen")
		env.provider.script(
			chatAnswerText("<reply>Доброго ранку, це хуйня.</reply>"),
			chatAnswerText("<reply>Good morning everyone.</reply>"),
		)
		showsUpTranslateReact(t, env, 603, member(103), nil, tap)

		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		if calls[1].Static != calls[0].Static || calls[1].Dynamic != calls[0].Dynamic {
			t.Error("translate guard retry mutated Static or Dynamic prefix")
		}
		if !strings.Contains(calls[1].User, "unacceptable language") || !strings.HasSuffix(calls[1].User, chatprompt.ReplyNote) {
			t.Errorf("translate retry User missing guard cue or ReplyNote:\n%s", calls[1].User)
		}
		sends := env.callsFor("sendMessage")
		want := showsUpTranslateHeader(t, env, "showsup_translate_header") + "\nGood morning everyone."
		if len(sends) != 1 || sends[0].Params["text"] != want {
			t.Fatalf("sends = %+v, want %q", sends, want)
		}

		// Retry returning SAME increments chatTranslateSameCount, sends nothing, and keeps latch.
		sameBefore := chatTranslateSameCount.Load()
		showsUpTranslateSeed(t, env, 604, "Доброго ранку всім")
		env.provider.script(
			chatAnswerText("<reply>Перша хуйня відповідь.</reply>"),
			chatAnswerText("<reply>SAME.</reply>"),
		)
		showsUpTranslateReact(t, env, 604, member(104), nil, tap)

		if len(env.provider.calls()) != 4 {
			t.Fatalf("total provider calls = %d, want 4", len(env.provider.calls()))
		}
		if len(env.callsFor("sendMessage")) != 1 {
			t.Fatalf("sendMessage count changed after retry SAME: %d", len(env.callsFor("sendMessage")))
		}
		if chatTranslateSameCount.Load() != sameBefore+1 {
			t.Errorf("chatTranslateSameCount = %d, want %d", chatTranslateSameCount.Load(), sameBefore+1)
		}
		if !env.mr.Exists(showsUpTranslateLatchKey(env.chatID, 604)) {
			t.Error("retry SAME released latch")
		}
		assertChatBreakersClean(t)
	})

	t.Run("repeat violation, retry error, and tight deadline retain 24h latch without spin or PII logs", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			msgID     int64
			tight     bool
			wantCalls int
			script    []func(context.Context, chatRequest) (chatAnswer, error)
		}{
			{
				name:      "repeat violation",
				msgID:     605,
				wantCalls: 2,
				script: []func(context.Context, chatRequest) (chatAnswer, error){
					chatAnswerText("<reply>Перша хуйня відповідь.</reply>"),
					chatAnswerText("<reply>Друга p1zda відповідь.</reply>"),
				},
			},
			{
				name:      "retry error",
				msgID:     606,
				wantCalls: 2,
				script: []func(context.Context, chatRequest) (chatAnswer, error){
					chatAnswerText("<reply>Перша хуйня відповідь.</reply>"),
					chatAnswerErr(&claude.HTTPError{Status: 500, Type: "api_error"}),
				},
			},
			{
				name:      "tight deadline",
				msgID:     607,
				tight:     true,
				wantCalls: 1,
				script: []func(context.Context, chatRequest) (chatAnswer, error){
					chatAnswerText("<reply>Перша хуйня відповідь.</reply>"),
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				hook := mreqLogCapture(t)
				env := newShowsUpTranslateEnv(t)
				if tc.tight {
					chatSwap(t, &chatGuardMinRetryRemaining, 2*time.Minute)
				}
				const secretSource = "secret-source-toxic-phrase-991"
				showsUpTranslateSeed(t, env, tc.msgID, secretSource)
				droppedBefore := chatGuardDroppedCount.Load()
				failedBefore := chatTranslateFailedCount.Load()

				env.provider.script(tc.script...)
				showsUpTranslateReact(t, env, tc.msgID, member(110), nil, tap)

				if len(env.provider.calls()) != tc.wantCalls {
					t.Fatalf("%s: provider calls = %d, want %d", tc.name, len(env.provider.calls()), tc.wantCalls)
				}
				if len(env.callsFor("sendMessage")) != 0 {
					t.Fatalf("%s: sent %d messages, want 0", tc.name, len(env.callsFor("sendMessage")))
				}
				if !env.mr.Exists(showsUpTranslateLatchKey(env.chatID, tc.msgID)) {
					t.Errorf("%s: showsUpTranslateLatchKey released on guard drop (allows reaction DoS)", tc.name)
				}
				if chatGuardDroppedCount.Load() != droppedBefore+1 {
					t.Errorf("%s: chatGuardDroppedCount did not increment", tc.name)
				}
				if chatTranslateFailedCount.Load() != failedBefore+1 {
					t.Errorf("%s: chatTranslateFailedCount did not increment", tc.name)
				}

				// Second member tapping 🤓 on the same message must trigger 0 provider calls.
				showsUpTranslateReact(t, env, tc.msgID, member(111), nil, tap)
				if len(env.provider.calls()) != tc.wantCalls {
					t.Fatalf("%s: second member tap caused %d calls (reaction spin!)", tc.name, len(env.provider.calls()))
				}
				assertChatBreakersClean(t)

				for _, line := range mreqLogLines(hook) {
					for _, secret := range []string{secretSource, "хуйня", "p1zda"} {
						if strings.Contains(line, secret) {
							t.Fatalf("%s: log leaked %q: %s", tc.name, secret, line)
						}
					}
				}
			})
		}
	})

	t.Run("StopChat during translate guard retry releases 24h latch cleanly", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		chatSwap(t, &chatStopWait, 2*time.Second)
		restoreChatPool(t)
		retryStarted := make(chan struct{})
		env.provider.script(
			chatAnswerText("<reply>Перша хуйня відповідь.</reply>"),
			func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
				close(retryStarted)
				<-ctx.Done()
				return chatAnswer{}, ctx.Err()
			},
		)

		task := chatTranslateTask{
			bot: env.bot, chatID: env.chatID, userID: 120, messageID: 608,
			provider: chatconv.ProviderAnthropic, text: "Guten Abend",
		}
		if err := env.rc.Set(context.Background(), showsUpTranslateLatchKey(env.chatID, 608), "1", time.Hour).Err(); err != nil {
			t.Fatal(err)
		}
		if !chatTranslateEnqueue(task) {
			t.Fatal("the translate job was not queued")
		}
		select {
		case <-retryStarted:
		case <-time.After(3 * time.Second):
			t.Fatal("translate guard retry did not start")
		}
		if !StopChat() {
			t.Fatal("StopChat timed out")
		}

		if got := len(env.callsFor("sendMessage")); got != 0 {
			t.Fatalf("cut-off translate guard retry sent %d messages", got)
		}
		if env.mr.Exists(showsUpTranslateLatchKey(env.chatID, 608)) {
			t.Fatal("shutdown during translate guard retry kept the latch")
		}
		assertChatBreakersClean(t)
	})
}
