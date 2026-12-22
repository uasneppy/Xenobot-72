package modules

import (
	"context"
	"html"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// Reaction spam from new accounts (Phase 54, reaction_guard). The different messages a member reacts
// to are counted for an hour. A newcomer who has not written and reaches reactionGuardLimit has all
// their reactions in the group removed once, is recorded and posted to the log with a Ban button, and
// for reactionGuardWindow their reactions reach no presence feature. Nobody is muted or banned, nothing
// is said in the group, and without Redis or on any failed read nothing happens.

const (
	reactionGuardLimit  = 20
	reactionGuardWindow = time.Hour
)

// reactionPacer paces the removals across replicas with keys of its own. A removal that cannot start
// within MaxWait is given up, so it ends inside the reaction handler's budget.
var reactionPacer = ratelimit.NewTelegramPacer(ratelimit.TelegramPacerOptions{
	NextKey:    "xenobot:mod:react:pace:next",
	BlockKey:   "xenobot:mod:react:pace:block",
	Interval:   100 * time.Millisecond,
	MaxRetries: 1,
	MaxWait:    2 * time.Second,
})

// reactionCountScript answers -1 while the member is held (KEYS[1]). Otherwise it adds the message
// (ARGV[1], empty for a removal) to the hour's set (KEYS[2]) and returns how many messages the set
// holds when this one is new to it, else 0.
var reactionCountScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 1 then
	return -1
end
if ARGV[1] == '' or redis.call('SADD', KEYS[2], ARGV[1]) == 0 then
	return 0
end
if redis.call('TTL', KEYS[2]) < 0 then
	redis.call('EXPIRE', KEYS[2], ARGV[2])
end
return redis.call('SCARD', KEYS[2])
`)

// reactionGuard applies the rule to one reaction update and reports whether the update is spent: then
// no presence feature sees it.
func reactionGuard(b *gotgbot.Bot, mru *gotgbot.MessageReactionUpdated) bool {
	// Anonymous reactions have no user.
	if mru.User == nil || mru.User.Id <= 0 || staffServiceUserIDs[mru.User.Id] {
		return false
	}
	client := modRedisClient()
	if client == nil {
		return false
	}
	ctx, cancel := presenceStepContext()
	defer cancel()
	chatID, userID := mru.Chat.Id, mru.User.Id
	settings, err := newcomers.Get(ctx, chatID)
	if err != nil {
		newcomerWarnf(chatID, "the settings could not be read", err)
		return false
	}
	if !settings.ReactionGuard || presenceIsStaffGroup(chatID) {
		return false
	}

	tag := "{" + strconv.FormatInt(chatID, 10) + "}:" + strconv.FormatInt(userID, 10)
	held, set := "xenobot:mod:react:held:"+tag, "xenobot:mod:react:"+tag
	message := ""
	if len(mru.NewReaction) > 0 { // taking a reaction away does not count
		message = strconv.FormatInt(mru.MessageId, 10)
	}
	count, err := reactionCountScript.Run(ctx, client, []string{held, set}, message, int(reactionGuardWindow.Seconds())).Int()
	switch {
	case err != nil:
		newcomerWarnf(chatID, "a reaction could not be counted", err)
		return false
	case count < 0:
		if message == "" {
			return true
		}
		// An admin who approved the member meanwhile lifts the hold.
		if memberDeletionExempt(b, chatID, userID) {
			return false
		}
		reactionRemove(ctx, b, &mru.Chat, userID)
		return true
	case count != reactionGuardLimit: // the one update that brings the set to the limit
		return false
	}

	if isNew, wrote := newcomerState(ctx, chatID, userID); !isNew || wrote || memberDeletionExempt(b, chatID, userID) {
		return false
	}
	won, err := client.SetNX(ctx, held, "1", reactionGuardWindow).Result()
	if err != nil {
		newcomerWarnf(chatID, "a member could not be held", err)
		return false
	}
	if !won {
		return true
	}
	reason := ""
	if !reactionRemove(ctx, b, &mru.Chat, userID) {
		reason = html.UnescapeString(settingsText(modLogTranslator(ctx, chatID), "modlog_reaction_kept"))
	}
	chat := mru.Chat
	recordModeration(b, modEntry{
		Chat: &chat, TargetID: userID, TargetName: mru.User.FirstName, ActorKind: modrecords.ActorRule,
		Action: modrecords.ActionDelete, Source: modrecords.SourceReaction, Reason: reason,
	})
	return true
}

// reactionRemove removes all of the member's reactions in the group and reports whether Telegram
// confirmed it. Without the delete right nothing is asked.
func reactionRemove(ctx context.Context, b *gotgbot.Bot, chat *gotgbot.Chat, userID int64) bool {
	if !chat_status.CanBotDelete(b, nil, chat) {
		return false
	}
	err := reactionPacer.Do(ctx, func(callCtx context.Context) error {
		_, err := b.DeleteAllMessageReactionsWithContext(callCtx, chat.Id, &gotgbot.DeleteAllMessageReactionsOpts{UserId: userID})
		return err
	})
	if err != nil {
		log.Warnf("[Newcomers] the reactions of user %d in chat %d were not removed: %s", userID, chat.Id, escalationErrClass(err))
		return false
	}
	return true
}

// reactionRecord reports whether a record is the reaction rule's, on which the log post offers Ban.
func reactionRecord(r modrecords.Record) bool {
	return r.Source == modrecords.SourceReaction && r.Action == modrecords.ActionDelete && r.ActorKind == modrecords.ActorRule
}
