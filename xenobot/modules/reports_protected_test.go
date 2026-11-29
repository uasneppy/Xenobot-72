package modules

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// TestReportActionCallbacksRefuseProtectedTargets proves the report card's Kick and Ban
// never act on an administrator, the bot or a Telegram service identity, whatever user
// ID the (unauthenticated) callback data names (MMZ-01).
func TestReportActionCallbacksRefuseProtectedTargets(t *testing.T) {
	client := newModuleBotClient()
	adminID := uniqueLinkOwnerID()
	client.responses["getChatAdministrators"] = json.RawMessage(fmt.Sprintf(
		`[{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"Xenobot-72"},"can_pin_messages":true,"can_delete_messages":true,"can_restrict_members":true,"can_promote_members":true,"can_change_info":true,"can_invite_users":true,"can_manage_chat":true},`+
			`{"status":"administrator","user":{"id":%d,"is_bot":false,"first_name":"Promoted"},"can_be_edited":true}]`,
		adminID,
	))
	client.responses["getChatMember"] = json.RawMessage(fmt.Sprintf(
		`{"status":"administrator","user":{"id":%d,"is_bot":false,"first_name":"Promoted"},"can_be_edited":true}`,
		adminID,
	))
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Report Chat"}
	presser := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	t.Cleanup(func() { cache.InvalidateAdminCache(chat.Id) })

	answers := 0
	for _, action := range []string{"kick", "ban"} {
		for _, target := range []int64{adminID, bot.Id, 777000} {
			data := encodeCallbackData("report", map[string]string{
				"a": action,
				"u": fmt.Sprint(target),
				"m": "505",
			})
			ctx := newModuleCallbackContext(bot, chat, presser, data)
			if err := reportsModule.markResolvedButtonHandler(bot, ctx); err != ext.EndGroups {
				t.Fatalf("%s of %d error = %v, want EndGroups", action, target, err)
			}
			answers++
		}
	}

	if calls := client.callsFor("banChatMember"); len(calls) != 0 {
		t.Fatalf("banChatMember calls = %d, want none for protected targets", len(calls))
	}
	if calls := client.callsFor("unbanChatMember"); len(calls) != 0 {
		t.Fatalf("unbanChatMember calls = %d, want no kick of a protected target", len(calls))
	}
	if calls := client.callsFor("editMessageText"); len(calls) != 0 {
		t.Fatalf("editMessageText calls = %d, want the report card left as it is", len(calls))
	}
	calls := client.callsFor("answerCallbackQuery")
	if len(calls) != answers {
		t.Fatalf("answerCallbackQuery calls = %d, want one alert per press (%d)", len(calls), answers)
	}
	for _, call := range calls {
		if call.Params["show_alert"] != true {
			t.Fatalf("answer params = %v, want an alert", call.Params)
		}
	}
}
