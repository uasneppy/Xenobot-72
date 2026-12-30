package daymem

import (
	"context"
	"slices"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

// deletePoints deletes points of a chat with their links and returns how many points went.
func deletePoints(tx *gorm.DB, chatID int64, ids []int64) (int64, error) {
	var deleted int64
	for some := range slices.Chunk(ids, batch) {
		if err := tx.Where("chat_id = ? AND point_id IN ?", chatID, some).Delete(&models.ChatDayLink{}).Error; err != nil {
			return 0, err
		}
		res := tx.Where("chat_id = ? AND id IN ?", chatID, some).Delete(&models.ChatDayPoint{})
		if res.Error != nil {
			return 0, res.Error
		}
		deleted += res.RowsAffected
	}
	return deleted, nil
}

// trimPoints deletes the points of all that are not among keep.
func trimPoints(tx *gorm.DB, chatID int64, all, keep []Point) error {
	kept := make(map[int64]bool, len(keep))
	for _, p := range keep {
		kept[p.ID] = true
	}
	var ids []int64
	for _, p := range all {
		if !kept[p.ID] {
			ids = append(ids, p.ID)
		}
	}
	_, err := deletePoints(tx, chatID, ids)
	return err
}

// deleteRowPoints deletes every point of one row.
func deleteRowPoints(tx *gorm.DB, chatID, dayID int64) error {
	var ids []int64
	if err := tx.Model(&models.ChatDayPoint{}).Where("chat_id = ? AND day_id = ?", chatID, dayID).Pluck("id", &ids).Error; err != nil {
		return err
	}
	_, err := deletePoints(tx, chatID, ids)
	return err
}

// deleteRow deletes one row with its points and links.
func deleteRow(tx *gorm.DB, chatID, dayID int64) error {
	if err := deleteRowPoints(tx, chatID, dayID); err != nil {
		return err
	}
	return tx.Where("chat_id = ? AND id = ?", chatID, dayID).Delete(&models.ChatDay{}).Error
}

// markGone records that date was deleted. lastLogID keeps the chat's covered position from falling back,
// which would make the writer read messages again.
func markGone(tx *gorm.DB, chatID int64, date string, lastLogID int64) error {
	row, err := findRow(tx, chatID, models.ChatDayGone, date)
	if err != nil {
		return err
	}
	if row == nil {
		row = newRow(chatID, models.ChatDayGone, date)
		row.Days = 0
	}
	row.LastLogID = max(row.LastLogID, lastLogID)
	return tx.Save(row).Error
}

// removePoints is deletePoints for a removal of a member or a message: the mood of a day that loses a point
// goes too, because it was written from the same lines.
func removePoints(tx *gorm.DB, chatID int64, ids []int64) (int64, error) {
	for some := range slices.Chunk(ids, batch) {
		days := tx.Model(&models.ChatDayPoint{}).Select("day_id").Where("chat_id = ? AND id IN ?", chatID, some)
		if err := tx.Model(&models.ChatDay{}).Where("chat_id = ? AND id IN (?)", chatID, days).Update("mood", "").Error; err != nil {
			return 0, err
		}
	}
	return deletePoints(tx, chatID, ids)
}

// Remove takes back points found by what they say: it deletes them, clears the moods of their days and of the
// rows in moodDays, and returns how many points and named moods went.
func Remove(ctx context.Context, chatID int64, ids, moodDays []int64) (int64, error) {
	var removed int64
	err := write(ctx, "remove what names a member", func(tx *gorm.DB) error {
		for some := range slices.Chunk(moodDays, batch) {
			res := tx.Model(&models.ChatDay{}).Where("chat_id = ? AND id IN ? AND mood <> ''", chatID, some).Update("mood", "")
			if res.Error != nil {
				return res.Error
			}
			removed += res.RowsAffected
		}
		n, err := removePoints(tx, chatID, ids)
		removed += n
		return err
	}, chatID)
	if err != nil {
		return 0, err
	}
	return removed, nil
}

// All returns every note, day and month of the chat with its points and their links.
func All(ctx context.Context, chatID int64) ([]Day, error) {
	tx, err := reader(ctx)
	if err != nil {
		return nil, err
	}
	var rows []models.ChatDay
	err = tx.Where("chat_id = ? AND kind <> ?", chatID, models.ChatDayGone).Find(&rows).Error
	var days []Day
	if err == nil {
		days, err = withPoints(tx, chatID, rows)
	}
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the daily memory of chat %d", chatID)
	}
	return days, nil
}

// DeletePoint deletes one point of the chat and reports whether it was there.
func DeletePoint(ctx context.Context, chatID, id int64) (bool, error) {
	var deleted int64
	err := write(ctx, "delete a point", func(tx *gorm.DB) error {
		var err error
		deleted, err = deletePoints(tx, chatID, []int64{id})
		return err
	}, chatID)
	return err == nil && deleted > 0, err
}

// DeleteDay deletes one day, month or notes row of the chat and reports whether it was there. A day or
// today's notes leave a gone row, so the writer never writes that date again.
func DeleteDay(ctx context.Context, chatID, id int64) (bool, error) {
	found := false
	err := write(ctx, "delete a day", func(tx *gorm.DB) error {
		var rows []models.ChatDay
		if err := tx.Where("chat_id = ? AND id = ? AND kind <> ?", chatID, id, models.ChatDayGone).Limit(1).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		found = true
		row := rows[0]
		if row.Kind == models.ChatDayMonth {
			return deleteRow(tx, chatID, row.ID)
		}
		// The date's other row (notes beside a day after a zone change) goes with it.
		var same []models.ChatDay
		if err := tx.Where("chat_id = ? AND day = ? AND kind IN ?", chatID, row.Day,
			[]string{models.ChatDayNotes, models.ChatDayDay}).Find(&same).Error; err != nil {
			return err
		}
		var lastLogID int64
		for _, r := range same {
			lastLogID = max(lastLogID, r.LastLogID)
			if err := deleteRow(tx, chatID, r.ID); err != nil {
				return err
			}
		}
		return markGone(tx, chatID, row.Day, lastLogID)
	}, chatID)
	return err == nil && found, err
}

// deleteLinked deletes the points that carry a link of one of kinds to one of refs.
func deleteLinked(ctx context.Context, what string, chatID int64, kinds []string, refs []int64) (int64, error) {
	var deleted int64
	err := write(ctx, what, func(tx *gorm.DB) error {
		var ids []int64
		for some := range slices.Chunk(refs, batch) {
			var found []int64
			if err := tx.Model(&models.ChatDayLink{}).Where("chat_id = ? AND kind IN ? AND ref IN ?", chatID, kinds, some).
				Pluck("point_id", &found).Error; err != nil {
				return err
			}
			ids = append(ids, found...)
		}
		slices.Sort(ids)
		var err error
		deleted, err = removePoints(tx, chatID, slices.Compact(ids))
		return err
	}, chatID)
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// DeleteMember deletes every point about the member or made from their messages and returns how many.
func DeleteMember(ctx context.Context, chatID, userID int64) (int64, error) {
	return deleteLinked(ctx, "delete the points of a member", chatID,
		[]string{models.ChatDayLinkAbout, models.ChatDayLinkSource}, []int64{userID})
}

// DeleteMessages deletes every point made from one of the messages and returns how many.
func DeleteMessages(ctx context.Context, chatID int64, ids ...int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return deleteLinked(ctx, "delete the points of messages", chatID, []string{models.ChatDayLinkMessage}, ids)
}

func deleteChat(tx *gorm.DB, chatID int64) error {
	for _, model := range []any{&models.ChatDayLink{}, &models.ChatDayPoint{}, &models.ChatDay{}} {
		if err := tx.Where("chat_id = ?", chatID).Delete(model).Error; err != nil {
			return err
		}
	}
	return nil
}

// DeleteChat deletes every day, month, notes and gone row of the chat. Opt-outs stay.
func DeleteChat(ctx context.Context, chatID int64) error {
	return write(ctx, "delete the daily memory of a chat", func(tx *gorm.DB) error {
		return deleteChat(tx, chatID)
	}, chatID)
}

// Wipe is DeleteChat followed by a gone row for each of dates, the last of them holding covered, so that
// a writer that stays on starts after what was wiped.
func Wipe(ctx context.Context, chatID int64, dates []string, covered int64) error {
	for _, date := range dates {
		if !validDate(date) {
			return ErrInvalidEntry
		}
	}
	return write(ctx, "wipe the daily memory of a chat", func(tx *gorm.DB) error {
		if err := deleteChat(tx, chatID); err != nil {
			return err
		}
		for i, date := range dates {
			var lastLogID int64
			if i == len(dates)-1 {
				lastLogID = covered
			}
			if err := markGone(tx, chatID, date, lastLogID); err != nil {
				return err
			}
		}
		return nil
	}, chatID)
}

// CountAbout counts the chat's points about the member.
func CountAbout(ctx context.Context, chatID, userID int64) (int, error) {
	tx, err := reader(ctx)
	if err != nil {
		return 0, err
	}
	var n int64
	err = tx.Model(&models.ChatDayLink{}).
		Where("chat_id = ? AND kind = ? AND ref = ?", chatID, models.ChatDayLinkAbout, userID).Count(&n).Error
	if err != nil {
		return 0, xenoerrors.Wrapf(err, "count the points about a member of chat %d", chatID)
	}
	return int(n), nil
}

// ChatsAbout lists the chats that hold a point about the member.
func ChatsAbout(ctx context.Context, userID int64) ([]int64, error) {
	tx, err := reader(ctx)
	if err != nil {
		return nil, err
	}
	var ids []int64
	// The literal kind lets PostgreSQL use the partial index on ref.
	err = tx.Model(&models.ChatDayLink{}).Where("kind = 'a' AND ref = ?", userID).
		Distinct("chat_id").Order("chat_id").Pluck("chat_id", &ids).Error
	if err != nil {
		return nil, xenoerrors.Wrap(err, "list the chats about a member")
	}
	return ids, nil
}

// Rekey moves a group's days, months, points, gone rows and opt-outs to its new chat ID. The new group
// numbers its messages anew, so message links and today's notes are dropped and every last_log_id is 0.
// A row the new chat already has wins over the moved one, and a date the new chat deleted stays deleted.
func Rekey(ctx context.Context, oldChatID, newChatID int64) error {
	if oldChatID == newChatID {
		return nil
	}
	return write(ctx, "move the daily memory of a chat", func(tx *gorm.DB) error {
		if err := dropNotes(tx, oldChatID); err != nil {
			return err
		}
		if err := tx.Where("chat_id = ? AND kind = ?", oldChatID, models.ChatDayLinkMessage).Delete(&models.ChatDayLink{}).Error; err != nil {
			return err
		}
		var old []models.ChatDay
		if err := tx.Where("chat_id = ?", oldChatID).Find(&old).Error; err != nil {
			return err
		}
		for _, row := range old {
			there, err := findRow(tx, newChatID, row.Kind, row.Day)
			if err != nil {
				return err
			}
			if there == nil && row.Kind == models.ChatDayDay {
				if there, err = findRow(tx, newChatID, models.ChatDayGone, row.Day); err != nil {
					return err
				}
			}
			if there != nil {
				if err := deleteRow(tx, oldChatID, row.ID); err != nil {
					return err
				}
			}
		}
		if err := tx.Model(&models.ChatDay{}).Where("chat_id = ?", oldChatID).
			Updates(map[string]any{"chat_id": newChatID, "last_log_id": 0}).Error; err != nil {
			return err
		}
		for _, model := range []any{&models.ChatDayPoint{}, &models.ChatDayLink{}} {
			if err := tx.Model(model).Where("chat_id = ?", oldChatID).Update("chat_id", newChatID).Error; err != nil {
				return err
			}
		}
		return moveOptOuts(tx, oldChatID, newChatID)
	}, oldChatID, newChatID)
}
