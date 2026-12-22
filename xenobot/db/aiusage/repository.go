// Package aiusage stores the daily counts of AI calls and tokens per group, feature and provider.
// A row only ever gains: every replica adds what it counted.
package aiusage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

const (
	dayLayout = "2006-01-02"
	batchRows = 500
)

// ErrUnknownOutcome reports a commit that failed: the counts may or may not have been added, so
// adding them again could count a call twice.
var ErrUnknownOutcome = errors.New("ai usage: commit outcome unknown")

var errNoDatabase = errors.New("database not initialized")

// Row is the counts of one group, lane and provider. ChatID 0 is no group. Input is the whole
// prompt, cached parts included, and Output includes billed thinking.
type Row struct {
	ChatID     int64
	Lane       string
	Provider   string
	Calls      int64
	Input      int64
	Output     int64
	CacheRead  int64
	CacheWrite int64
}

// Add adds rows to the counts of the UTC day of day, all of them or none. An error that wraps
// ErrUnknownOutcome leaves that open; after any other error nothing was added. Rows must not
// repeat a chat, lane and provider.
func Add(ctx context.Context, day time.Time, rows []Row) error {
	if len(rows) == 0 {
		return nil
	}
	if db.DB == nil {
		return errNoDatabase
	}
	// One order for every replica, so two upserts of the same rows cannot deadlock.
	rows = slices.Clone(rows)
	slices.SortFunc(rows, func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.ChatID, b.ChatID), cmp.Compare(a.Lane, b.Lane), cmp.Compare(a.Provider, b.Provider))
	})
	stored := day.UTC().Format(dayLayout)
	batch := make([]models.ChatAIUsage, len(rows))
	for i, r := range rows {
		batch[i] = models.ChatAIUsage{
			ChatID: r.ChatID, Day: stored, Lane: r.Lane, Provider: r.Provider, Calls: r.Calls,
			InputTokens: r.Input, OutputTokens: r.Output,
			CacheReadTokens: r.CacheRead, CacheWriteTokens: r.CacheWrite,
		}
	}
	sets := map[string]any{}
	for _, column := range []string{"calls", "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens"} {
		sets[column] = gorm.Expr("ai_usage_daily." + column + " + excluded." + column)
	}

	tx := db.DB.WithContext(ctx).Begin()
	if tx.Error != nil {
		return xenoerrors.Wrapf(tx.Error, "[ai_usage] begin")
	}
	err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "chat_id"}, {Name: "day"}, {Name: "lane"}, {Name: "provider"}},
		DoUpdates: clause.Assignments(sets),
	}).CreateInBatches(&batch, batchRows).Error
	if err != nil {
		tx.Rollback()
		return xenoerrors.Wrapf(err, "[ai_usage] add")
	}
	if err := tx.Commit().Error; err != nil {
		return fmt.Errorf("%w: %w", ErrUnknownOutcome, err)
	}
	return nil
}

// Sum returns a group's totals per lane and provider from the UTC day of since on.
func Sum(ctx context.Context, chatID int64, since time.Time) ([]Row, error) {
	if db.DB == nil {
		return nil, errNoDatabase
	}
	var rows []Row
	err := db.DB.WithContext(ctx).Model(&models.ChatAIUsage{}).
		Select("chat_id, lane, provider, SUM(calls) AS calls, SUM(input_tokens) AS input, "+
			"SUM(output_tokens) AS output, SUM(cache_read_tokens) AS cache_read, "+
			"SUM(cache_write_tokens) AS cache_write").
		Where("chat_id = ? AND day >= ?", chatID, since.UTC().Format(dayLayout)).
		Group("chat_id, lane, provider").Order("lane, provider").
		Scan(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "[ai_usage] sum")
	}
	return rows, nil
}

// DeleteOlderThan deletes at most limit rows of days before the UTC day of cutoff.
func DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	if db.DB == nil {
		return 0, errNoDatabase
	}
	old := db.DB.Model(&models.ChatAIUsage{}).Select("chat_id, day, lane, provider").
		Where("day < ?", cutoff.UTC().Format(dayLayout)).Limit(limit)
	res := db.DB.WithContext(ctx).Where("(chat_id, day, lane, provider) IN (?)", old).Delete(&models.ChatAIUsage{})
	if res.Error != nil {
		return 0, xenoerrors.Wrapf(res.Error, "[ai_usage] delete old")
	}
	return res.RowsAffected, nil
}
