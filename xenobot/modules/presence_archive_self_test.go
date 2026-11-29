//go:build testtools

package modules

import (
	"context"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// TestPresenceArchiveNeverReArchivesItsOwnCopy holds CHT-02: when the highlights archive
// is a topic of the same group, the bot's copy is a message of that group, so enough
// reactions on it would archive it again with no end. The copy is claimed when it is
// posted, and reactions on it archive nothing.
func TestPresenceArchiveNeverReArchivesItsOwnCopy(t *testing.T) {
	env := newArchiveReactionEnv(t)
	chatID := -1000000000000 - (nextFlowID() % 1000000000)
	presenceArchiveCleanup(t, chatID)
	chat := gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "Lab"}

	const msgID int64 = 777
	if err := chatLogRecord(env.rc, chatID, chatLogEntry{MessageID: msgID, UserID: 101, Name: "Author", Text: "standout"}); err != nil {
		t.Fatalf("chatLogRecord: %v", err)
	}
	// The stand-in answers every copyMessage with message 9991, the copy in the topic.
	if err := chatLogRecord(env.rc, chatID, chatLogEntry{MessageID: 9991, UserID: staffTestBotID, Name: "Bot", Text: "standout"}); err != nil {
		t.Fatalf("chatLogRecord: %v", err)
	}
	chatSwap(t, &presenceSettingsGet, func(context.Context, int64) (presence.Settings, error) {
		return presence.Settings{
			ArchiveEnabled:   true,
			ArchiveChatID:    chatID,
			ArchiveThreadID:  19,
			ArchiveThreshold: 2,
			ArchiveEmojiMode: presence.ArchiveEmojiModePositive,
			ArchiveDelivery:  presence.ArchiveDeliveryCopy,
		}, nil
	})

	env.react(chat, msgID, &gotgbot.User{Id: 401, FirstName: "A"}, nil, []string{"🔥"})
	env.react(chat, msgID, &gotgbot.User{Id: 402, FirstName: "B"}, nil, []string{"🔥"})
	if got := len(env.callsFor("copyMessage")); got != 1 {
		t.Fatalf("copyMessage count after the original crossed = %d, want 1", got)
	}

	env.react(chat, 9991, &gotgbot.User{Id: 403, FirstName: "C"}, nil, []string{"🔥"})
	env.react(chat, 9991, &gotgbot.User{Id: 404, FirstName: "D"}, nil, []string{"🔥"})
	env.react(chat, 9991, &gotgbot.User{Id: 405, FirstName: "E"}, nil, []string{"🔥"})
	if got := len(env.callsFor("copyMessage")); got != 1 {
		t.Fatalf("copyMessage count after reactions on the copy = %d, want 1: the copy was archived again", got)
	}
}
