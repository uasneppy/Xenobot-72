package modules

import (
	"context"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func TestChatApplyAvoidedWholeWords(t *testing.T) {
	list := func(action, phrase string) []presence.AvoidPhrase {
		return []presence.AvoidPhrase{{Action: action, Phrase: phrase}}
	}
	if _, ok := chatMatchAvoided("Привіт, друже", list(presence.AvoidCut, "привіт")); !ok {
		t.Error("привіт must match Привіт, друже")
	}
	if _, ok := chatMatchAvoided("Дякую за привітання", list(presence.AvoidCut, "привіт")); ok {
		t.Error("привіт must not match привітання")
	}
	if _, ok := chatMatchAvoided("OK.", list(presence.AvoidCut, "ok")); !ok {
		t.Error("ok must match OK.")
	}
	if _, ok := chatMatchAvoided("okay then", list(presence.AvoidCut, "ok")); ok {
		t.Error("ok must not match okay")
	}
	if _, ok := chatMatchAvoided("as an AI model", list(presence.AvoidCut, "as an ai")); !ok {
		t.Error("a two-word phrase must match across one space")
	}
	got, ok := chatMatchAvoided("alpha beta", []presence.AvoidPhrase{{Action: presence.AvoidCut, Phrase: "beta"}, {Action: presence.AvoidSilent, Phrase: "alpha"}})
	if !ok || got.Phrase != "beta" {
		t.Errorf("first listed match must win, got %+v", got)
	}
	if out := chatCutAvoided("Well, as an AI I think so.", list(presence.AvoidCut, "as an ai")); out != "Well, I think so." {
		t.Errorf("cut = %q", out)
	}
}

func chatAvoidSet(t *testing.T, chatID int64, list ...presence.AvoidPhrase) {
	t.Helper()
	presenceCleanup(t, chatID)
	if err := presence.SetAvoidPhrases(context.Background(), chatID, list, 1); err != nil {
		t.Fatalf("SetAvoidPhrases: %v", err)
	}
}

func TestChatAvoidedReplies(t *testing.T) {
	const first = "Well, well, well, look who is back at the console again."
	t.Run("cut removes the phrase", func(t *testing.T) {
		env, ask := chatStyleRetryEnv(t)
		chatAvoidSet(t, env.chatID, presence.AvoidPhrase{Action: presence.AvoidCut, Phrase: "reactor"})
		env.provider.script(chatAnswerText("The reactor holds steady today."))
		got, ok := ask("status?")
		if !ok || got != "The holds steady today." {
			t.Fatalf("sent %q (%v)", got, ok)
		}
		if n := len(env.provider.calls()); n != 1 {
			t.Fatalf("provider calls = %d, want 1", n)
		}
	})
	t.Run("retry makes one extra call and sends the second answer", func(t *testing.T) {
		env, ask := chatStyleRetryEnv(t)
		chatAvoidSet(t, env.chatID, presence.AvoidPhrase{Action: presence.AvoidRetry, Phrase: "delve into"})
		env.provider.script(chatAnswerText("Let us delve into the reactor logs."), chatAnswerText("Let us read the reactor logs."))
		got, ok := ask("status?")
		if !ok || got != "Let us read the reactor logs." {
			t.Fatalf("sent %q (%v)", got, ok)
		}
		calls := env.provider.calls()
		if len(calls) != 2 || !strings.Contains(calls[1].User, chatprompt.AvoidNote("delve into")) {
			t.Fatalf("calls = %d, want 2 with the avoid note", len(calls))
		}
	})
	t.Run("retry after a repetition retry cuts instead", func(t *testing.T) {
		env, ask := chatStyleRetryEnv(t)
		env.provider.script(chatAnswerText(first))
		ask("status?")
		chatAvoidSet(t, env.chatID, presence.AvoidPhrase{Action: presence.AvoidRetry, Phrase: "reactor"})
		env.provider.script(
			chatAnswerText("Well, well, well, look who asks about the console once more."),
			chatAnswerText("Fine, the reactor holds steady, which is more than you do."),
		)
		got, ok := ask("and now?")
		if !ok || got != "Fine, the holds steady, which is more than you do." {
			t.Fatalf("sent %q (%v)", got, ok)
		}
		if n := len(env.provider.calls()); n != 3 {
			t.Fatalf("provider calls = %d, want 3 (no second retry)", n)
		}
	})
}

func TestChatAvoidedSilentShedsReply(t *testing.T) {
	env, ask := chatStyleRetryEnv(t)
	chatAvoidSet(t, env.chatID, presence.AvoidPhrase{Action: presence.AvoidSilent, Phrase: "as an ai"})
	shed, failed := chatShedCount.Load(), chatFailedCount.Load()
	env.provider.script(chatAnswerText("Well, as an AI model I cannot say."))
	if got, ok := ask("status?"); ok {
		t.Fatalf("sent %q, want nothing", got)
	}
	if chatShedCount.Load()-shed != 1 || chatFailedCount.Load() != failed {
		t.Errorf("shed +%d, failed +%d, want shed +1 and failed +0", chatShedCount.Load()-shed, chatFailedCount.Load()-failed)
	}
	if chatBreaker(chatconv.ProviderAnthropic).isPaused(env.chatID, raidNow()) {
		t.Error("a silent phrase must not count as a provider failure")
	}
}

func TestChimeAvoided(t *testing.T) {
	t.Run("retry phrase is cut with no extra call", func(t *testing.T) {
		env := newChimeEnv(t, presence.ChimeModeSometimes)
		chatAvoidSet(t, env.chatID, presence.AvoidPhrase{Action: presence.AvoidRetry, Phrase: "gently"})
		alice := env.member("Alice")
		env.provider.script(chatAnswerText(`{"score":4,"say":"Lift it gently, then rest."}`))
		env.deliver(env.message(alice, chimeEligibleText))
		if sends := env.sends(); len(sends) != 1 || sends[0] != "Lift it, then rest." {
			t.Fatalf("sends = %q", sends)
		}
		if n := len(env.provider.calls()); n != 1 {
			t.Fatalf("provider calls = %d, want 1", n)
		}
	})
	t.Run("silent phrase silences and gives cooldowns back", func(t *testing.T) {
		env := newChimeEnv(t, presence.ChimeModeSometimes)
		chatAvoidSet(t, env.chatID, presence.AvoidPhrase{Action: presence.AvoidSilent, Phrase: "gently"})
		alice := env.member("Alice")
		env.provider.script(chatAnswerText(`{"score":4,"say":"Lift it gently, then rest."}`))
		env.deliver(env.message(alice, chimeEligibleText))
		env.wantQuiet(alice.Id, "silent avoided phrase")
	})
}

func TestChatCutAvoidedTidiesOnlyTheCutSite(t *testing.T) {
	cut := func(phrase string) []presence.AvoidPhrase {
		return []presence.AvoidPhrase{{Action: presence.AvoidCut, Phrase: phrase}}
	}
	for _, c := range []struct{ name, in, phrase, want string }{
		{"french spacing elsewhere stays", "Bonjour ! Comme on dit, as an AI Ça va ?", "as an ai", "Bonjour ! Comme on dit, Ça va ?"},
		{"leading smiley stays", ":) as an AI sure", "as an ai", ":) sure"},
		{"double space far from the cut stays", "far  away. Then as an AI it ends.", "as an ai", "far  away. Then it ends."},
		{"no doubled space at the cut", "one as an AI two", "as an ai", "one two"},
		{"no space before following punctuation", "That is, as an AI, fine.", "as an ai", "That is,, fine."},
		{"space before punctuation closes up", "Sure as an AI.", "as an ai", "Sure."},
		{"cut at the start drops the exposed separator", "As an AI, I think so.", "as an ai", "I think so."},
		{"line breaks stay", "a\nas an AI\nb", "as an ai", "a\nb"},
		{"no neighbours", "foo,as an AI,bar", "as an ai", "foo,,bar"},
	} {
		if got := chatCutAvoided(c.in, cut(c.phrase)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestChatAvoidNonWordEdges(t *testing.T) {
	list := func(phrase string) []presence.AvoidPhrase {
		return []presence.AvoidPhrase{{Action: presence.AvoidCut, Phrase: phrase}}
	}
	if _, ok := chatMatchAvoided("wow!!!", list("!!!")); !ok {
		t.Error("!!! must match after a word")
	}
	if _, ok := chatMatchAvoided("hmm... right", list("...")); !ok {
		t.Error("... must match after a word")
	}
	if _, ok := chatMatchAvoided("well...ok", list("well...")); !ok {
		t.Error("a trailing non-word edge needs no boundary after it")
	}
	if _, ok := chatMatchAvoided("okay", list("ok")); ok {
		t.Error("a word edge still needs its boundary")
	}
	if got := chatCutAvoided("wow!!!", list("!!!")); got != "wow" {
		t.Errorf("cut = %q", got)
	}
}
