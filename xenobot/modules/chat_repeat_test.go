package modules

import (
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func TestChatRepeatsItself(t *testing.T) {
	prior := "Well, well, well, look who finally decided to check the reactor logs today."
	t.Run("same opening", func(t *testing.T) {
		opening, ok := chatRepeatsItself("Well well well LOOK at this, something else entirely follows here.", []string{"Hello there", prior})
		if !ok || opening != "well well well look" {
			t.Fatalf("got (%q, %v)", opening, ok)
		}
	})
	t.Run("short reply", func(t *testing.T) {
		if _, ok := chatRepeatsItself("Well, well, well, look.", []string{prior}); ok {
			t.Fatal("a reply under 6 words must not repeat")
		}
	})
	t.Run("gram overlap", func(t *testing.T) {
		recent := []string{"one two three four five six seven eight nine ten"}
		// 6 words after a different opening: 4-grams x a b c / a b c d / b c d e, share 2 of 3 with the prior.
		if _, ok := chatRepeatsItself("zero three four five six seven eight", recent); !ok {
			t.Fatal("overlap above 40% must repeat")
		}
	})
	t.Run("spread across turns", func(t *testing.T) {
		recent := []string{"aa bb cc dd ee ff gg", "hh ii jj kk ll mm nn"}
		// 4-grams: x1 aa.. none... build reply sharing one gram with each turn only (2 of 5 grams total, 1 each).
		reply := "start bb cc dd ee ii jj kk ll end"
		if _, ok := chatRepeatsItself(reply, recent); ok {
			t.Fatal("overlap under 40% per turn must not repeat")
		}
	})
	t.Run("cyrillic case and punctuation", func(t *testing.T) {
		_, ok := chatRepeatsItself("«ОТЖЕ, ось що буде далі», кажу вам серйозно.", []string{"Отже ось що буде з реактором завтра вранці"})
		if !ok {
			t.Fatal("Cyrillic openings must compare case-insensitively without punctuation")
		}
	})
}

func chatStyleRetryEnv(t *testing.T) (*chatEnv, func(text string) (string, bool)) {
	env := newChatEnv(t)
	chatSwap(t, &chatCooldown, time.Millisecond)
	alice := env.member("Alice")
	ask := func(text string) (string, bool) {
		env.mr.FastForward(time.Second)
		before := len(env.sends())
		env.deliver(env.mention(alice, text))
		sent := env.sends()
		if len(sent) == before {
			return "", false
		}
		return sent[len(sent)-1], true
	}
	return env, ask
}

func TestChatStyleRetry(t *testing.T) {
	const first = "Well, well, well, look who is back at the console again."
	t.Run("repeat is retried once", func(t *testing.T) {
		env, ask := chatStyleRetryEnv(t)
		env.provider.script(chatAnswerText(first))
		ask("status?")
		env.provider.script(
			chatAnswerText("Well, well, well, look who asks about the reactor once more."),
			chatAnswerText("Reactor holds steady, which is more than I can say for you."),
		)
		got, ok := ask("and now?")
		if !ok || got != "Reactor holds steady, which is more than I can say for you." {
			t.Fatalf("sent %q (%v)", got, ok)
		}
		calls := env.provider.calls()
		if len(calls) != 3 {
			t.Fatalf("provider calls = %d, want 3", len(calls))
		}
		if !strings.Contains(calls[2].User, chatprompt.RepetitionNote("well well well look")) {
			t.Fatalf("retry request lacks the repetition note:\n%s", calls[2].User)
		}
	})
	t.Run("a repeating second answer is sent", func(t *testing.T) {
		env, ask := chatStyleRetryEnv(t)
		env.provider.script(chatAnswerText(first))
		ask("status?")
		second := "Well, well, well, look at the reactor, still humming along nicely."
		env.provider.script(chatAnswerText("Well, well, well, look who asks about the reactor once more."), chatAnswerText(second))
		got, _ := ask("and now?")
		if got != second {
			t.Fatalf("sent %q, want %q", got, second)
		}
		if n := len(env.provider.calls()); n != 3 {
			t.Fatalf("provider calls = %d, want 3 (no second style retry)", n)
		}
	})
}

func TestChatStyleRetryIsGuarded(t *testing.T) {
	env, ask := chatStyleRetryEnv(t)
	env.provider.script(chatAnswerText("Well, well, well, look who is back at the console again."))
	ask("status?")
	firstRepeat := "Well, well, well, look who asks about the reactor once more."
	env.provider.script(
		chatAnswerText(firstRepeat),
		chatAnswerText("This is хуйня draft that opens differently today."),
		chatAnswerText("Still хуйня draft after the guard retry as well."),
	)
	got, ok := ask("and now?")
	if !ok || got != firstRepeat {
		t.Fatalf("sent %q (%v), want the first guarded answer", got, ok)
	}
	if strings.Contains(strings.Join(env.sends(), "\n"), "хуйня") {
		t.Fatal("a blocked word reached the group")
	}
}
