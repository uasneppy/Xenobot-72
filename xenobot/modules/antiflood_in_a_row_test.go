package modules

import (
	"sync"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
)

// TestAntifloodCountsMessagesInARow holds review B3 on the counter itself: the flood limit is on
// messages in a row, so a message from anyone else in the same chat drops the previous sender's
// counter, a second message from the same sender does not, and another chat's sender changes nothing.
func TestAntifloodCountsMessagesInARow(t *testing.T) {
	mod := antifloodStruct{}
	const chatID, otherChatID, member, other = int64(-4545), int64(-4546), int64(7), int64(8)
	settings := &db.AntifloodSettings{ChatId: chatID, Limit: 3}
	send := func(msgID int64) (bool, floodControl) {
		return mod.countFloodMessage(chatID, member, msgID, 1, settings)
	}

	for msgID := int64(1); msgID <= 3; msgID++ {
		if punish, state := send(msgID); punish || state.messageCount != int(msgID) {
			t.Fatalf("message %d: punish %v, count %d; want no punishment and count %d", msgID, punish, state.messageCount, msgID)
		}
	}

	// The member's own next message and a message in another chat leave the count alone.
	mod.noteFloodSender(chatID, member)
	mod.noteFloodSender(otherChatID, other)
	if _, ok := mod.syncHelperMap.Load(floodKey{chatId: chatID, userId: member}); !ok {
		t.Fatal("the member's counter was dropped by their own message or by another chat's sender")
	}

	// Someone else's message (an admin's, say: it is noted and never counted) starts the count over.
	mod.noteFloodSender(chatID, other)
	if _, ok := mod.syncHelperMap.Load(floodKey{chatId: chatID, userId: member}); ok {
		t.Fatal("the member's counter survived another sender's message")
	}
	for i, msgID := range []int64{10, 11, 12} {
		if punish, state := send(msgID); punish || state.messageCount != i+1 {
			t.Fatalf("after the break, message %d: punish %v, count %d; want no punishment and count %d", msgID, punish, state.messageCount, i+1)
		}
	}
	punish, state := send(13)
	if !punish || state.messageCount != 4 {
		t.Fatalf("fourth message in a row: punish %v, count %d; want a punishment at count 4", punish, state.messageCount)
	}
	if len(state.messageIDs) != 4 || state.messageIDs[0] != 10 || state.messageIDs[3] != 13 {
		t.Fatalf("the burst's message IDs = %v, want only the four messages in a row (10 to 13)", state.messageIDs)
	}

	// The chat's latest-sender entry is a *floodControl, so the cleaner forgets it with the counters.
	mod.cleanupOnce(state.lastActivity + 601)
	mod.syncHelperMap.Range(func(key, _ any) bool {
		t.Errorf("entry %+v is still stored 601 s after the chat's last message", key)
		return true
	})
}

// TestAntifloodConcurrentSendersLeaveOneCounter holds review B3 while a chat's messages are handled
// at the same time, as the dispatcher does: three members and an administrator (noted, never
// counted) write at once, and when they are done only the chat's latest sender may hold a counter,
// and a member who wrote last holds one. Noting the sender and counting used to be separate steps,
// so a sender who was no longer the latest could keep a counter, and a member's fresh counter could
// be dropped by a message that was handled before theirs, which let a burst pass the limit.
func TestAntifloodConcurrentSendersLeaveOneCounter(t *testing.T) {
	const chatID, admin, perSender = int64(-4547), int64(4), 25
	// Three members send 25 messages each, so a limit of 100 is never passed and no counter is reset.
	settings := &db.AntifloodSettings{ChatId: chatID, Limit: 100}

	for round := 0; round < 300; round++ {
		mod := antifloodStruct{}
		var wg sync.WaitGroup
		start := make(chan struct{})
		for sender := int64(1); sender <= admin; sender++ {
			wg.Add(1)
			go func(sender int64) {
				defer wg.Done()
				<-start
				for i := int64(0); i < perSender; i++ {
					if sender == admin {
						mod.noteFloodSender(chatID, sender)
						continue
					}
					mod.countFloodMessage(chatID, sender, sender*1000+i, 1, settings)
				}
			}(sender)
		}
		close(start)
		wg.Wait()

		entry, ok := mod.syncHelperMap.Load(floodChatKey(chatID))
		if !ok {
			t.Fatalf("round %d: the chat has no latest-sender entry", round)
		}
		latest := entry.(*floodControl).userId
		counted := false
		mod.syncHelperMap.Range(func(key, value any) bool {
			k := key.(floodKey)
			if k.chatId != chatID || k.userId == 0 {
				return true
			}
			if k.userId != latest {
				t.Errorf("round %d: the latest sender is %d, but sender %d still has a counter (count %d)", round, latest, k.userId, value.(*floodControl).messageCount)
				return true
			}
			counted = value.(*floodControl).messageCount > 0
			return true
		})
		if latest != admin && !counted {
			t.Errorf("round %d: member %d wrote last and has no counter", round, latest)
		}
		if t.Failed() {
			return
		}
	}
}

// TestAntifloodWatcherCountsOnlyMessagesInARow holds review B3 through checkFlood: with a limit of
// 2, a member who never sends more than two messages in a row is left alone however many they send
// at an ordinary pace (one every 10 seconds; TestAntifloodBusyChat holds the quick one), whether the
// message in between comes from another member, an administrator or the linked channel, and the
// third message in a row is still punished. The count used to be cleared only by a 60 second pause
// in the member's own messages.
func TestAntifloodWatcherCountsOnlyMessagesInARow(t *testing.T) {
	resetAntifloodState(t)
	t.Cleanup(func() { resetAntifloodState(t) })
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Flood Chat"}
	member := gotgbot.User{Id: 42, FirstName: "Member"}
	otherMember := gotgbot.User{Id: 43, FirstName: "Other"}
	// The cached administrator list decides who is exempt: the bot (which may restrict) and admin.
	admin := gotgbot.User{Id: 44, FirstName: "Admin"}
	seedCallbackAdmins(t, chat.Id,
		gotgbot.MergedChatMember{
			Status:             "administrator",
			User:               gotgbot.User{Id: 999, IsBot: true, FirstName: "Xenobot-72"},
			CanRestrictMembers: true,
		},
		gotgbot.MergedChatMember{Status: "administrator", User: admin},
	)
	if err := antiflood.SetFlood(chat.Id, 2); err != nil {
		t.Fatalf("SetFlood() error = %v", err)
	}
	if err := antiflood.SetFloodMode(chat.Id, "mute"); err != nil {
		t.Fatalf("SetFloodMode() error = %v", err)
	}

	msgID, sentAt := int64(900), int64(1_700_000_000)
	send := func(from gotgbot.User) {
		t.Helper()
		msgID++
		sentAt += 10
		ctx := newModuleMessageContext(bot, chat, from, "hello")
		ctx.EffectiveMessage.MessageId = msgID
		ctx.EffectiveMessage.Date = sentAt
		if err := antifloodModule.checkFlood(bot, ctx); err != ext.ContinueGroups {
			t.Fatalf("checkFlood(message %d) error = %v, want ContinueGroups", msgID, err)
		}
	}
	channelPost := func() {
		t.Helper()
		msgID++
		channel := gotgbot.Chat{Id: -1003267074952, Type: "channel", Title: "Linked Channel"}
		msg := &gotgbot.Message{
			MessageId:          msgID,
			Date:               1,
			Chat:               chat,
			From:               &gotgbot.User{Id: 777000, FirstName: "Telegram"},
			SenderChat:         &channel,
			IsAutomaticForward: true,
			Text:               "channel post",
		}
		ctx := ext.NewContext(bot, &gotgbot.Update{UpdateId: msgID, Message: msg}, nil)
		if err := antifloodModule.checkFlood(bot, ctx); err != ext.ContinueGroups {
			t.Fatalf("checkFlood(linked channel) error = %v, want ContinueGroups", err)
		}
	}
	mutes := func() int { return len(client.callsFor("restrictChatMember")) }

	breaks := []struct {
		name string
		run  func()
	}{
		{"another member", func() { send(otherMember) }},
		{"an administrator", func() { send(admin) }},
		{"the linked channel", channelPost},
	}
	send(member)
	send(member)
	for _, b := range breaks {
		b.run()
		send(member)
		send(member)
		if got := mutes(); got != 0 {
			t.Fatalf("after a message from %s, two more messages muted the member (%d mutes); the count must start over", b.name, got)
		}
	}

	send(member)
	if got := mutes(); got != 1 {
		t.Fatalf("restrictChatMember calls = %d after three messages in a row, want 1", got)
	}

	// The administrator is noted but never counted.
	for range 4 {
		send(admin)
	}
	if got := mutes(); got != 1 {
		t.Fatalf("restrictChatMember calls = %d after the administrator's own run, want still 1", got)
	}
}
