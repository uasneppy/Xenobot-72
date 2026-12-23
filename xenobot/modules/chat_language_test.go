//go:build testtools

package modules

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func TestChatScriptMismatch(t *testing.T) {
	cases := []struct {
		name, code, text string
		want             bool
	}{
		{"ukrainian reply in ukrainian group", "uk", "Запит відхилено. Це погана ідея, мешканцю.", false},
		{"english reply in ukrainian group", "uk", "Request denied. It is a really bad idea, resident.", true},
		{"short english is never judged", "uk", "OK then", false},
		{"names inside a ukrainian reply", "uk", "Xenobot-72 відповідає: це погана ідея, Bambang не погодиться.", false},
		{"ukrainian reply in english group", "en", "Запит відхилено. Це погана ідея, мешканцю.", true},
		{"english reply in english group", "en", "Request denied. It is a really bad idea.", false},
		{"hindi is not judged", "hi", "Request denied. It is a really bad idea, resident.", false},
		{"russian group expects cyrillic", "ru", "Request denied. It is a really bad idea, resident.", true},
	}
	for _, c := range cases {
		if got := chatScriptMismatch(c.code, c.text); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestChatExplicitLanguageRequest(t *testing.T) {
	for _, yes := range []string{"відповідай англійською", "answer in English please", "переклади це", "reply in Polish", "по-русски можно?"} {
		if !chatExplicitLanguageRequest(yes) {
			t.Errorf("%q should read as a language request", yes)
		}
	}
	for _, no := range []string{"Привіт, як справи?", "розкажи про темпе", "what is the capital of France"} {
		if chatExplicitLanguageRequest(no) {
			t.Errorf("%q should not read as a language request", no)
		}
	}
}

func TestChatDropForeignBotTurns(t *testing.T) {
	turns := []chatprompt.Turn{
		{Name: "Ola", Text: "Привіт"},
		{Bot: true, Text: "Request denied. It is a really bad idea, resident."},
		{Name: "Ola", Text: "hello there, english message from a member"},
		{Bot: true, Text: "Запит відхилено. Це погана ідея, мешканцю."},
	}
	got := chatDropForeignBotTurns(turns, "uk")
	if len(got) != 3 || got[1].Name != "Ola" || !got[2].Bot {
		t.Fatalf("got %+v, want the English bot turn removed and members kept", got)
	}
	if len(chatDropForeignBotTurns(turns, "hi")) != 4 {
		t.Error("a language this does not judge lost a turn")
	}
	if len(turns) != 4 {
		t.Error("the input slice was changed")
	}
	turns[1].LeftOut, turns[2].LeftOut = 5, 2
	if got := chatDropForeignBotTurns(turns, "uk"); got[1].LeftOut != 7 || got[2].LeftOut != 0 {
		t.Errorf("messages left out before a removed turn are not counted any more: %+v", got)
	}
}

func TestChatWithLanguageRetryKeepsReminderLast(t *testing.T) {
	req := chatRequest{User: "body", UserNoMedia: "nomedia"}
	got := chatWithLanguageRetry(req, "Ukrainian (Українська)")
	for _, text := range []string{got.User, got.UserNoMedia} {
		if !strings.Contains(text, "not written in Ukrainian") || !strings.HasSuffix(text, chatprompt.ReplyNote) {
			t.Errorf("retry text is wrong: %q", text)
		}
	}
	if req.User != "body" {
		t.Error("the original request was changed")
	}
}

var errChatTestProvider = errors.New("scripted provider failure")

const (
	languageTestEnglish   = "Request denied. It is a really bad idea, resident."
	languageTestUkrainian = "Запит відхилено. Це погана ідея, мешканцю."
)

// TestChatLanguageInstructionInRequest proves what the model is told in a group on the default
// language: the Ukrainian persona, the imperative in the dynamic block and the same instruction as
// the last line of the user turn.
func TestChatLanguageInstructionInRequest(t *testing.T) {
	env := newChatEnv(t)
	env.deliver(env.mention(env.member("Alice"), "що таке темпе?"))
	calls := env.provider.calls()
	if len(calls) != 1 {
		t.Fatalf("provider calls = %d, want 1", len(calls))
	}
	req := calls[0]
	if req.Static != chatprompt.StaticFor("uk") {
		t.Error("a Ukrainian-language group did not get the Ukrainian persona")
	}
	if !strings.Contains(req.Dynamic, "Reply language: reply in Ukrainian (Українська).") {
		t.Errorf("dynamic block has no reply-language instruction:\n%s", req.Dynamic)
	}
	if !strings.HasSuffix(req.User, chatprompt.ReplyLanguageReminder("Ukrainian (Українська)")) {
		t.Errorf("the user turn does not end with the language reminder:\n%s", req.User)
	}
}

// TestChatLanguageRetry proves the guard: an English answer in a Ukrainian group is asked for again
// once with a stronger instruction as the last text and only the second answer is sent, a member who
// asks for English gets the first answer with no retry, and a failed retry leaves the first answer.
func TestChatLanguageRetry(t *testing.T) {
	t.Run("english answer is retried once", func(t *testing.T) {
		env := newChatEnv(t)
		chatSwap(t, &chatLanguageGuard, true)
		env.provider.script(chatAnswerText(languageTestEnglish), chatAnswerText(languageTestUkrainian))
		env.deliver(env.mention(env.member("Alice"), "що таке темпе?"))
		if sends := env.sends(); len(sends) != 1 || sends[0] != languageTestUkrainian {
			t.Fatalf("sends = %q, want only the retried Ukrainian answer", sends)
		}
		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want the answer and one retry", len(calls))
		}
		if !strings.HasSuffix(calls[1].User, chatprompt.ReplyNote) || !strings.Contains(calls[1].User, "not written in Ukrainian (Українська)") {
			t.Errorf("retry request lacks the stronger instruction:\n%s", calls[1].User)
		}
		if strings.Contains(calls[0].User, "not written in") {
			t.Error("the first request already carried the retry note")
		}
	})
	t.Run("explicit language request is not retried", func(t *testing.T) {
		env := newChatEnv(t)
		chatSwap(t, &chatLanguageGuard, true)
		env.provider.script(chatAnswerText(languageTestEnglish))
		env.deliver(env.mention(env.member("Alice"), "answer in English: what is tempe?"))
		if sends := env.sends(); len(sends) != 1 || sends[0] != languageTestEnglish {
			t.Fatalf("sends = %q, want the English answer", sends)
		}
		if got := len(env.provider.calls()); got != 1 {
			t.Fatalf("provider calls = %d, want 1", got)
		}
	})
	t.Run("a failed retry keeps the first answer", func(t *testing.T) {
		env := newChatEnv(t)
		chatSwap(t, &chatLanguageGuard, true)
		env.provider.script(chatAnswerText(languageTestEnglish), chatAnswerErr(errChatTestProvider))
		env.deliver(env.mention(env.member("Alice"), "що таке темпе?"))
		if sends := env.sends(); len(sends) != 1 || sends[0] != languageTestEnglish {
			t.Fatalf("sends = %q, want the first answer", sends)
		}
	})
	t.Run("a ukrainian answer costs no retry", func(t *testing.T) {
		env := newChatEnv(t)
		chatSwap(t, &chatLanguageGuard, true)
		env.provider.script(chatAnswerText(languageTestUkrainian))
		env.deliver(env.mention(env.member("Alice"), "що таке темпе?"))
		if got := len(env.provider.calls()); got != 1 {
			t.Fatalf("provider calls = %d, want 1", got)
		}
	})
}

// TestChatLanguageTranscriptFilter proves that an English reply of the bot, written before the rule
// changed, is left out of the next request of a Ukrainian-language group while the members' lines stay.
func TestChatLanguageTranscriptFilter(t *testing.T) {
	env := newChatEnv(t)
	alice, bob := env.member("Alice"), env.member("Bob")
	// The old reply is stored while the guard is off, as it was before the deploy.
	env.provider.script(chatAnswerText(languageTestEnglish))
	env.deliver(env.mention(alice, "що таке темпе?"))
	chatSwap(t, &chatLanguageGuard, true)
	env.provider.script(chatAnswerText(languageTestUkrainian))
	env.deliver(env.mention(bob, "а соя?"))
	calls := env.provider.calls()
	if len(calls) != 2 {
		t.Fatalf("provider calls = %d, want 2", len(calls))
	}
	second := calls[1].User
	if strings.Contains(second, languageTestEnglish) {
		t.Errorf("the old English reply reached the next request:\n%s", second)
	}
	if !strings.Contains(second, "Alice: що таке темпе?") {
		t.Errorf("the member's earlier line was lost:\n%s", second)
	}
}

// TestChatQuoteSurvivesFilteredHistoryTurn proves that a reply to a bot turn the history readers leave out
// (an English reply in a Ukrainian group, or a leaked planning draft) still sends the replied-to message
// as the quote when it is safe to show, instead of dropping both the history line and the quote.
func TestChatQuoteSurvivesFilteredHistoryTurn(t *testing.T) {
	const quoteHeader = "[The message the speaker is replying to, for context]"
	t.Run("a foreign-script bot turn filtered from history is quoted", func(t *testing.T) {
		env := newChatEnv(t)
		alice, bob := env.member("Alice"), env.member("Bob")
		// The old reply is stored while the guard is off, as it was before the deploy.
		env.provider.script(chatAnswerText(languageTestEnglish))
		env.deliver(env.mention(alice, "що таке темпе?"))
		var replyID int64
		for _, entry := range chatReadHistoryEntries(context.Background(), env.rc, env.chatID) {
			if entry.Role == "b" {
				replyID = entry.MessageID
			}
		}
		if replyID == 0 {
			t.Fatal("the old reply was not stored in the transcript")
		}
		chatSwap(t, &chatLanguageGuard, true)
		env.mr.FastForward(time.Minute)
		env.provider.script(chatAnswerText(languageTestUkrainian))
		msg := env.mention(bob, "чому так?")
		msg.ReplyToMessage = &gotgbot.Message{MessageId: replyID, Date: msg.Date, Chat: msg.Chat, From: &env.bot.User, Text: languageTestEnglish}
		env.deliver(msg)

		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		second := calls[1].User
		if got := strings.Count(second, languageTestEnglish); got != 1 {
			t.Fatalf("the replied-to message appears %d times, want once (as the quote only):\n%s", got, second)
		}
		if !strings.Contains(second, quoteHeader+"\nXenobot-72: "+languageTestEnglish) {
			t.Fatalf("the replied-to message was dropped from the request:\n%s", second)
		}
	})
	t.Run("a leaked draft is neither history nor quote", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		const draft = "The user is asking about tempe. I should reply in Ukrainian and keep it short."
		const draftID = 7002
		err := chatRecordExchangeThread(env.rc, env.chatID, 0,
			chatHistoryEntry{Name: "Alice", Text: "що таке темпе?", MessageID: 7001},
			chatHistoryEntry{Text: draft, MessageID: draftID})
		if err != nil {
			t.Fatal(err)
		}
		env.provider.script(chatAnswerText(languageTestUkrainian))
		msg := env.mention(alice, "і що?")
		msg.ReplyToMessage = &gotgbot.Message{MessageId: draftID, Date: msg.Date, Chat: msg.Chat, From: &env.bot.User, Text: draft}
		env.deliver(msg)

		calls := env.provider.calls()
		if len(calls) != 1 {
			t.Fatalf("provider calls = %d, want 1", len(calls))
		}
		if strings.Contains(calls[0].User, "I should reply in Ukrainian") || strings.Contains(calls[0].User, quoteHeader) {
			t.Fatalf("a leaked planning draft reached the provider:\n%s", calls[0].User)
		}
	})
}
