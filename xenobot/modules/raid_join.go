package modules

import (
	"context"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/raiddetection"
)

// raidSettingsTimeout bounds every settings read of the raid triggers and of /autolockdown.
const raidSettingsTimeout = 2 * time.Second

// raidSettingsLookup is the read of a chat's raid detection settings used by the join
// counters, the flood watchers and /autolockdown, always under raidSettingsTimeout. It is
// a variable only so a test can make the read fail or see its deadline; production code
// never reassigns it.
var raidSettingsLookup = raiddetection.GetSettings

// raidNeedsPerformerLookup reports whether deciding if a join counts depends on the
// performer's live status: the member is not the bot, the join is not a request, and the
// performer is neither the member, the bot nor the anonymous admin. Unlike the lockdown
// guard's own test it includes a bot account added by someone, because an admin who adds a
// bot is not a raid.
func raidNeedsPerformerLookup(in lockdownJoinInput) bool {
	return in.MemberID != in.BotID &&
		in.Path != models.JoinPathRequest &&
		in.PerformerID != in.MemberID &&
		in.PerformerID != in.BotID &&
		!in.PerformerAnonymousAdmin
}

// raidJoinCounts is the counting rule of the join surge (D-02, RAID-07): whether one join
// is evidence of a raid. It does not count the bot itself, a join request (nobody got in),
// an approved user, or a member added by the anonymous admin or by a live creator or
// administrator other than themselves, a bot an admin added included. Everything else
// counts: self-joins, joins the bot performed, and joins whose performer's status is
// unknown (an empty PerformerStatus).
func raidJoinCounts(in lockdownJoinInput, approved bool) bool {
	switch {
	case in.MemberID == in.BotID, in.Path == models.JoinPathRequest, approved:
		return false
	case in.PerformerID == in.MemberID:
		return true
	case in.PerformerAnonymousAdmin:
		return false
	case in.PerformerStatus == gotgbot.ChatMemberStatusCreator,
		in.PerformerStatus == gotgbot.ChatMemberStatusAdministrator:
		return false
	}
	return true
}

// raidMemberJoinPerformer is the first half of counting a chat_member join toward the
// chat's join surge: it builds the join's input and, when joins are counted here, makes the
// one live lookup of the performer that the count needs. settings is nil when joins are not
// counted (not a supergroup, no Redis, unreadable settings or every trigger off); the input
// is returned either way. looked is true whenever the live lookup was made, whether it
// worked (PerformerStatus set) or failed (PerformerStatus empty), so the join guard and the
// recent-joins tracker never ask Telegram a second time about the same join.
func raidMemberJoinPerformer(b *gotgbot.Bot, chat *gotgbot.Chat, update *gotgbot.ChatMemberUpdated) (settings *models.ChatRaidDetection, in lockdownJoinInput, looked bool) {
	in = lockdownMemberJoinInput(b, update)
	raidNoteArrivals(chat, in)
	settings, ok := raidJoinSettings(chat)
	if !ok {
		return nil, in, false
	}
	if raidNeedsPerformerLookup(in) {
		looked = true
		// A failed lookup leaves the status empty, which counts.
		if live, lookupErr := lockdownLiveMember(b, chat.Id, update.From.Id); lookupErr != nil {
			log.Warnf("[RaidDetection] could not check performer %d in chat %d: %v", update.From.Id, chat.Id, lookupErr)
		} else {
			in.PerformerStatus = live.Status
		}
	}
	return settings, in, looked
}

// raidCountMemberJoin counts the join a chat_member update reports toward the chat's join
// surge and starts a lockdown when enough different accounts joined within a minute. in is
// the input raidMemberJoinPerformer returned, with its settings (nil counts nothing). It is
// best effort and never bans, restricts or deletes anything (the lockdown it starts bans
// through the worker and the guard, by their own rules).
func raidCountMemberJoin(b *gotgbot.Bot, chat *gotgbot.Chat, settings *models.ChatRaidDetection, in lockdownJoinInput) {
	if settings == nil {
		return
	}
	if raidJoinsCountedFor(chat.Id, in) {
		raidRecordAndFire(b, chat, settings, []int64{in.MemberID})
	}
}

// raidMessageJoinsPerformer is the first half of counting the joins a new_chat_members
// service message reports: it builds the inputs of every named user (in the message's
// order, with the performer's ID) and, when joins are counted here, makes the one live
// lookup of the message's performer, whose status it fills into every input. settings is
// nil when joins are not counted; the inputs are returned either way. looked is true
// whenever the live lookup was made, whether it worked or failed (an empty status), so the
// join guard and the recent-joins tracker never ask Telegram a second time about the same
// message.
func raidMessageJoinsPerformer(b *gotgbot.Bot, chat *gotgbot.Chat, msg *gotgbot.Message) (settings *models.ChatRaidDetection, inputs []lockdownJoinInput, performerID int64, looked bool) {
	inputs, performerID = lockdownMessageJoinInputs(b, chat, msg)
	raidNoteArrivals(chat, inputs...)
	settings, ok := raidJoinSettings(chat)
	if !ok {
		return nil, inputs, performerID, false
	}
	needsLookup := false
	for _, in := range inputs {
		needsLookup = needsLookup || raidNeedsPerformerLookup(in)
	}
	if needsLookup && performerID > 0 {
		looked = true
		// A failed lookup leaves the status empty, which counts.
		if live, lookupErr := lockdownLiveMember(b, chat.Id, performerID); lookupErr != nil {
			log.Warnf("[RaidDetection] could not check performer %d in chat %d: %v", performerID, chat.Id, lookupErr)
		} else {
			for i := range inputs {
				inputs[i].PerformerStatus = live.Status
			}
		}
	}
	return settings, inputs, performerID, looked
}

// raidCountMessageJoins counts the joins a new_chat_members service message reports by
// the same rule as raidCountMemberJoin, in one counter write, and starts a lockdown when
// enough different accounts joined within a minute. A user who also arrived as a
// chat_member update is the same account and counts once. inputs and settings are what
// raidMessageJoinsPerformer returned (nil settings counts nothing).
//
// A self-performed join (the sender is the one new member) is left to the chat_member
// update: the Bot API sends the service message of a join request an administrator
// approved with the joiner as its sender and only member, exactly like a join by link, so
// the message cannot tell an approved request from a raider. The chat_member update names
// the approver as its performer, and raidJoinCounts judges it there. The bot gets
// chat_member updates wherever it is an administrator, and a lockdown needs that anyway.
func raidCountMessageJoins(b *gotgbot.Bot, chat *gotgbot.Chat, settings *models.ChatRaidDetection, inputs []lockdownJoinInput) {
	if settings == nil {
		return
	}
	counted := make([]int64, 0, len(inputs))
	for _, in := range inputs {
		if in.PerformerID == in.MemberID {
			continue
		}
		if raidJoinsCountedFor(chat.Id, in) {
			counted = append(counted, in.MemberID)
		}
	}
	raidRecordAndFire(b, chat, settings, counted)
}

// raidJoinSettings is what both join counters check before they count anything. It reports
// the chat's raid detection settings and true when joins are to be counted: the chat is a
// supergroup, Redis is available, the settings could be read (one bounded read under
// raidSettingsTimeout; an unreadable answer counts nothing) and at least one of the three
// triggers, or the deletion of spam pictures, is on. The join list is what the flood trigger,
// the AI paths and the picture check read to tell a new member, which is why any of those
// switches keeps it written; only the join surge switch lets a count start a lockdown
// (raidRecordAndFire checks it on its own).
func raidJoinSettings(chat *gotgbot.Chat) (*models.ChatRaidDetection, bool) {
	if chat.Type != "supergroup" || raidRedis() == nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidSettingsTimeout)
	settings, err := raidSettingsLookup(ctx, chat.Id)
	cancel()
	if err != nil {
		log.Debugf("[RaidDetection] settings of chat %d could not be read, counting nothing: %v", chat.Id, err)
		return nil, false
	}
	if settings == nil || (!settings.JoinEnabled && !settings.FloodEnabled && !settings.AIEnabled &&
		!aispamMediaSwitchOn(context.Background(), chat.Id)) {
		return nil, false
	}
	return settings, true
}

// raidNoteArrivals notes every person who joined, whoever let them in, while the chat's AI spam
// filter is on (or in practice): the picture check and the filter's newcomer test are about all who
// joined lately, not about raid evidence. Both updates of one join name the same account, so it
// is noted once. Bots, join requests and the bot itself are left out. It asks Telegram nothing.
func raidNoteArrivals(chat *gotgbot.Chat, inputs ...lockdownJoinInput) {
	if chat.Type != "supergroup" || raidRedis() == nil {
		return
	}
	ids := make([]int64, 0, len(inputs))
	for _, in := range inputs {
		if !in.MemberIsBot && in.MemberID != in.BotID && in.Path != models.JoinPathRequest {
			ids = append(ids, in.MemberID)
		}
	}
	if len(ids) == 0 || aispamModeNow(context.Background(), chat.Id) == aispam.ModeOff {
		return
	}
	if _, err := recordRaidAccounts(chat.Id, raidPartArrived, ids, raidJoinWindow, raidRecentWindow); err != nil {
		log.Debugf("[RaidDetection] the arrivals of chat %d could not be noted: %v", chat.Id, err)
	}
}

// raidJoinsCountedFor applies raidJoinCounts to one join. The approved-user read is made
// only for a join that would count otherwise.
func raidJoinsCountedFor(chatID int64, in lockdownJoinInput) bool {
	if !raidJoinCounts(in, false) {
		return false
	}
	return raidJoinCounts(in, approvals.IsUserApproved(chatID, in.MemberID))
}

// raidRecordAndFire stores the counted accounts in the chat's joined set in one script
// call and starts the lockdown when the chat's join surge is on and the number of
// different accounts that joined within the window reaches its threshold.
func raidRecordAndFire(b *gotgbot.Bot, chat *gotgbot.Chat, settings *models.ChatRaidDetection, userIDs []int64) {
	if len(userIDs) == 0 {
		return
	}
	th := advThresholdsFor(context.Background(), chat.Id)
	joinWindow := advRaidJoinWindow(th)
	recentWindow := advRaidRecentWindow(th)
	// The picture check covers 24 hours whatever the group's window, so the list keeps that long.
	if recentWindow < raidRecentWindow && aispamMediaSwitchOn(context.Background(), chat.Id) {
		recentWindow = raidRecentWindow
	}
	count, err := recordRaidJoinsWith(chat.Id, userIDs, joinWindow, recentWindow)
	if err != nil {
		log.Debugf("[RaidDetection] join counter write for chat %d failed: %v", chat.Id, err)
		return
	}
	if settings.JoinEnabled && count >= settings.JoinThreshold {
		raidFire(b, chat, raidTrigger{
			Kind:   models.LockdownTriggerJoinSurge,
			Count:  count,
			Window: int(joinWindow / time.Second),
		})
	}
}
