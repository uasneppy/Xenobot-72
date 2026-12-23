//go:build testtools

package modules

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
)

// commentsLock is one group with the comments lock, whose live membership answers a test scripts.
type commentsLock struct {
	t      *testing.T
	chat   gotgbot.Chat
	bot    *gotgbot.Bot
	client *moduleBotClient
	nextID int64
}

func newCommentsLock(t *testing.T) *commentsLock {
	t.Helper()
	l := &commentsLock{t: t, chat: gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Talk"}, client: newModuleBotClient()}
	l.bot = newModuleTestBot(l.client)
	if err := locks.UpdateLock(l.chat.Id, "comments", true); err != nil {
		t.Fatalf("UpdateLock: %v", err)
	}
	return l
}

func (l *commentsLock) answer(user gotgbot.User, status string, err error) {
	delete(l.client.errors, "getChatMember")
	l.client.responses["getChatMember"] = []byte(memberJSON(user, status))
	if err != nil {
		l.client.errors["getChatMember"] = err
	}
}

// say runs one message through the watcher and reports whether it was deleted and how often the bot
// asked Telegram about the sender.
func (l *commentsLock) say(from gotgbot.User, senderChat *gotgbot.Chat) (deleted bool, asked int) {
	l.t.Helper()
	l.nextID++
	msg := &gotgbot.Message{MessageId: l.nextID, Date: time.Now().Unix(), Chat: l.chat, From: &from, SenderChat: senderChat, Text: "a comment"}
	lookups := func() (n int) {
		for _, call := range l.client.callsFor("getChatMember") {
			if fmt.Sprint(call.Params["user_id"]) != fmt.Sprint(l.bot.Id) {
				n++
			}
		}
		return n
	}
	deletes, before := len(l.client.callsFor("deleteMessage")), lookups()
	ctx := ext.NewContext(l.bot, &gotgbot.Update{UpdateId: uniqueLinkOwnerID(), Message: msg}, nil)
	if err := locksModule.restHandler(l.bot, ctx); err != ext.ContinueGroups {
		l.t.Fatalf("restHandler = %v, want ContinueGroups", err)
	}
	return len(l.client.callsFor("deleteMessage")) > deletes, lookups() - before
}

// TestCommentsLockMembership: only a sender Telegram says is not in the group loses the message. A
// member is asked about once in 10 minutes, with Redis and without, and an answer that is no answer
// keeps the message and is not remembered.
func TestCommentsLockMembership(t *testing.T) {
	for _, backend := range []string{"redis", "no redis"} {
		t.Run(backend, func(t *testing.T) {
			mr := withMiniredisServer(t)
			now := time.Now()
			mreqSwap(t, &deletionNow, func() time.Time { return now })
			if backend != "redis" {
				mreqSwap(t, &modRedisClient, func() *redis.Client { return nil })
			}
			l := newCommentsLock(t)
			member := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "In"}
			l.answer(member, "member", nil)
			total := 0
			for range 3 {
				deleted, asked := l.say(member, nil)
				if deleted {
					t.Fatal("a member's message was deleted")
				}
				total += asked
			}
			if total != 1 {
				t.Errorf("Telegram was asked %d times about one member, want once", total)
			}
			now = now.Add(11 * time.Minute)
			mr.FastForward(11 * time.Minute)
			l.answer(member, "left", nil)
			for range 2 {
				if deleted, asked := l.say(member, nil); !deleted || asked != 1 {
					t.Errorf("10 minutes later, no longer a member: deleted = %v, asked %d, want a fresh answer each time", deleted, asked)
				}
			}

			unknown := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Who"}
			l.answer(unknown, "member", errors.New("timeout"))
			for range 2 {
				if deleted, asked := l.say(unknown, nil); deleted || asked != 1 {
					t.Errorf("unknown membership: deleted = %v, asked %d, want the message kept and nothing remembered", deleted, asked)
				}
			}
			l.answer(unknown, "left", nil)
			if deleted, _ := l.say(unknown, nil); !deleted {
				t.Error("a sender outside the group kept the comment")
			}

			ads := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel", Title: "Ads"}
			l.answer(member, "member", errors.New("timeout"))
			if deleted, asked := l.say(gotgbot.User{Id: 136817688, IsBot: true, FirstName: "Channel"}, &ads); !deleted || asked != 0 {
				t.Errorf("a channel's comment: deleted = %v, asked %d, want it deleted with no question", deleted, asked)
			}
		})
	}
}
