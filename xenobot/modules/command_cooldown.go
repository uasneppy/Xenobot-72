package modules

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
)

// The limits of the member commands that cost an outside request or several Telegram calls, per member
// and per chat a minute. Variables only so a test can change them.
var (
	outsideCommandUserCooldown  = 5 * time.Second
	outsideCommandChatPerMinute = 20
	lookupCommandUserCooldown   = 2 * time.Second
	lookupCommandChatPerMinute  = 30

	commandBudgetNow = time.Now
)

// commandBudget names one shared budget; its limits are read at use.
type commandBudget struct {
	name   string
	limits func() (perUser time.Duration, perChatMinute int)
}

var (
	// outsideCommands is /tr, /wiki, /ud and /github, which call an outside service.
	outsideCommands = commandBudget{"out", func() (time.Duration, int) {
		return outsideCommandUserCooldown, outsideCommandChatPerMinute
	}}
	// lookupCommands is /ping, /info, /id, /runs and /stat.
	lookupCommands = commandBudget{"look", func() (time.Duration, int) {
		return lookupCommandUserCooldown, lookupCommandChatPerMinute
	}}
)

// limitedCommand runs resp while the budget allows the sender in this chat. Beyond it the command ends
// the update as a handled one does and answers nothing.
func limitedCommand(budget commandBudget, resp handlers.Response) handlers.Response {
	return func(b *gotgbot.Bot, ctx *ext.Context) error {
		if ctx.EffectiveChat != nil && ctx.EffectiveSender != nil &&
			!budget.allow(context.Background(), ctx.EffectiveChat.Id, ctx.EffectiveSender.Id()) {
			return ext.EndGroups
		}
		return resp(b, ctx)
	}
}

// allow claims the sender's cooldown and counts the chat's minute, in Redis, or in this process when
// Redis is missing or fails.
func (budget commandBudget) allow(ctx context.Context, chatID, userID int64) bool {
	perUser, perMinute := budget.limits()
	minute := commandBudgetNow().Unix() / 60
	tag := fmt.Sprintf("xenobot:cmd:{%d}:%s:", chatID, budget.name)
	userKey := fmt.Sprintf("%su:%d", tag, userID)
	chatKey := fmt.Sprintf("%sm:%d", tag, minute)
	if client := chatRedisClient(); client != nil {
		redisCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
		defer cancel()
		// A key set with no time would never end, so no cooldown means no key.
		won, err := true, error(nil)
		if perUser > 0 {
			won, err = client.SetNX(redisCtx, userKey, "1", perUser).Result()
		}
		if err == nil && !won {
			return false
		}
		if err == nil {
			pipe := client.TxPipeline()
			count := pipe.Incr(redisCtx, chatKey)
			pipe.Expire(redisCtx, chatKey, 2*time.Minute)
			if _, err = pipe.Exec(redisCtx); err == nil {
				return count.Val() <= int64(perMinute)
			}
		}
	}
	return commandLocal.allow(userKey, chatKey, perUser, perMinute)
}

// commandLocalMax bounds each table of the in-process fallback.
const commandLocalMax = 10000

// commandFallback is the budget of one process, used without Redis.
type commandFallback struct {
	mu    sync.Mutex
	users map[string]time.Time // user key to the end of its cooldown
	chats map[string]commandMinute
}

type commandMinute struct {
	n     int
	until time.Time
}

var commandLocal = &commandFallback{users: map[string]time.Time{}, chats: map[string]commandMinute{}}

// allow is commandBudget.allow in memory. A full table forgets its ended entries and, when none has
// ended, refuses, so it never grows past its bound.
func (f *commandFallback) allow(userKey, chatKey string, perUser time.Duration, perMinute int) bool {
	now := commandBudgetNow()
	f.mu.Lock()
	defer f.mu.Unlock()
	if now.Before(f.users[userKey]) {
		return false
	}
	if len(f.users) >= commandLocalMax {
		for key, until := range f.users {
			if !now.Before(until) {
				delete(f.users, key)
			}
		}
	}
	if len(f.chats) >= commandLocalMax {
		for key, count := range f.chats {
			if !now.Before(count.until) {
				delete(f.chats, key)
			}
		}
	}
	count, known := f.chats[chatKey]
	if len(f.users) >= commandLocalMax || (!known && len(f.chats) >= commandLocalMax) {
		return false
	}
	f.users[userKey] = now.Add(perUser)
	count.n++
	count.until = now.Add(time.Minute)
	f.chats[chatKey] = count
	return count.n <= perMinute
}
