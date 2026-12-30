//go:build testtools

package modules

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// A service message of the bot (/id, /info, a moderation notice) can carry IDs and @usernames. It is no
// context for the provider: only a message of the conversation feature is.
const botServiceText = "User ID: 123456789, @secretuser was muted"

func botServiceMessage(chatID, id int64) *gotgbot.Message {
	return &gotgbot.Message{
		MessageId: id, Date: 1, Text: botServiceText,
		From: &gotgbot.User{Id: 999, IsBot: true, FirstName: "Xenobot-72"},
		Chat: gotgbot.Chat{Id: chatID, Type: "supergroup"},
	}
}

func wantNoServiceText(t *testing.T, calls []chatRequest) {
	t.Helper()
	for _, c := range calls {
		if strings.Contains(c.User, "secretuser") || strings.Contains(c.User, "123456789") {
			t.Errorf("the request quotes the bot's service message:\n%s", c.User)
		}
	}
}

func TestReferendumNeverQuotesBotServiceMessages(t *testing.T) {
	env := newChatPollEnv(t)
	chatSwap(t, &chatToyChatCooldown, 0)
	chatSwap(t, &chatToyUserCooldown, 0)
	alice := env.member("Alice")
	draft := `{"question":"Lunch?","options":["Tempe","Soup"]}`

	env.provider.script(chatAnswerText(draft))
	env.deliverMessage(env.referendumCmd(alice, 0, "lunch", botServiceMessage(env.chatID, 40)))
	calls := env.provider.calls()
	if len(calls) != 1 {
		t.Fatalf("provider calls = %d, want 1", len(calls))
	}
	wantNoServiceText(t, calls)

	// A line the conversation feature said is still quoted.
	if err := chatRememberOwn(env.rc, env.chatID, 41); err != nil {
		t.Fatal(err)
	}
	env.provider.script(chatAnswerText(draft))
	env.deliverMessage(env.referendumCmd(alice, 0, "lunch", botServiceMessage(env.chatID, 41)))
	calls = env.provider.calls()
	if len(calls) != 2 || !strings.Contains(calls[1].User, "secretuser") {
		t.Fatalf("calls = %d, want the bot's own conversation line quoted", len(calls))
	}
}

func TestInspectNeverQuotesBotServiceMessages(t *testing.T) {
	env := newChatInspectEnv(t)
	alice := env.member("Alice")
	env.provider.script(chatAnswerText(`{"emoji":"🔥","verdict":"Fine."}`))

	env.deliverMessage(env.inspectCmd(alice, 0, botServiceMessage(env.chatID, 40)))
	if calls := env.provider.calls(); len(calls) != 0 {
		wantNoServiceText(t, calls)
		t.Fatalf("provider calls = %d, want 0", len(calls))
	}
	sends := env.callsFor("sendMessage")
	if len(sends) != 1 || !strings.Contains(sends[0].Params["text"], "/inspect") {
		t.Fatalf("sends = %v, want the usage line", sends)
	}
}

func TestChatReactNeverQuotesBotServiceMessages(t *testing.T) {
	env := newChatReactEnv(t)
	alice := env.member("Alice")
	env.provider.script(chatAnswerText(`{"emoji":"🔥"}`))

	msg := env.message(alice, "well that is that")
	msg.ReplyToMessage = botServiceMessage(env.chatID, 40)
	msg.Quote = &gotgbot.TextQuote{Text: "@secretuser"}
	env.deliver(msg)
	calls := env.provider.calls()
	if len(calls) != 1 {
		t.Fatalf("provider calls = %d, want 1", len(calls))
	}
	wantNoServiceText(t, calls)
}

// Telegram may forbid polls in a group: the member who asked is told, not left with a "typing" that ends.
func TestReferendumSaysWhenThePollCannotBeSent(t *testing.T) {
	env := newChatPollEnv(t)
	env.bot = newWireTestBot(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendPoll") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: not enough rights to send polls"}`)
			return
		}
		env.handleTelegram(w, r)
	})
	env.bot.User = gotgbot.User{Id: 999, IsBot: true, FirstName: "Xenobot-72", Username: "xenobot72"}
	env.provider.script(chatAnswerText(`{"question":"Lunch?","options":["Tempe","Soup"]}`))

	env.deliverMessage(env.referendumCmd(env.member("Alice"), 0, "lunch", nil))

	sends := env.callsFor("sendMessage")
	want := chatCannedText(env.chatID, "referendum_malfunction")
	if len(sends) != 1 || unquoteWireParam(sends[0].Params["text"]) != want {
		t.Fatalf("sends = %v, want the malfunction line %q", sends, want)
	}
}
