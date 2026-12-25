package modules

import (
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestZombiesKicksOnlyGoneAccounts proves /zombies kicks an account only when it is gone by
// the settings gate's one test (the deleted name with no last name and no username), and
// never an administrator, whatever its name (MMZ-10).
func TestZombiesKicksOnlyGoneAccounts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		member string
		kicked bool
	}{
		{name: "gone", member: `{"status":"member","user":{"id":88,"is_bot":false,"first_name":"Deleted Account"}}`, kicked: true},
		{name: "username", member: `{"status":"member","user":{"id":88,"is_bot":false,"first_name":"Deleted Account","username":"joker"}}`},
		{name: "last name", member: `{"status":"member","user":{"id":88,"is_bot":false,"first_name":"Deleted Account","last_name":"Smith"}}`},
		{name: "administrator", member: `{"status":"administrator","user":{"id":88,"is_bot":false,"first_name":"Deleted Account"},"can_be_edited":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newModuleBotClient()
			client.responses["getChatMember"] = []byte(tc.member)
			bot := newModuleTestBot(client)
			chatID := uniqueModuleChatID()
			require.NoError(t, chats.EnsureChatInDb(chatID, "zombie chat"))
			require.NoError(t, db.DB.Model(&models.Chat{}).Where("chat_id = ?", chatID).
				Update("users", models.Int64Array{88}).Error)
			t.Cleanup(func() { _ = db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{}).Error })

			chat := gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "Zombie Chat"}
			if err := miscModule.zombies(bot, newModuleMessageContext(bot, chat, admin777000(), "/zombies")); err != ext.EndGroups {
				t.Fatalf("zombies: %v", err)
			}
			groupRunJobs.wait()
			kicks := len(client.callsFor("unbanChatMember"))
			if tc.kicked && kicks != 1 {
				t.Fatalf("unbanChatMember calls = %d, want the gone account kicked", kicks)
			}
			if !tc.kicked && kicks != 0 {
				t.Fatalf("unbanChatMember calls = %d, want a live account or an admin left alone", kicks)
			}
		})
	}
}
