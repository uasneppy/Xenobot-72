// Package trustedlinks stores the websites and Telegram chats each group's admins trust.
package trustedlinks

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

// MaxEntries is the most entries kept per group. The cap is soft: two adds at once can pass it by one.
const MaxEntries = 100

var errNoDatabase = errors.New("database not initialized")

// AddResult is what Add did.
type AddResult int

const (
	// Added means the entry was stored.
	Added AddResult = iota
	// Duplicate means the group already trusts the entry.
	Duplicate
	// Full means the group holds MaxEntries.
	Full
)

// list is the cached value: the entries of a chat.
type list struct {
	Entries []string `msgpack:"e"`
}

// CacheKey is the cache key of a chat's list. Its prefix is listed in skipLocal.
func CacheKey(chatID int64) string {
	return cache.CacheKey("trusted_links", chatID)
}

// Get returns the chat's entries through the cache. It creates nothing and returns its error.
func Get(ctx context.Context, chatID int64) ([]string, error) {
	cached, err := cache.GetFromCacheOrLoad(ctx, CacheKey(chatID), cache.DefaultCacheTTL, func(ctx context.Context) (list, error) {
		rows, err := List(ctx, chatID)
		if err != nil {
			return list{}, err
		}
		entries := make([]string, 0, len(rows))
		for _, row := range rows {
			entries = append(entries, row.Entry)
		}
		return list{Entries: entries}, nil
	})
	return cached.Entries, err
}

// List returns the chat's rows in the order they were added, without the cache.
func List(ctx context.Context, chatID int64) ([]models.ChatTrustedLink, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read trusted links")
	}
	var rows []models.ChatTrustedLink
	if err := db.DB.WithContext(ctx).Where("chat_id = ?", chatID).Order("id").Find(&rows).Error; err != nil {
		return nil, xenoerrors.Wrapf(err, "read the trusted links of chat %d", chatID)
	}
	return rows, nil
}

// GetEntry reads one row by ID, only when it belongs to the chat: a missing and a foreign ID are
// nil, nil.
func GetEntry(ctx context.Context, chatID, id int64) (*models.ChatTrustedLink, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read a trusted link")
	}
	var row models.ChatTrustedLink
	err := db.DB.WithContext(ctx).Where("id = ? AND chat_id = ?", id, chatID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read a trusted link of chat %d", chatID)
	}
	return &row, nil
}

// Count counts the chat's entries, without the cache.
func Count(ctx context.Context, chatID int64) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "count trusted links")
	}
	var n int64
	if err := db.DB.WithContext(ctx).Model(&models.ChatTrustedLink{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
		return 0, xenoerrors.Wrapf(err, "count the trusted links of chat %d", chatID)
	}
	return n, nil
}

// Add stores entry, a value of trustedlink.Normalize, and drops the key.
func Add(ctx context.Context, chatID int64, entry string, by int64) (AddResult, error) {
	if db.DB == nil {
		return Added, xenoerrors.Wrap(errNoDatabase, "write trusted links")
	}
	result := Added
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var same, all int64
		if err := tx.Model(&models.ChatTrustedLink{}).Where("chat_id = ? AND entry = ?", chatID, entry).Count(&same).Error; err != nil {
			return err
		}
		if same > 0 {
			result = Duplicate
			return nil
		}
		if err := tx.Model(&models.ChatTrustedLink{}).Where("chat_id = ?", chatID).Count(&all).Error; err != nil {
			return err
		}
		if all >= MaxEntries {
			result = Full
			return nil
		}
		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).
			Create(&models.ChatTrustedLink{ChatID: chatID, Entry: entry, CreatedBy: by, CreatedAt: time.Now()})
		if insert.Error == nil && insert.RowsAffected == 0 {
			result = Duplicate
		}
		return insert.Error
	})
	if err != nil {
		return result, xenoerrors.Wrapf(err, "add a trusted link of chat %d", chatID)
	}
	if result == Added {
		cache.DeleteCache(CacheKey(chatID))
	}
	return result, nil
}

// RemoveByID deletes one row by ID, only when it belongs to the chat, in one statement, and
// returns the row that went (nil when none did).
func RemoveByID(ctx context.Context, chatID, id int64) (*models.ChatTrustedLink, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "remove a trusted link")
	}
	var rows []models.ChatTrustedLink
	result := db.DB.WithContext(ctx).Clauses(clause.Returning{}).Where("id = ? AND chat_id = ?", id, chatID).Delete(&rows)
	if result.Error != nil {
		return nil, xenoerrors.Wrapf(result.Error, "remove a trusted link of chat %d", chatID)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	cache.DeleteCache(CacheKey(chatID))
	return &rows[0], nil
}
