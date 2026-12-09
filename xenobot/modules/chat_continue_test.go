package modules

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func TestJoinContinuation(t *testing.T) {
	overlap := "the lift was stuck for hours" // 28 runes
	cases := []struct{ name, first, second, want string }{
		{"overlap removed", "Start. " + overlap, overlap + " and then it moved.", "Start. " + overlap + " and then it moved."},
		{"short overlap kept", "abc defghijklm", "defghijklm nop", "abc defghijklm defghijklm nop"},
		{"no overlap one space", "First half", "second half.", "First half second half."},
		{"punctuation joins with none", "First half", ", second half.", "First half, second half."},
		{"cyrillic overlap removed", "Початок. ліфт застряг на кілька годин", "ліфт застряг на кілька годин і потім поїхав.", "Початок. ліфт застряг на кілька годин і потім поїхав."},
		{"leading whitespace trimmed", "First half", "\n  second", "First half second"},
	}
	for _, c := range cases {
		if got := joinContinuation(c.first, c.second); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func truncatedStep(text string) func(context.Context, chatRequest) (chatAnswer, error) {
	return func(context.Context, chatRequest) (chatAnswer, error) {
		return chatAnswer{Text: text, Outcome: chatTruncated, OutputTokens: 5}, nil
	}
}

func TestChatContinueTruncated(t *testing.T) {
	env := newChatEnv(t)
	call := chatCall{Lane: "brief", ChatID: env.chatID}
	yes := func() bool { return true }
	req := chatRequest{Static: "s", Dynamic: "d", Background: "bg", User: "question"}
	first := chatAnswer{Text: "The story begins", Outcome: chatTruncated, OutputTokens: 7}

	env.provider.script(chatAnswerText("and ends well."))
	got := chatContinue(context.Background(), context.Background(), call, "anthropic", req, first, yes)
	if got.Text != "The story begins and ends well." || got.Outcome == chatTruncated || got.OutputTokens != 7 {
		t.Fatalf("got %+v", got)
	}
	calls := env.provider.calls()
	if len(calls) != 1 || !strings.HasSuffix(calls[0].User, chatprompt.ContinueNote(first.Text)) || calls[0].Background != "bg" {
		t.Fatalf("second request wrong: %+v", calls)
	}

	for name, step := range map[string]func(context.Context, chatRequest) (chatAnswer, error){
		"error":   chatAnswerErr(errors.New("boom")),
		"refusal": func(context.Context, chatRequest) (chatAnswer, error) { return chatAnswer{Outcome: chatRefused}, nil },
		"empty":   chatAnswerText("  "),
	} {
		env.provider.script(step)
		if got := chatContinue(context.Background(), context.Background(), call, "anthropic", req, first, yes); got.Text != first.Text || got.Outcome != chatTruncated {
			t.Errorf("%s: first answer not kept: %+v", name, got)
		}
	}
	if chatBreaker("anthropic").isPaused(env.chatID, raidNow()) {
		t.Error("a failed continuation counted against the breaker")
	}

	before := len(env.provider.calls())
	if got := chatContinue(context.Background(), context.Background(), call, "anthropic", req, first, func() bool { return false }); got.Text != first.Text {
		t.Error("refused reserve changed the answer")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	chatContinue(cancelled, cancelled, call, "anthropic", req, first, yes)
	done := chatAnswer{Text: "complete", Outcome: chatAnswered}
	if got := chatContinue(context.Background(), context.Background(), call, "anthropic", req, done, yes); got.Text != "complete" {
		t.Error("answered first changed")
	}
	if len(env.provider.calls()) != before {
		t.Error("a provider call was made when none was allowed")
	}
}

func TestChatBriefContinues(t *testing.T) {
	env := newChatEnv(t)
	chatLogTurnOn(t, env)
	alice, bob, carol, dave := env.member("Alice"), env.member("Bob"), env.member("Carol"), env.member("Dave")
	msgs := briefTalk(env, alice, bob, carol)
	env.provider.script(truncatedStep("Bob said the lift is stuck and Carol"), chatAnswerText("called maintenance to fix it."))
	cmd := env.briefCommand(dave, msgs[1])
	env.markDeleted(cmd.MessageId)
	env.deliver(cmd)
	if n := len(env.provider.calls()); n != 2 {
		t.Fatalf("provider calls = %d, want 2", n)
	}
	sends := strings.Join(env.sends(), "\n")
	if !strings.Contains(sends, "Carol called maintenance to fix it.") || strings.Contains(sends, "…") {
		t.Fatalf("brief not delivered whole: %q", sends)
	}
}

func TestChatReplyContinuesOnlyWhenShort(t *testing.T) {
	env := newChatEnv(t)
	alice := env.member("Alice")
	short := strings.Repeat("a", 299) + " and"
	env.provider.script(truncatedStep(short), chatAnswerText("then it stopped."))
	env.deliver(env.mention(alice, "tell me"))
	if n := len(env.provider.calls()); n != 2 {
		t.Fatalf("short reply: provider calls = %d, want 2", n)
	}
	long := strings.Repeat("b", 899) + " and"
	env.provider.script(truncatedStep(long))
	env.deliver(env.mention(env.member("Bob"), "tell me more"))
	if n := len(env.provider.calls()); n != 3 {
		t.Fatalf("long reply: provider calls = %d, want 3 in all", n)
	}
}
