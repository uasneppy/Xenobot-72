//go:build testtools

package modules

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/channels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/devs"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
)

// /info with an ID names nobody the sender could not already see: the records come from every group.
func TestInfoScope(t *testing.T) {
	withRealLocales(t)
	target, asker := uniqueLinkOwnerID(), gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Asker"}
	for id, name := range map[int64]string{target: "Hidden Person", asker.Id: "Hidden Asker"} {
		if err := user.UpdateUser(id, "", name); err != nil {
			t.Fatalf("UpdateUser: %v", err)
		}
	}
	private := gotgbot.Chat{Id: asker.Id, Type: "private"}
	group := func() gotgbot.Chat {
		return gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Facility"}
	}
	privateChannel, publicChannel := uniqueModuleChatID(), uniqueModuleChatID()
	if err := channels.UpdateChannel(privateChannel, "Hidden Channel", ""); err != nil {
		t.Fatalf("UpdateChannel: %v", err)
	}
	if err := channels.UpdateChannel(publicChannel, "Hidden No More", fmt.Sprintf("public%d", target)); err != nil {
		t.Fatalf("UpdateChannel: %v", err)
	}
	recorded := group()
	if err := chats.UpdateChat(recorded.Id, recorded.Title, target); err != nil {
		t.Fatalf("UpdateChat: %v", err)
	}
	info := func(t *testing.T, chat gotgbot.Chat, id int64, member string) string {
		t.Helper()
		client := newChatMemberClient()
		client.set(chat.Id, target, member, "")
		if err := miscModule.info(client.bot(), newModuleMessageContext(client.bot(), chat, asker, fmt.Sprintf("/info %d", id))); err != ext.EndGroups {
			t.Fatalf("info: %v", err)
		}
		calls := client.callsFor("sendMessage")
		if len(calls) != 1 {
			t.Fatalf("replies = %d, want 1", len(calls))
		}
		return fmt.Sprint(calls[0].Params["text"])
	}

	for name, tc := range map[string]struct {
		chat   gotgbot.Chat
		id     int64
		member string
		shown  bool
	}{
		"somebody of another group, in private":  {private, target, "left", false},
		"somebody of another group, in a group":  {group(), target, "left", false},
		"somebody recorded in this group":        {recorded, target, "left", true},
		"a member who never wrote here":          {group(), target, "member", true},
		"the sender":                             {private, asker.Id, "left", true},
		"a private channel":                      {private, privateChannel, "left", false},
		"a channel with a public username":       {private, publicChannel, "left", true},
		"a private channel, asked about in chat": {group(), privateChannel, "left", false},
	} {
		t.Run(name, func(t *testing.T) {
			if text := info(t, tc.chat, tc.id, tc.member); strings.Contains(text, "Hidden") != tc.shown {
				t.Fatalf("shown = %v, want %v: %q", !tc.shown, tc.shown, text)
			}
		})
	}

	if err := devs.AddSudo(asker.Id); err != nil {
		t.Fatalf("AddSudo: %v", err)
	}
	t.Cleanup(func() { _ = devs.RemSudo(asker.Id) })
	if text := info(t, private, target, "left"); !strings.Contains(text, "Hidden Person") {
		t.Fatalf("the team cannot look a user up: %q", text)
	}
}
