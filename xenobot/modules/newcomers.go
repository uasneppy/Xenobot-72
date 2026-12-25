package modules

import (
	"context"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
)

// Who is still a newcomer (Phase 54). Rows exist only for people who joined while a rule that asks
// who is new was on, so everyone else is trusted. Whatever cannot be read is "not new": no failure
// ever makes a member a target. A group with every such rule off costs one cached settings read per
// message, join or leave, and no database write.

const (
	newcomerTimeout = 2 * time.Second
	// newcomerAlbumTTL covers every delivery of one album's items.
	newcomerAlbumTTL = time.Hour
)

// updateUncleanKey is the ctx.Data boolean of a message a rule acted on without marking it as being
// removed (the forward blocklist): it does not count as clean.
const updateUncleanKey = "newcomer.unclean"

// Variables only so a test can fail or count the row reads, and fail the write.
var (
	newcomerStateLookup   = newcomers.State
	newcomerSettingsWrite = newcomers.Set
)

var newcomerWarnGate = memberDeleteWarnGate{label: "Newcomers"}

func newcomerWarnf(chatID int64, what string, err error) {
	if newcomerWarnGate.allow(chatID, time.Now()) {
		log.WithField("chat_id", chatID).Warnf("[Newcomers] %s: %s", what, escalationErrClass(err))
	}
}

// newcomerRulesOn reports whether a rule that asks who is new is on. A setting that cannot be read is off.
func newcomerRulesOn(ctx context.Context, chatID int64) bool {
	settings, err := newcomers.Get(ctx, chatID)
	if err != nil {
		newcomerWarnf(chatID, "the settings could not be read", err)
		return false
	}
	return settings.NeedsRows()
}

// newcomerState reports whether the member is still new, and whether a message of theirs has counted.
func newcomerState(ctx context.Context, chatID, userID int64) (isNew, wrote bool) {
	if !newcomerRulesOn(ctx, chatID) {
		return false, false
	}
	isNew, wrote, err := newcomerStateLookup(ctx, chatID, userID)
	if err != nil {
		newcomerWarnf(chatID, "a member's row could not be read", err)
		return false, false
	}
	return isNew, wrote
}

// newcomerRowMemoKey keeps one update's read of its sender's row, which the AI filter, the picture
// check, the rules and the count share.
const newcomerRowMemoKey = "newcomer.row"

type newcomerRow struct {
	userID       int64
	isNew, wrote bool
	err          error
}

// newcomerRowOf is newcomerStateLookup asked once per update. Like it, it does not ask whether a
// rule is on.
func newcomerRowOf(ctx *ext.Context, chatID, userID int64) newcomerRow {
	if row, ok := ctx.Data[newcomerRowMemoKey].(newcomerRow); ok && row.userID == userID {
		return row
	}
	readCtx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	row := newcomerRow{userID: userID}
	row.isNew, row.wrote, row.err = newcomerStateLookup(readCtx, chatID, userID)
	if row.err != nil {
		newcomerWarnf(chatID, "a member's row could not be read", row.err)
		row.isNew, row.wrote = false, false
	}
	newcomerMemo(ctx, newcomerRowMemoKey, row)
	return row
}

// newcomerJoined records a join. It is called for every delivery, not only the one that wins the join's
// dedupe claim: a quick rejoin loses that claim to the first join. Bots never get a row.
func newcomerJoined(chatID int64, chatType string, user gotgbot.User, at time.Time) {
	if (chatType != "group" && chatType != "supergroup") || user.IsBot || user.Id <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	if !newcomerRulesOn(ctx, chatID) {
		return
	}
	if err := newcomers.Joined(ctx, chatID, user.Id, at); err != nil {
		newcomerWarnf(chatID, "a join could not be recorded", err)
	}
}

// newcomerLeft forgets a member who left at at, unless they have joined again since.
func newcomerLeft(chatID, userID int64, at time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	// Settings that cannot be read do not stop the delete: the row of someone gone is of no use.
	if settings, err := newcomers.Get(ctx, chatID); err == nil && !settings.NeedsRows() {
		return
	}
	if err := newcomers.Delete(ctx, chatID, userID, at); err != nil {
		newcomerWarnf(chatID, "a leaving member's row could not be deleted", err)
	}
}

// newcomerApproved trusts a member an admin approved.
func newcomerApproved(chatID, userID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	if !newcomerRulesOn(ctx, chatID) {
		return
	}
	if err := newcomers.Trust(ctx, chatID, userID, time.Now()); err != nil {
		newcomerWarnf(chatID, "an approved member could not be trusted", err)
	}
}

// newcomerUnclean takes back what a message counted when moderation removes it afterwards.
func newcomerUnclean(chatID, userID, messageID int64) {
	if userID <= 0 || messageID <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	if !newcomerRulesOn(ctx, chatID) {
		return
	}
	if err := newcomers.Unclean(ctx, chatID, userID, messageID); err != nil {
		newcomerWarnf(chatID, "a removed message's count could not be taken back", err)
	}
}

// newcomerDropChat drops the settings and rows of a group that changed its ID: like every per-chat
// setting they do not move to the new one.
func newcomerDropChat(chatID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	if err := newcomers.DeleteChat(ctx, chatID); err != nil {
		newcomerWarnf(chatID, "the data of a migrated chat could not be deleted", err)
	}
}

// applyNewcomerSettings is the one write of a group's newcomer, repeat and reaction rules from the
// settings menu. It judges no person's rights.
func applyNewcomerSettings(ctx context.Context, chatID, by int64, change func(*newcomers.Settings)) (newcomers.Settings, error) {
	return newcomerSettingsWrite(ctx, chatID, by, change)
}

// markUpdateUnclean records that a rule acted on the update's message.
func markUpdateUnclean(ctx *ext.Context) {
	if ctx.Data == nil {
		ctx.Data = map[string]any{}
	}
	ctx.Data[updateUncleanKey] = true
	noteUpdateTaken(ctx)
}

// newcomerCountMessage counts a new message no filter touched toward the sender's trust. It runs at
// the message log's handler, after every filter, whatever the log itself is set to. A message the AI
// filter is still judging counts only once the filter lets it pass.
func newcomerCountMessage(b *gotgbot.Bot, ctx *ext.Context) {
	msg := ctx.Message // edits never count
	if msg == nil || (msg.Chat.Type != "group" && msg.Chat.Type != "supergroup") {
		return
	}
	if _, slash, ok := raidFloodItemKey(msg); !ok || slash {
		return
	}
	userID, ok := raidFloodSenderCounts(b, ctx)
	if !ok || ctx.EffectiveSender.User.IsBot {
		return
	}
	// A message only handed to a requirement job counts, as the message log records it: the job takes
	// the count back when it deletes the message.
	if unclean, _ := ctx.Data[updateUncleanKey].(bool); unclean || updateRemovedByModeration(ctx) {
		return
	}
	// With no rule on, the settings the rules already read for this update end it here.
	if settings, ok := ctx.Data[newcomerSettingsMemoKey].(newcomers.Settings); ok && !settings.NeedsRows() {
		return
	}
	// A row this update already read is not read again.
	known := false
	if row, ok := ctx.Data[newcomerRowMemoKey].(newcomerRow); ok && row.userID == userID && row.err == nil {
		if !row.isNew {
			return
		}
		known = true
	}
	chatID, messageID, group, pending := msg.Chat.Id, msg.MessageId, msg.MediaGroupId, updateModerated(ctx)
	deferModerated(ctx, func() {
		if pending && newcomerAlreadyDeleted(chatID, messageID) {
			return
		}
		newcomerCount(chatID, userID, messageID, group, known)
	})
}

// newcomerAlreadyDeleted reports a requirement job that was faster than the count.
func newcomerAlreadyDeleted(chatID, messageID int64) bool {
	ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	client := chatRedisClient()
	return client != nil && chatIsModerated(ctx, client, chatID, messageID)
}

// newcomerCount counts the message. known says the sender was just read as new.
func newcomerCount(chatID, userID, messageID int64, album string, known bool) {
	ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	if !known {
		if isNew, _ := newcomerState(ctx, chatID, userID); !isNew {
			return
		}
	}
	if album != "" && !newcomerAlbumFirst(ctx, chatID, album) {
		return
	}
	if err := newcomers.CountClean(ctx, chatID, userID, messageID, time.Now()); err != nil {
		newcomerWarnf(chatID, "a message could not be counted", err)
	}
}

// newcomerAlbumFirst lets one item of an album count, on whichever replica. Without Redis no item
// does: a member then earns trust later, never sooner.
func newcomerAlbumFirst(ctx context.Context, chatID int64, album string) bool {
	client := modRedisClient()
	if client == nil {
		return false
	}
	first, err := client.SetNX(ctx, "xenobot:mod:newc:{"+strconv.FormatInt(chatID, 10)+"}:"+album, "1", newcomerAlbumTTL).Result()
	return err == nil && first
}
