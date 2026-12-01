package modules

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// purgeMarkedInChat reports whether any admin holds a /purgefrom mark in the chat.
func purgeMarkedInChat(chatID int64) bool {
	marked := false
	delMsgs.Range(func(key, _ any) bool {
		if k, ok := key.(purgeMarkKey); ok && k.chatID == chatID {
			marked = true
			return false
		}
		return true
	})
	return marked
}

// TestPurgeMarksArePerAdmin proves two admins purging at once each keep their own
// /purgefrom mark: the second admin's /purgefrom is not refused because of the first's
// mark, and their /purgeto deletes from their own mark, never the other admin's (MMZ-12).
func TestPurgeMarksArePerAdmin(t *testing.T) {
	client := newModuleBotClient()
	secondID := uniqueLinkOwnerID()
	client.responses["getChatAdministrators"] = json.RawMessage(fmt.Sprintf(
		`[{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"Xenobot-72"},"can_delete_messages":true,"can_restrict_members":true},`+
			`{"status":"administrator","user":{"id":%d,"is_bot":false,"first_name":"Second"},"can_delete_messages":true}]`,
		secondID,
	))
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Purge Chat"}
	first := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	second := gotgbot.User{Id: secondID, FirstName: "Second"}
	t.Cleanup(func() {
		delMsgs.Delete(purgeMark(chat.Id, first.Id))
		delMsgs.Delete(purgeMark(chat.Id, second.Id))
		cache.InvalidateAdminCache(chat.Id)
	})

	send := func(handler func(*gotgbot.Bot, *ext.Context) error, from gotgbot.User, text string, replyTo int64) {
		t.Helper()
		ctx := newModuleMessageContext(bot, chat, from, text)
		ctx.EffectiveMessage.ReplyToMessage = &gotgbot.Message{MessageId: replyTo, Date: 1, Chat: chat, Text: "x"}
		if err := handler(bot, ctx); err != ext.EndGroups {
			t.Fatalf("%s by %d error = %v, want EndGroups", text, from.Id, err)
		}
	}

	send(purgesModule.purgeFrom, first, "/purgefrom", 10)
	send(purgesModule.purgeFrom, second, "/purgefrom", 20)
	stored, ok := delMsgs.Load(purgeMark(chat.Id, second.Id))
	if entry, isEntry := stored.(delMsgEntry); !ok || !isEntry || entry.msgID != 20 {
		t.Fatalf("second admin's mark = %#v, want message 20 (their /purgefrom must not be refused)", stored)
	}

	send(purgesModule.purgeTo, second, "/purgeto", 22)
	deleted := map[int64]bool{}
	for _, call := range client.callsFor("deleteMessage") {
		deleted[staffParamInt(call.Params, "message_id")] = true
	}
	for id := int64(20); id <= 22; id++ {
		if !deleted[id] {
			t.Fatalf("deleted = %v, want message %d of the second admin's range", deleted, id)
		}
	}
	for id := int64(10); id < 20; id++ {
		if deleted[id] {
			t.Fatalf("deleted = %v, the second admin's /purgeto used the first admin's mark", deleted)
		}
	}
	if _, ok := delMsgs.Load(purgeMark(chat.Id, first.Id)); !ok {
		t.Fatal("the first admin's mark was consumed by the second admin's /purgeto")
	}
}
