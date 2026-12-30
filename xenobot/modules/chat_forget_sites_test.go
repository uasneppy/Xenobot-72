//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// withForgetting gives the group a Message log, so that what the bot deletes on purpose leaves a tombstone.
func withForgetting(t *testing.T, chatID int64) {
	t.Helper()
	withChatProviders(t, true, true, false)
	client := modRedisClient()
	mreqSwap(t, &chatRedisClient, func() *redis.Client { return client })
	chatConvCleanup(t, chatID)
	if err := chatconv.SetLogEnabled(t.Context(), chatID, true, 1); err != nil {
		t.Fatalf("SetLogEnabled: %v", err)
	}
}

// wantForgotten fails unless the AI was told to forget every one of ids and none of kept.
func wantForgotten(t *testing.T, chatID int64, ids []int64, kept ...int64) {
	t.Helper()
	for _, id := range slices.Concat(ids, kept) {
		forgotten, err := chatSummaryAIForgotten(context.Background(), chatRedisClient(), chatID, id)
		if err != nil {
			t.Fatalf("tombstone of %d: %v", id, err)
		}
		if want := slices.Contains(ids, id); forgotten != want {
			t.Errorf("message %d forgotten = %v, want %v", id, forgotten, want)
		}
	}
}

// deleteLimited answers the deletion of one message with a rate limit.
type deleteLimited struct {
	gotgbot.BotClient
	messageID int64
}

func (c deleteLimited) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	if method == "deleteMessage" && params["message_id"] == c.messageID {
		return nil, &gotgbot.TelegramError{Code: 429, Description: "Too Many Requests: retry after 30"}
	}
	if ids, _ := params["message_ids"].([]int64); slices.Contains(ids, c.messageID) {
		return nil, &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message can't be deleted"}
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// TestDeletingCommandsForget: what an admin has the bot delete leaves what the AI keeps.
func TestDeletingCommandsForget(t *testing.T) {
	defer raidPosts.wait()
	admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	newChat := func(t *testing.T) (*gotgbot.Bot, gotgbot.Chat) {
		withMiniredisServer(t)
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Forget Chat"}
		withForgetting(t, chat.Id)
		return newModuleTestBot(newModuleBotClient()), chat
	}
	run := func(t *testing.T, err error) {
		t.Helper()
		if err != nil && err != ext.EndGroups {
			t.Fatalf("command error = %v", err)
		}
	}

	t.Run("purge", func(t *testing.T) {
		defer raidPosts.wait()
		bot, chat := newChat(t)
		run(t, purgesModule.purge(bot, newPurgeReplyContext(bot, chat, admin, "/purge", 105, 101)))
		wantForgotten(t, chat.Id, []int64{101, 102, 103, 104}, 100, 106)
	})
	t.Run("purgefrom and purgeto", func(t *testing.T) {
		defer raidPosts.wait()
		bot, chat := newChat(t)
		run(t, purgesModule.purgeFrom(bot, newPurgeReplyContext(bot, chat, admin, "/purgefrom", 210, 201)))
		run(t, purgesModule.purgeTo(bot, newPurgeReplyContext(bot, chat, admin, "/purgeto", 211, 203)))
		wantForgotten(t, chat.Id, []int64{201, 202, 203}, 200, 204)
	})
	t.Run("del", func(t *testing.T) {
		defer raidPosts.wait()
		bot, chat := newChat(t)
		lastMessagesSeed(t, chat.Id, 42, deletionNow(), 100, 101)
		run(t, purgesModule.delCmd(bot, newPurgeReplyContext(bot, chat, admin, "/del", 105, 101)))
		wantForgotten(t, chat.Id, []int64{101}, 100)
		wantLastMessages(t, chat.Id, 42, 100)
	})
	// The members' last-messages lists: 42 wrote the replied message, 43's lines are known from the log and 44's from
	// nowhere.
	last := func(t *testing.T, chat gotgbot.Chat, first int64) (want func(gone ...int64)) {
		t.Helper()
		lastMessagesSeed(t, chat.Id, 42, deletionNow(), first-1, first, first+3)
		lastMessagesSeed(t, chat.Id, 43, deletionNow(), first-2, first+1)
		lastMessagesSeed(t, chat.Id, 44, deletionNow(), first+2)
		for id, userID := range map[int64]int64{first - 2: 43, first + 1: 43} {
			if err := chatLogRecord(chatRedisClient(), chat.Id, chatLogEntry{MessageID: id, UserID: userID, Name: "Bo", Text: "x"}); err != nil {
				t.Fatal(err)
			}
		}
		return func(gone ...int64) {
			t.Helper()
			for userID, ids := range map[int64][]int64{42: {first - 1, first, first + 3}, 43: {first - 2, first + 1}, 44: {first + 2}} {
				kept := slices.DeleteFunc(ids, func(id int64) bool { return userID != 44 && slices.Contains(gone, id) })
				wantLastMessages(t, chat.Id, userID, kept...)
			}
		}
	}
	t.Run("purge and the last messages", func(t *testing.T) {
		defer raidPosts.wait()
		bot, chat := newChat(t)
		want := last(t, chat, 101)
		run(t, purgesModule.purge(bot, newPurgeReplyContext(bot, chat, admin, "/purge", 105, 101)))
		want(101, 102, 103, 104)
	})
	t.Run("a purge that failed and the last messages", func(t *testing.T) {
		defer raidPosts.wait()
		bot, chat := newChat(t)
		want := last(t, chat, 201)
		bot.BotClient.(*moduleBotClient).errors = map[string]error{"deleteMessage": errors.New("connection reset")}
		run(t, purgesModule.purge(bot, newPurgeReplyContext(bot, chat, admin, "/purge", 205, 201)))
		want()
	})
	// A purge of many messages meets rate limits; what it left in the group is still there for the clean-up button.
	for name, command := range map[string]int64{"a purge": 105, "a purge of many": 130} {
		t.Run(name+" that left a message and the last messages", func(t *testing.T) {
			defer raidPosts.wait()
			bot, chat := newChat(t)
			want := last(t, chat, 101)
			bot.BotClient = deleteLimited{bot.BotClient, 104}
			run(t, purgesModule.purge(bot, newPurgeReplyContext(bot, chat, admin, "/purge", command, 101)))
			want(101, 102, 103)
			wantForgotten(t, chat.Id, []int64{101, 102, 103}, 104)
		})
	}
	t.Run("purgefrom, purgeto and the last messages", func(t *testing.T) {
		defer raidPosts.wait()
		bot, chat := newChat(t)
		want := last(t, chat, 101)
		run(t, purgesModule.purgeFrom(bot, newPurgeReplyContext(bot, chat, admin, "/purgefrom", 110, 101)))
		run(t, purgesModule.purgeTo(bot, newPurgeReplyContext(bot, chat, admin, "/purgeto", 111, 103)))
		want(101, 102, 103)
	})
	t.Run("the delete button and the last messages", func(t *testing.T) {
		defer raidPosts.wait()
		bot, chat := newChat(t)
		want := last(t, chat, 101)
		run(t, purgesModule.deleteButtonHandler(bot, newModuleCallbackContext(bot, chat, admin,
			encodeCallbackData("deleteMsg", map[string]string{"m": "102"}))))
		want(102)
	})
	t.Run("the delete button", func(t *testing.T) {
		defer raidPosts.wait()
		bot, chat := newChat(t)
		run(t, purgesModule.deleteButtonHandler(bot, newModuleCallbackContext(bot, chat, admin,
			encodeCallbackData("deleteMsg", map[string]string{"m": "101"}))))
		wantForgotten(t, chat.Id, []int64{101}, 100)
	})

	for name, tc := range map[string]struct {
		text string
		call func(*gotgbot.Bot, *ext.Context) error
	}{
		"dban":  {"/dban bad", bansModule.dBan},
		"dkick": {"/dkick bad", bansModule.dkick},
		"dmute": {"/dmute bad", mutesModule.dMute},
		"dwarn": {"/dwarn bad", warnsModule.dWarnUser},
		"ban":   {"/ban bad", bansModule.ban}, // deletes nothing
	} {
		t.Run(name, func(t *testing.T) {
			defer raidPosts.wait()
			withMiniredisServer(t)
			s := newModerationGoldenSite(t)
			withForgetting(t, s.chat.Id)
			lastMessagesSeed(t, s.chat.Id, 42, s.now, 302, 303)
			run(t, tc.call(s.bot, s.commandCtx(tc.text, true, false)))
			if name == "ban" {
				wantForgotten(t, s.chat.Id, nil, 303)
				wantLastMessages(t, s.chat.Id, 42, 302, 303)
				return
			}
			wantForgotten(t, s.chat.Id, []int64{303}, 302)
			wantLastMessages(t, s.chat.Id, 42, 302)
		})
	}
}

// TestDeletingRulesForget: so does what the rules delete after it was logged.
func TestDeletingRulesForget(t *testing.T) {
	t.Run("the earlier messages of a flood", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		withForgetting(t, env.group)
		t.Cleanup(func() { db.DB.Where("chat_id = ?", env.group).Delete(&models.AntifloodSettings{}) })
		if err := antiflood.SetFlood(env.group, 3); err != nil {
			t.Fatalf("SetFlood: %v", err)
		}
		if err := antiflood.SetFloodMsgDel(env.group, true); err != nil {
			t.Fatalf("SetFloodMsgDel: %v", err)
		}
		member := env.member()
		var ids []int64
		muted, forgottenFirst := false, false
		env.bot.BotClient = &reportHook{BotClient: env.bot.BotClient, before: func(method string) {
			if method == "restrictChatMember" {
				muted = true
				forgottenFirst, _ = chatSummaryAIForgotten(context.Background(), chatRedisClient(), env.group, ids[0])
			}
		}}
		for range 4 {
			update := env.message(member, "hello")
			env.process(update)
			ids = append(ids, update.Message.MessageId)
		}
		if !muted || forgottenFirst {
			t.Errorf("muted %v, forgotten before that %v: the clean-up may not hold up the mute", muted, forgottenFirst)
		}
		// The fourth was never logged: its update was marked while it was handled.
		wantForgotten(t, env.group, ids[:3], ids[3])
		wantLastMessages(t, env.group, member.Id)
	})

	t.Run("a blocked forward and the album it is in", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		withForgetting(t, env.group)
		marked := false
		env.dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, func(_ *gotgbot.Bot, ctx *ext.Context) error {
			marked = updateRemovedByModeration(ctx)
			return ext.ContinueGroups
		}), chatLogGroup)
		member := env.member()
		env.process(env.message(member, "hello"))
		if marked {
			t.Fatal("an ordinary message is marked")
		}
		env.forward(member)
		if !marked {
			t.Error("the message log still sees a blocked forward")
		}
		ids := env.album(member, "a1", 2)
		update := env.photo(member, "a1", "")
		update.Message.ForwardOrigin = channelOrigin(env.source)
		env.process(update)
		wantForgotten(t, env.group, ids)
		if got := lastMessagesOf(t, env.group, member.Id); len(got) != 1 {
			t.Errorf("remembered %v, want the ordinary message alone", got)
		}
	})

	t.Run("a message that deletes itself", func(t *testing.T) {
		env := newSelfDestructEnv(t, 60)
		withForgetting(t, env.chat.Id)
		setNow := selfDestructClock(t, env.now)
		member := env.member()
		first := env.sendMember(&member, func(m *gotgbot.Message) { m.Text = "hello" })
		second := env.sendMember(&member, func(m *gotgbot.Message) { m.Text = "again" })
		memberDeleteTestFlush(t)
		env.pass()
		wantForgotten(t, env.chat.Id, nil, first, second)
		setNow(env.now.Add(61 * time.Second))
		env.pass()
		wantForgotten(t, env.chat.Id, []int64{first, second})
	})

	t.Run("a message edited too late, and no notice", func(t *testing.T) {
		env := newMemberDeletionEnv(t)
		withForgetting(t, env.chat.Id)
		env.storeMemberRule(deletion.KindMemberEdited, memberEditedRuleDelay)
		if err := deletion.SetRule(t.Context(), env.chat.Id, deletion.KindPinned, 0); err != nil {
			t.Fatalf("SetRule: %v", err)
		}
		env.primeAdminCache()
		member := env.member()
		id, pin := env.lateEdit(&member, 90, nil), env.sendPin()
		env.wantDeletedOnce(id)
		env.wantDeletedOnce(pin)
		wantForgotten(t, env.chat.Id, []int64{id}, pin)
	})
}
