package modules

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
)

// Messages the AI spam filter was not sure about (Phase 58). One from a newcomer, or a risky one, stays in
// the group, is recorded with its text and asked about in the log channel: Spam deletes it and marks the
// text, Fine marks it good. It is no deletion and no raid verdict, and /why and /history never show it.

const (
	// aispamDoubtBar is the lowest probability worth an admin's look. Chosen by the author, not measured.
	aispamDoubtBar = 0.60
	// aispamDoubtsPerDay is how often a group's admins are asked in a day of its own clock. Chosen by the
	// author, not measured.
	aispamDoubtsPerDay = 10
	aispamDoubtDayLife = 48 * time.Hour
)

// aispamDoubt asks the admins about a message the filter kept, when its verdict came near the bar and
// somebody can read the question. task carries the verdict's words.
func aispamDoubt(ctx context.Context, task aispamTask, probability float64) {
	if probability < aispamDoubtBar || ctx.Err() != nil || !task.risky && !aispamSenderNew(ctx, task.chatID, task.userID) ||
		!aispamPracticeLog(ctx, task.chatID) || aispamTaken(ctx, task) || !aispamDoubtClaim(ctx, task) {
		return
	}
	if group, album := strings.CutPrefix(task.itemKey, "g:"); album {
		modAlbumKeepItem(task.chatID, task.messageID, group) // for Spam, which takes the whole album
	}
	entry := aispamEntry(task)
	entry.Source, entry.Practice = modrecords.SourceAIDoubt, true
	recordModeration(task.bot, entry)
}

// aispamTaken reports a message another rule of the group took away, or tried to, while the provider was
// asked: it was not left in the group, and that rule has told the admins of it.
func aispamTaken(ctx context.Context, task aispamTask) bool {
	return task.taken != nil && task.taken.Load() || chatIsModerated(ctx, chatRedisClient(), task.chatID, task.messageID)
}

// aispamSenderNew reports a member who joined in the last 24 hours, whoever let them in, as far as the raid
// counters and the arrivals list know, or is still new by a setting on the Newcomers page. What cannot be read is no newcomer.
func aispamSenderNew(ctx context.Context, chatID, userID int64) bool {
	if client := raidRedis(); client != nil {
		if joined, _, err := raidAICheckCandidateWithin(client, chatID, userID, "", raidRecentWindow); err == nil && joined {
			return true
		}
		if raidArrivedRecently(client, chatID, userID) {
			return true
		}
	}
	isNew, _ := newcomerState(ctx, chatID, userID)
	return isNew
}

// aispamDoubtClaim takes one of the group's questions of the day for the item, a message or an album, which
// is asked about once. Without Redis nobody is asked: nothing could keep count.
func aispamDoubtClaim(ctx context.Context, task aispamTask) bool {
	client := modRedisClient()
	if client == nil {
		return false
	}
	day := raidNow().In(chatClock(ctx, task.chatID)).Format("20060102")
	ctx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
	defer cancel()
	first, err := client.SetNX(ctx, "xenobot:aispam:doubt:"+modDoneKey(task.chatID, task.itemKey), 1, modStateTTL).Result()
	if err != nil || !first {
		return false
	}
	key := fmt.Sprintf("xenobot:aispam:doubts:{%d}:%s", task.chatID, day)
	n, err := client.Incr(ctx, key).Result()
	if err == nil {
		err = client.Expire(ctx, key, aispamDoubtDayLife).Err()
	}
	return err == nil && n <= aispamDoubtsPerDay
}

// spamDoubtRefusal is the answer to Spam on a message that stays all the same, "" when it may go. Spam deletes
// the message, so it spares an administrator as /spam does, and it does nothing about a member nobody could look
// up. An error answer of Telegram means the member is not in the group.
func spamDoubtRefusal(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record) string {
	member, err := lockdownLiveMemberContext(press.ctx, b, rec.ChatID, rec.TargetID)
	switch {
	case err != nil && !isTelegramClientError(err):
		log.Warnf("[AISpam] live check of user %d in chat %d failed: %s", rec.TargetID, rec.ChatID, escalationErrClass(err))
		return settingsText(press.tr, "spam_try_again")
	case member.Status == gotgbot.ChatMemberStatusCreator || member.Status == gotgbot.ChatMemberStatusAdministrator:
		return settingsText(press.tr, "spam_unavailable")
	}
	return ""
}

// spamDeleteDoubt deletes the message an admin called spam, with its album, and records that as the admin's
// deletion. It returns what to tell the admin, and whether it recorded one.
func spamDeleteDoubt(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, anonymous bool) (string, bool) {
	if rec.MessageID == 0 { // the group became a supergroup since (modrecords.Rekey)
		return settingsText(press.tr, "spam_doubt_not_deleted"), false
	}
	item := "m:" + strconv.FormatInt(rec.MessageID, 10)
	if group := modAlbumOf(rec.ChatID, rec.MessageID); group != "" {
		item = "g:" + group
	}
	removed := aispamRemove(aispamTask{bot: b, chatID: rec.ChatID, messageID: rec.MessageID, userID: rec.TargetID, itemKey: item})
	if !removed.gone {
		return settingsText(press.tr, "spam_doubt_not_deleted"), false
	}
	recorded := removed.confirmed && removed.first
	if recorded {
		entry := spamPresserEntry(press, rec, modrecords.ActionDelete, anonymous)
		entry.Source, entry.MessageID = modrecords.SourceAISpam, rec.MessageID
		recordModeration(b, entry)
	}
	return settingsText(press.tr, "spam_doubt_gone"), recorded
}

// spamPresserEntry is the record of what a button's press did to the member, as the presser's.
func spamPresserEntry(press *correctionPress, rec *modrecords.Record, action string, anonymous bool) modEntry {
	_, name, _ := extraction.GetUserInfo(rec.TargetID)
	entry := modEntry{
		Chat: modRecordChat(rec.ChatID), TargetID: rec.TargetID, TargetName: name,
		ActorKind: modrecords.ActorAdmin, Actor: &press.query.From, Action: action, Source: modrecords.SourceCommand,
		guardID: press.query.From.Id,
	}
	if anonymous {
		entry.ActorKind, entry.Actor = modrecords.ActorAnonAdmin, nil
	}
	return entry
}
