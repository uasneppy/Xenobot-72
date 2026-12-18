//go:build testtools

package modules

import (
	"fmt"
	"html"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

// TestFiltersAndBlacklistsSplitLongLists is the regression test of review B27: a /filters or /blacklists
// list over Telegram's message limit goes out as several messages, each within the limit and cut between
// two names. Before, the whole list was one message, which Telegram refuses, so the admin saw nothing.
func TestFiltersAndBlacklistsSplitLongLists(t *testing.T) {
	// 14 names of 100 code points. An ampersand takes five characters once escaped, so the list is
	// near 7,000 characters.
	names := make([]string, 0, 14)
	for i := range 14 {
		names = append(names, fmt.Sprintf("%02d", i)+strings.Repeat("&", 98))
	}
	admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}

	check := func(t *testing.T, client *moduleBotClient) {
		t.Helper()
		calls := client.callsFor("sendMessage")
		if len(calls) < 2 {
			t.Fatalf("sendMessage calls = %d, want the list in several messages", len(calls))
		}
		all := ""
		for i, call := range calls {
			text, _ := call.Params["text"].(string)
			if n := utf16Len(text); n > int64(formatting.MaxMessageLength) {
				t.Errorf("message %d is %d UTF-16 units, over %d", i, n, formatting.MaxMessageLength)
			}
			if opened, closed := strings.Count(text, "<code>"), strings.Count(text, "</code>"); opened == 0 || opened != closed {
				t.Errorf("message %d has %d <code> and %d </code>", i, opened, closed)
			}
			if mode := fmt.Sprint(call.Params["parse_mode"]); mode != formatting.HTML {
				t.Errorf("message %d parse mode = %q, want HTML", i, mode)
			}
			all += text
		}
		for _, name := range names {
			if got := strings.Count(all, "<code>"+html.EscapeString(name)+"</code>"); got != 1 {
				t.Errorf("name %s… is in the messages %d times, want once and whole", name[:2], got)
			}
		}
	}

	t.Run("filters", func(t *testing.T) {
		chatID := filterApplyChat(t)
		filterApplySeed(t, chatID, names...)
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		chat := gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "Long List Chat"}
		if err := filtersModule.filtersList(bot, newModuleMessageContext(bot, chat, admin, "/filters")); err != ext.EndGroups {
			t.Fatalf("filtersList error = %v, want EndGroups", err)
		}
		check(t, client)
	})

	t.Run("blacklists", func(t *testing.T) {
		chatID := blacklistApplyChat(t)
		blacklistApplySeed(t, chatID, "warn", names...)
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		chat := gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "Long List Chat"}
		if err := blacklistsModule.listBlacklists(bot, newModuleMessageContext(bot, chat, admin, "/blacklists")); err != ext.EndGroups {
			t.Fatalf("listBlacklists error = %v, want EndGroups", err)
		}
		check(t, client)
	})
}
