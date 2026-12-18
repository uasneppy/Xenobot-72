//go:build testtools

package modules

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
)

// TestPurgeRangeRefusedInForum proves a range purge never reaches another forum topic (review B8).
// Message IDs are numbered across the whole group, so /purge, /purgefrom and /purgeto in a group
// with topics delete nothing and mark nothing: they answer with one refusal, sent into the topic
// the command came from. /del still deletes the one replied message, and a group without topics
// purges as before.
func TestPurgeRangeRefusedInForum(t *testing.T) {
	withRealLocales(t)
	admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	// forumTopicContext sends the command as message 400 in topic 70, as a reply to message 390.
	const topicID, commandID, replyID = 70, 400, 390

	newForum := func(t *testing.T) gotgbot.Chat {
		t.Helper()
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Forum", IsForum: true}
		t.Cleanup(func() { delMsgs.Delete(purgeMark(chat.Id, admin.Id)) })
		return chat
	}
	// refusal checks the one message a refused command sends and returns its parameters.
	refusal := func(t *testing.T, client *moduleBotClient, command string) map[string]any {
		t.Helper()
		if calls := client.callsFor("deleteMessage"); len(calls) != 0 {
			t.Fatalf("%s in a group with topics made %d deleteMessage calls, want none", command, len(calls))
		}
		sends := client.callsFor("sendMessage")
		if len(sends) != 1 {
			t.Fatalf("%s in a group with topics sent %d messages, want one refusal", command, len(sends))
		}
		params := sends[0].Params
		if text := fmt.Sprint(params["text"]); !strings.Contains(text, "/del") || strings.Contains(text, "purges_forum_refused") {
			t.Fatalf("%s refusal text = %q, want the forum refusal that points to /del", command, text)
		}
		if got := fmt.Sprint(params["parse_mode"]); got != "HTML" {
			t.Fatalf("%s refusal parse_mode = %q, want HTML", command, got)
		}
		return params
	}

	type handler func(*gotgbot.Bot, *ext.Context) error
	ranged := []struct {
		name string
		text string
		run  handler
	}{
		{name: "purge", text: "/purge", run: purgesModule.purge},
		{name: "purgefrom", text: "/purgefrom", run: purgesModule.purgeFrom},
		{name: "purgeto", text: "/purgeto", run: purgesModule.purgeTo},
	}
	for _, tc := range ranged {
		t.Run(tc.name+" in a topic", func(t *testing.T) {
			chat := newForum(t)
			client := newModuleBotClient()
			bot := newModuleTestBot(client)
			if tc.name == "purgeto" {
				// A mark is waiting, so only the refusal keeps /purgeto from deleting 380 to 390.
				delMsgs.Store(purgeMark(chat.Id, admin.Id), delMsgEntry{userID: admin.Id, timestamp: time.Now(), msgID: 380})
			}
			if err := tc.run(bot, forumTopicContext(bot, chat, admin, tc.text, true)); err != ext.EndGroups {
				t.Fatalf("%s error = %v, want EndGroups", tc.text, err)
			}
			params := refusal(t, client, tc.text)
			if got := staffParamInt(params, "message_thread_id"); got != topicID {
				t.Fatalf("%s refusal message_thread_id = %d, want the command's topic %d", tc.text, got, topicID)
			}
			if tc.name == "purgefrom" && purgeMarkedInChat(chat.Id) {
				t.Fatalf("%s set a purge mark in a group with topics", tc.text)
			}
		})
		t.Run(tc.name+" in General", func(t *testing.T) {
			chat := newForum(t)
			client := newModuleBotClient()
			bot := newModuleTestBot(client)
			if tc.name == "purgeto" {
				delMsgs.Store(purgeMark(chat.Id, admin.Id), delMsgEntry{userID: admin.Id, timestamp: time.Now(), msgID: 380})
			}
			if err := tc.run(bot, newPurgeReplyContext(bot, chat, admin, tc.text, commandID, replyID)); err != ext.EndGroups {
				t.Fatalf("%s error = %v, want EndGroups", tc.text, err)
			}
			params := refusal(t, client, tc.text)
			if got := staffParamInt(params, "message_thread_id"); got != 0 {
				t.Fatalf("%s refusal in General message_thread_id = %d, want none", tc.text, got)
			}
			if tc.name == "purgefrom" && purgeMarkedInChat(chat.Id) {
				t.Fatalf("%s set a purge mark in a group with topics", tc.text)
			}
		})
	}

	t.Run("del in a topic deletes only the replied message and the command", func(t *testing.T) {
		chat := newForum(t)
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		if err := purgesModule.delCmd(bot, forumTopicContext(bot, chat, admin, "/del", true)); err != ext.EndGroups {
			t.Fatalf("/del error = %v, want EndGroups", err)
		}
		deleted := map[int64]bool{}
		for _, call := range client.callsFor("deleteMessage") {
			deleted[staffParamInt(call.Params, "message_id")] = true
		}
		if len(deleted) != 2 || !deleted[replyID] || !deleted[commandID] {
			t.Fatalf("/del in a topic deleted %v, want only the replied message %d and the command %d", deleted, replyID, commandID)
		}
		if sends := client.callsFor("sendMessage"); len(sends) != 0 {
			t.Fatalf("/del in a topic sent %d messages, want none", len(sends))
		}
	})

	t.Run("purge in a group without topics still deletes the range", func(t *testing.T) {
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Plain Group"}
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		if err := purgesModule.purge(bot, newPurgeReplyContext(bot, chat, admin, "/purge", 105, 101)); err != ext.EndGroups {
			t.Fatalf("/purge error = %v, want EndGroups", err)
		}
		deleted := map[int64]bool{}
		for _, call := range client.callsFor("deleteMessage") {
			deleted[staffParamInt(call.Params, "message_id")] = true
		}
		for id := int64(101); id <= 105; id++ {
			if !deleted[id] {
				t.Fatalf("/purge in a group without topics deleted %v, want messages 101 to 105", deleted)
			}
		}
		sends := client.callsFor("sendMessage")
		if len(sends) != 1 {
			t.Fatalf("/purge in a group without topics sent %d messages, want the one done notice", len(sends))
		}
		if got := staffParamInt(sends[0].Params, "message_thread_id"); got != 0 {
			t.Fatalf("done notice message_thread_id = %d, want none in a group without topics", got)
		}
	})
}
