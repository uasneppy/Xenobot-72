//go:build testtools

package modules

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
)

// lastMessagesOf returns the message IDs remembered of a person, oldest first.
func lastMessagesOf(t *testing.T, chatID, userID int64) []int64 {
	t.Helper()
	raw, err := modRedisClient().ZRange(t.Context(), lastMessagesKey(chatID, userID), 0, -1).Result()
	if err != nil {
		t.Fatalf("read the last messages: %v", err)
	}
	ids := make([]int64, 0, len(raw))
	for _, s := range raw {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			t.Fatalf("remembered %q, want message IDs only", s)
		}
		ids = append(ids, id)
	}
	return ids
}

func wantLastMessages(t *testing.T, chatID, userID int64, want ...int64) {
	t.Helper()
	if got := lastMessagesOf(t, chatID, userID); !slices.Equal(got, want) {
		t.Fatalf("remembered %v, want %v", got, want)
	}
}

// lastMessagesSeed remembers messages of a person sent at one moment.
func lastMessagesSeed(t *testing.T, chatID, userID int64, at time.Time, ids ...int64) {
	t.Helper()
	for _, id := range ids {
		if err := modRedisClient().ZAdd(t.Context(), lastMessagesKey(chatID, userID),
			redis.Z{Score: float64(at.Unix()), Member: id}).Err(); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
}

func TestLastMessagesRemembered(t *testing.T) {
	t.Run("the last 50 per person and group for 47 hours", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		member, other := env.member(), env.member()
		var ids []int64
		for range lastMessagesKept + 2 {
			update := env.message(member, "hello")
			env.process(update)
			ids = append(ids, update.Message.MessageId)
		}
		photo := env.photo(other, "", "")
		env.process(photo)
		wantLastMessages(t, env.group, member.Id, ids[2:]...)
		wantLastMessages(t, env.group, other.Id, photo.Message.MessageId)
		if ttl := modRedisClient().TTL(t.Context(), lastMessagesKey(env.group, member.Id)).Val(); ttl != 47*time.Hour {
			t.Errorf("remembered for %v, want 47h", ttl)
		}
		if n := lastMessagesCount(env.group, member.Id, deletionNow()); n != lastMessagesKept {
			t.Errorf("count = %d, want %d", n, lastMessagesKept)
		}
		// Too old for Telegram to delete.
		now := deletionNow()
		mreqSwap(t, &deletionNow, func() time.Time { return now.Add(47*time.Hour + time.Minute) })
		if n := lastMessagesCount(env.group, member.Id, deletionNow()); n != 0 {
			t.Errorf("count two days later = %d, want none", n)
		}
	})

	t.Run("an ID that is too old goes with the next message", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		member := env.member()
		env.process(env.message(member, "hello"))
		now := deletionNow()
		mreqSwap(t, &deletionNow, func() time.Time { return now.Add(46 * time.Hour) })
		second := env.message(member, "hello")
		env.process(second)
		mreqSwap(t, &deletionNow, func() time.Time { return now.Add(48 * time.Hour) })
		third := env.message(member, "hello")
		env.process(third)
		wantLastMessages(t, env.group, member.Id, second.Message.MessageId, third.Message.MessageId)
	})

	t.Run("no bot, channel, anonymous admin, service message or private chat", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		member := env.member()
		for name, change := range map[string]func(*gotgbot.Message){
			"a bot":           func(m *gotgbot.Message) { m.From = &gotgbot.User{Id: member.Id, IsBot: true} },
			"a channel":       func(m *gotgbot.Message) { m.SenderChat = &gotgbot.Chat{Id: -1005, Type: "channel"} },
			"anonymous admin": func(m *gotgbot.Message) { m.SenderChat = &env.groupChat },
			"a new title":     func(m *gotgbot.Message) { m.Text, m.NewChatTitle = "", "Title" },
			"a private chat":  func(m *gotgbot.Message) { m.Chat = gotgbot.Chat{Id: member.Id, Type: "private"} },
		} {
			update := env.message(member, "hello")
			change(update.Message)
			ctx := ext.NewContext(env.bot, update, nil)
			if err := lockdownModule.albumCollector(env.bot, ctx); err != ext.ContinueGroups {
				t.Fatalf("%s: albumCollector = %v, want ContinueGroups", name, err)
			}
			if keys := modRedisClient().Keys(t.Context(), "xenobot:mod:last:*").Val(); len(keys) != 0 {
				t.Errorf("%s was remembered: %v", name, keys)
			}
		}
	})

	t.Run("what the bot removed is not counted", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		member := env.member()
		kept := env.message(member, "hello")
		env.process(kept)
		env.album(member, "a1", 2)
		env.process(env.photo(member, "a1", "spam")) // removes the album
		env.process(env.photo(member, "a1", ""))     // a late item goes too
		env.process(env.message(member, "spam"))
		wantLastMessages(t, env.group, member.Id, kept.Message.MessageId)
	})

	t.Run("a group whose messages delete themselves", func(t *testing.T) {
		withMiniredisServer(t)
		chatID, userID := uniqueModuleChatID(), uniqueLinkOwnerID()
		deletionCleanup(t, chatID)
		if err := deletion.SetRule(t.Context(), chatID, deletion.KindMemberSelfDestruct, 600); err != nil {
			t.Fatalf("SetRule: %v", err)
		}
		now := deletionNow()
		lastMessagesSeed(t, chatID, userID, now.Add(-11*time.Minute), 1, 2)
		lastMessagesSeed(t, chatID, userID, now.Add(-time.Minute), 3)
		if n := lastMessagesCount(chatID, userID, now); n != 1 {
			t.Errorf("count = %d, want the one that is still there", n)
		}
	})

	t.Run("nothing without Redis", func(t *testing.T) {
		env := newAlbumEnv(t, "none", "mute")
		member := env.member()
		withoutModRedis(t)
		env.process(env.message(member, "hello"))
		if n := lastMessagesCount(env.group, member.Id, deletionNow()); n != 0 {
			t.Errorf("count = %d, want none", n)
		}
	})
}
