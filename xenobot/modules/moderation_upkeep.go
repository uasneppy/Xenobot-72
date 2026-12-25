package modules

import (
	"context"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reportcards"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
)

// Upkeep of the moderation records (Phase 51) and of what goes with them (Phase 53): records are kept
// for a year, evidence until it expires, spam marks and reports for 90 days, and all of them
// follow a group to its new ID. The names of accounts not seen for a year are emptied here too.

const (
	// modRecordRetention is how long a record is kept.
	modRecordRetention = 365 * 24 * time.Hour
	// userNameRetention is how long the names of an account that is not seen are kept.
	userNameRetention = 365 * 24 * time.Hour
	// reportRetention is how long a report is kept: from its creation while open, else from its closing.
	reportRetention = 90 * 24 * time.Hour
)

// Variables rather than constants so tests can shorten or fail them.
var (
	// modRecordSweepBatch rows go in one delete, at most modRecordSweepBatches deletes a cycle and table.
	modRecordSweepBatch   = 1000
	modRecordSweepBatches = 20
	modRecordDeleteOld    = modrecords.DeleteOlderThan
	modEvidenceDeleteOld  = modevidence.DeleteExpired
	spamMarkDeleteOld     = spammarks.DeleteOlderThan
	reportDeleteOld       = reportcards.DeleteOlderThan
	modRecordRekey        = modrecords.Rekey
)

// sweepModRecords is the hourly staff sweep's part of the upkeep, run under its lock and context: it
// deletes what is past its time, a bounded number of batches at a time, and posts the log summaries
// that are still waiting. A failed delete is left for the next cycle and stops no other.
func sweepModRecords(ctx context.Context, b *gotgbot.Bot) {
	now := time.Now()
	for _, old := range []struct {
		what   string
		cutoff time.Time
		delete func(context.Context, time.Time, int) (int64, error)
	}{
		{"records", now.Add(-modRecordRetention), modRecordDeleteOld},
		{"evidence", now, modEvidenceDeleteOld},
		{"spam marks", now.Add(-spammarks.Lifetime), spamMarkDeleteOld},
		{"reports", now.Add(-reportRetention), reportDeleteOld},
		{"newcomer rows", now.Add(-newcomers.Retention), newcomers.DeleteOlderThan},
		{"AI usage", now.Add(-aiUsageRetention), aiusage.DeleteOlderThan},
		{"user names", now.Add(-userNameRetention), func(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
			return user.BlankStaleNames(ctx, cutoff, limit, config.AppConfig.OwnerId, b.Id)
		}},
	} {
		for range modRecordSweepBatches {
			if ctx.Err() != nil {
				return
			}
			n, err := old.delete(ctx, old.cutoff, modRecordSweepBatch)
			if ctx.Err() != nil {
				return // shutting down: no warning, and the summaries wait for the next cycle
			}
			if err != nil {
				log.Warnf("[ModRecord] the old %s could not be deleted: %s", old.what, escalationErrClass(err))
				break
			}
			if n < int64(modRecordSweepBatch) {
				break
			}
		}
	}
	modFlushLogSummaries(ctx, b)
}

// rekeyModRecords moves a group's records, evidence, spam marks and reports when the group changes its
// ID. It is safe to repeat.
func rekeyModRecords(oldChatID, newChatID int64) {
	for _, table := range []struct {
		what  string
		rekey func(context.Context, int64, int64) error
	}{
		{"records", modRecordRekey},
		{"evidence", modevidence.Rekey},
		{"spam marks", spammarks.Rekey},
		{"reports", reportcards.Rekey},
	} {
		// Each table has its own time, so one slow move does not take the others'.
		ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
		err := table.rekey(ctx, oldChatID, newChatID)
		cancel()
		if err != nil {
			log.Warnf("[ModRecord] the %s of chat %d were not moved to chat %d: %s",
				table.what, oldChatID, newChatID, escalationErrClass(err))
		}
	}
}
