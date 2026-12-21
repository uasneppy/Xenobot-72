// Package filteropts stores each group's switches for what its word filters catch.
package filteropts

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

var errNoDatabase = errors.New("database not initialized")

// Options is a chat's filter switches; the zero value is a chat with no row.
type Options struct {
	// CatchDisguised makes the blacklist match a word written with look-alike letters too.
	CatchDisguised bool `msgpack:"d"`
}

// CacheKey is the cache key of a chat's options. Its prefix is listed in skipLocal.
func CacheKey(chatID int64) string {
	return cache.CacheKey("filter_options", chatID)
}

// Get returns the chat's options through the cache. It creates nothing and returns its error.
func Get(ctx context.Context, chatID int64) (Options, error) {
	return cache.GetFromCacheOrLoad(ctx, CacheKey(chatID), cache.DefaultCacheTTL, func(ctx context.Context) (Options, error) {
		return GetFresh(ctx, chatID)
	})
}

// GetFresh is Get without the cache.
func GetFresh(ctx context.Context, chatID int64) (Options, error) {
	if db.DB == nil {
		return Options{}, xenoerrors.Wrap(errNoDatabase, "read filter options")
	}
	var row models.ChatFilterOptions
	err := db.DB.WithContext(ctx).Where("chat_id = ?", chatID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Options{}, nil
	}
	if err != nil {
		return Options{}, xenoerrors.Wrapf(err, "read the filter options of chat %d", chatID)
	}
	return Options{CatchDisguised: row.CatchDisguised}, nil
}

// SetCatchDisguised writes the Catch disguised words switch with one column-targeted upsert and
// drops the key.
func SetCatchDisguised(ctx context.Context, chatID int64, on bool, by int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "write filter options")
	}
	err := db.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "chat_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"catch_disguised", "updated_by", "updated_at"}),
	}).Create(&models.ChatFilterOptions{ChatID: chatID, CatchDisguised: on, UpdatedBy: by, UpdatedAt: time.Now()}).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "write the filter options of chat %d", chatID)
	}
	cache.DeleteCache(CacheKey(chatID))
	return nil
}
