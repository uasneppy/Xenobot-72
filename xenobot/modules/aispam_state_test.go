//go:build testtools

package modules

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
)

// TestAISpamMessageState reads what the model is told of a message: both ends of a long text, whether
// its letters are disguised, and a reply only when the member replied to somebody.
func TestAISpamMessageState(t *testing.T) {
	defer raidPosts.wait()
	e := newCorrectEnv(t)
	var body atomic.Value
	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body.Store(raw)
		_, _ = fmt.Fprint(w, aispamDecisionBody(0.1, "none"))
	})
	ask := func(t *testing.T, msg gotgbot.Message) map[string]any {
		t.Helper()
		body.Store([]byte(nil))
		e.post(t, msg, false)
		var sent struct {
			State struct {
				Message map[string]any `json:"message"`
			} `json:"state"`
		}
		if err := json.Unmarshal(body.Load().([]byte), &sent); err != nil {
			t.Fatalf("the request: %v", err)
		}
		return sent.State.Message
	}

	const ad = " and now buy cheap coins"
	text, _ := ask(t, gotgbot.Message{Text: "start " + strings.Repeat("слово ", 900) + ad})["text"].(string)
	if n := len([]rune(text)); !strings.HasPrefix(text, "start слово") || !strings.HasSuffix(text, ad) || n < 4096 || n > 4200 {
		t.Errorf("a long text: %d characters, start %.30q, end %q", n, text, text[max(len(text)-30, 0):])
	}

	topic := gotgbot.Message{MessageId: 50, Chat: e.chat, From: &e.admin, ForumTopicCreated: &gotgbot.ForumTopicCreated{Name: "Ads"}}
	question := gotgbot.Message{MessageId: 51, Chat: e.chat, From: &e.admin, Text: "anyone?"}
	for name, tc := range map[string]struct {
		msg       gotgbot.Message
		reply     bool
		disguised bool
	}{
		"a message in a topic": {msg: gotgbot.Message{Text: "hello in the topic", IsTopicMessage: true, MessageThreadId: 50, ReplyToMessage: &topic}},
		"a reply in a topic":   {msg: gotgbot.Message{Text: "yes, here", IsTopicMessage: true, MessageThreadId: 50, ReplyToMessage: &question}, reply: true},
		"plain Cyrillic":       {msg: gotgbot.Message{Text: "привіт усім, як справи"}},
		"a Hindi joiner":       {msg: gotgbot.Message{Text: "प्रत्\u200dयेक सदस्य"}},
		"look-alike letters":   {msg: gotgbot.Message{Text: "еаsy mоney for everyone"}, disguised: true}, // Cyrillic е, а, о
		"in a hidden link":     {msg: gotgbot.Message{Text: "look", Entities: []gotgbot.MessageEntity{{Type: "text_link", Length: 4, Url: "https://pаypal.example"}}}, disguised: true},
	} {
		sent := ask(t, tc.msg)
		if sent["is_reply"] != tc.reply {
			t.Errorf("%s: is_reply = %v, want %v", name, sent["is_reply"], tc.reply)
		}
		if got, there := sent["has_disguised_letters"]; there != tc.disguised || there && got != true {
			t.Errorf("%s: has_disguised_letters = %v (%v), want %v", name, got, there, tc.disguised)
		}
	}
}

// TestAISpamMirrorFitsOneMessage: the copy for the operator holds the start of a long text and of a long
// quote, and stays one Telegram message.
func TestAISpamMirrorFitsOneMessage(t *testing.T) {
	e := newCorrectEnv(t)
	config.AppConfig.MessageDump = uniqueModuleChatID() // put back by the environment's config helper
	e.post(t, gotgbot.Message{
		Text: "start " + strings.Repeat("o", 4000), ExternalReply: externalChannelReply("Coins"),
		Quote: &gotgbot.TextQuote{Text: strings.Repeat("q", 4000)},
	}, false)
	mirrors := e.callsTo("sendMessage", config.AppConfig.MessageDump)
	if len(mirrors) != 1 {
		t.Fatalf("mirrors = %d, want 1", len(mirrors))
	}
	text := fmt.Sprint(mirrors[0].Params["text"])
	if n := utf16Units(text); n > modLogMaxUnits || !strings.Contains(text, "\nstart ooo") || !strings.Contains(text, "qqq") {
		t.Errorf("the copy is %d units", n)
	}
}

// TestAISpamMirrorsOnlyWhatItDeleted: the texts say that the operator gets each message deleted on the AI's
// verdict, so one that Telegram left in the group is not copied.
func TestAISpamMirrorsOnlyWhatItDeleted(t *testing.T) {
	e := newRightEnv(t)
	config.AppConfig.MessageDump = uniqueModuleChatID() // put back by the environment's config helper
	copies := func() int { return len(e.callsTo("sendMessage", config.AppConfig.MessageDump)) }
	e.write(t, "easy money for all, write me")
	if got := copies(); got != 1 {
		t.Fatalf("copies = %d after a deletion, want 1", got)
	}
	e.botMay(false)
	e.write(t, "easy money for all, write me")
	if got := copies(); got != 1 {
		t.Errorf("copies = %d, want none of the message that stayed", got-1)
	}
}
