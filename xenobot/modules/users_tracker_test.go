package modules

import (
	"context"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestUsersTrackerSkipsChatsAndServiceAccounts holds M10: the users tracker
// records real users only, never a sender_chat (an anonymous admin's group, a
// linked channel) or a Telegram service account, as a user or a chat member.
func TestUsersTrackerSkipsChatsAndServiceAccounts(t *testing.T) {
	bot := newModuleTestBot(newModuleBotClient())
	chatID := uniqueModuleChatID()
	chat := gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "Tracker Chat"}
	linked := gotgbot.Chat{Id: chatID - 1, Type: "channel", Title: "Linked"}
	service := gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group"}
	tg := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	t.Cleanup(func() {
		_ = db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{}).Error
		_ = db.DB.Where("user_id IN ?", []int64{chatID, chatID - 1}).Delete(&models.User{}).Error
	})

	messages := []*gotgbot.Message{
		// An anonymous admin: the group itself is sender_chat.
		{MessageId: 1, Date: 1, Chat: chat, From: &service, SenderChat: &chat, Text: "anon"},
		// A linked channel's automatic forward.
		{MessageId: 2, Date: 1, Chat: chat, From: &tg, SenderChat: &linked, IsAutomaticForward: true, Text: "post"},
		// A reply to the anonymous admin's message.
		{MessageId: 3, Date: 1, Chat: chat, From: &gotgbot.User{Id: 777000, FirstName: "Telegram"}, Text: "re",
			ReplyToMessage: &gotgbot.Message{MessageId: 1, Date: 1, Chat: chat, From: &service, SenderChat: &chat}},
	}
	for _, msg := range messages {
		ctx := ext.NewContext(bot, &gotgbot.Update{UpdateId: msg.MessageId, Message: msg}, nil)
		if err := usersModule.logUsers(bot, ctx); err != ext.ContinueGroups {
			t.Fatalf("logUsers error = %v, want ContinueGroups", err)
		}
	}
	DrainUsersAsyncWrites()

	var users int64
	if err := db.DB.Model(&models.User{}).Where("user_id IN ?", []int64{chatID, chatID - 1, 1087968824}).Count(&users).Error; err != nil {
		t.Fatalf("count users: %v", err)
	}
	if users != 0 {
		t.Fatalf("user rows for chat or service IDs = %d, want 0", users)
	}
	var row models.Chat
	if err := db.DB.Where("chat_id = ?", chatID).Limit(1).Find(&row).Error; err != nil {
		t.Fatalf("read chat: %v", err)
	}
	for _, id := range row.Users {
		if id <= 0 || id == 777000 || id == 1087968824 {
			t.Fatalf("chat users = %v, want no chat or service ID", row.Users)
		}
	}
}

// TestAsyncWorkersRecoverFromPanics holds M11: a panic inside a users tracker
// write or a walk of the member list is recovered and still counted as done,
// instead of crashing the process.
func TestAsyncWorkersRecoverFromPanics(t *testing.T) {
	spawnAsyncUpdate(func() { panic("async write panicked") })
	DrainUsersAsyncWrites()

	if !startGroupWalk(uniqueModuleChatID(), groupRunZombies, func(context.Context) { panic("walk panicked") }) {
		t.Fatal("the walk did not start")
	}
	groupRunJobs.wait()
}
