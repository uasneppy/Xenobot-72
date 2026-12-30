// Package adminguard stores each group's admin guard switch and the admins it has paused. A
// pause lives in the database, so a restart or a cache flush frees nobody. The tables are never
// exported, imported, reset or copied. No log line built here carries anything but IDs and an
// error class.
package adminguard

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

var errNoDatabase = errors.New("database not initialized")

// State is a chat's switch; the zero value is a chat with the guard off, which has no pauses.
// The pauses are not part of it: they are never read from the cache.
type State struct {
	Enabled bool `msgpack:"e"`
}

// Pause is one paused admin: how many people they had removed, and since when.
type Pause struct {
	ChatID, UserID int64
	Removed        int
	CreatedAt      time.Time
}

// CacheKey is the cache key of a chat's state. Its prefix is listed in skipLocal.
func CacheKey(chatID int64) string {
	return cache.CacheKey("admin_guard", chatID)
}

// Get returns the chat's switch through the cache. It creates nothing and returns its error.
func Get(ctx context.Context, chatID int64) (State, error) {
	return cache.GetFromCacheOrLoad(ctx, CacheKey(chatID), cache.DefaultCacheTTL, func(ctx context.Context) (State, error) {
		return GetFresh(ctx, chatID)
	})
}

// GetFresh is Get without the cache.
func GetFresh(ctx context.Context, chatID int64) (State, error) {
	if db.DB == nil {
		return State{}, xenoerrors.Wrap(errNoDatabase, "read the admin guard")
	}
	var row models.ChatAdminGuard
	err := db.DB.WithContext(ctx).Where("chat_id = ?", chatID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && !row.Enabled) {
		return State{}, nil
	}
	if err != nil {
		return State{}, xenoerrors.Wrapf(err, "read the admin guard of chat %d", chatID)
	}
	return State{Enabled: true}, nil
}

// ListPauses returns the chat's pauses, oldest first, without the cache.
func ListPauses(ctx context.Context, chatID int64) ([]Pause, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "list the admin guard pauses")
	}
	var rows []models.ChatAdminGuardPause
	if err := db.DB.WithContext(ctx).Where("chat_id = ?", chatID).Order("created_at, user_id").Find(&rows).Error; err != nil {
		return nil, xenoerrors.Wrapf(err, "list the admin guard pauses of chat %d", chatID)
	}
	pauses := make([]Pause, 0, len(rows))
	for _, row := range rows {
		pauses = append(pauses, Pause{ChatID: row.ChatID, UserID: row.UserID, Removed: row.Removed, CreatedAt: row.CreatedAt})
	}
	return pauses, nil
}

// SetEnabled writes the chat's switch and drops the key. Turning it off deletes the chat's
// pauses in the same transaction.
func SetEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "write the admin guard")
	}
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The switch first: its row lock waits for an AddPause in flight, whose pause the delete
		// below then sees.
		err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "chat_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"enabled", "updated_by", "updated_at"}),
		}).Create(&models.ChatAdminGuard{ChatID: chatID, Enabled: on, UpdatedBy: by, UpdatedAt: time.Now()}).Error
		if err != nil || on {
			return err
		}
		return tx.Where("chat_id = ?", chatID).Delete(&models.ChatAdminGuardPause{}).Error
	})
	if err != nil {
		return xenoerrors.Wrapf(err, "write the admin guard of chat %d", chatID)
	}
	cache.DeleteCache(CacheKey(chatID))
	return nil
}

// AddPause stores a pause. added is true for the one caller whose insert
// wrote the row, and false when the admin is paused already or the switch is off. A zero
// CreatedAt is now.
func AddPause(ctx context.Context, p Pause) (added bool, err error) {
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "add an admin guard pause")
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now()
	}
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row models.ChatAdminGuard
		// Locked, so that turning the guard off cannot pass between this read and the insert.
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("chat_id = ?", p.ChatID).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && !row.Enabled) {
			return nil
		}
		if err != nil {
			return err
		}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.ChatAdminGuardPause{
			ChatID: p.ChatID, UserID: p.UserID, Removed: p.Removed, CreatedAt: p.CreatedAt.UTC(),
		})
		added = res.Error == nil && res.RowsAffected == 1
		return res.Error
	})
	if err != nil {
		return false, xenoerrors.Wrapf(err, "add an admin guard pause in chat %d", p.ChatID)
	}
	return added, nil
}

// EndPause deletes the admin's pause. ended is false when there was none.
func EndPause(ctx context.Context, chatID, userID int64) (ended bool, err error) {
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "end an admin guard pause")
	}
	res := db.DB.WithContext(ctx).Where("chat_id = ? AND user_id = ?", chatID, userID).Delete(&models.ChatAdminGuardPause{})
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "end an admin guard pause in chat %d", chatID)
	}
	return res.RowsAffected == 1, nil
}

// lastWarn is when IsPaused last logged a failed read, in Unix nanoseconds.
var lastWarn atomic.Int64

// IsPaused says whether the bot must not obey the user in the chat. The switch is read through
// the cache, so a group with the guard off costs one cached read; with it on, the pause itself is
// read from the database, so that a stale cache entry neither frees a paused admin nor keeps one.
// What cannot be read is not a pause, so that a database fault never locks every admin out; that
// is logged at most once a minute.
func IsPaused(ctx context.Context, chatID, userID int64) bool {
	state, err := Get(ctx, chatID)
	var paused bool
	if err == nil && state.Enabled {
		paused, err = hasPause(ctx, chatID, userID)
	}
	if err == nil {
		return paused
	}
	now := time.Now().UnixNano()
	if last := lastWarn.Load(); now-last >= int64(time.Minute) && lastWarn.CompareAndSwap(last, now) {
		log.Warnf("[AdminGuard] the pauses of chat %d could not be read, user %d counts as not paused: %s",
			chatID, userID, errClass(err))
	}
	return false
}

// hasPause looks the one pause up in the database.
func hasPause(ctx context.Context, chatID, userID int64) (bool, error) {
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "read an admin guard pause")
	}
	var n int64
	err := db.DB.WithContext(ctx).Model(&models.ChatAdminGuardPause{}).
		Where("chat_id = ? AND user_id = ?", chatID, userID).Count(&n).Error
	if err != nil {
		return false, xenoerrors.Wrapf(err, "read an admin guard pause in chat %d", chatID)
	}
	return n > 0, nil
}

// errClass names an error without its text, which can hold a statement.
func errClass(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "error"
	}
}
