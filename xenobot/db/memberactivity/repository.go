// Package memberactivity stores the passive activity record of the Welcome-backs community feature
// (Phase 47).
package memberactivity

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

var (
	// ErrInvalidValue is returned, before any statement, for an argument that cannot be used.
	ErrInvalidValue = errors.New("memberactivity: invalid value")
	errNotYet       = errors.New("memberactivity: not implemented")
)

// WelcomeRule is when a returning member earns a welcome-back.
type WelcomeRule struct {
	Allow    bool
	MinDays  int
	Gap      time.Duration
	Cooldown time.Duration
}

// UTCDay is the day number of t since the epoch, in UTC.
func UTCDay(t time.Time) int64 { return -1 }

// Observe records a member's activity.
func Observe(ctx context.Context, chatID, userID int64, now time.Time, rule WelcomeRule) (bool, error) {
	return false, errNotYet
}

// Get reads a member's record.
func Get(ctx context.Context, chatID, userID int64) (models.ChatMemberActivity, bool, error) {
	return models.ChatMemberActivity{}, false, errNotYet
}

// DeleteMember removes a member's record.
func DeleteMember(ctx context.Context, chatID, userID int64) (bool, error) { return false, errNotYet }

// DeleteChat removes a chat's records.
func DeleteChat(ctx context.Context, chatID int64) error { return errNotYet }

// DeleteChatTx removes a chat's records inside tx.
func DeleteChatTx(tx *gorm.DB, chatID int64) error { return errNotYet }
