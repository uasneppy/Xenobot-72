//go:build testtools

package modules

import (
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/admin"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// The bot appointed everyone it promoted, so Telegram would let any admin with the right to promote
// demote or retitle them through it.
func TestAdminChangesNeedTheTargetsRights(t *testing.T) {
	const promote, both = `"can_promote_members":true`, `"can_promote_members":true,"can_restrict_members":true`
	commands := map[string]struct {
		text, method string
		run          func(*helpers.CommandContext) error
	}{
		"demote": {"/demote %d", "promoteChatMember", adminModule.demote},
		"title":  {"/title %d Captain", "setChatAdministratorCustomTitle", adminModule.setTitle},
	}
	for name, tc := range map[string]struct {
		status, rights, target string
		want                   int
	}{
		"fewer rights":      {"administrator", promote, both, 0},
		"the same rights":   {"administrator", both, both, 1},
		"more rights":       {"administrator", both, promote, 1},
		"the creator":       {"creator", "", both, 1},
		"no admin any more": {"member", "", promote, 0},
	} {
		for command, cmd := range commands {
			t.Run(name+"/"+command, func(t *testing.T) {
				sender, target := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Sender"}, uniqueLinkOwnerID()
				chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Facility"}
				client := newChatMemberClient()
				client.set(chat.Id, sender.Id, tc.status, tc.rights)
				client.set(chat.Id, target, "administrator", tc.target)
				client.responses["getChatAdministrators"] = []byte(fmt.Sprintf(
					`[{"status":"administrator","user":{"id":%d,"is_bot":false,"first_name":"Target"},%s}]`, target, tc.target))
				bot := client.bot()
				c, err := helpers.BuildCommandContext(bot, newModuleMessageContext(bot, chat, sender, fmt.Sprintf(cmd.text, target)))
				if err != nil {
					t.Fatalf("BuildCommandContext: %v", err)
				}
				_ = cmd.run(c)
				if got := len(client.callsFor(cmd.method)); got != tc.want {
					t.Fatalf("%s calls = %d, want %d", cmd.method, got, tc.want)
				}
			})
		}
	}
}

// AnonAdmin mode lets any anonymous admin pass a right check; these commands ask who it is.
func TestAdminChangesAskAnonymousAdminsForProof(t *testing.T) {
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadAdmin(dispatcher)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Facility"}
	if err := admin.SetAnonAdminMode(chat.Id, true); err != nil {
		t.Fatalf("SetAnonAdminMode: %v", err)
	}
	for _, text := range []string{"/promote 42", "/demote 42", "/title 42 Captain"} {
		client := newModuleBotClient()
		msg := &gotgbot.Message{
			MessageId: 5, Date: 1, Chat: chat, SenderChat: &chat, Text: text,
			From: &gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"},
		}
		if err := dispatcher.ProcessUpdate(newModuleTestBot(client), &gotgbot.Update{UpdateId: 1, Message: msg}, nil); err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		if n := len(client.callsFor("promoteChatMember")) + len(client.callsFor("setChatAdministratorCustomTitle")); n != 0 {
			t.Errorf("%s changed an admin without a proof", text)
		}
		sent := client.callsFor("sendMessage")
		if len(sent) != 1 || sent[0].Params["reply_markup"] == nil {
			t.Errorf("%s: sent %v, want the one proof prompt", text, sent)
		}
	}
}
