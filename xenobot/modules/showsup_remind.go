package modules

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reminder"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// The remind reaction command (Phase 39, SHOW-01b, P39-06, P39-08). A member's newly added 🫡 on a message, while the
// admins' Remind switch is on, stores one reminder (IDs and a due time, never text) for the next 10:00 of the group's
// zone that is at least six hours away and confirms it to the member in private; removing the 🫡 deletes it. The work
// runs inside the reaction handler's chatJobs count on its own context from chatContext(), so StopChat ends it, and it
// starts no goroutine. A strict per-member stamp of the newest update applied for the emoji orders an add against a
// removal: an add re-reads the stamp after its insert and deletes the row when a newer removal has stamped meanwhile,
// so every interleaving of an add and a newer removal ends with no reminder. The delivery is the reminder worker's
// (showsup_worker.go).

const (
	// showsUpRemindDueHour is the local hour a reminder is delivered at.
	showsUpRemindDueHour = 10
	// showsUpRecordTimeout bounds a reminder row write that runs on a context a shutdown cannot cancel.
	showsUpRecordTimeout = 5 * time.Second
	// showsUpTitleRunes caps the group title a reminder text names.
	showsUpTitleRunes = 64
	// showsUpSupergroupBase is the chat ID at or below which a chat is a supergroup (the Bot API ranges); only such a
	// chat has a t.me/c/ link.
	showsUpSupergroupBase int64 = -1000000000000
	// chatRemindBudgetFamily is the hourly add budget family (xenobot:chat:rmd:b:..., WR-04).
	chatRemindBudgetFamily = "rmd:b"
)

var (
	// showsUpNow is the clock of the Shows Up features, a variable only so a test can fix the hour.
	showsUpNow = time.Now
	// showsUpRemindMinLead is the least time between a tap and its delivery, showsUpRemindCreateTimeout bounds the
	// creation (a stamp, a paced getChat, an insert and a paced private send: more than the reaction step's 3 s), and
	// showsUpRemindStampTTL is how long the stamp of an emoji is kept. Package variables only so a test can change them.
	showsUpRemindMinLead       = 6 * time.Hour
	showsUpRemindCreateTimeout = 12 * time.Second
	showsUpRemindStampTTL      = 10 * time.Minute
	showsUpRemindCancelTTL     = time.Hour
	showsUpRemindProtectedTTL  = 10 * time.Minute
	// chatRemindUserHourlyBudget, chatRemindChatHourlyBudget and chatRemindGlobalHourlyBudget bound 🫡 adds per
	// member, per group and fleet-wide in one UTC hour (WR-04, departing from P39-06 'no cooldown').
	chatRemindUserHourlyBudget   int64 = 10
	chatRemindChatHourlyBudget   int64 = 200
	chatRemindGlobalHourlyBudget int64 = 2000
	// showsUpRemindAdd stores a reminder and showsUpRemindDeleteOne deletes one; variables only so a test can run a
	// removal between the insert and the re-check, or make a delete fail.
	showsUpRemindAdd       = reminder.Add
	showsUpRemindDeleteOne = reminder.DeleteOne

	// The reminder counters of the creation (P39-23), in memory per replica: made (stored and confirmed, or kept
	// with an unknown confirmation), cancelled (a removal or a re-check deleted a row) and dropped (the confirmation
	// was refused or rate limited, so the row went).
	showsUpRemindMadeCount      atomic.Int64
	showsUpRemindCancelledCount atomic.Int64
	showsUpRemindDroppedCount   atomic.Int64
)

// showsUpRemindStampScript is the strict compare-and-set of an emoji's stamp (P39-08) plus the cancel tombstone
// (WR-01). KEYS: the stamp, the cancel tombstone. ARGV: the update ID, the stamp TTL in seconds, "1" on removal or "0"
// on add, the cancel tombstone TTL in seconds. It writes the stamp and answers 1 only when the update is newer than the
// stored stamp, else 0 (stale), atomically setting the tombstone on a removal and clearing it on a newer add.
var showsUpRemindStampScript = redis.NewScript(`
local cur = tonumber(redis.call('GET', KEYS[1]) or '0') or 0
if tonumber(ARGV[1]) <= cur then return 0 end
redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
if ARGV[3] == '1' then
	redis.call('SET', KEYS[2], '1', 'EX', ARGV[4])
else
	redis.call('DEL', KEYS[2])
end
return 1
`)

// showsUpRemindStampKey is the stamp of one member's remind emoji on one message.
func showsUpRemindStampKey(chatID, msgID, userID int64) string {
	return presenceChatTag(chatID) + "rmd:s:" + strconv.FormatInt(msgID, 10) + ":" + strconv.FormatInt(userID, 10)
}

// showsUpRemindCancelKey is the durable cancel tombstone written when a member removes 🫡, so a rate-limited forward
// never restores the row and any restored row drops before Take (WR-01).
func showsUpRemindCancelKey(chatID, msgID, userID int64) string {
	return presenceChatTag(chatID) + "rmd:x:" + strconv.FormatInt(msgID, 10) + ":" + strconv.FormatInt(userID, 10)
}

// showsUpRemindProtectedKey caches whether a group has protected content for 10 minutes so repeated 🫡 adds avoid
// calling getChat through the fleet-wide conversation pacer (WR-04).
func showsUpRemindProtectedKey(chatID int64) string {
	return presenceChatTag(chatID) + "rmd:pc"
}

// showsUpRecordContext is the context of a reminder row write: it survives a cancelled run and is bounded.
func showsUpRecordContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), showsUpRecordTimeout)
}

// showsUpRemindDue is when a reminder asked for at now is delivered: the next 10:00 in the group's zone that is at
// least showsUpRemindMinLead away (P39-06). time.Date normalises the next day across a month end or a change of
// offset.
func showsUpRemindDue(now time.Time, loc *time.Location) time.Time {
	local := now.In(loc)
	due := time.Date(local.Year(), local.Month(), local.Day(), showsUpRemindDueHour, 0, 0, 0, loc)
	if due.Sub(now) < showsUpRemindMinLead {
		due = time.Date(local.Year(), local.Month(), local.Day()+1, showsUpRemindDueHour, 0, 0, 0, loc)
	}
	return due
}

// showsUpJumpURL is the link to a message of a supergroup (an ID at or below -1000000000000): t.me/c/ with the ID
// without its -100 prefix, which works for public supergroups too. Any other chat, and a message ID that is not
// positive, has no link and gets "" (no button).
func showsUpJumpURL(chatID, msgID int64) string {
	if chatID > showsUpSupergroupBase || msgID <= 0 {
		return ""
	}
	return "https://t.me/c/" + strconv.FormatInt(showsUpSupergroupBase-chatID, 10) + "/" + strconv.FormatInt(msgID, 10)
}

// showsUpRemindTitle is the group's title as a reminder text names it, cleaned of control and format characters and
// cut to 64 runes, or the chat ID when there is none. The texts are sent as plain text, so it is not escaped.
func showsUpRemindTitle(title string, chatID int64) string {
	if cleaned := chatprompt.Clean(title, showsUpTitleRunes); cleaned != "" {
		return cleaned
	}
	return strconv.FormatInt(chatID, 10)
}

// showsUpRemindKeyboard is the one URL button that opens the message in the group, or nil when the chat has no link or
// the label is missing.
func showsUpRemindKeyboard(chatID, msgID int64) *gotgbot.InlineKeyboardMarkup {
	url := showsUpJumpURL(chatID, msgID)
	label := chatCannedText(chatID, "showsup_remind_button")
	if url == "" || label == "" {
		return nil
	}
	return &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{{Text: label, Url: url}}}}
}

// showsUpRateLimited reports a send the pacer refused or Telegram answered with 429: nothing was sent.
func showsUpRateLimited(err error) bool {
	return errors.Is(err, ratelimit.ErrRateLimited) || followupIsTooManyRequests(err)
}

// showsUpHandleRemind runs the remind command for a member's newly added (added) or removed 🫡 while the admins' Remind
// switch is on (P39-06, P39-08). It runs on its own context derived from chatContext(), never on the reaction step's
// shorter one, so StopChat still ends it.
func showsUpHandleRemind(b *gotgbot.Bot, mru *gotgbot.MessageReactionUpdated, added bool, updateID int64) {
	if b == nil || mru == nil || mru.MessageId <= 0 {
		return
	}
	if _, ok := chatReactionSenderAllowed(mru); !ok {
		return
	}
	ctx, cancel := context.WithTimeout(chatContext(), showsUpRemindCreateTimeout)
	defer cancel()
	if added {
		showsUpRemindCreate(ctx, b, mru, updateID)
		return
	}
	showsUpRemindCancel(ctx, mru, updateID)
}

// showsUpRemindCreate is the add path (P39-06): Redis, no lockdown (fail closed) and the audience, then the stamp, one
// paced getChat (a protected chat or a failed call stops), the confirmation built, the insert (the caps and the unique
// key inside the repository's transaction; a cap or a repeat sends nothing), the stamp read again (a newer removal
// deletes the row) and the confirmation sent in private.
func showsUpRemindCreate(ctx context.Context, b *gotgbot.Bot, mru *gotgbot.MessageReactionUpdated, updateID int64) {
	chatID, userID, msgID := mru.Chat.Id, mru.User.Id, mru.MessageId
	fields := log.Fields{"chat_id": chatID, "user_id": userID}
	client := presenceRedisClient()
	if client == nil || presenceIsLockedDown(chatID) {
		return
	}
	conv, err := chatSettingsLookup(ctx, chatID)
	if err != nil || !chatAudienceAllows(ctx, b, conv.Audience, chatID, userID) {
		return
	}
	if chatReserveWith(client, chatID, userID, chatRemindBudgetFamily,
		chatRemindUserHourlyBudget, chatRemindChatHourlyBudget, chatRemindGlobalHourlyBudget) != chatBudgetReserved {
		return
	}
	if ok, err := showsUpRemindStamp(ctx, client, chatID, msgID, userID, updateID, false); !ok {
		if err != nil {
			log.WithFields(fields).Debugf("[Presence] the remind stamp could not be written: %s", chatRedisErrClass(err))
		}
		return
	}
	title, ok := showsUpRemindProtectedAndTitle(ctx, b, client, mru, fields)
	if !ok {
		return
	}
	loc := chatClock(ctx, chatID)
	due := showsUpRemindDue(showsUpNow(), loc)
	text := chatCannedTextWith(chatID, "showsup_remind_confirm", i18n.TranslationParams{
		"group": showsUpRemindTitle(title, chatID),
		"date":  formatChatDate(due, loc),
		"time":  due.In(loc).Format("15:04"),
		"zone":  timezoneLabelAt(due, loc),
	})
	if text == "" {
		return
	}
	result, err := showsUpRemindAdd(ctx, reminder.Entry{ChatID: chatID, UserID: userID, MessageID: msgID, DueAt: due})
	switch {
	case err != nil:
		log.WithFields(fields).Warn("[Presence] a reminder could not be stored")
		return
	case result != reminder.Added:
		log.WithFields(fields).Debugf("[Presence] a reminder was not stored (result %d)", int(result))
		return
	}
	if !showsUpRemindStampHeld(ctx, client, chatID, msgID, userID, updateID) {
		if showsUpRemindDelete(ctx, chatID, userID, msgID) {
			showsUpCount(&showsUpRemindCancelledCount, "remind", "cancelled")
		}
		return
	}
	showsUpRemindConfirm(ctx, b, chatID, userID, msgID, text)
}

// showsUpRemindCancel is the removal path (P39-08): the stamp and cancel tombstone, then the delete. A stale stamp (a
// newer add holds it) deletes nothing. Without Redis, or when the stamp cannot be written, the removal is honoured
// anyway: a reminder the member may have cancelled is never kept on a guess.
func showsUpRemindCancel(ctx context.Context, mru *gotgbot.MessageReactionUpdated, updateID int64) {
	chatID, userID, msgID := mru.Chat.Id, mru.User.Id, mru.MessageId
	if client := presenceRedisClient(); client != nil {
		ok, err := showsUpRemindStamp(ctx, client, chatID, msgID, userID, updateID, true)
		if err == nil && !ok {
			return
		}
	}
	if showsUpRemindDelete(ctx, chatID, userID, msgID) {
		showsUpCount(&showsUpRemindCancelledCount, "remind", "cancelled")
	}
}

// showsUpRemindStamp applies the strict stamp of this update and atomically updates the cancel tombstone (set on
// removal, cleared on add); an update without an ID (only in tests) still updates the tombstone directly.
func showsUpRemindStamp(ctx context.Context, client *redis.Client, chatID, msgID, userID, updateID int64, cancelMark bool) (bool, error) {
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	cancelKey := showsUpRemindCancelKey(chatID, msgID, userID)
	if updateID == 0 {
		if cancelMark {
			_ = client.Set(rCtx, cancelKey, "1", showsUpRemindCancelTTL).Err()
		} else {
			_ = client.Del(rCtx, cancelKey).Err()
		}
		return true, nil
	}
	mode := "0"
	if cancelMark {
		mode = "1"
	}
	applied, err := showsUpRemindStampScript.Run(rCtx, client,
		[]string{showsUpRemindStampKey(chatID, msgID, userID), cancelKey},
		updateID, int64(showsUpRemindStampTTL.Seconds()), mode, int64(showsUpRemindCancelTTL.Seconds())).Int()
	if err != nil {
		return false, err
	}
	return applied == 1, nil
}

// showsUpRemindIsCancelled reports whether a member removed 🫡 within the cancel tombstone window.
func showsUpRemindIsCancelled(ctx context.Context, client *redis.Client, chatID, msgID, userID int64) (bool, error) {
	if client == nil {
		return false, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	n, err := client.Exists(rCtx, showsUpRemindCancelKey(chatID, msgID, userID)).Result()
	return n > 0, err
}

// showsUpRemindStampHeld reports whether the stamp still names this update after the insert. A newer removal, a read
// that fails and a stamp that is gone all answer false, so the row is deleted: never kept on a guess.
func showsUpRemindStampHeld(ctx context.Context, client *redis.Client, chatID, msgID, userID, updateID int64) bool {
	if updateID == 0 {
		return true
	}
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	stamp, err := client.Get(rCtx, showsUpRemindStampKey(chatID, msgID, userID)).Int64()
	return err == nil && stamp == updateID
}

// showsUpRemindProtectedAndTitle checks whether the chat has protected content (cached 10 minutes in rmd:pc so
// repeated adds avoid calling getChat through chatPacer, WR-04) and returns the group's title when reminders are allowed.
func showsUpRemindProtectedAndTitle(ctx context.Context, b *gotgbot.Bot, client *redis.Client, mru *gotgbot.MessageReactionUpdated, fields log.Fields) (string, bool) {
	chatID := mru.Chat.Id
	key := showsUpRemindProtectedKey(chatID)
	rCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	cached, cacheErr := client.Get(rCtx, key).Result()
	cancel()
	if cacheErr == nil {
		if cached == "1" {
			return "", false
		}
		if cached == "0" {
			if mru.Chat.Title != "" {
				return mru.Chat.Title, true
			}
			if row, err := chats.GetChatBasicInfoCachedContext(ctx, chatID); err == nil && row != nil {
				return row.ChatName, true
			}
			return "", true
		}
	}
	chat, err := showsUpRemindChat(ctx, b, chatID)
	if err != nil || chat == nil {
		if err != nil {
			log.WithFields(fields).Debugf("[Presence] the chat could not be read for a reminder: %s", chatSendErrClass(err))
		}
		return "", false
	}
	val := "0"
	if chat.HasProtectedContent {
		val = "1"
	}
	setCtx, setCancel := context.WithTimeout(ctx, chatRedisTimeout)
	_ = client.Set(setCtx, key, val, showsUpRemindProtectedTTL).Err()
	setCancel()
	if chat.HasProtectedContent {
		return "", false
	}
	return chat.Title, true
}

// showsUpRemindChat reads the group once through the conversation pacer: its title and whether its messages are
// protected (a protected message cannot be forwarded, so no reminder is stored).
func showsUpRemindChat(ctx context.Context, b *gotgbot.Bot, chatID int64) (*gotgbot.ChatFullInfo, error) {
	var chat *gotgbot.ChatFullInfo
	err := chatPaced(ctx, chatID, func(callCtx context.Context) error {
		var getErr error
		chat, getErr = b.GetChatWithContext(callCtx, chatID, nil)
		return getErr
	})
	return chat, err
}

// showsUpRemindDelete deletes the member's reminder of one message on a context a shutdown cannot cancel and reports
// whether a row went; a failed delete is logged by IDs.
func showsUpRemindDelete(ctx context.Context, chatID, userID, msgID int64) bool {
	record, cancel := showsUpRecordContext(ctx)
	defer cancel()
	removed, err := showsUpRemindDeleteOne(record, chatID, userID, msgID)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Warn("[Presence] a reminder could not be deleted")
		return false
	}
	return removed
}

// showsUpRemindConfirm sends the confirmation to the member's private chat through the conversation pacer, as plain
// text with the jump button when the chat has a link. A member who never started the bot or blocked it (403), and a
// send the pacer refused or Telegram rate limited, get no reminder: the row is deleted, because a reminder the member
// was never told about is worse than a lost tap. Any other failure, an unknown outcome included, keeps the row.
func showsUpRemindConfirm(ctx context.Context, b *gotgbot.Bot, chatID, userID, msgID int64, text string) {
	opts := &gotgbot.SendMessageOpts{LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true}}
	if markup := showsUpRemindKeyboard(chatID, msgID); markup != nil {
		opts.ReplyMarkup = *markup
	}
	err, issued := showsUpPaced(ctx, userID, func(callCtx context.Context) error {
		_, sendErr := b.SendMessageWithContext(callCtx, userID, text, opts)
		return sendErr
	})
	fields := log.Fields{"chat_id": chatID, "user_id": userID}
	switch {
	case err == nil:
		showsUpCount(&showsUpRemindMadeCount, "remind", "made")
	case settingsEditIsForbidden(err) || !issued || showsUpRateLimited(err):
		showsUpRemindDelete(ctx, chatID, userID, msgID)
		showsUpCount(&showsUpRemindDroppedCount, "remind", "dropped")
		log.WithFields(fields).Debugf("[Presence] the reminder confirmation was refused, the reminder is dropped: %s", chatSendErrClass(err))
	default:
		showsUpCount(&showsUpRemindMadeCount, "remind", "made")
		log.WithFields(fields).Debugf("[Presence] the reminder confirmation may not have arrived, the reminder is kept: %s", chatSendErrClass(err))
	}
}
