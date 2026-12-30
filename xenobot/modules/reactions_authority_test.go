package modules

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/reactions"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// TestReactionCommandsRefuseRestrictedMember proves /addreaction, /removereaction and
// /resetreactions refuse a restricted member who is not an administrator, even when the
// restriction still lets them change the group's info (gotgbot merges that member
// permission into the same field an administrator's right uses, MMZ-02, UTL-01).
func TestReactionCommandsRefuseRestrictedMember(t *testing.T) {
	defer raidPosts.wait()
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Reaction Chat"}
	member := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Restricted"}
	client.responses["getChatMember"] = json.RawMessage(fmt.Sprintf(
		`{"status":"restricted","user":{"id":%d,"is_bot":false,"first_name":"Restricted"},"is_member":true,"can_send_messages":true,"can_change_info":true,"can_invite_users":true,"can_pin_messages":true}`,
		member.Id,
	))
	t.Cleanup(func() {
		_ = reactions.ResetReactions(chat.Id)
		cache.InvalidateAdminCache(chat.Id)
	})
	if err := reactions.AddReaction(chat.Id, "hello", "👍"); err != nil {
		t.Fatalf("seed reaction: %v", err)
	}

	for _, tt := range []struct {
		name string
		text string
		run  func(*gotgbot.Bot, *ext.Context) error
	}{
		{name: "add", text: "/addreaction spam 🔥", run: reactionsModule.addReaction},
		{name: "remove", text: "/removereaction hello", run: reactionsModule.removeReaction},
		{name: "reset", text: "/resetreactions", run: reactionsModule.resetReactions},
	} {
		t.Run(tt.name, func(t *testing.T) {
			defer raidPosts.wait()
			ctx := newModuleMessageContext(bot, chat, member, tt.text)
			if err := tt.run(bot, ctx); err != ext.EndGroups {
				t.Fatalf("%s error = %v, want EndGroups", tt.name, err)
			}
			got := reactions.GetReactions(chat.Id)
			if len(got) != 1 || got["hello"] != "👍" {
				t.Fatalf("reactions after a restricted member's %s = %v, want only hello 👍", tt.name, got)
			}
		})
	}
}
