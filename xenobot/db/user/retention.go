package user

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// BlankStaleNames empties the username and name of up to limit accounts not seen or written since cutoff
// and returns how many it emptied. The row, its ID and its language stay. The accounts in keep and the
// bot's team are never touched. Both times are asked, because a row written without a sighting has no
// usable last_activity.
func BlankStaleNames(ctx context.Context, cutoff time.Time, limit int, keep ...int64) (int64, error) {
	stale := func(tx *gorm.DB) *gorm.DB {
		tx = tx.Where("COALESCE(username, '') <> '' OR COALESCE(name, '') <> ''").
			Where("last_activity IS NULL OR last_activity < ?", cutoff).
			Where("updated_at IS NULL OR updated_at < ?", cutoff).
			Where("user_id NOT IN (?)", db.DB.Model(&models.DevSettings{}).Select("user_id").
				Where("is_dev = ? OR sudo = ?", true, true))
		if len(keep) > 0 {
			tx = tx.Where("user_id NOT IN ?", keep)
		}
		return tx
	}
	var ids []int64
	if err := db.DB.WithContext(ctx).Model(&models.User{}).Scopes(stale).Limit(limit).
		Pluck("user_id", &ids).Error; err != nil {
		return 0, fmt.Errorf("list stale user names: %w", err)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	// The conditions are asked again, so an account seen since the list was read keeps its name.
	// UpdateColumns leaves updated_at as it was.
	result := db.DB.WithContext(ctx).Model(&models.User{}).Scopes(stale).Where("user_id IN ?", ids).
		UpdateColumns(map[string]any{"username": "", "name": ""})
	if result.Error != nil {
		return 0, fmt.Errorf("blank stale user names: %w", result.Error)
	}
	for _, id := range ids {
		cache.DeleteCache(cache.CacheKey("user", id))
	}
	return result.RowsAffected, nil
}
