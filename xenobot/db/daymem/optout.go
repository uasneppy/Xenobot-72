package daymem

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

// OptedOut returns the members of a chat who asked not to be written about, read fresh.
func OptedOut(ctx context.Context, chatID int64) (map[int64]bool, error) {
	tx, err := reader(ctx)
	if err != nil {
		return nil, err
	}
	var ids []int64
	if err := tx.Model(&models.ChatMemoryOptOut{}).Where("chat_id = ?", chatID).Pluck("user_id", &ids).Error; err != nil {
		return nil, xenoerrors.Wrapf(err, "read the opt-outs of chat %d", chatID)
	}
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// OptedOutChats returns the chats where the member asked not to be written about, read fresh.
func OptedOutChats(ctx context.Context, userID int64) ([]int64, error) {
	tx, err := reader(ctx)
	if err != nil {
		return nil, err
	}
	var ids []int64
	err = tx.Model(&models.ChatMemoryOptOut{}).Where("user_id = ?", userID).Order("chat_id").Pluck("chat_id", &ids).Error
	if err != nil {
		return nil, xenoerrors.Wrap(err, "list the chats a member opted out of")
	}
	return ids, nil
}

// SetOptOut records or takes back a member's wish not to be written about. It removes no point.
func SetOptOut(ctx context.Context, chatID, userID int64, on bool) error {
	if userID <= 0 {
		return ErrInvalidEntry
	}
	return write(ctx, "set a memory opt-out", func(tx *gorm.DB) error {
		if !on {
			return tx.Where("chat_id = ? AND user_id = ?", chatID, userID).Delete(&models.ChatMemoryOptOut{}).Error
		}
		row := models.ChatMemoryOptOut{ChatID: chatID, UserID: userID, CreatedAt: time.Now().UTC().Truncate(time.Second)}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
	}, chatID)
}

// moveOptOuts moves a chat's opt-outs to newChatID, keeping the ones already there.
func moveOptOuts(tx *gorm.DB, oldChatID, newChatID int64) error {
	var rows []models.ChatMemoryOptOut
	if err := tx.Where("chat_id = ?", oldChatID).Find(&rows).Error; err != nil {
		return err
	}
	for i := range rows {
		rows[i].ChatID = newChatID
	}
	if len(rows) > 0 {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(rows, batch/4).Error; err != nil {
			return err
		}
	}
	return tx.Where("chat_id = ?", oldChatID).Delete(&models.ChatMemoryOptOut{}).Error
}
