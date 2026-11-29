package modules

import (
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/pins"
)

// TestPinStatusEscapesChatTitle proves the /antichannelpin and /cleanlinked status views
// escape the group's title before splicing it into their HTML reply (MMZ-03).
func TestPinStatusEscapesChatTitle(t *testing.T) {
	withRealLocales(t)
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chatID := uniqueModuleChatID()
	chat := gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "Q&A <dev>"}
	user := gotgbot.User{Id: 777000, FirstName: "Telegram"}

	run := func(handler func(*gotgbot.Bot, *ext.Context) error, text string) {
		t.Helper()
		if err := handler(bot, newModuleMessageContext(bot, chat, user, text)); err != ext.EndGroups {
			t.Fatalf("%s error = %v, want EndGroups", text, err)
		}
	}

	for _, enabled := range []bool{false, true} {
		if err := pins.SetAntiChannelPin(chatID, enabled); err != nil {
			t.Fatalf("SetAntiChannelPin: %v", err)
		}
		if err := pins.SetCleanLinked(chatID, enabled); err != nil {
			t.Fatalf("SetCleanLinked: %v", err)
		}
		run(pinsModule.antichannelpin, "/antichannelpin")
		run(pinsModule.cleanlinked, "/cleanlinked")
	}

	sends := client.callsFor("sendMessage")
	if len(sends) != 4 {
		t.Fatalf("sendMessage calls = %d, want four status replies", len(sends))
	}
	for _, call := range sends {
		text, _ := call.Params["text"].(string)
		if strings.Contains(text, "<dev>") || strings.Contains(text, "Q&A") {
			t.Fatalf("status reply %q carries the raw title", text)
		}
		if !strings.Contains(text, "Q&amp;A &lt;dev&gt;") || !strings.Contains(text, "<b>") {
			t.Fatalf("status reply %q does not carry the escaped title", text)
		}
	}
}
