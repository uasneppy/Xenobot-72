//go:build testtools

package modules

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/filters"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// withoutModRedis makes the punishment claim and the view memory see no Redis.
func withoutModRedis(t *testing.T) {
	t.Helper()
	mreqSwap(t, &modRedisClient, func() *redis.Client { return nil })
}

func TestModClaimAndViewSeen(t *testing.T) {
	mr := withMiniredisServer(t)
	chat := uniqueModuleChatID()

	if !modClaimPunish(chat, "m:1", false) || modClaimPunish(chat, "m:1", true) || modClaimPunish(chat, "m:1", false) {
		t.Fatal("the first claim of an item wins and every later one loses")
	}
	if !modClaimPunish(chat, "m:2", true) || !modClaimPunish(chat+1, "m:1", false) {
		t.Fatal("another item and another chat have their own claims")
	}
	if ttl := mr.TTL(modDoneKey(chat, "m:1")); ttl != 48*time.Hour {
		t.Fatalf("claim TTL = %v, want 48h", ttl)
	}

	if modViewSeen(chat, 7, "aa") || !modViewSeen(chat, 7, "aa") {
		t.Fatal("a stored hash is seen the second time only")
	}
	if modViewSeen(chat, 7, "bb") || !modViewSeen(chat, 7, "bb") {
		t.Fatal("a changed hash replaces the stored one")
	}
	if ttl := mr.TTL(modViewKey(chat, 7)); ttl != 48*time.Hour {
		t.Fatalf("view TTL = %v, want 48h", ttl)
	}
	modViewForget(chat, 7)
	if modViewSeen(chat, 7, "bb") {
		t.Fatal("a forgotten hash is not seen")
	}

	mr.SetError("boom")
	if !modClaimPunish(chat, "m:9", false) || modClaimPunish(chat, "m:9", true) || modViewSeen(chat, 9, "aa") {
		t.Fatal("a Redis error claims for a new message only and sees nothing")
	}
	mr.SetError("")
	withoutModRedis(t)
	if !modClaimPunish(chat, "m:1", false) || modClaimPunish(chat, "m:1", true) || modViewSeen(chat, 7, "bb") {
		t.Fatal("without Redis a new message claims, an edit does not and nothing is seen")
	}
}

// onceEnv is the forward blocklist environment with the blacklist, antiflood and filters loaded, so
// every watcher that a message or an edit can reach runs.
type onceEnv struct{ *fwdWatchEnv }

// newOnceEnv blacklists "spam" with action blacklistAction and lists the source with fwdAction.
func newOnceEnv(t *testing.T, fwdAction, blacklistAction string) *onceEnv {
	t.Helper()
	env := &onceEnv{newFwdWatchEnv(t, fwdAction)}
	manualRecordsCleanup(t, env.group)
	botSiteWarnsCleanup(t, env.group)
	t.Cleanup(func() {
		if err := blacklists.RemoveAllBlacklist(env.group); err != nil {
			t.Errorf("RemoveAllBlacklist: %v", err)
		}
	})
	if err := blacklists.AddBlacklist(env.group, "spam"); err != nil {
		t.Fatalf("AddBlacklist: %v", err)
	}
	if err := blacklists.SetBlacklistAction(env.group, blacklistAction); err != nil {
		t.Fatalf("SetBlacklistAction: %v", err)
	}
	LoadBlacklists(env.dispatcher)
	LoadAntiflood(env.dispatcher)
	LoadFilters(env.dispatcher)
	return env
}

// message is a member's message dated now.
func (e *onceEnv) message(from gotgbot.User, text string) *gotgbot.Update {
	update := e.messageUpdate(e.groupChat, &from, text)
	update.Message.Date = deletionNow().Unix()
	return update
}

// edit is msg edited to text, delivered as Telegram does.
func (e *onceEnv) edit(msg gotgbot.Message, text string) *gotgbot.Update {
	msg.Text = text
	msg.EditDate = deletionNow().Unix()
	return &gotgbot.Update{UpdateId: e.updateID(), EditedMessage: &msg}
}

func (e *onceEnv) wantDeletes(t *testing.T, want ...int64) {
	t.Helper()
	got := e.deletedIDs()
	if len(got) != len(want) {
		t.Fatalf("deleted %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("deleted %v, want %v", got, want)
		}
	}
}

// wantPunishments fails unless the bot's ban, restrict and unban calls are exactly these methods.
func (e *onceEnv) wantPunishments(t *testing.T, want ...string) {
	t.Helper()
	var got []string
	for _, call := range e.writes(e.group) {
		got = append(got, call.Method)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("punishments = %v, want %v", got, want)
	}
}

func TestEditedMessagesAndOnePunishment(t *testing.T) {
	t.Run("an edit into a blocked word is punished once", func(t *testing.T) {
		env := newOnceEnv(t, "none", "mute")
		member := env.member()
		first := env.message(member, "hello")
		env.process(first)
		env.wantDeletes(t)

		env.process(env.edit(*first.Message, "spam"))
		env.wantDeletes(t, first.Message.MessageId)
		env.wantPunishments(t, "restrictChatMember")

		env.process(env.edit(*first.Message, "more spam"))
		env.wantDeletes(t, first.Message.MessageId, first.Message.MessageId)
		env.wantPunishments(t, "restrictChatMember")
		// The second edit lost the claim but deleted the message: it is a delete record.
		autoRows(t, env.group, member.Id, "mute blacklist rule 0", "delete blacklist rule 0")
	})

	t.Run("a forward matching both lists is muted once", func(t *testing.T) {
		env := newOnceEnv(t, "mute", "ban")
		member := env.member()
		update := env.forwardUpdate(env.groupChat, &member, channelOrigin(env.source))
		update.Message.Text = "spam"
		env.process(update)
		env.wantPunishments(t, "restrictChatMember")
	})

	t.Run("a forward list with no action leaves the blacklist's punishment", func(t *testing.T) {
		env := newOnceEnv(t, "none", "ban")
		member := env.member()
		update := env.forwardUpdate(env.groupChat, &member, channelOrigin(env.source))
		update.Message.Text = "spam"
		env.process(update)
		env.wantPunishments(t, "banChatMember")
	})

	t.Run("a forward whose punishment is taken leaves the member unlatched", func(t *testing.T) {
		env := newOnceEnv(t, "mute", "ban")
		member := env.member()
		taken := env.forwardUpdate(env.groupChat, &member, channelOrigin(env.source))
		modClaimPunish(env.group, raidAIItemKey(taken.Message), false)
		env.process(taken)
		env.wantPunishments(t)
		autoRows(t, env.group, member.Id, "delete fwdblock rule 0")
		env.process(env.forwardUpdate(env.groupChat, &member, channelOrigin(env.source)))
		env.wantPunishments(t, "restrictChatMember")
	})

	t.Run("no redis: a new message is punished, an edit only deleted", func(t *testing.T) {
		env := newOnceEnv(t, "none", "mute")
		withoutModRedis(t)
		member := env.member()
		first := env.message(member, "spam")
		env.process(first)
		env.wantPunishments(t, "restrictChatMember")
		env.process(env.edit(*first.Message, "spam again"))
		env.wantDeletes(t, first.Message.MessageId, first.Message.MessageId)
		env.wantPunishments(t, "restrictChatMember")
	})

	t.Run("an edit older than the drop age is ignored", func(t *testing.T) {
		env := newOnceEnv(t, "none", "mute")
		member := env.member()
		old := env.message(member, "hello")
		old.Message.Date = deletionNow().Add(-deletionDropAge - time.Hour).Unix()
		env.process(env.edit(*old.Message, "spam"))
		env.wantDeletes(t)
		env.wantPunishments(t)
	})

	t.Run("exempt senders stay exempt on edits", func(t *testing.T) {
		env := newOnceEnv(t, "none", "mute")
		approved := env.member()
		if err := approvals.AddApprovedUser(env.group, approved.Id, env.owner, ""); err != nil {
			t.Fatalf("approve: %v", err)
		}
		t.Cleanup(func() { _ = approvals.RemoveAllApprovedUsers(env.group) })
		env.process(env.edit(*env.message(approved, "hello").Message, "spam"))
		env.process(env.edit(*env.message(gotgbot.User{Id: env.owner, FirstName: "Owner"}, "hello").Message, "spam"))

		anonymous := env.message(gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group"}, "hello").Message
		anonymous.SenderChat = &env.groupChat
		env.process(env.edit(*anonymous, "spam"))

		linked := env.message(gotgbot.User{Id: 777000, FirstName: "Telegram"}, "hello").Message
		linked.SenderChat = &gotgbot.Chat{Id: env.source, Type: "channel", Title: "Linked"}
		linked.IsAutomaticForward = true
		env.process(env.edit(*linked, "spam"))

		env.wantDeletes(t)
		env.wantPunishments(t)
	})

	t.Run("antiflood and filters ignore edits", func(t *testing.T) {
		env := newOnceEnv(t, "none", "mute")
		resetAntifloodState(t)
		t.Cleanup(func() {
			db.DB.Where("chat_id = ?", env.group).Delete(&models.AntifloodSettings{})
			dbcache.DeleteCache(dbcache.CacheKey("antiflood", env.group))
			resetAntifloodState(t)
		})
		if err := antiflood.SetFlood(env.group, 3); err != nil {
			t.Fatalf("SetFlood: %v", err)
		}
		if err := filters.AddFilter(env.group, "hello", "filter reply", "", nil, 1); err != nil {
			t.Fatalf("AddFilter: %v", err)
		}
		t.Cleanup(func() { _ = filters.RemoveAllFilters(env.group) })
		member := env.member()
		msg := env.message(member, "x").Message
		for range 20 {
			env.process(env.edit(*msg, "hello"))
		}
		if _, _, sent := env.activity(env.group); sent != 0 {
			t.Fatalf("the bot sent %d messages for edits, want none", sent)
		}
		env.wantDeletes(t)
		env.wantPunishments(t)
	})
}

// onceAI is an AI spam dispatcher over a fresh group with the provider stand-in counting requests.
type onceAI struct {
	bot        *gotgbot.Bot
	client     *moduleBotClient
	dispatcher *ext.Dispatcher
	chat       gotgbot.Chat
	requests   *atomic.Int32
	fail       *atomic.Bool
	mu         *sync.Mutex
	bodies     *[]string
}

func newOnceAI(t *testing.T, probability float64) *onceAI {
	t.Helper()
	resetAISpamRuntime()
	t.Cleanup(resetAISpamRuntime)
	withAISpamTestConfig(t, "typesafe-test-key", true, 0)
	withMiniredisServer(t)
	mreqSwap(t, &raidSettingsLookup, func(context.Context, int64) (*models.ChatRaidDetection, error) {
		return &models.ChatRaidDetection{AIEnabled: false, AIThreshold: 5}, nil
	})
	env := &onceAI{requests: &atomic.Int32{}, fail: &atomic.Bool{}, mu: &sync.Mutex{}, bodies: &[]string{}}
	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		env.requests.Add(1)
		body, _ := io.ReadAll(r.Body)
		env.mu.Lock()
		*env.bodies = append(*env.bodies, string(body))
		env.mu.Unlock()
		if env.fail.Load() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(aispamDecisionBody(probability, "scam")))
	})
	env.client = newModuleBotClient()
	env.bot = newModuleTestBot(env.client)
	env.chat = gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Edit Chat"}
	if err := aispam.SetAISpamEnabled(env.chat.Id, true); err != nil {
		t.Fatalf("SetAISpamEnabled: %v", err)
	}
	env.dispatcher = ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadAISpam(env.dispatcher)
	return env
}

func (e *onceAI) send(t *testing.T, from gotgbot.User, id int64, text string, edited bool, change func(*gotgbot.Message)) {
	t.Helper()
	msg := &gotgbot.Message{MessageId: id, Date: time.Now().Unix(), Chat: e.chat, From: &from, Text: text}
	if change != nil {
		change(msg)
	}
	update := &gotgbot.Update{UpdateId: id, Message: msg}
	if edited {
		msg.EditDate = time.Now().Unix()
		update = &gotgbot.Update{UpdateId: id, EditedMessage: msg}
	}
	aispamProcessRawUpdate(t, e.dispatcher, e.bot, update)
	waitAISpamChecks()
}

func (e *onceAI) wantRequests(t *testing.T, want int32) {
	t.Helper()
	if got := e.requests.Load(); got != want {
		t.Fatalf("provider requests = %d, want %d", got, want)
	}
}

func TestAISpamJudgesEdits(t *testing.T) {
	member := gotgbot.User{Id: 4242, FirstName: "Member"}

	t.Run("only a changed view is judged again", func(t *testing.T) {
		e := newOnceAI(t, 0.01)
		e.send(t, member, 1, "hello there", false, nil)
		e.send(t, member, 1, "hello there", true, nil)
		// A link preview changes nothing the filter reads.
		e.send(t, member, 1, "hello there", true, func(m *gotgbot.Message) {
			m.LinkPreviewOptions = &gotgbot.LinkPreviewOptions{IsDisabled: true}
		})
		e.wantRequests(t, 1)
		e.send(t, member, 1, "hello world", true, nil)
		e.wantRequests(t, 2)

		e.mu.Lock()
		defer e.mu.Unlock()
		if last := (*e.bodies)[len(*e.bodies)-1]; !strings.Contains(last, `"messages_last_hour":1`) {
			t.Fatalf("an edit grew the sender's hourly count: %s", last)
		}
	})

	t.Run("a failed check forgets the view", func(t *testing.T) {
		e := newOnceAI(t, 0.01)
		e.fail.Store(true)
		e.send(t, member, 1, "hello", false, nil)
		e.fail.Store(false)
		e.send(t, member, 1, "hello", true, nil)
		e.wantRequests(t, 2)
	})

	t.Run("an edit older than the drop age is ignored", func(t *testing.T) {
		e := newOnceAI(t, 0.99)
		e.send(t, member, 1, "hello", true, func(m *gotgbot.Message) {
			m.Date = time.Now().Add(-deletionDropAge - time.Hour).Unix()
		})
		e.wantRequests(t, 0)
	})

	t.Run("an edit is deleted, and takes no claim", func(t *testing.T) {
		e := newOnceAI(t, 0.99)
		e.send(t, member, 1, "BUY COINS", true, nil)
		e.wantRequests(t, 1)
		if len(e.client.callsFor("deleteMessage")) != 1 {
			t.Fatal("a flagged edit must be deleted")
		}
		if !modClaimPunish(e.chat.Id, "m:1", true) {
			t.Fatal("an AI delete must not take the punishment claim")
		}
	})

	t.Run("exempt senders stay exempt on edits", func(t *testing.T) {
		e := newOnceAI(t, 0.99)
		e.client.responses = aispamAdminClient().responses
		e.send(t, gotgbot.User{Id: 42, FirstName: "Admin"}, 1, "BUY COINS", true, nil)
		approved := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Approved"}
		if err := approvals.AddApprovedUser(e.chat.Id, approved.Id, 1, ""); err != nil {
			t.Fatalf("approve: %v", err)
		}
		t.Cleanup(func() { _ = approvals.RemoveAllApprovedUsers(e.chat.Id) })
		e.send(t, approved, 2, "BUY COINS", true, nil)
		e.send(t, gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group"}, 3, "BUY COINS", true,
			func(m *gotgbot.Message) { m.SenderChat = &e.chat })
		e.send(t, gotgbot.User{Id: 777000, FirstName: "Telegram"}, 4, "BUY COINS", true, func(m *gotgbot.Message) {
			m.SenderChat = &gotgbot.Chat{Id: e.chat.Id - 1, Type: "channel"}
			m.IsAutomaticForward = true
		})
		e.wantRequests(t, 0)
	})
}
