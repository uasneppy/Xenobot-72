package modules

import (
	"context"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
)

// Upkeep of the moderation records (Phase 51): they are kept for a year and follow a group to its
// new ID.

// modRecordRetention is how long a record is kept.
const modRecordRetention = 365 * 24 * time.Hour

// Variables rather than constants so tests can shorten or fail them.
var (
	// modRecordSweepBatch records go in one delete, at most modRecordSweepBatches deletes a cycle.
	modRecordSweepBatch   = 1000
	modRecordSweepBatches = 20
	modRecordDeleteOld    = modrecords.DeleteOlderThan
	modRecordRekey        = modrecords.Rekey
)

// sweepModRecords is the hourly staff sweep's part of the upkeep, run under its lock and context: it
// deletes the records past their year, a bounded number of batches at a time, and posts the log
// summaries that are still waiting. A failed delete is left for the next cycle.
func sweepModRecords(ctx context.Context, b *gotgbot.Bot) {
	cutoff := time.Now().Add(-modRecordRetention)
	for range modRecordSweepBatches {
		if ctx.Err() != nil {
			return
		}
		n, err := modRecordDeleteOld(ctx, cutoff, modRecordSweepBatch)
		if ctx.Err() != nil {
			return // shutting down: no warning, and the summaries wait for the next cycle
		}
		if err != nil {
			log.Warnf("[ModRecord] the old records could not be deleted: %s", escalationErrClass(err))
			break
		}
		if n < int64(modRecordSweepBatch) {
			break
		}
	}
	modFlushLogSummaries(ctx, b)
}

// rekeyModRecords moves a group's records when the group changes its ID. It is safe to repeat.
func rekeyModRecords(oldChatID, newChatID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
	defer cancel()
	if err := modRecordRekey(ctx, oldChatID, newChatID); err != nil {
		log.Warnf("[ModRecord] the records of chat %d were not moved to chat %d: %s", oldChatID, newChatID, escalationErrClass(err))
	}
}
