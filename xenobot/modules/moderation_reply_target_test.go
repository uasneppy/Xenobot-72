package modules

import (
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/warns"
)

// TestDeleteCommandsRefuseMismatchedReply holds M1: /dban, /dmute and /dwarn
// with an explicit target that is not the sender of the replied message delete
// nothing and punish nobody; they answer one refusal.
func TestDeleteCommandsRefuseMismatchedReply(t *testing.T) {
	withRealLocales(t)
	cases := []struct {
		name string
		cmd  string
		run  func(*gotgbot.Bot, *ext.Context) error
	}{
		{name: "dban", cmd: "/dban", run: bansModule.dBan},
		{name: "dmute", cmd: "/dmute", run: mutesModule.dMute},
		{name: "dwarn", cmd: "/dwarn", run: warnsModule.dWarnUser},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := newModuleBotClient()
			bot := newModuleTestBot(client)
			chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Reply Chat"}
			admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}
			author := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Author"}
			other := uniqueLinkOwnerID()

			ctx := newBanReplyContext(bot, chat, admin, author, fmt.Sprintf("%s %d spam", tc.cmd, other))
			if err := tc.run(bot, ctx); err != ext.EndGroups {
				t.Fatalf("%s error = %v, want EndGroups", tc.name, err)
			}
			for _, method := range []string{"deleteMessage", "banChatMember", "restrictChatMember"} {
				if calls := client.callsFor(method); len(calls) != 0 {
					t.Fatalf("%s calls = %d, want none", method, len(calls))
				}
			}
			if n, _ := warns.GetWarns(other, chat.Id); n != 0 {
				t.Fatalf("warns of the explicit target = %d, want 0", n)
			}
			if n, _ := warns.GetWarns(author.Id, chat.Id); n != 0 {
				t.Fatalf("warns of the reply's author = %d, want 0", n)
			}
			sent := client.callsFor("sendMessage")
			if len(sent) != 1 || fmt.Sprint(sent[0].Params["text"]) == "" {
				t.Fatalf("sendMessage calls = %v, want one refusal", sent)
			}
		})
	}
}

// TestBanChannelActsOnExtractedChannel holds M2: /ban and /unban with a channel
// ID replying to another channel's post act on the channel named, never on the
// reply's sender.
func TestBanChannelActsOnExtractedChannel(t *testing.T) {
	named := int64(-1001000000000) - uniqueLinkOwnerID()%1000000
	replied := named - 1
	for _, tc := range []struct {
		name, cmd, method string
		run               func(*gotgbot.Bot, *ext.Context) error
	}{
		{name: "ban", cmd: "/ban", method: "banChatSenderChat", run: bansModule.ban},
		{name: "unban", cmd: "/unban", method: "unbanChatSenderChat", run: bansModule.unban},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newModuleBotClient()
			bot := newModuleTestBot(client)
			chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Ban Chat"}
			admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}
			ctx := newModuleMessageContext(bot, chat, admin, fmt.Sprintf("%s %d", tc.cmd, named))
			ctx.EffectiveMessage.ReplyToMessage = &gotgbot.Message{
				MessageId:  304,
				Date:       1,
				Chat:       chat,
				SenderChat: &gotgbot.Chat{Id: replied, Type: "channel", Title: "Other Channel"},
				Text:       "channel post",
			}
			if err := tc.run(bot, ctx); err != ext.EndGroups {
				t.Fatalf("%s error = %v, want EndGroups", tc.name, err)
			}
			calls := client.callsFor(tc.method)
			if len(calls) != 1 {
				t.Fatalf("%s calls = %d, want 1", tc.method, len(calls))
			}
			if got := fmt.Sprint(calls[0].Params["sender_chat_id"]); got != fmt.Sprint(named) {
				t.Fatalf("%s sender_chat_id = %s, want the named channel %d", tc.method, got, named)
			}
		})
	}
}

// TestDeleteCommandsPunishBeforeBestEffortDelete holds review B31: /dban, /dkick and /dmute
// punish first and then delete the replied message on a best-effort basis. A message
// Telegram will no longer delete (older than 48 hours, already removed) still ends in the
// punishment and its reply.
func TestDeleteCommandsPunishBeforeBestEffortDelete(t *testing.T) {
	cases := []struct {
		name   string
		text   string
		method string
		run    func(*gotgbot.Bot, *ext.Context) error
	}{
		{name: "dban", text: "/dban bad post", method: "banChatMember", run: bansModule.dBan},
		{name: "dkick", text: "/dkick cleanup", method: "unbanChatMember", run: bansModule.dkick},
		{name: "dmute", text: "/dmute cleanup", method: "restrictChatMember", run: mutesModule.dMute},
	}
	for _, tc := range cases {
		for _, deleteFails := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s delete fails %t", tc.name, deleteFails), func(t *testing.T) {
				client := newModuleBotClient()
				if deleteFails {
					client.errors["deleteMessage"] = &gotgbot.TelegramError{
						Method: "deleteMessage", Code: 400, Description: "Bad Request: message can't be deleted",
					}
				}
				bot := newModuleTestBot(client)
				chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Reply Chat"}
				admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}
				target := gotgbot.User{Id: 42, FirstName: "Member"}

				ctx := newBanReplyContext(bot, chat, admin, target, tc.text)
				if err := tc.run(bot, ctx); err != ext.EndGroups {
					t.Fatalf("%s error = %v, want EndGroups", tc.text, err)
				}

				if calls := client.callsFor(tc.method); len(calls) != 1 {
					t.Fatalf("%s calls = %d, want the punishment", tc.method, len(calls))
				}
				deletes := client.callsFor("deleteMessage")
				if len(deletes) != 1 || fmt.Sprint(deletes[0].Params["message_id"]) != "303" {
					t.Fatalf("deleteMessage calls = %v, want one for the replied message 303", deletes)
				}
				if calls := client.callsFor("sendMessage"); len(calls) != 1 {
					t.Fatalf("sendMessage calls = %d, want the punishment's reply", len(calls))
				}

				punishedAt, deletedAt := -1, -1
				client.mu.Lock()
				for i, call := range client.calls {
					switch call.Method {
					case tc.method:
						punishedAt = i
					case "deleteMessage":
						deletedAt = i
					}
				}
				client.mu.Unlock()
				if punishedAt > deletedAt {
					t.Fatalf("%s was call %d and deleteMessage call %d, want the punishment first", tc.method, punishedAt, deletedAt)
				}
			})
		}
	}
}
