//go:build testtools

package modules

import (
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
)

func TestMemberCommandCooldown(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	dispatcher := ext.NewDispatcher(nil)
	LoadMisc(dispatcher)

	var updateID int64
	send := func(chatID, userID int64, text string) {
		t.Helper()
		updateID++
		chat := gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "Cooldown"}
		ctx := newModuleMessageContext(bot, chat, gotgbot.User{Id: userID, FirstName: "Member"}, text)
		ctx.EffectiveMessage.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: int64(len(text))}}
		if err := dispatcher.ProcessUpdate(bot, ctx.Update, nil); err != nil {
			t.Fatalf("ProcessUpdate(%s): %v", text, err)
		}
	}
	sent := func() int { return len(client.callsFor("sendMessage")) }

	run := func(t *testing.T, advance func(time.Duration)) {
		chatID, first := uniqueModuleChatID(), uniqueLinkOwnerID()
		before := sent()
		send(chatID, first, "/runs")
		send(chatID, first, "/stat") // same budget, inside the member's window
		if got := sent() - before; got != 1 {
			t.Fatalf("replies inside the member's window = %d, want 1", got)
		}
		advance(lookupCommandUserCooldown)
		send(chatID, first, "/runs")
		if got := sent() - before; got != 2 {
			t.Fatalf("replies after the window = %d, want 2", got)
		}
		previous := lookupCommandChatPerMinute
		lookupCommandChatPerMinute = 3
		t.Cleanup(func() { lookupCommandChatPerMinute = previous })
		send(chatID, uniqueLinkOwnerID(), "/runs")
		send(chatID, uniqueLinkOwnerID(), "/runs")
		if got := sent() - before; got != 3 {
			t.Fatalf("replies at the group's minute limit = %d, want 3", got)
		}
		send(uniqueModuleChatID(), first+1, "/runs")
		if got := sent() - before; got != 4 {
			t.Fatalf("another group has its own limit: replies = %d, want 4", got)
		}
	}

	clock := time.Unix(1_700_000_040, 0)
	previousNow := commandBudgetNow
	commandBudgetNow = func() time.Time { return clock }
	t.Cleanup(func() { commandBudgetNow = previousNow })

	t.Run("redis", func(t *testing.T) {
		mr, _ := withChatRedis(t)
		run(t, mr.FastForward)
	})
	t.Run("without redis", func(t *testing.T) {
		previous := chatRedisClient
		chatRedisClient = func() *redis.Client { return nil }
		t.Cleanup(func() { chatRedisClient = previous })
		run(t, func(d time.Duration) { clock = clock.Add(d) })
	})
}
