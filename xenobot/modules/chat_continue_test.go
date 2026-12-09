package modules

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func TestJoinContinuation(t *testing.T) {
	overlap := "the lift was stuck for hours" // 28 runes
	cases := []struct{ name, first, second, want string }{
		{"overlap removed", "Start. " + overlap, overlap + " and then it moved.", "Start. " + overlap + " and then it moved."},
		{"short overlap kept", "abc defghijklm", "defghijklm nop", "abc defghijklm defghijklm nop"},
		{"no overlap one space", "First half", "second half.", "First half second half."},
		{"terminal punctuation still gets a space", "It was stuck.", "Then it moved", "It was stuck. Then it moved"},
		{"leading newline kept", "Line one.", "\nLine two", "Line one.\nLine two"},
		{"first ends with whitespace", "Line one. ", "Line two", "Line one. Line two"},
		{"opening bracket", "See (", "this)", "See (this)"},
		{"newlines survive an overlap", "Intro. " + overlap, overlap + " and then:\n\nPara two\n- item", "Intro. " + overlap + " and then:\n\nPara two\n- item"},
		{"newline right after overlap", "Intro. " + overlap, overlap + "\nNext line", "Intro. " + overlap + "\nNext line"},
		{"punctuation joins with none", "First half", ", second half.", "First half, second half."},
		{"cyrillic overlap removed", "Початок. ліфт застряг на кілька годин", "ліфт застряг на кілька годин і потім поїхав.", "Початок. ліфт застряг на кілька годин і потім поїхав."},
		{"leading whitespace trimmed", "First half", "  second", "First half second"},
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

	env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
		return chatAnswer{Text: "and ends well.", OutputTokens: 4, InputTokens: 10}, nil
	})
	req.User += "\n\nReply language: Ukrainian (unless asked)."
	got := chatContinue(context.Background(), context.Background(), call, "anthropic", req, first, yes)
	if got.Text != "The story begins and ends well." || got.Outcome == chatTruncated || got.OutputTokens != 11 || got.InputTokens != 10 {
		t.Fatalf("got %+v", got)
	}
	calls := env.provider.calls()
	if len(calls) != 1 || !strings.Contains(calls[0].User, chatprompt.ContinueNote(first.Text)) || calls[0].Background != "bg" {
		t.Fatalf("second request wrong: %+v", calls)
	}
	if !strings.HasSuffix(calls[0].User, "\n\nReply language: Ukrainian (unless asked).") {
		t.Fatalf("the reply-language reminder is not last: %q", calls[0].User)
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
	b := chatBreaker("anthropic")
	b.mu.Lock()
	if g := b.groups[env.chatID]; g != nil && g.failures != 0 {
		t.Errorf("a failed continuation counted %d breaker failures", g.failures)
	}
	b.mu.Unlock()

	before := len(env.provider.calls())
	tight, cancelTight := context.WithTimeout(context.Background(), chatGuardMinRetryRemaining-time.Second)
	defer cancelTight()
	reserved := false
	if got := chatContinue(tight, context.Background(), call, "anthropic", req, first, func() bool { reserved = true; return true }); got.Text != first.Text || reserved || len(env.provider.calls()) != before {
		t.Errorf("too little deadline left: want first answer, no reserve, no call; got %+v reserved=%v", got, reserved)
	}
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

func TestChatOptionalCallLeavesTimeToSend(t *testing.T) {
	env := newChatEnv(t)
	chatSwap(t, &chatGuardMinRetryRemaining, 20*time.Millisecond)
	chatSwap(t, &chatSendReserve, 300*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	env.provider.script(func(c context.Context, _ chatRequest) (chatAnswer, error) {
		<-c.Done() // a provider that never answers in time
		return chatAnswer{}, c.Err()
	})
	first := chatAnswer{Text: "The story begins", Outcome: chatTruncated}
	got := chatContinue(ctx, context.Background(), chatCall{Lane: "brief", ChatID: env.chatID}, "anthropic", chatRequest{User: "q"}, first, func() bool { return true })
	if got.Text != first.Text {
		t.Fatalf("first answer not kept: %+v", got)
	}
	if ctx.Err() != nil {
		t.Fatal("the job context expired: no time left to send")
	}
	if d, _ := ctx.Deadline(); time.Until(d) < 200*time.Millisecond {
		t.Fatalf("only %v left to send", time.Until(d))
	}
}

func TestChatLanguageRetryNeedsDeadline(t *testing.T) {
	env := newChatEnv(t)
	tight, cancel := context.WithTimeout(context.Background(), chatGuardMinRetryRemaining-time.Second)
	defer cancel()
	job := chatJob{chatID: env.chatID, provider: "anthropic", turn: chatprompt.Turn{Text: "status?"}}
	answer := chatAnswer{Text: "Привіт, як справи сьогодні у вас?"}
	text, outcome := chatRunPrepareReply(tight, context.Background(), job, log.Fields{}, "en", "English", chatRequest{User: "q"}, &answer, nil)
	if outcome != chatRunSend || text != answer.Text {
		t.Fatalf("got (%q, %v), want the first answer sent", text, outcome)
	}
	if n := len(env.provider.calls()); n != 0 {
		t.Fatalf("provider calls = %d, want 0 with too little deadline left", n)
	}
}
