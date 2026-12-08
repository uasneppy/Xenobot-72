//go:build testtools

package modules

import (
	"context"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// moderatedMarkHandler stands in for a moderation watcher of an earlier group: it marks every message of the
// chat as being removed and lets the update go on, as the blacklist, lock and antiflood watchers do.
type moderatedMarkHandler struct{ chatID int64 }

func (h moderatedMarkHandler) CheckUpdate(_ *gotgbot.Bot, ctx *ext.Context) bool {
	return ctx.EffectiveMessage != nil && ctx.EffectiveMessage.Chat.Id == h.chatID
}

func (h moderatedMarkHandler) HandleUpdate(_ *gotgbot.Bot, ctx *ext.Context) error {
	markUpdateModerated(ctx)
	return ext.ContinueGroups
}

func (h moderatedMarkHandler) Name() string { return "moderated-mark" }

// TestModerationWatchersMarkTheUpdate (Phase 46 review WR-04): the watchers that delete a member's message in
// the update's own run and then let the update continue mark it, so a later group can tell the message is going.
// A message the watcher leaves alone is not marked.
func TestModerationWatchersMarkTheUpdate(t *testing.T) {
	t.Run("blacklist", func(t *testing.T) {
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Blacklist Chat"}
		member := gotgbot.User{Id: 42, FirstName: "Member"}
		if err := blacklists.AddBlacklist(chat.Id, "spam"); err != nil {
			t.Fatal(err)
		}
		if err := blacklists.SetBlacklistAction(chat.Id, "none"); err != nil {
			t.Fatal(err)
		}
		hit := newModuleMessageContext(bot, chat, member, "this has spam inside")
		if err := blacklistsModule.blacklistWatcher(bot, hit); err != ext.ContinueGroups {
			t.Fatalf("blacklistWatcher = %v", err)
		}
		if len(client.callsFor("deleteMessage")) != 1 || !updateModerated(hit) {
			t.Errorf("a blacklisted message was deleted (%d calls) but the update is not marked", len(client.callsFor("deleteMessage")))
		}
		clean := newModuleMessageContext(bot, chat, member, "a perfectly fine message")
		if err := blacklistsModule.blacklistWatcher(bot, clean); err != ext.ContinueGroups {
			t.Fatalf("blacklistWatcher = %v", err)
		}
		if updateModerated(clean) {
			t.Error("a message the blacklist left alone was marked")
		}
	})

	t.Run("locks", func(t *testing.T) {
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Lock Chat"}
		member := gotgbot.User{Id: 42, FirstName: "Member"}
		for _, kind := range []string{"url", "media"} {
			if err := locks.UpdateLock(chat.Id, kind, true); err != nil {
				t.Fatal(err)
			}
		}
		urlCtx := newModuleMessageContext(bot, chat, member, "https://example.com")
		urlCtx.EffectiveMessage.Entities = []gotgbot.MessageEntity{{Type: "url", Offset: 0, Length: 19}}
		if err := locksModule.permHandler(bot, urlCtx); err != ext.ContinueGroups {
			t.Fatalf("permHandler = %v", err)
		}
		mediaCtx := newModuleMessageContext(bot, chat, member, "photo")
		mediaCtx.EffectiveMessage.Photo = []gotgbot.PhotoSize{{FileId: "photo-1"}}
		if err := locksModule.restHandler(bot, mediaCtx); err != ext.ContinueGroups {
			t.Fatalf("restHandler = %v", err)
		}
		if len(client.callsFor("deleteMessage")) != 2 || !updateModerated(urlCtx) || !updateModerated(mediaCtx) {
			t.Errorf("locked content was deleted (%d calls) but an update is not marked: perm=%v rest=%v",
				len(client.callsFor("deleteMessage")), updateModerated(urlCtx), updateModerated(mediaCtx))
		}
		plain := newModuleMessageContext(bot, chat, member, "hello")
		_ = locksModule.permHandler(bot, plain)
		_ = locksModule.restHandler(bot, plain)
		if updateModerated(plain) {
			t.Error("an unlocked message was marked")
		}
	})

	t.Run("antiflood", func(t *testing.T) {
		resetAntifloodState(t)
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Flood Chat"}
		member := gotgbot.User{Id: 42, FirstName: "Member"}
		if err := antiflood.SetFlood(chat.Id, 1); err != nil {
			t.Fatal(err)
		}
		if err := antiflood.SetFloodMode(chat.Id, "mute"); err != nil {
			t.Fatal(err)
		}
		first := newModuleMessageContext(bot, chat, member, "one")
		if err := antifloodModule.checkFlood(bot, first); err != ext.ContinueGroups {
			t.Fatalf("checkFlood = %v", err)
		}
		if updateModerated(first) {
			t.Error("a message under the flood limit was marked")
		}
		second := newModuleMessageContext(bot, chat, member, "two")
		second.EffectiveMessage.MessageId = 102
		if err := antifloodModule.checkFlood(bot, second); err != ext.ContinueGroups {
			t.Fatalf("checkFlood = %v", err)
		}
		if len(client.callsFor("deleteMessage")) != 1 || !updateModerated(second) {
			t.Errorf("a flood message was deleted (%d calls) but the update is not marked", len(client.callsFor("deleteMessage")))
		}
	})
}

// TestRoomMemorySkipsModeratedMessages (Phase 46 review WR-04): an ambient message the group's moderation
// removed is never sent to the provider and never becomes a note, whichever way the removal is signalled.
func TestRoomMemorySkipsModeratedMessages(t *testing.T) {
	type tc struct {
		name  string
		setup func(env *chatEnv, alice *gotgbot.User, msg *gotgbot.Message)
		// thinking runs inside the provider call, for a removal that lands while the writer is working.
		thinking func(env *chatEnv, msg *gotgbot.Message)
		// calls is how many provider calls the writer may make.
		calls int
		want  string
	}
	cases := []tc{
		{name: "a watcher marked the update", setup: func(env *chatEnv, _ *gotgbot.User, _ *gotgbot.Message) {
			env.dispatcher.AddHandlerToGroup(moderatedMarkHandler{chatID: env.chatID}, 7)
		}},
		{name: "a marker written by a later removal before the writer starts", setup: func(env *chatEnv, _ *gotgbot.User, msg *gotgbot.Message) {
			chatMarkModerated(env.chatID, msg.MessageId)
		}},
		{name: "a marker that lands while the provider thinks", thinking: func(env *chatEnv, msg *gotgbot.Message) {
			chatMarkModerated(env.chatID, msg.MessageId)
		}, calls: 1},
		{name: "a marker of another message changes nothing", setup: func(env *chatEnv, _ *gotgbot.User, msg *gotgbot.Message) {
			chatMarkModerated(env.chatID, msg.MessageId+1000)
		}, calls: 1, want: "Keeps bees"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newRoomMemoryEnv(t)
			alice := env.member("Alice")
			msg := env.message(alice, roomTalk)
			if c.setup != nil {
				c.setup(env, alice, msg)
			}
			env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
				if c.thinking != nil {
					c.thinking(env, msg)
				}
				return chatAnswer{Text: `{"notes":["Keeps bees"]}`}, nil
			})
			env.deliver(msg)
			if got := len(env.provider.calls()); got != c.calls {
				t.Errorf("provider calls = %d, want %d", got, c.calls)
			}
			if got := roomNotes(t, env, alice); got != c.want {
				t.Errorf("notes = %q, want %q", got, c.want)
			}
		})
	}

	t.Run("an unreadable marker never captures", func(t *testing.T) {
		env := newRoomMemoryEnv(t)
		alice := env.member("Alice")
		msg := env.message(alice, roomTalk)
		env.mr.Close()
		if !chatIsModerated(context.Background(), env.rc, env.chatID, msg.MessageId) {
			t.Error("a marker that cannot be read counts as not moderated")
		}
	})
}

// TestAsyncModerationWritesTheMarker (Phase 46 review WR-04): the removals that happen after their update ended
// (a member requirement's delete, an AI spam verdict's delete) write the marker before they delete.
func TestAsyncModerationWritesTheMarker(t *testing.T) {
	t.Run("member requirements", func(t *testing.T) {
		env := newChatEnv(t)
		member := env.member("Alice")
		c := memberReqCase{
			Chat: gotgbot.Chat{Id: env.chatID, Type: "supergroup"}, User: *member, Source: memberReqFromMessage,
			MessageID: 777, MessageDate: 1, Settings: &models.ChatRequirements{DeleteMessages: true},
		}
		memberReqDeleteMessage(context.Background(), env.bot, c)
		if !env.mr.Exists(chatModeratedKey(env.chatID, 777)) {
			t.Error("a requirement delete wrote no moderation marker")
		}
		off := c
		off.MessageID = 778
		off.Settings = &models.ChatRequirements{}
		memberReqDeleteMessage(context.Background(), env.bot, off)
		if env.mr.Exists(chatModeratedKey(env.chatID, 778)) {
			t.Error("a message the requirements do not delete was marked")
		}
	})

	t.Run("ai spam verdict", func(t *testing.T) {
		withModerationGoldenLocales(t)
		e := newAISpamNoticeEnv(t)
		id := e.spam(t, noticeGoldenTarget, 0)
		e.wantDeleted(t, id)
		if !e.redis.Exists(chatModeratedKey(e.chat.Id, id)) {
			t.Error("an AI spam deletion wrote no moderation marker")
		}
	})
}
