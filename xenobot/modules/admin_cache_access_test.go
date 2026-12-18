package modules

import (
	"encoding/json"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// TestAdminCacheAllowsOnlyAdministrators is the regression test of review B26: /admincache reloads the
// admin list only for an administrator, the creator or an anonymous admin. Before, it refused only the
// status "member", so a restricted member, a kicked user or somebody who is not in the group (a comment in
// a discussion group) forced a reload and a reply each time.
func TestAdminCacheAllowsOnlyAdministrators(t *testing.T) {
	memberStatus := func(status string) json.RawMessage {
		switch status {
		case "restricted":
			return json.RawMessage(`{"status":"restricted","user":{"id":42,"is_bot":false,"first_name":"Member"},"is_member":true,"can_send_messages":false,"until_date":0}`)
		case "administrator":
			return json.RawMessage(`{"status":"administrator","user":{"id":50,"is_bot":false,"first_name":"Helper"},"can_delete_messages":true}`)
		default:
			return json.RawMessage(`{"status":"left","user":{"id":1087968824,"is_bot":true,"first_name":"Group"}}`)
		}
	}

	for _, tc := range []struct {
		name      string
		from      gotgbot.User
		status    string
		anonymous bool
		reloads   bool
	}{
		{name: "restricted member", from: gotgbot.User{Id: 42, FirstName: "Member"}, status: "restricted"},
		{name: "user who left", from: gotgbot.User{Id: 13, FirstName: "Left User"}},
		{name: "kicked user", from: gotgbot.User{Id: 14, FirstName: "Kicked User"}},
		{name: "administrator", from: gotgbot.User{Id: 50, FirstName: "Helper"}, status: "administrator", reloads: true},
		{name: "creator", from: gotgbot.User{Id: 777000, FirstName: "Telegram"}, reloads: true},
		{name: "anonymous admin", from: gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group"}, status: "left", anonymous: true, reloads: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newModuleBotClient()
			if tc.status != "" {
				client.responses["getChatMember"] = memberStatus(tc.status)
			}
			bot := newModuleTestBot(client)
			chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Admin Chat"}
			t.Cleanup(func() { cache.InvalidateAdminCache(chat.Id) })

			ctx := newModuleMessageContext(bot, chat, tc.from, "/admincache")
			if tc.anonymous {
				// An anonymous admin posts as the group itself.
				msg := *ctx.EffectiveMessage
				msg.SenderChat = &chat
				ctx = ext.NewContext(bot, &gotgbot.Update{UpdateId: 1, Message: &msg}, nil)
			}
			cmdCtx, err := helpers.BuildCommandContext(bot, ctx)
			if err != nil {
				t.Fatalf("BuildCommandContext failed: %v", err)
			}
			if err := adminModule.adminCache(cmdCtx); err != ext.EndGroups {
				t.Fatalf("adminCache() error = %v, want EndGroups", err)
			}

			reloads := len(client.callsFor("getChatAdministrators"))
			if tc.reloads && reloads == 0 {
				t.Errorf("getChatAdministrators calls = 0, want the admin list reloaded")
			}
			if !tc.reloads && reloads != 0 {
				t.Errorf("getChatAdministrators calls = %d, want no reload for a sender who is not an admin", reloads)
			}
			if replies := len(client.callsFor("sendMessage")); replies != 1 {
				t.Errorf("sendMessage calls = %d, want one reply", replies)
			}
		})
	}
}
