//go:build testtools

package modules

import (
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
)

// TestBlacklistWatcherIgnoresLinkedChannelPosts is the regression test of review B10: a post of the linked
// channel that Telegram forwards into the discussion group is left alone whatever the word's action, as
// antiflood leaves it. Before, the watcher deleted the post (and its comments with it) and then tried the
// punishment on the channel's ID.
func TestBlacklistWatcherIgnoresLinkedChannelPosts(t *testing.T) {
	for _, action := range []string{"warn", "mute", "kick", "ban"} {
		t.Run(action, func(t *testing.T) {
			client := newModuleBotClient()
			bot := newModuleTestBot(client)
			chat := gotgbot.Chat{Id: blacklistApplyChat(t), Type: "supergroup", Title: "Discussion Group"}
			blacklistApplySeed(t, chat.Id, action, "spam")

			channel := gotgbot.Chat{Id: -1003267074952, Type: "channel", Title: "Linked Channel"}
			post := &gotgbot.Message{
				MessageId:          700,
				Date:               1,
				Chat:               chat,
				From:               &gotgbot.User{Id: 777000, FirstName: "Telegram"},
				SenderChat:         &channel,
				IsAutomaticForward: true,
				Text:               "channel post about spam",
			}
			ctx := ext.NewContext(bot, &gotgbot.Update{UpdateId: 700, Message: post}, nil)
			if err := blacklistsModule.blacklistWatcher(bot, ctx); err != ext.ContinueGroups {
				t.Fatalf("blacklistWatcher(linked channel) error = %v, want ContinueGroups", err)
			}
			for _, method := range []string{"deleteMessage", "restrictChatMember", "banChatMember", "banChatSenderChat", "unbanChatMember", "sendMessage"} {
				if calls := client.callsFor(method); len(calls) != 0 {
					t.Errorf("%s calls = %d, want the linked channel's post left alone", method, len(calls))
				}
			}
		})
	}
}
