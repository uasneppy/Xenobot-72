package modules

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/adminguard"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lockdown"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// The admin guard: an administrator who removes guardRemovals different people within guardWindow,
// by the bot's commands and buttons, by hand or from a Staff Group, is paused (the bot stops obeying
// them in that group) until its owner decides. The live creator is never paused, neither is the
// anonymous admin account, which can be the creator, and an answer that cannot be had pauses nobody.

const (
	guardRemovals = 10
	guardWindow   = 5 * time.Minute
	// guardAlertOnlyEvery is how often the owner is told of an admin who is not paused.
	guardAlertOnlyEvery = time.Hour
	// guardDBTimeout bounds each read and write of the guard.
	guardDBTimeout = 2 * time.Second
)

// guardTallyScript adds one removed person to an admin's window, drops those who fell out of it and
// returns how many different people are left. ARGV: now in milliseconds, the person, the window in
// milliseconds.
var guardTallyScript = redis.NewScript(`
redis.call('ZADD', KEYS[1], ARGV[1], ARGV[2])
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', '(' .. (ARGV[1] - ARGV[3]))
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return redis.call('ZCARD', KEYS[1])
`)

func guardTallyKey(chatID, adminID int64) string {
	return fmt.Sprintf("xenobot:mod:guard:{%d}:%d", chatID, adminID)
}

func guardLockKey(chatID, adminID int64) string {
	return fmt.Sprintf("xenobot:mod:guard:lock:{%d}:%d", chatID, adminID)
}

func init() {
	logWatchers = append(logWatchers, handlers.NewChatMember(nil, guardOnChatMember))
}

// guardOn reports whether the group has the guard switched on; what cannot be read is off. It is one
// cached read.
func guardOn(chatID int64) bool {
	ctx, cancel := context.WithTimeout(context.Background(), guardDBTimeout)
	defer cancel()
	state, err := adminguard.Get(ctx, chatID)
	if err != nil {
		log.Warnf("[AdminGuard] the switch of chat %d could not be read: %s", chatID, escalationErrClass(err))
	}
	return state.Enabled
}

// guardCountEntry counts the removal a moderation record is about, when a person took it.
func guardCountEntry(b *gotgbot.Bot, e modEntry) {
	if e.Action != modrecords.ActionBan && e.Action != modrecords.ActionKick || e.TargetIsChat || e.Practice {
		return
	}
	switch e.ActorKind {
	case modrecords.ActorAdmin, modrecords.ActorAnonAdmin, modrecords.ActorStaff:
	default:
		return
	}
	adminID := e.guardID
	if adminID == 0 && e.Actor != nil {
		adminID = e.Actor.Id
	}
	guardCount(b, e.Chat, adminID, e.TargetID)
}

// guardCount counts that adminID removed targetID from chat. It returns at once: with the guard off
// after one cached read, and otherwise the counting runs in raidPostAsync. Without Redis nothing is
// counted.
func guardCount(b *gotgbot.Bot, chat *gotgbot.Chat, adminID, targetID int64) {
	if b == nil || chat == nil || adminID <= 0 || targetID <= 0 || adminID == targetID || adminID == b.Id || targetID == b.Id {
		return
	}
	// The anonymous admin account stands for a person; no other service account does.
	if adminID != lockdownGroupAnonymousBot && staffServiceUserIDs[adminID] {
		return
	}
	if !guardOn(chat.Id) || raidRedis() == nil {
		return
	}
	group := *chat
	raidPostAsync("adminGuard", func() { guardTally(b, &group, adminID, targetID) })
}

// guardTally adds the removal to the admin's window and, past the limit, pauses them. The anonymous
// admin account, and an admin cleaning up a lockdown (guardOnlyTells), are only told of, once an
// hour. Its log lines name no admin, who may be anonymous.
func guardTally(b *gotgbot.Bot, chat *gotgbot.Chat, adminID, targetID int64) {
	client := raidRedis()
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	key := guardTallyKey(chat.Id, adminID)
	count, err := guardTallyScript.Run(ctx, client, []string{key},
		raidNow().UnixMilli(), targetID, guardWindow.Milliseconds()).Int()
	if err != nil {
		log.Warnf("[AdminGuard] a removal in chat %d was not counted: %s", chat.Id, escalationErrClass(err))
		return
	}
	if count < guardRemovals {
		return
	}

	// The creator is never paused, and whoever cannot be read now is asked again at the next removal.
	var member gotgbot.MergedChatMember
	if adminID != lockdownGroupAnonymousBot {
		member, err = lockdownLiveMember(b, chat.Id, adminID)
		if err != nil {
			log.Warnf("[AdminGuard] an admin of chat %d could not be checked: %s", chat.Id, escalationErrClass(err))
			return
		}
		if member.Status != gotgbot.ChatMemberStatusAdministrator {
			return
		}
	}
	removed := guardRemoved(chat.Id, key)
	if chat.Title == "" {
		chat.Title = chats.GetChatSettings(chat.Id).ChatName
	}
	alert := guardAlert{chat: chat, adminID: adminID, member: member, count: count, removed: removed}

	if anonymous := adminID == lockdownGroupAnonymousBot; anonymous || guardLockdownOfOthers(chat.Id, adminID) {
		won, err := guardTakeLatch(client, chat.Id, adminID)
		if err != nil {
			log.Warnf("[AdminGuard] an alert of chat %d was not sent: %s", chat.Id, escalationErrClass(err))
		} else if won {
			alert.lockdown = !anonymous
			alert.send(b)
		}
		return
	}

	dbCtx, dbCancel := context.WithTimeout(context.Background(), guardDBTimeout)
	defer dbCancel()
	added, err := adminguard.AddPause(dbCtx, adminguard.Pause{ChatID: chat.Id, UserID: adminID, Removed: count})
	if err != nil {
		log.Warnf("[AdminGuard] an admin of chat %d was not paused: %s", chat.Id, escalationErrClass(err))
		return
	}
	if added {
		alert.send(b)
	}
}

// guardTakeLatch takes the hour's latch of an alert about an admin who is not paused.
func guardTakeLatch(client *redis.Client, chatID, adminID int64) (bool, error) {
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	return client.SetNX(ctx, guardLockKey(chatID, adminID), "1", guardAlertOnlyEvery).Result()
}

// guardLockdownOfOthers reports an active lockdown that a trigger or somebody else than adminID
// started, during which removing many people is cleaning up. A lockdown the admin started
// themself changes nothing, so /lockdown is no way round the guard. An unreadable one counts as
// none.
func guardLockdownOfOthers(chatID, adminID int64) bool {
	current, err := lockdown.GetActiveFresh(chatID)
	return err == nil && current != nil && (lockdownStartedAutomatically(current) || current.StartedBy != adminID)
}

// guardRemoved are the people in an admin's window; a failed read lists nobody.
func guardRemoved(chatID int64, key string) []int64 {
	// Its own time: the live lookup before it may have taken longer than a Redis round trip may.
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	members, err := raidRedis().ZRange(ctx, key, 0, -1).Result()
	if err != nil {
		log.Warnf("[AdminGuard] the removed people of chat %d could not be read: %s", chatID, escalationErrClass(err))
	}
	ids := make([]int64, 0, len(members))
	for _, m := range members {
		if id, err := strconv.ParseInt(m, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// guardForgetCount starts an admin's count again.
func guardForgetCount(chatID, adminID int64) {
	client := raidRedis()
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(cache.Context, raidRedisTimeout)
	defer cancel()
	if err := client.Del(ctx, guardTallyKey(chatID, adminID), guardLockKey(chatID, adminID)).Err(); err != nil {
		log.Warnf("[AdminGuard] a count of chat %d was not reset: %s", chatID, escalationErrClass(err))
	}
}

// guardEndPause ends an admin's pause and starts their count again. ended is false when there was
// none.
func guardEndPause(chatID, adminID int64) (ended bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), guardDBTimeout)
	defer cancel()
	ended, err = adminguard.EndPause(ctx, chatID, adminID)
	if err != nil {
		log.Warnf("[AdminGuard] a pause in chat %d was not ended: %s", chatID, escalationErrClass(err))
		return false, err
	}
	guardForgetCount(chatID, adminID)
	return ended, nil
}

// applyAdminGuard switches the guard of a group; off ends every pause.
func applyAdminGuard(ctx context.Context, chatID int64, on bool, by int64) error {
	return adminguard.SetEnabled(ctx, chatID, on, by)
}

// guardOnChatMember counts a removal made by hand and ends the pause of whoever stops being an
// administrator. This bot's own removals are counted where it records them.
func guardOnChatMember(b *gotgbot.Bot, ctx *ext.Context) (err error) {
	err = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("guardOnChatMember", "AdminGuard")

	upd := ctx.ChatMember
	if upd == nil || !logGroupChat(upd.Chat) {
		return err
	}
	old, now := upd.OldChatMember.MergeChatMember(), upd.NewChatMember.MergeChatMember()
	target := now.User.Id
	if target == b.Id {
		return err
	}

	lostRole := old.Status == gotgbot.ChatMemberStatusAdministrator && now.Status != gotgbot.ChatMemberStatusAdministrator
	if lostRole || now.Status == gotgbot.ChatMemberStatusCreator {
		if chatID := upd.Chat.Id; guardOn(chatID) {
			raidPostAsync("adminGuardRole", func() { _, _ = guardEndPause(chatID, target) })
		}
	}

	by := upd.From
	if by.Id == target || by.Id == b.Id || now.User.IsBot || by.IsBot && by.Id != lockdownGroupAnonymousBot {
		return err
	}
	banned := now.Status == gotgbot.ChatMemberStatusKicked && old.Status != gotgbot.ChatMemberStatusKicked
	kicked := now.Status == gotgbot.ChatMemberStatusLeft && logInGroup(old)
	if banned || kicked {
		chat := upd.Chat
		guardCount(b, &chat, by.Id, target)
	}
	return err
}
