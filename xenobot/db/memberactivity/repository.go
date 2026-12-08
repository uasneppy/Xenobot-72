// Package memberactivity stores the passive activity record of the Welcome-backs community feature
// (Phase 47): per member and chat, the first and last unix second the member was seen, how many distinct UTC
// days they were active on, and when they were last welcomed back. Observe records one observation and, in
// the same step, decides whether it is a return worth a welcome: a member who was active on enough distinct
// days, was away for at least the gap and was not welcomed back within the cooldown. The decision is one
// conditional UPDATE whose WHERE re-checks every part, so of any number of concurrent observations of one
// returning member exactly one wins, across replicas and restarts.
//
// Every read and write is a fresh query scoped by (chat, member): nothing here is cached, and the table holds
// IDs, counts and unix seconds only, never text or names. It is never exported, imported or copied; a seen
// leave, /forgetme, Welcome-backs Off, a presence reset and an import that writes the switch off or turns it
// on from off delete rows (DeleteMember, DeleteChat, DeleteChatTx). No error built here carries anything but
// IDs.
package memberactivity

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

var (
	// ErrInvalidValue is returned, before any statement, for a chat ID that is not negative or a user ID that
	// is not positive.
	ErrInvalidValue = errors.New("memberactivity: invalid value")

	errNoDatabase = errors.New("database not initialized")
)

// WelcomeRule is when a returning member earns a welcome-back. With Allow false an observation only records
// activity and never claims a welcome. Otherwise the member needs at least MinDays distinct active days, a
// last sighting at least Gap before the observation, and no welcome-back within Cooldown.
type WelcomeRule struct {
	Allow    bool
	MinDays  int
	Gap      time.Duration
	Cooldown time.Duration
}

const secondsPerDay = 86400

// UTCDay is the day number of t counted from the Unix epoch in UTC (t.Unix() divided by 86400).
func UTCDay(t time.Time) int64 {
	return t.Unix() / secondsPerDay
}

const (
	insertActivitySQL = `INSERT INTO chat_member_activity
(chat_id, user_id, first_seen_unix, last_seen_unix, active_days, last_active_day, welcomed_back_unix)
VALUES (?, ?, ?, ?, 1, ?, 0)
ON CONFLICT (chat_id, user_id) DO NOTHING`

	// claimWelcomeSQL moves the member's record forward and stamps the welcome in one statement whose WHERE
	// re-checks every part of the rule, so only one concurrent caller matches the row.
	claimWelcomeSQL = `UPDATE chat_member_activity
SET welcomed_back_unix = ?,
    last_seen_unix = ?,
    active_days = active_days + CASE WHEN last_active_day < ? THEN 1 ELSE 0 END,
    last_active_day = CASE WHEN last_active_day < ? THEN ? ELSE last_active_day END
WHERE chat_id = ? AND user_id = ?
  AND active_days >= ?
  AND last_seen_unix <= ?
  AND (welcomed_back_unix = 0 OR welcomed_back_unix <= ?)`

	// touchActivitySQL records an observation without a welcome: a later UTC day adds one active day, an older
	// or same-day observation adds none and never moves the clock backwards.
	touchActivitySQL = `UPDATE chat_member_activity
SET last_seen_unix = CASE WHEN last_seen_unix < ? THEN ? ELSE last_seen_unix END,
    active_days = active_days + CASE WHEN last_active_day < ? THEN 1 ELSE 0 END,
    last_active_day = CASE WHEN last_active_day < ? THEN ? ELSE last_active_day END
WHERE chat_id = ? AND user_id = ?`
)

func checkScope(chatID, userID int64) error {
	if chatID >= 0 || userID <= 0 {
		return ErrInvalidValue
	}
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "use the member activity")
	}
	return nil
}

// Observe records one observation of a member at now and reports whether it is a welcome-back this caller
// won. A member with no row gets one (first seen and last seen now, one active day) and is never welcomed. For
// a known member with rule.Allow, one conditional update claims the welcome when the rule holds (see
// WelcomeRule), stamps welcomed_back_unix and moves last_seen to now; every other observation only touches
// the row. A chat ID that is not negative or a user ID that is not positive is ErrInvalidValue.
func Observe(ctx context.Context, chatID, userID int64, now time.Time, rule WelcomeRule) (bool, error) {
	if err := checkScope(chatID, userID); err != nil {
		return false, err
	}
	nowUnix := now.Unix()
	today := UTCDay(now)
	conn := db.DB.WithContext(ctx)

	ins := conn.Exec(insertActivitySQL, chatID, userID, nowUnix, nowUnix, today)
	if ins.Error != nil {
		return false, xenoerrors.Wrapf(ins.Error, "record the activity of user %d in chat %d", userID, chatID)
	}
	if ins.RowsAffected == 1 {
		return false, nil
	}

	if rule.Allow {
		claim := conn.Exec(claimWelcomeSQL,
			nowUnix, nowUnix, today, today, today,
			chatID, userID,
			rule.MinDays,
			now.Add(-rule.Gap).Unix(),
			now.Add(-rule.Cooldown).Unix(),
		)
		if claim.Error != nil {
			return false, xenoerrors.Wrapf(claim.Error, "claim the welcome-back of user %d in chat %d", userID, chatID)
		}
		if claim.RowsAffected == 1 {
			return true, nil
		}
	}

	touch := conn.Exec(touchActivitySQL, nowUnix, nowUnix, today, today, today, chatID, userID)
	if touch.Error != nil {
		return false, xenoerrors.Wrapf(touch.Error, "touch the activity of user %d in chat %d", userID, chatID)
	}
	return false, nil
}

// Get reads one member's activity record; found is false when the member has none.
func Get(ctx context.Context, chatID, userID int64) (models.ChatMemberActivity, bool, error) {
	if err := checkScope(chatID, userID); err != nil {
		return models.ChatMemberActivity{}, false, err
	}
	var row models.ChatMemberActivity
	err := db.DB.WithContext(ctx).Where("chat_id = ? AND user_id = ?", chatID, userID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.ChatMemberActivity{}, false, nil
	}
	if err != nil {
		return models.ChatMemberActivity{}, false, xenoerrors.Wrapf(err, "read the activity of user %d in chat %d", userID, chatID)
	}
	return row, true, nil
}

// DeleteMember removes one member's activity record in one chat and reports whether a row went.
func DeleteMember(ctx context.Context, chatID, userID int64) (bool, error) {
	if err := checkScope(chatID, userID); err != nil {
		return false, err
	}
	res := db.DB.WithContext(ctx).Where("chat_id = ? AND user_id = ?", chatID, userID).Delete(&models.ChatMemberActivity{})
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "delete the activity of user %d in chat %d", userID, chatID)
	}
	return res.RowsAffected > 0, nil
}

// DeleteChat removes every activity record of a chat.
func DeleteChat(ctx context.Context, chatID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the member activity")
	}
	return DeleteChatTx(db.DB.WithContext(ctx), chatID)
}

// DeleteChatTx removes every activity record of a chat inside tx.
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the member activity")
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatMemberActivity{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the member activity of chat %d", chatID)
	}
	return nil
}
