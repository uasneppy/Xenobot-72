// Package milestones stores the member-count milestone high-water mark of the Milestones community feature
// (Phase 47). For picks the milestone a member count has reached (50, 100, 250, 500, 1000, then every 1, 2.5
// and 5 times 10^n step), and Observe keeps one monotonic mark per chat: the first observation stores a
// silent baseline, a higher milestone is claimed by exactly one of any number of concurrent callers, and a
// lower or equal one changes nothing, so a milestone is announced once and a shrinking group never repeats it.
//
// Every read and write is a fresh query: nothing here is cached. The table is never exported, imported or
// copied; Milestones Off, a presence reset and an import that writes the switch off or turns it on from off
// delete the row (DeleteChat, DeleteChatTx), so the next observation after re-enabling is a silent baseline.
// No error built here carries anything but IDs.
package milestones

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

var (
	// ErrInvalidValue is returned, before any statement, for a chat ID that is not negative or a milestone
	// that is negative.
	ErrInvalidValue = errors.New("milestones: invalid value")

	errNoDatabase = errors.New("database not initialized")
)

// Outcome is what Observe did with a milestone.
type Outcome int

// The outcomes of Observe.
const (
	// Baseline: the chat had no mark, the milestone was stored as a silent baseline and nothing is announced.
	Baseline Outcome = iota
	// Crossed: the milestone is higher than the mark, this caller moved the mark and may announce it.
	Crossed
	// Unchanged: the milestone is not higher than the mark, nothing changed.
	Unchanged
)

// Result is the answer of Observe: the outcome and, for Crossed, the mark before it moved (what Release
// puts back).
type Result struct {
	Outcome  Outcome
	Previous int64
}

// maxMilestoneBase bounds the 10^n series For walks: the largest milestone is 5 times this.
const maxMilestoneBase int64 = 1_000_000_000_000

// For returns the largest milestone at or below count: 0 below 50, then 50, 100, 250, 500, 1000 and every 1,
// 2.5 and 5 times 10^n above. It is pure.
func For(count int64) int64 {
	switch {
	case count < 50:
		return 0
	case count < 100:
		return 50
	case count < 250:
		return 100
	case count < 500:
		return 250
	case count < 1000:
		return 500
	}
	best := int64(0)
	for base := int64(1000); base <= maxMilestoneBase; base *= 10 {
		for _, m := range [3]int64{base, base * 5 / 2, base * 5} {
			if m <= count && m > best {
				best = m
			}
		}
	}
	return best
}

func checkChat(chatID int64) error {
	if chatID >= 0 {
		return ErrInvalidValue
	}
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "use the milestones")
	}
	return nil
}

// Observe records milestone for chatID at now, in one transaction. With no row the milestone is stored as a
// silent baseline (Baseline). With a row the row is locked and read: a milestone above the high-water mark
// moves it and returns Crossed with the mark it replaced, so of many concurrent callers exactly one gets
// Crossed; an equal or lower milestone returns Unchanged and writes nothing.
func Observe(ctx context.Context, chatID, milestone int64, now time.Time) (Result, error) {
	if err := checkChat(chatID); err != nil {
		return Result{}, err
	}
	if milestone < 0 {
		return Result{}, ErrInvalidValue
	}
	var result Result
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ins := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "chat_id"}},
			DoNothing: true,
		}).Create(&models.ChatMilestone{ChatID: chatID, HighWater: milestone, UpdatedUnix: now.Unix()})
		if ins.Error != nil {
			return ins.Error
		}
		if ins.RowsAffected == 1 {
			result = Result{Outcome: Baseline}
			return nil
		}
		var row models.ChatMilestone
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("chat_id = ?", chatID).Take(&row).Error; err != nil {
			return err
		}
		if row.HighWater >= milestone {
			result = Result{Outcome: Unchanged, Previous: row.HighWater}
			return nil
		}
		if err := tx.Model(&models.ChatMilestone{}).Where("chat_id = ?", chatID).
			Updates(map[string]any{"high_water": milestone, "updated_unix": now.Unix()}).Error; err != nil {
			return err
		}
		result = Result{Outcome: Crossed, Previous: row.HighWater}
		return nil
	})
	if err != nil {
		return Result{}, xenoerrors.Wrapf(err, "observe a milestone of chat %d", chatID)
	}
	return result, nil
}

// Release gives a crossing back: it writes previous as the high-water mark only while the mark is still
// milestone, and reports whether it did, so a release never undoes a later crossing.
func Release(ctx context.Context, chatID, milestone, previous int64) (bool, error) {
	if err := checkChat(chatID); err != nil {
		return false, err
	}
	if milestone < 0 || previous < 0 {
		return false, ErrInvalidValue
	}
	res := db.DB.WithContext(ctx).Model(&models.ChatMilestone{}).
		Where("chat_id = ? AND high_water = ?", chatID, milestone).
		Update("high_water", previous)
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "release a milestone of chat %d", chatID)
	}
	return res.RowsAffected == 1, nil
}

// Get reads a chat's high-water mark; found is false when the chat has none.
func Get(ctx context.Context, chatID int64) (int64, bool, error) {
	if err := checkChat(chatID); err != nil {
		return 0, false, err
	}
	var row models.ChatMilestone
	err := db.DB.WithContext(ctx).Where("chat_id = ?", chatID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, xenoerrors.Wrapf(err, "read the milestone of chat %d", chatID)
	}
	return row.HighWater, true, nil
}

// DeleteChat removes a chat's high-water mark.
func DeleteChat(ctx context.Context, chatID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the milestone")
	}
	return DeleteChatTx(db.DB.WithContext(ctx), chatID)
}

// DeleteChatTx removes a chat's high-water mark inside tx.
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the milestone")
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatMilestone{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the milestone of chat %d", chatID)
	}
	return nil
}
