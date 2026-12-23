// Package topicsummary stores a group topic's rolling summary (chat_topic_summaries), written
// from the group's message log. Every query is keyed by (chat_id, thread_id) and read fresh, never
// cached, so an admin's Clear, Off, /forgetme, or /aiforget is seen at the next read and never
// overwritten by an in-flight summary run.
package topicsummary

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

// MaxSummaryRunes is the longest summary stored in chat_topic_summaries.
const MaxSummaryRunes = 1500

var (
	errNoDatabase     = errors.New("database not initialized")
	ErrInvalidSummary = errors.New("topicsummary: summary exceeds limit")
)

// Summary is one topic's stored rolling summary and the newest log message ID it covers.
type Summary struct {
	Text      string
	LastLogID int64
}

// Get returns the topic's summary fresh from the database (Summary{} for no row). It creates
// nothing and returns any error.
func Get(ctx context.Context, chatID, threadID int64) (Summary, error) {
	if db.DB == nil {
		return Summary{}, xenoerrors.Wrap(errNoDatabase, "read topic summary")
	}
	var row models.ChatTopicSummary
	err := db.DB.WithContext(ctx).
		Where("chat_id = ? AND thread_id = ?", chatID, threadID).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Summary{}, nil
	}
	if err != nil {
		return Summary{}, xenoerrors.Wrapf(err, "read the topic summary of chat %d thread %d", chatID, threadID)
	}
	return Summary{Text: row.Summary, LastLogID: row.LastLogID}, nil
}

// ReplaceIf stores text and lastLogID only while the topic's stored summary still matches expected
// on both fields (Summary{} for no row), returning whether the write applied. The check and write
// share one row-locked transaction.
func ReplaceIf(ctx context.Context, chatID, threadID int64, expected Summary, text string, lastLogID int64) (bool, error) {
	if utf8.RuneCountInString(text) > MaxSummaryRunes {
		return false, ErrInvalidSummary
	}
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "write topic summary")
	}
	applied := false
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row models.ChatTopicSummary
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("chat_id = ? AND thread_id = ?", chatID, threadID).
			Take(&row).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if expected.Text != "" || expected.LastLogID != 0 {
				return nil
			}
			res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.ChatTopicSummary{
				ChatID:    chatID,
				ThreadID:  threadID,
				Summary:   text,
				LastLogID: lastLogID,
				UpdatedAt: time.Now(),
			})
			if res.Error != nil {
				return res.Error
			}
			applied = res.RowsAffected == 1
			return nil
		case err != nil:
			return err
		}
		if row.LastLogID != expected.LastLogID || row.Summary != expected.Text {
			return nil
		}
		res := tx.Model(&models.ChatTopicSummary{}).
			Where("chat_id = ? AND thread_id = ?", chatID, threadID).
			Updates(map[string]any{
				"summary":     text,
				"last_log_id": lastLogID,
				"updated_at":  time.Now(),
			})
		if res.Error != nil {
			return res.Error
		}
		applied = true
		return nil
	})
	if err != nil {
		return false, xenoerrors.Wrapf(err, "write the topic summary of chat %d thread %d", chatID, threadID)
	}
	return applied, nil
}

// DeleteThread removes the summary row for (chatID, threadID).
func DeleteThread(ctx context.Context, chatID, threadID int64) error {
	_, err := DeleteThreadRemoved(ctx, chatID, threadID)
	return err
}

// DeleteThreadRemoved removes the summary row for (chatID, threadID) and reports whether a row was deleted.
func DeleteThreadRemoved(ctx context.Context, chatID, threadID int64) (bool, error) {
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "delete topic summary")
	}
	res := db.DB.WithContext(ctx).
		Where("chat_id = ? AND thread_id = ?", chatID, threadID).
		Delete(&models.ChatTopicSummary{})
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "delete the topic summary of chat %d thread %d", chatID, threadID)
	}
	return res.RowsAffected > 0, nil
}

// DeleteReached removes the summaries of the given topics (of every topic when none is given) that have
// read the log up to messageID or further, so whatever that message said may be in them.
func DeleteReached(ctx context.Context, chatID, messageID int64, threadIDs ...int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete reached topic summaries")
	}
	tx := db.DB.WithContext(ctx).Where("chat_id = ? AND last_log_id >= ?", chatID, messageID)
	if len(threadIDs) > 0 {
		tx = tx.Where("thread_id IN ?", threadIDs)
	}
	if err := tx.Delete(&models.ChatTopicSummary{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the reached topic summaries of chat %d", chatID)
	}
	return nil
}

// DeleteChat removes every topic summary row of chatID.
func DeleteChat(ctx context.Context, chatID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete chat topic summaries")
	}
	return DeleteChatTx(db.DB.WithContext(ctx), chatID)
}

// DeleteChatTx is DeleteChat inside the caller's transaction.
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete chat topic summaries")
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatTopicSummary{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the topic summaries of chat %d", chatID)
	}
	return nil
}
