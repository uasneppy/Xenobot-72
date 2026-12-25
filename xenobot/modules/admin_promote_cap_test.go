//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/devs"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// promoterClient answers getChatMember for one user with a set record.
type promoterClient struct {
	*moduleBotClient
	userID int64
	record string
}

func (c promoterClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method == "getChatMember" && fmt.Sprint(params["user_id"]) == fmt.Sprint(c.userID) {
		return json.RawMessage(c.record), nil
	}
	return c.moduleBotClient.RequestWithContext(ctx, token, method, params, opts)
}

// TestPromoteGrantsOnlyWhatThePromoterHolds: being on the bot's team gives no extra right to hand out;
// only the chat's creator hands out rights their own record does not list.
func TestPromoteGrantsOnlyWhatThePromoterHolds(t *testing.T) {
	const teamID = int64(770055)
	if err := devs.AddDev(teamID); err != nil {
		t.Fatalf("AddDev: %v", err)
	}
	t.Cleanup(func() { _ = devs.RemDev(teamID) })

	for _, tc := range []struct {
		name, status string
		wantAll      bool
	}{
		{"a team member who is an administrator", "administrator", false},
		{"the creator", "creator", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := newModuleBotClient()
			base.responses["promoteChatMember"] = json.RawMessage(`true`)
			client := promoterClient{base, teamID, fmt.Sprintf(
				`{"status":%q,"can_invite_users":true,"user":{"id":%d,"is_bot":false,"first_name":"Dev"}}`, tc.status, teamID)}
			bot := newModuleTestBot(base)
			bot.BotClient = client
			chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Admin Chat"}
			ctx := newBanReplyContext(bot, chat, gotgbot.User{Id: teamID, FirstName: "Dev"},
				gotgbot.User{Id: 42, FirstName: "Member"}, "/promote")
			cmd, err := helpers.BuildCommandContext(bot, ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := adminModule.promote(cmd); err != ext.EndGroups {
				t.Fatalf("promote() = %v", err)
			}
			calls := base.callsFor("promoteChatMember")
			if len(calls) != 1 {
				t.Fatalf("promoteChatMember calls = %d, want 1", len(calls))
			}
			params := calls[0].Params
			if fmt.Sprint(params["can_invite_users"]) != "true" {
				t.Errorf("can_invite_users = %v, want the right the promoter holds", params["can_invite_users"])
			}
			for _, right := range []string{"can_delete_messages", "can_change_info", "can_pin_messages"} {
				if got := fmt.Sprint(params[right]) == "true"; got != tc.wantAll {
					t.Errorf("%s granted = %t, want %t", right, got, tc.wantAll)
				}
			}
		})
	}
}
