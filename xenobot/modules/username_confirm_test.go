//go:build testtools

package modules

import (
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
)

// The stored holder of a username can be a previous one. A command that grants a role asks Telegram.
func TestRoleCommandsConfirmUsername(t *testing.T) {
	defer raidPosts.wait()
	const name = "handed_over_name"
	target := uniqueLinkOwnerID()
	if err := user.UpdateUser(target, name, "Previous holder"); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	for label, tc := range map[string]struct {
		live string
		fail bool
		want bool
	}{
		"still theirs":           {live: "Handed_Over_Name", want: true},
		"another name now":       {live: "somebody_else"},
		"no name now":            {},
		"Telegram did not reply": {fail: true},
	} {
		t.Run(label, func(t *testing.T) {
			defer raidPosts.wait()
			client := newChatMemberClient()
			id := fmt.Sprint(target)
			client.chats[id] = fmt.Sprintf(`{"id":%s,"type":"private","first_name":"P","username":%q}`, id, tc.live)
			if tc.fail {
				client.chats[id] = ""
			}
			chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Facility"}
			bot := client.bot()
			_ = approvalsModule.approveUser(bot, newModuleMessageContext(bot, chat, admin, "/approve @"+name))
			if got := approvals.IsUserApproved(chat.Id, target); got != tc.want {
				t.Fatalf("approved = %v, want %v", got, tc.want)
			}
		})
	}
}
