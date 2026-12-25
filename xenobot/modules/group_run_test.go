//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// withFastGroupRuns installs a walk pacer with a 1 ms interval for the test and ends its claims with it.
func withFastGroupRuns(t *testing.T) {
	t.Helper()
	opts := groupRunPacerOptions
	opts.Interval, opts.RetryAfterUnit = time.Millisecond, time.Millisecond
	mreqSwap(t, &groupRunPacer, ratelimit.NewTelegramPacer(opts))
	t.Cleanup(func() { groupRunsRested(t) })
}

// groupRunsRested waits for the walks in flight and ends every rest, as if groupRunCooldown had passed.
func groupRunsRested(t *testing.T) {
	t.Helper()
	groupRunJobs.wait()
	groupRunClaims.Lock()
	clear(groupRunClaims.until)
	groupRunClaims.Unlock()
	if client := raidRedis(); client != nil {
		keys, _ := client.Keys(context.Background(), "xenobot:grouprun:{*").Result()
		for _, key := range keys {
			if len(key) < 5 || key[len(key)-5:] != ":last" {
				client.Del(context.Background(), key)
			}
		}
	}
}

func groupRunSite(t *testing.T, members int) (*moduleBotClient, *gotgbot.Bot, gotgbot.Chat) {
	t.Helper()
	withRealLocales(t)
	withMiniredisServer(t)
	withFastGroupRuns(t)
	client := newModuleBotClient()
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Big Chat"}
	ids := make([]int64, members)
	for i := range ids {
		ids[i] = int64(5000 + i)
	}
	seedChatUsers(t, chat.Id, ids...)
	return client, newModuleTestBot(client), chat
}

func groupRunSaid(key string) string {
	return settingsText(i18n.MustNewTranslator("uk"), key)
}

// TestUnbanAllRunsOnce: however often the owner presses Yes, and on whichever replica, the group's members are
// walked once, and the press does not wait for it.
func TestUnbanAllRunsOnce(t *testing.T) {
	client, bot, chat := groupRunSite(t, 10)
	yes := encodeCallbackData("unbanall", map[string]string{"a": "yes"})
	press := func() {
		if err := bansModule.unbanAllCallback(bot, newModuleCallbackContext(bot, chat, admin777000(), yes)); err != ext.EndGroups {
			t.Errorf("unbanAllCallback error = %v, want EndGroups", err)
		}
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(press)
	}
	wg.Wait()
	groupRunJobs.wait()
	press() // the group rests
	groupRunClaims.Lock()
	clear(groupRunClaims.until) // another replica knows of the run from Redis alone
	groupRunClaims.Unlock()
	press()
	groupRunJobs.wait()
	if calls := client.callsFor("unbanChatMember"); len(calls) != 10 {
		t.Fatalf("unbanChatMember calls = %d, want one for each of the 10 members", len(calls))
	}
	busy := 0
	for _, call := range client.callsFor("answerCallbackQuery") {
		if call.Params["text"] == groupRunSaid("common_group_run_busy") {
			busy++
		}
	}
	if busy != 21 {
		t.Fatalf("presses refused = %d, want all but the first of 22", busy)
	}
	edits := client.callsFor("editMessageText")
	if len(edits) != 2 || edits[0].Params["text"] != groupRunSaid("bans_unbanall_running") {
		t.Fatalf("edits = %+v, want the running text, then the result", edits)
	}
	if markup, _ := edits[0].Params["reply_markup"].(gotgbot.InlineKeyboardMarkup); len(markup.InlineKeyboard) != 0 {
		t.Fatalf("the running card keeps the buttons %+v", markup.InlineKeyboard)
	}
}

// TestZombiesIsBounded: one scan at a time, at most groupRunMaxMembers a scan, the next goes on from there.
func TestZombiesIsBounded(t *testing.T) {
	client, bot, chat := groupRunSite(t, 10)
	mreqSwap(t, &groupRunMaxMembers, 6)
	scan := func() {
		if err := miscModule.zombies(bot, newModuleMessageContext(bot, chat, admin777000(), "/zombies")); err != ext.EndGroups {
			t.Fatalf("zombies error = %v, want EndGroups", err)
		}
		groupRunJobs.wait()
	}
	visited := func() map[string]int {
		seen := map[string]int{}
		for _, call := range client.callsFor("getChatMember") {
			if id := fmt.Sprint(call.Params["user_id"]); len(id) == 4 && id[0] == '5' {
				seen[id]++
			}
		}
		return seen
	}
	scan()
	scan()
	if seen := visited(); len(seen) != 6 {
		t.Fatalf("members read = %v, want the first 6 and none by the second command", seen)
	}
	groupRunsRested(t)
	scan()
	if seen := visited(); len(seen) != 10 {
		t.Fatalf("members read after the next scan = %v, want all 10", seen)
	}
}

// groupRunLimitedClient answers every call of method after the first with a long 429.
type groupRunLimitedClient struct {
	*moduleBotClient
	method string
}

func (c groupRunLimitedClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (raw json.RawMessage, err error) {
	raw, err = c.moduleBotClient.RequestWithContext(ctx, token, method, params, opts)
	if method == c.method && len(c.callsFor(method)) > 1 {
		return nil, &gotgbot.TelegramError{Code: 429, ResponseParams: &gotgbot.ResponseParameters{RetryAfter: 30000}}
	}
	return raw, err
}

func TestGroupRunsStopAtARateLimit(t *testing.T) {
	t.Run("unbanall", func(t *testing.T) {
		client, bot, chat := groupRunSite(t, 10)
		bot.BotClient = groupRunLimitedClient{client, "unbanChatMember"}
		yes := encodeCallbackData("unbanall", map[string]string{"a": "yes"})
		if err := bansModule.unbanAllCallback(bot, newModuleCallbackContext(bot, chat, admin777000(), yes)); err != ext.EndGroups {
			t.Fatalf("unbanAllCallback error = %v, want EndGroups", err)
		}
		groupRunJobs.wait()
		if calls := client.callsFor("unbanChatMember"); len(calls) != 2 {
			t.Fatalf("unbanChatMember calls = %d, want none after the 429", len(calls))
		}
		if last := groupRunResume(t.Context(), chat.Id, groupRunUnbanAll); last != 5000 {
			t.Fatalf("the next run goes on after %d, want after 5000, the last one done", last)
		}
		// The limit is that group's alone.
		if err := groupRunCall(t.Context(), uniqueModuleChatID(), func(context.Context) error { return nil }); err != nil {
			t.Fatalf("a call of another group = %v, want it made", err)
		}
	})
	t.Run("purge", func(t *testing.T) {
		client, bot, chat := groupRunSite(t, 0)
		bot.BotClient = groupRunLimitedClient{client, "deleteMessages"}
		if err := purgesModule.purge(bot, newPurgeReplyContext(bot, chat, admin777000(), "/purge", 1101, 101)); err != ext.EndGroups {
			t.Fatalf("purge error = %v, want EndGroups", err)
		}
		if calls := client.callsFor("deleteMessages"); len(calls) != 2 {
			t.Fatalf("deleteMessages calls = %d, want none after the 429", len(calls))
		}
	})
}

// TestPurgeCallsAreFew: the largest purge takes ten calls and the one that tries the first message, and a group has
// one purge at a time.
func TestPurgeCallsAreFew(t *testing.T) {
	client, bot, chat := groupRunSite(t, 0)
	purge := func() {
		t.Helper()
		if err := purgesModule.purge(bot, newPurgeReplyContext(bot, chat, admin777000(), "/purge", 1101, 101)); err != ext.EndGroups {
			t.Fatalf("purge error = %v, want EndGroups", err)
		}
	}
	release, ok := claimGroupRun(chat.Id, groupRunPurge)
	if !ok {
		t.Fatal("the group's first purge was refused")
	}
	purge()
	sends := client.callsFor("sendMessage")
	if len(client.callsFor("deleteMessage")) != 0 || len(sends) != 1 || sends[0].Params["text"] != groupRunSaid("common_group_run_busy") {
		t.Fatalf("a second purge at the same time was not refused: %+v", sends)
	}
	release(0)
	purge()
	purge() // no rest between two purges
	if many := len(client.callsFor("deleteMessages")); many != 20 {
		t.Fatalf("deleteMessages calls = %d, want 10 for each purge of 1000", many)
	}
}
