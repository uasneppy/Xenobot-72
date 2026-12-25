package modules

import (
	"context"
	"crypto/rand"
	"errors"
	"html"
	"slices"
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
// their reactions in the group removed, is recorded and posted to the log with a Ban button, and is
// held for reactionGuardWindow: their reactions reach no presence feature and are removed again. Each
// reaction of a held member is judged again. Nobody is muted or banned, nothing is said in the group,
// and without Redis or on any failed read nothing is removed.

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

// Variables only so a test can count the read and see one warning per chat.
var (
	reactionSettingsGet    = newcomers.Get
	reactionRemoveWarnGate = memberDeleteWarnGate{label: "Newcomers"}
)

// reactionAskAgain is the hold's value while the member's standing could not be read: the next
// reaction is judged, and until then nothing is held against them.
const reactionAskAgain = "ask"

// reactionCountScript answers -1 while the member is held (KEYS[1]), or the limit, taking the hold,
// for a reaction added while the standing is still to be asked. Otherwise it adds the message
// (ARGV[1], empty for a removal) to the hour's set (KEYS[2]) and returns how many messages the set
// holds when this one is new to it, else 0. The message that brings the set to the limit (ARGV[4])
// holds the member in the same step, so no later reaction waits for the decision; the hold's value
// (ARGV[3]) says whose it is, so a script sent again still answers its maker with the limit.
var reactionCountScript = redis.NewScript(`
local owner = redis.call('GET', KEYS[1])
if owner == ARGV[3] then
	return tonumber(ARGV[4])
end
if owner == ARGV[5] then
	if ARGV[1] == '' then
		return 0
	end
	redis.call('SET', KEYS[1], ARGV[3], 'KEEPTTL')
	return tonumber(ARGV[4])
end
if owner then
	return -1
end
if ARGV[1] == '' or redis.call('SADD', KEYS[2], ARGV[1]) == 0 then
	return 0
end
if redis.call('TTL', KEYS[2]) < 0 then
	redis.call('EXPIRE', KEYS[2], ARGV[2])
end
local count = redis.call('SCARD', KEYS[2])
if count == tonumber(ARGV[4]) then
	redis.call('SET', KEYS[1], ARGV[3], 'EX', ARGV[2])
end
return count
`)

// reactionStanding is what the rule may do with a member; unknown when something could not be read.
type reactionStanding int

const (
	reactionUnknown reactionStanding = iota
	reactionSpared
	reactionNewcomer
)

// reactionStandingOf reads whether the member is new, has never written and is not exempt.
func reactionStandingOf(ctx context.Context, b *gotgbot.Bot, chatID, userID int64) reactionStanding {
	isNew, wrote, err := newcomerStateLookup(ctx, chatID, userID)
	if err != nil {
		newcomerWarnf(chatID, "a member's row could not be read", err)
		return reactionUnknown
	}
	if !isNew || wrote {
		return reactionSpared
	}
	approved, err := memberDeletionApprovedLookup(ctx, chatID, userID)
	if err != nil {
		newcomerWarnf(chatID, "an approval could not be read", err)
		return reactionUnknown
	}
	if approved {
		return reactionSpared
	}
	switch memberDeletionAdminStatus(b, chatID, userID) {
	case memberDeletionNotAdmin:
		return reactionNewcomer
	case memberDeletionIsAdmin:
		return reactionSpared
	}
	return reactionUnknown
}

// reactionLift ends a hold.
func reactionLift(ctx context.Context, client *redis.Client, chatID int64, held string) {
	// The checks may have used up the handler's time.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), raidRedisTimeout)
	defer cancel()
	if err := client.Del(ctx, held).Err(); err != nil {
		newcomerWarnf(chatID, "a hold could not be lifted", err)
	}
}

// reactionAskLater turns a hold nobody could judge into one the next reaction judges again.
func reactionAskLater(ctx context.Context, client *redis.Client, chatID int64, held string) {
	// The checks may have used up the handler's time.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), raidRedisTimeout)
	defer cancel()
	err := client.SetArgs(ctx, held, reactionAskAgain, redis.SetArgs{Mode: "XX", KeepTTL: true}).Err()
	if err != nil && !errors.Is(err, redis.Nil) {
		newcomerWarnf(chatID, "a hold could not be kept for later", err)
	}
}

// reactionHoldIs reports whether the hold exists and is the one this update made: the script may have
// run although its reply was lost.
func reactionHoldIs(ctx context.Context, client *redis.Client, held, token string) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), raidRedisTimeout)
	defer cancel()
	owner, err := client.Get(ctx, held).Result()
	return err == nil && owner == token
}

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
	settings, err := reactionSettingsGet(ctx, chatID)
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
	token := rand.Text()
	count, err := reactionCountScript.Run(ctx, client, []string{held, set},
		message, int(reactionGuardWindow.Seconds()), token, reactionGuardLimit, reactionAskAgain).Int()
	if err != nil {
		if !reactionHoldIs(ctx, client, held, token) {
			newcomerWarnf(chatID, "a reaction could not be counted", err)
			return false
		}
		count = reactionGuardLimit
	}

	if count < 0 { // held
		if reactionOnlyRemoves(mru) { // the presence features still hear what was taken back
			return false
		}
		switch reactionStandingOf(ctx, b, chatID, userID) {
		case reactionSpared:
			reactionLift(ctx, client, chatID, held)
			return false
		case reactionNewcomer:
			reactionRemove(ctx, b, &mru.Chat, userID)
		}
		return true
	}
	if count != reactionGuardLimit { // only the one update that brings the set to the limit goes on
		return false
	}
	switch reactionStandingOf(ctx, b, chatID, userID) {
	case reactionNewcomer:
	case reactionSpared:
		reactionLift(ctx, client, chatID, held)
		return false
	case reactionUnknown:
		reactionAskLater(ctx, client, chatID, held)
		return false
	}

	source, reason := modrecords.SourceReaction, ""
	if why := reactionRemove(ctx, b, &mru.Chat, userID); why != "" {
		source = modrecords.SourceReactionKept
		reason = html.UnescapeString(settingsText(modLogTranslator(ctx, chatID), why))
	}
	chat := mru.Chat
	recordModeration(b, modEntry{
		Chat: &chat, TargetID: userID, TargetName: mru.User.FirstName, ActorKind: modrecords.ActorRule,
		Action: modrecords.ActionDelete, Source: source, Reason: reason,
	})
	return true
}

// reactionOnlyRemoves reports an update that adds no reaction.
func reactionOnlyRemoves(mru *gotgbot.MessageReactionUpdated) bool {
	old := make(map[gotgbot.MergedReactionType]bool, len(mru.OldReaction))
	for _, r := range mru.OldReaction {
		old[r.MergeReactionType()] = true
	}
	return !slices.ContainsFunc(mru.NewReaction, func(r gotgbot.ReactionType) bool { return !old[r.MergeReactionType()] })
}

// reactionRemove removes all of the member's reactions in the group. It returns "" when Telegram
// confirmed it, else the text key that says why not. Without the delete right nothing is asked.
func reactionRemove(ctx context.Context, b *gotgbot.Bot, chat *gotgbot.Chat, userID int64) string {
	can, known := chat_status.BotDeleteRight(b, chat)
	if !known {
		return "modlog_reaction_unconfirmed"
	}
	if !can {
		return "modlog_reaction_kept"
	}
	err := reactionPacer.DoChat(ctx, chat.Id, func(callCtx context.Context) error {
		_, err := b.DeleteAllMessageReactionsWithContext(callCtx, chat.Id, &gotgbot.DeleteAllMessageReactionsOpts{UserId: userID})
		return err
	})
	if err != nil {
		if reactionRemoveWarnGate.allow(chat.Id, time.Now()) {
			log.Warnf("[Newcomers] the reactions of user %d in chat %d were not removed: %s", userID, chat.Id, escalationErrClass(err))
		}
		return "modlog_reaction_unconfirmed"
	}
	return ""
}

// reactionRecord reports whether a record is the reaction rule's, on which the log post offers Ban.
func reactionRecord(r modrecords.Record) bool {
	return reactionSource(r.Source) && r.Action == modrecords.ActionDelete && r.ActorKind == modrecords.ActorRule
}

// reactionSource reports whether a record's source is the reaction rule, whether or not it removed
// anything.
func reactionSource(source string) bool {
	return source == modrecords.SourceReaction || source == modrecords.SourceReactionKept
}
