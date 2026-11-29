package modules

import (
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/rules"
)

// TestRulesButtonViewEscapesStoredText proves /rulesbutton's status view escapes the
// stored custom button text before splicing it into its HTML reply (MMZ-04).
func TestRulesButtonViewEscapesStoredText(t *testing.T) {
	withRealLocales(t)
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chatID := uniqueModuleChatID()
	chat := gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "Rules Chat"}
	user := gotgbot.User{Id: 777000, FirstName: "Telegram"}

	if err := rules.SetChatRulesButton(chatID, "Rules <here & now"); err != nil {
		t.Fatalf("SetChatRulesButton: %v", err)
	}
	t.Cleanup(func() { _ = rules.SetChatRulesButton(chatID, "") })

	if err := rulesModule.rulesBtn(bot, newModuleMessageContext(bot, chat, user, "/rulesbutton")); err != ext.EndGroups {
		t.Fatalf("rulesBtn view error = %v, want EndGroups", err)
	}

	sends := client.callsFor("sendMessage")
	if len(sends) != 1 {
		t.Fatalf("sendMessage calls = %d, want one status reply", len(sends))
	}
	text, _ := sends[0].Params["text"].(string)
	if strings.Contains(text, "<here") || !strings.Contains(text, "Rules &lt;here &amp; now") {
		t.Fatalf("status reply %q, want the stored text escaped", text)
	}
}
