//go:build testtools

package modules

import (
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
)

// TestModerationReadsNestedRichBlocks proves that what a rich message hides inside a quotation is
// read like the rest: by the blacklist and by the AI filter. The library's own walk never goes there.
func TestModerationReadsNestedRichBlocks(t *testing.T) {
	const word = "casino"
	plain := gotgbot.RichTextString(word)
	quoted := func(block gotgbot.RichBlock) gotgbot.RichBlock {
		return gotgbot.RichBlockBlockQuotation{Blocks: []gotgbot.RichBlock{block}}
	}
	caption := &gotgbot.RichBlockCaption{Text: plain}
	for name, block := range map[string]gotgbot.RichBlock{
		"table caption":    gotgbot.RichBlockTable{Caption: plain},
		"file caption":     gotgbot.RichBlockDocument{Caption: caption},
		"file credit":      gotgbot.RichBlockDocument{Caption: &gotgbot.RichBlockCaption{Text: gotgbot.RichTextString("x"), Credit: plain}},
		"folded quote":     gotgbot.RichBlockExpandableBlockQuotation{Text: plain},
		"button in a line": gotgbot.RichBlockParagraph{Text: gotgbot.RichTextButton{Button: gotgbot.RichMessageButton{Text: plain}}},
		"split across runs": gotgbot.RichBlockTable{Caption: gotgbot.RichTextArray{
			gotgbot.RichTextBold{Text: gotgbot.RichTextString("cas")}, gotgbot.RichTextString("ino"),
		}},
		"quoted twice": quoted(gotgbot.RichBlockTable{Caption: plain}),
		"in a list": gotgbot.RichBlockList{Items: []gotgbot.RichBlockListItem{
			{Blocks: []gotgbot.RichBlock{gotgbot.RichBlockDocument{Caption: caption}}},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			client := newModuleBotClient()
			bot := newModuleTestBot(client)
			chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Blacklist Chat"}
			if err := blacklists.AddBlacklist(chat.Id, word); err != nil {
				t.Fatal(err)
			}
			msg := rich(chat, quoted(block))
			msg.MessageId, msg.Date = 7, 1
			msg.From = &gotgbot.User{Id: 42, FirstName: "Member"}
			ctx := ext.NewContext(bot, &gotgbot.Update{UpdateId: 7, Message: msg}, nil)
			_ = blacklistsModule.blacklistWatcher(bot, ctx)
			if got := len(client.callsFor("deleteMessage")); got != 1 {
				t.Errorf("deleteMessage calls = %d, want 1; the view is %q", got, moderationViewOf(msg).MatchText())
			}
			if text := aispamMessageText(msg); !strings.Contains(text, word) {
				t.Errorf("the AI filter is sent %q", text)
			}
		})
	}
}
