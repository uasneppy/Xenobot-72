package modules

import (
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/channels"
)

// TestUsersRecordsOnlyChannelForwardOrigins proves the users tracker stores a forward's
// origin chat in the channels table only when it is a channel, never a supergroup or a
// group (MMZ-13).
func TestUsersRecordsOnlyChannelForwardOrigins(t *testing.T) {
	defer raidPosts.wait()
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Users Chat"}
	sender := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Forwarder"}

	forward := func(origin gotgbot.Chat) {
		t.Helper()
		ctx := newModuleMessageContext(bot, chat, sender, "forwarded")
		ctx.EffectiveMessage.ForwardOrigin = gotgbot.MessageOriginChannel{Date: 1, Chat: origin, MessageId: 5}
		if err := usersModule.logUsers(bot, ctx); err != ext.ContinueGroups {
			t.Fatalf("logUsers() = %v, want ContinueGroups", err)
		}
		DrainUsersAsyncWrites()
	}

	supergroup := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Public Group", Username: "pubgroup"}
	forward(supergroup)
	if _, _, found := channels.GetChannelInfoById(supergroup.Id); found {
		t.Fatalf("a supergroup forward origin was stored as a channel")
	}

	channel := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel", Title: "News", Username: "newschan"}
	forward(channel)
	if _, _, found := channels.GetChannelInfoById(channel.Id); !found {
		t.Fatalf("a channel forward origin was not stored")
	}
}
