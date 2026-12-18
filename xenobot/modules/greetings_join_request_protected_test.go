package modules

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// TestJoinRequestBanRefusesProtectedTargets holds review B9: the join request card's Ban
// never acts on an administrator, the bot or a Telegram service identity, whatever user ID
// the (unauthenticated) callback data names. A card can outlive a promotion, so the check
// reads who the target is now.
func TestJoinRequestBanRefusesProtectedTargets(t *testing.T) {
	client := newModuleBotClient()
	adminID := uniqueLinkOwnerID()
	client.responses["getChatAdministrators"] = json.RawMessage(fmt.Sprintf(
		`[{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"Xenobot-72"},"can_pin_messages":true,"can_delete_messages":true,"can_restrict_members":true,"can_promote_members":true,"can_change_info":true,"can_invite_users":true,"can_manage_chat":true},`+
			`{"status":"administrator","user":{"id":%d,"is_bot":false,"first_name":"Promoted"},"can_be_edited":true}]`,
		adminID,
	))
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Greeting Chat"}
	presser := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	t.Cleanup(func() { cache.InvalidateAdminCache(chat.Id) })

	targets := []int64{adminID, bot.Id, 777000}
	for _, target := range targets {
		data := encodeCallbackData("join_request", map[string]string{"a": "ban", "u": fmt.Sprint(target)})
		ctx := newModuleCallbackContext(bot, chat, presser, data)
		if err := greetingsModule.joinRequestHandler(bot, ctx); err != ext.EndGroups {
			t.Fatalf("ban of %d error = %v, want EndGroups", target, err)
		}
	}

	if calls := client.callsFor("banChatMember"); len(calls) != 0 {
		t.Fatalf("banChatMember calls = %d, want none for protected targets", len(calls))
	}
	if calls := client.callsFor("declineChatJoinRequest"); len(calls) != 0 {
		t.Fatalf("declineChatJoinRequest calls = %d, want none for protected targets", len(calls))
	}
	if calls := client.callsFor("editMessageText"); len(calls) != 0 {
		t.Fatalf("editMessageText calls = %d, want the join request card left as it is", len(calls))
	}
	calls := client.callsFor("answerCallbackQuery")
	if len(calls) != len(targets) {
		t.Fatalf("answerCallbackQuery calls = %d, want one alert per press (%d)", len(calls), len(targets))
	}
	for _, call := range calls {
		if call.Params["show_alert"] != true {
			t.Fatalf("answer params = %v, want an alert", call.Params)
		}
	}
}
