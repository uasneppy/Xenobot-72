package modules

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/notes"
	"github.com/uasneppy/Xenobot-72/xenobot/db/rules"
)

// topicMessageContext is a command sent inside a forum topic that replies to nothing:
// Telegram sets reply_to_message to the topic's forum_topic_created root.
func topicMessageContext(bot *gotgbot.Bot, chat gotgbot.Chat, text string) *ext.Context {
	ctx := newModuleMessageContext(bot, chat, gotgbot.User{Id: 777000, FirstName: "Telegram"}, text)
	ctx.EffectiveMessage.IsTopicMessage = true
	ctx.EffectiveMessage.MessageThreadId = 70
	ctx.EffectiveMessage.ReplyToMessage = &gotgbot.Message{
		MessageId:         70,
		Date:              1,
		Chat:              chat,
		ForumTopicCreated: &gotgbot.ForumTopicCreated{Name: "topic"},
	}
	return ctx
}

func replyParamsTarget(t *testing.T, call moduleBotCall) string {
	t.Helper()
	raw, err := json.Marshal(call.Params["reply_parameters"])
	if err != nil {
		t.Fatalf("marshal reply_parameters: %v", err)
	}
	return string(raw)
}

// TestCommandsIgnoreForumTopicRoot proves /get, /rules, /tell and /stickerid never take a
// forum topic's root service message for the message the command replied to (MMZ-05).
func TestCommandsIgnoreForumTopicRoot(t *testing.T) {
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Forum", IsForum: true}

	t.Run("get", func(t *testing.T) {
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		if err := notes.AddNote(chat.Id, "hello", "be kind", "", nil, db.TEXT, false, false, false, false, false, false); err != nil {
			t.Fatalf("AddNote: %v", err)
		}
		t.Cleanup(func() { _ = notes.RemoveAllNotes(chat.Id) })
		if err := notesModule.getNotes(bot, topicMessageContext(bot, chat, "/get hello")); err != ext.EndGroups {
			t.Fatalf("getNotes() error = %v, want EndGroups", err)
		}
		sends := client.callsFor("sendMessage")
		if len(sends) != 1 {
			t.Fatalf("sendMessage calls = %d, want the note", len(sends))
		}
		if got := replyParamsTarget(t, sends[0]); !strings.Contains(got, `"message_id":101`) {
			t.Fatalf("note reply_parameters = %s, want a reply to the command (101), not the topic root", got)
		}
	})

	t.Run("rules", func(t *testing.T) {
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		if err := rules.SetChatRules(chat.Id, "be kind"); err != nil {
			t.Fatalf("SetChatRules: %v", err)
		}
		t.Cleanup(func() { _ = rules.SetChatRules(chat.Id, "") })
		if err := rulesModule.sendRules(bot, topicMessageContext(bot, chat, "/rules")); err != ext.EndGroups {
			t.Fatalf("sendRules() error = %v, want EndGroups", err)
		}
		sends := client.callsFor("sendMessage")
		if len(sends) != 1 {
			t.Fatalf("sendMessage calls = %d, want the rules", len(sends))
		}
		if got := replyParamsTarget(t, sends[0]); !strings.Contains(got, `"message_id":101`) {
			t.Fatalf("rules reply_parameters = %s, want a reply to the command (101), not the topic root", got)
		}
	})

	t.Run("tell", func(t *testing.T) {
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		if err := miscModule.echomsg(bot, topicMessageContext(bot, chat, "/tell hello")); err != ext.EndGroups {
			t.Fatalf("echomsg() error = %v, want EndGroups", err)
		}
		if calls := client.callsFor("deleteMessage"); len(calls) != 0 {
			t.Fatalf("deleteMessage calls = %d, want the command kept (it replied to nobody)", len(calls))
		}
		for _, call := range client.callsFor("sendMessage") {
			if text, _ := call.Params["text"].(string); text == "hello" {
				t.Fatalf("/tell posted the admin's text as a reply to the topic root: %v", call.Params)
			}
		}
	})

	t.Run("stickerid", func(t *testing.T) {
		withRealLocales(t)
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		ctx := topicMessageContext(bot, chat, "/stickerid")
		ctx.EffectiveMessage.ReplyToMessage.Sticker = &gotgbot.Sticker{FileId: "root-sticker", FileUniqueId: "u"}
		if err := miscModule.stickerID(bot, ctx); err != ext.EndGroups {
			t.Fatalf("stickerID() error = %v, want EndGroups", err)
		}
		for _, call := range client.callsFor("sendMessage") {
			if text, _ := call.Params["text"].(string); strings.Contains(text, "root-sticker") {
				t.Fatalf("/stickerid read the topic root: %q", text)
			}
		}
	})
}
