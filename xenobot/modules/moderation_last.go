package modules

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
)

// The last messages of each person in each group (Phase 58): their IDs and dates and nothing else, written
// by the collector of handler group -4 so that an admin can delete them after a ban (moderation_wipe.go).

const (
	// lastMessagesKept is how many messages are remembered per person and group.
	lastMessagesKept = 50
	// lastMessagesTTL is how long one is remembered; Telegram lets a bot delete it for 48 hours.
	lastMessagesTTL = 47 * time.Hour
)

// lastMessagesKey is a sorted set of message IDs scored by the messages' own dates.
func lastMessagesKey(chatID, userID int64) string {
	return fmt.Sprintf("xenobot:mod:last:{%d}:%d", chatID, userID)
}

// lastMessageNote remembers a message of a person: no bot, no channel or anonymous admin, no service
// message and none the forward blocklist has just removed. It costs one pipelined round trip per message.
func lastMessageNote(b *gotgbot.Bot, ctx *ext.Context) {
	msg := ctx.EffectiveMessage
	userID, ok := raidFloodSenderCounts(b, ctx)
	if !ok || ctx.EffectiveSender.User.IsBot || !memberContentMessage(msg) || updateRemovedByModeration(ctx) {
		return
	}
	modAlbumDo(msg.Chat.Id, func(ctx context.Context, client *redis.Client) error {
		key := lastMessagesKey(msg.Chat.Id, userID)
		_, err := client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.ZAdd(ctx, key, redis.Z{Score: float64(msg.Date), Member: msg.MessageId})
			// The key lives on with every message, so what is past its time goes here.
			pipe.ZRemRangeByScore(ctx, key, "-inf", "("+strconv.FormatInt(deletionNow().Add(-lastMessagesTTL).Unix(), 10))
			pipe.ZRemRangeByRank(ctx, key, 0, -lastMessagesKept-1)
			pipe.Expire(ctx, key, lastMessagesTTL)
			return nil
		})
		return err
	})
}

// lastMessagesRange is the score range of what can still be deleted of the messages sent up to until: no
// older than Telegram allows, and in a group whose messages delete themselves no older than that.
func lastMessagesRange(chatID int64, until time.Time) *redis.ZRangeBy {
	age := lastMessagesTTL
	if delay, on := memberSelfDestructDelay(chatID); on {
		age = min(age, time.Duration(delay)*time.Second)
	}
	return &redis.ZRangeBy{
		Min: strconv.FormatInt(deletionNow().Add(-age).Unix(), 10), Max: strconv.FormatInt(until.Unix(), 10),
	}
}

// lastMessagesCount is how many of the person's messages sent up to until can be deleted.
func lastMessagesCount(chatID, userID int64, until time.Time) (n int64) {
	if userID <= 0 || modRedisClient() == nil {
		return 0
	}
	span := lastMessagesRange(chatID, until)
	modAlbumDo(chatID, func(ctx context.Context, client *redis.Client) (err error) {
		n, err = client.ZCount(ctx, lastMessagesKey(chatID, userID), span.Min, span.Max).Result()
		return err
	})
	return n
}

// lastMessagesTake removes the person's messages sent up to until from the memory and returns them, in
// one step, so of two presses one gets them. ok is false when the memory could not be read, which does
// not mean that nothing is in it.
func lastMessagesTake(chatID, userID int64, until time.Time) (taken []redis.Z, ok bool) {
	span := lastMessagesRange(chatID, until)
	var held *redis.ZSliceCmd
	ok = modAlbumDo(chatID, func(ctx context.Context, client *redis.Client) error {
		_, err := client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			key := lastMessagesKey(chatID, userID)
			held = pipe.ZRangeByScoreWithScores(ctx, key, span)
			pipe.ZRemRangeByScore(ctx, key, "-inf", span.Max)
			return nil
		})
		return err
	})
	if !ok {
		return nil, false
	}
	return held.Val(), true
}

// lastMessagesGiveBack undoes a take for the messages that were not deleted.
func lastMessagesGiveBack(chatID, userID int64, taken []redis.Z) {
	modAlbumDo(chatID, func(ctx context.Context, client *redis.Client) error {
		_, err := client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.ZAdd(ctx, lastMessagesKey(chatID, userID), taken...)
			pipe.Expire(ctx, lastMessagesKey(chatID, userID), lastMessagesTTL)
			return nil
		})
		return err
	})
}

// lastMessagesDrop forgets messages that are deleted already, so the button never counts them.
func lastMessagesDrop(chatID, userID int64, messageIDs ...int64) {
	lastMessagesDropAll(chatID, map[int64][]int64{userID: messageIDs})
}

// lastMessagesDropAll is lastMessagesDrop for the messages of several people, by who sent them.
func lastMessagesDropAll(chatID int64, messages map[int64][]int64) {
	modAlbumDo(chatID, func(ctx context.Context, client *redis.Client) error {
		_, err := client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
			for userID, ids := range messages {
				if userID <= 0 || len(ids) == 0 {
					continue
				}
				gone := make([]any, 0, len(ids))
				for _, id := range ids {
					gone = append(gone, id)
				}
				pipe.ZRem(ctx, lastMessagesKey(chatID, userID), gone...)
			}
			return nil
		})
		return err
	})
}

// modForgetDeleted is for messages an admin had the bot delete: the AI keeps nothing of them, and they no longer
// count among the last messages of those who sent them, senderIDs and whoever the message log names. A sender ID is
// 0 when unknown.
func modForgetDeleted(chatID int64, messageIDs []int64, senderIDs ...int64) {
	sent := chatForgetModerated(chatID, messageIDs...)
	if sent == nil {
		sent = map[int64][]int64{}
	}
	for _, userID := range senderIDs {
		sent[userID] = messageIDs
	}
	lastMessagesDropAll(chatID, sent)
}

// messageSenderID is who sent msg, 0 when that cannot be read.
func messageSenderID(msg *gotgbot.Message) int64 {
	if sender := msg.GetSender(); sender != nil {
		return sender.Id()
	}
	return 0
}
