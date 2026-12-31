//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestAISpamSendsTheMessageRepliedTo: a judged reply carries the text it answers as context, and no name
// or ID of its author; what was taken back, removed or cannot be checked is left out.
func TestAISpamSendsTheMessageRepliedTo(t *testing.T) {
	resetAISpamRuntime()
	withAISpamTestConfig(t, "typesafe-test-key", true, 0)
	_, client := withChatRedis(t)

	var (
		mu     sync.Mutex
		bodies []string
	)
	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading body: %v", err)
		}
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		_, _ = w.Write([]byte(aispamDecisionBody(0.1, "none")))
	})
	bot := newModuleTestBot(newModuleBotClient())
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadAISpam(dispatcher)

	const (
		repliedID = 5
		sentence  = "message.replied_to is the message this one replies to."
	)
	author := gotgbot.User{Id: 777_123_456, FirstName: "Scamauthor", Username: "scamauthorname"}
	newChat := func(t *testing.T) gotgbot.Chat {
		t.Helper()
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Reply Chat"}
		if err := aispam.SetAISpamEnabled(chat.Id, true); err != nil {
			t.Fatalf("SetAISpamEnabled() error = %v", err)
		}
		t.Cleanup(func() { db.DB.Where("chat_id = ?", chat.Id).Delete(&models.AISpamSettings{}) })
		return chat
	}
	replied := func(chat gotgbot.Chat, text string) *gotgbot.Message {
		return &gotgbot.Message{MessageId: repliedID, Date: 1, Chat: chat, From: &author, Text: text}
	}
	type sent struct {
		State struct {
			Message map[string]any `json:"message"`
		} `json:"state"`
		Questions map[string]aispamJevQuestion `json:"questions"`
	}
	// ask runs one reply of a fresh member and returns what the provider was sent.
	ask := func(t *testing.T, chat gotgbot.Chat, shape func(msg *gotgbot.Message)) sent {
		t.Helper()
		msg := gotgbot.Message{
			MessageId: 9, Date: 2, Chat: chat, Text: "yes it works, I tried",
			From: &gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Member"},
		}
		shape(&msg)
		mu.Lock()
		bodies = nil
		mu.Unlock()
		aispamProcessRawUpdate(t, dispatcher, bot, &gotgbot.Update{UpdateId: 9, Message: &msg})
		waitAISpamChecks()
		mu.Lock()
		defer mu.Unlock()
		if len(bodies) != 1 {
			t.Fatalf("provider requests = %d, want 1", len(bodies))
		}
		for _, private := range []string{author.FirstName, author.Username, "777123456"} {
			if strings.Contains(bodies[0], private) {
				t.Errorf("the request names the replied-to author: %q", private)
			}
		}
		var body sent
		if err := json.Unmarshal([]byte(bodies[0]), &body); err != nil {
			t.Fatalf("decoding the request: %v", err)
		}
		return body
	}
	carried := func(t *testing.T, body sent, want string) {
		t.Helper()
		got, present := body.State.Message["replied_to"]
		asked := strings.Contains(body.Questions["decision"].Instructions, sentence)
		if want == "" {
			if present || asked {
				t.Errorf("replied_to = %v, sentence asked = %v, want neither", got, asked)
			}
			return
		}
		if got != want || !asked {
			t.Errorf("replied_to = %v, sentence asked = %v, want %q", got, asked, want)
		}
	}
	plainReply := func(chat gotgbot.Chat, text string) func(*gotgbot.Message) {
		return func(msg *gotgbot.Message) { msg.ReplyToMessage = replied(chat, text) }
	}

	t.Run("text", func(t *testing.T) {
		chat := newChat(t)
		carried(t, ask(t, chat, plainReply(chat, "Earn 500 a day, ask me how")), "Earn 500 a day, ask me how")
	})
	t.Run("caption", func(t *testing.T) {
		chat := newChat(t)
		carried(t, ask(t, chat, func(msg *gotgbot.Message) {
			msg.ReplyToMessage = replied(chat, "")
			msg.ReplyToMessage.Caption = "Free coins here"
		}), "Free coins here")
	})
	t.Run("cut", func(t *testing.T) {
		chat := newChat(t)
		body := ask(t, chat, plainReply(chat, strings.Repeat("я", 900)))
		got, _ := body.State.Message["replied_to"].(string)
		if n := len([]rune(got)); n < 400 || n > 500 {
			t.Errorf("replied_to = %d runes, want at most 500", n)
		}
	})
	for name, shape := range map[string]func(chat gotgbot.Chat, msg *gotgbot.Message){
		"no reply": func(gotgbot.Chat, *gotgbot.Message) {},
		"no text":  func(chat gotgbot.Chat, msg *gotgbot.Message) { msg.ReplyToMessage = replied(chat, "  ") },
		"external reply": func(chat gotgbot.Chat, msg *gotgbot.Message) {
			msg.ReplyToMessage, msg.ExternalReply = replied(chat, "Earn now"), externalChannelReply("Elsewhere")
		},
		"another chat": func(chat gotgbot.Chat, msg *gotgbot.Message) {
			other := chat
			other.Id--
			msg.ReplyToMessage = replied(other, "Earn now")
		},
		"this bot's own message": func(chat gotgbot.Chat, msg *gotgbot.Message) {
			msg.ReplyToMessage = replied(chat, "Welcome, Scamauthor!")
			msg.ReplyToMessage.From = &bot.User
		},
		"topic root": func(chat gotgbot.Chat, msg *gotgbot.Message) {
			msg.ReplyToMessage = replied(chat, "Earn now")
			msg.IsTopicMessage, msg.MessageThreadId = true, repliedID
		},
	} {
		t.Run(name, func(t *testing.T) {
			chat := newChat(t)
			carried(t, ask(t, chat, func(msg *gotgbot.Message) { shape(chat, msg) }), "")
		})
	}
	for name, mark := range map[string]func(chatID int64){
		"forgotten with aiforget": func(chatID int64) {
			if err := chatMarkAIForgotten(context.Background(), client, chatID, repliedID); err != nil {
				t.Fatal(err)
			}
		},
		"removed by moderation": func(chatID int64) { chatMarkModerated(chatID, repliedID) },
		"author ran forgetme":   func(chatID int64) { chatMarkForgotten(context.Background(), chatID, author.Id, 1) },
	} {
		t.Run(name, func(t *testing.T) {
			chat := newChat(t)
			mark(chat.Id)
			carried(t, ask(t, chat, plainReply(chat, "Earn now")), "")
		})
	}
	for name, unreadable := range map[string]*redis.Client{
		"no redis":   nil,
		"redis down": redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1}),
	} {
		t.Run(name, func(t *testing.T) {
			chat := newChat(t)
			chatSwap(t, &chatRedisClient, func() *redis.Client { return unreadable })
			carried(t, ask(t, chat, plainReply(chat, "Earn now")), "")
		})
	}
}
