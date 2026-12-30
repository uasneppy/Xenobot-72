package daymem

import (
	"context"
	"slices"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// What the morning line reads: one point at a time, each offered once.

// OfferMorning returns the newest fit point of a closed day dated from or later that was never offered, and
// marks it offered. Of several callers one gets it. ok is false when there is none.
func OfferMorning(ctx context.Context, chatID int64, from string) (point Point, ok bool, err error) {
	if !validDate(from) {
		return Point{}, false, ErrInvalidEntry
	}
	err = write(ctx, "offer a point to the morning line", func(tx *gorm.DB) error {
		var rows []models.ChatDayPoint
		err := tx.Model(&models.ChatDayPoint{}).Select("chat_day_points.*").
			Joins("JOIN chat_days ON chat_days.id = chat_day_points.day_id AND chat_days.chat_id = chat_day_points.chat_id").
			Where("chat_day_points.chat_id = ? AND chat_day_points.fit = ? AND chat_day_points.offered = ?", chatID, true, false).
			Where("chat_days.kind = ? AND chat_days.day >= ?", models.ChatDayDay, from).
			Order("chat_days.day DESC, chat_day_points.pos DESC, chat_day_points.id DESC").Limit(1).Find(&rows).Error
		if err != nil || len(rows) == 0 {
			return err
		}
		if err := tx.Model(&rows[0]).Update("offered", true).Error; err != nil {
			return err
		}
		points, err := pointsOf(tx, chatID, []int64{rows[0].DayID}, true)
		if err != nil {
			return err
		}
		of := points[rows[0].DayID]
		if i := slices.IndexFunc(of, func(p Point) bool { return p.ID == rows[0].ID }); i >= 0 {
			point, ok = of[i], true
		}
		return nil
	}, chatID)
	if err != nil {
		return Point{}, false, err
	}
	return point, ok, nil
}

// ReturnMorning un-marks a point whose line was never sent, so that it can be offered again.
func ReturnMorning(ctx context.Context, chatID, id int64) error {
	return write(ctx, "return a point of the morning line", func(tx *gorm.DB) error {
		return tx.Model(&models.ChatDayPoint{}).Where("chat_id = ? AND id = ?", chatID, id).Update("offered", false).Error
	}, chatID)
}
