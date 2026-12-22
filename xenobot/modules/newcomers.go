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

// newcomerJoined records a join. Bots never get a row.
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

// newcomerLeft forgets a member who left.
func newcomerLeft(chatID, userID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	// Settings that cannot be read do not stop the delete: the row of someone gone is of no use.
	if settings, err := newcomers.Get(ctx, chatID); err == nil && !settings.NeedsRows() {
		return
	}
	if err := newcomers.Delete(ctx, chatID, userID); err != nil {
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
	if unclean, _ := ctx.Data[updateUncleanKey].(bool); unclean || updateModerated(ctx) {
		return
	}
	// With no rule on, the settings the rules already read for this update end it here.
	if settings, ok := ctx.Data[newcomerSettingsMemoKey].(newcomers.Settings); ok && !settings.NeedsRows() {
		return
	}
	chatID, messageID, group := msg.Chat.Id, msg.MessageId, msg.MediaGroupId
	deferModerated(ctx, func() { newcomerCount(chatID, userID, messageID, group) })
}

func newcomerCount(chatID, userID, messageID int64, album string) {
	ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	if isNew, _ := newcomerState(ctx, chatID, userID); !isNew {
		return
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
