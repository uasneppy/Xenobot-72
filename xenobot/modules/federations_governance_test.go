package modules

import (
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
)

// TestFedGovernanceIsLogged walks every command that changes who governs a federation or
// what it does, and reads what reaches its log chat.
func TestFedGovernanceIsLogged(t *testing.T) {
	withRealLocales(t)
	client := newChatMemberClient()
	bot := client.bot()
	owner := gotgbot.User{Id: uniquePositiveUserID(), FirstName: "Own<er"}
	fed, err := federations.CreateFederation(owner.Id, "Gov <Fed>")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	other, err := federations.CreateFederation(uniquePositiveUserID(), "Other Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(other.FedID) })
	target := uniquePositiveUserID()
	t.Cleanup(func() { db.DB.Where("user_id IN ?", []int64{owner.Id, other.OwnerID, target}).Delete(&models.User{}) })

	oldLog, newLog := uniqueModuleChatID(), uniqueModuleChatID()
	for _, chatID := range []int64{oldLog, newLog} {
		client.set(chatID, owner.Id, "administrator", "")
		require.NoError(t, lang.ChangeGroupLanguage(chatID, "en"))
	}
	require.NoError(t, federations.SetFedLogChat(fed.FedID, oldLog))

	client.responses["getChatAdministrators"] = []byte(fmt.Sprintf(
		`[{"status":"creator","user":{"id":%d,"is_bot":false,"first_name":"Owner"}}]`, owner.Id))

	private := gotgbot.Chat{Id: owner.Id, Type: "private"}
	run := func(command func(*gotgbot.Bot, *ext.Context) error, chat gotgbot.Chat, text string) {
		t.Helper()
		_ = command(bot, newModuleMessageContext(bot, chat, owner, text))
	}
	posted := func(chatID int64) string {
		var out []string
		for _, call := range client.callsFor("sendMessage") {
			if fmt.Sprint(call.Params["chat_id"]) == fmt.Sprint(chatID) {
				out = append(out, fmt.Sprint(call.Params["text"]))
			}
		}
		if len(out) == 0 {
			return ""
		}
		return out[len(out)-1]
	}
	const actor = "Own&lt;er</a>"
	want := func(chatID int64, parts ...string) {
		t.Helper()
		got := posted(chatID)
		for _, part := range append(parts, actor) {
			require.Contains(t, got, part)
		}
	}

	run(federationsModule.fedPromote, private, fmt.Sprintf("/fedpromote %d", target))
	want(oldLog, "Gov &lt;Fed&gt;", fmt.Sprint(target), "a federation admin")
	run(federationsModule.fedDemote, private, fmt.Sprintf("/feddemote %d", target))
	want(oldLog, "removed", fmt.Sprint(target))
	run(federationsModule.subFed, private, "/subfed "+other.FedID)
	want(oldLog, "subscribed", "Other Fed", other.FedID)
	run(federationsModule.unsubFed, private, "/unsubfed "+other.FedID)
	want(oldLog, "unsubscribed", "Other Fed")
	run(federationsModule.fedReason, private, "/fedreason on")
	want(oldLog, "made a reason required")
	run(federationsModule.fedReason, private, "/fedreason off")
	want(oldLog, "stopped requiring")
	run(federationsModule.renameFed, private, "/renamefed New <name>")
	want(oldLog, "Gov &lt;Fed&gt;", "New &lt;name&gt;")

	group := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Join <me>"}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", group.Id).Delete(&models.Chat{}) })
	client.set(group.Id, owner.Id, "creator", "")
	run(federationsModule.joinFed, group, "/joinfed "+fed.FedID)
	want(oldLog, "joined", "Join &lt;me&gt;", fmt.Sprint(group.Id))
	run(federationsModule.leaveFed, group, "/leavefed")
	want(oldLog, "took", "Join &lt;me&gt;")

	// A Staff Group is never named.
	_, err = staff.CreateStaffGroup(group.Id, owner.Id, "Secret staff")
	require.NoError(t, err)
	t.Cleanup(func() { db.DB.Where("chat_id = ?", group.Id).Delete(&models.StaffGroup{}) })
	run(federationsModule.joinFed, group, "/joinfed "+fed.FedID)
	want(oldLog, "a group")
	require.NotContains(t, posted(oldLog), "Join")
	require.NotContains(t, posted(oldLog), fmt.Sprint(group.Id))

	// The old log chat is told that the log moved, or was removed.
	channelForward := gotgbot.Chat{Id: newLog, Type: "supergroup", Title: "new log"}
	run(federationsModule.setFedLog, channelForward, "/setfedlog")
	want(oldLog, "changed its log chat")
	require.NoError(t, federations.SetFedLogChat(fed.FedID, newLog))
	run(federationsModule.unsetFedLog, private, "/unsetfedlog")
	want(newLog, "removed its log chat")

	require.NoError(t, federations.SetFedLogChat(fed.FedID, oldLog))
	ctx := newModuleCallbackContext(bot, private, owner, encodeCallbackData(fedCallbackNamespace, map[string]string{"a": "del", "f": fed.FedID}))
	_ = federationsModule.fedCallback(bot, ctx)
	want(oldLog, "deleted it", "New &lt;name&gt;")
}
