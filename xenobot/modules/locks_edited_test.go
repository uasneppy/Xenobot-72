//go:build testtools

package modules

import (
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
)

// TestLockWatchersSeeEditedMessages proves that both lock watchers, as LoadLocks registers them, judge an
// edited message like a new one: a member's plain message edited into a link is deleted once by each watcher
// (url is a lock of the first, previews of the second), and an administrator's edit is left alone.
func TestLockWatchersSeeEditedMessages(t *testing.T) {
	client := newModuleBotClient()
	admin := gotgbot.User{Id: 4301, FirstName: "Admin"}
	client.responses["getChatAdministrators"] = []byte(
		`[` +
			`{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"Xenobot-72"},"can_delete_messages":true},` +
			`{"status":"administrator","user":{"id":4301,"is_bot":false,"first_name":"Admin"},"can_delete_messages":true}` +
			`]`,
	)
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Lock Chat"}
	lockGoldenCleanup(t, chat.Id)
	for _, kind := range []string{"url", "previews"} {
		if err := locks.UpdateLock(chat.Id, kind, true); err != nil {
			t.Fatalf("UpdateLock(%s) error = %v", kind, err)
		}
	}
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadLocks(dispatcher)

	member := gotgbot.User{Id: 42, FirstName: "Member"}
	deletes := func() int { return len(client.callsFor("deleteMessage")) }
	process := func(update *gotgbot.Update) {
		t.Helper()
		if err := dispatcher.ProcessUpdate(bot, update, nil); err != nil {
			t.Fatalf("ProcessUpdate: %v", err)
		}
	}
	linkEdit := func(id int64, from gotgbot.User) *gotgbot.Message {
		return &gotgbot.Message{
			MessageId: id, Date: 1, EditDate: 60, Chat: chat, From: &from,
			Text:     "https://example.com",
			Entities: []gotgbot.MessageEntity{{Type: "url", Offset: 0, Length: 19}},
		}
	}

	process(&gotgbot.Update{UpdateId: 1, Message: &gotgbot.Message{MessageId: 201, Date: 1, Chat: chat, From: &member, Text: "hello"}})
	if got := deletes(); got != 0 {
		t.Fatalf("a plain new message was deleted %d times, want 0", got)
	}

	process(&gotgbot.Update{UpdateId: 2, EditedMessage: linkEdit(201, member)})
	calls := client.callsFor("deleteMessage")
	if len(calls) != 2 {
		t.Fatalf("a message edited into a locked link was deleted %d times, want once by each watcher", len(calls))
	}
	for _, call := range calls {
		if staffParamInt(call.Params, "chat_id") != chat.Id || staffParamInt(call.Params, "message_id") != 201 {
			t.Errorf("deleteMessage params = %v, want the edited message 201 of chat %d", call.Params, chat.Id)
		}
	}

	process(&gotgbot.Update{UpdateId: 3, EditedMessage: linkEdit(202, admin)})
	if got := deletes(); got != 2 {
		t.Fatalf("an administrator's edit was deleted: deleteMessage calls = %d, want still 2", got)
	}
}
