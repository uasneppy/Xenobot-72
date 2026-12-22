// Package reportcards stores the report cards and who reported (chat_reports, chat_report_votes,
// Phase 53). Every read is fresh and never cached. Times are stored in UTC.
package reportcards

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

// The states of a report.
const (
	StateOpen   = "open"
	StateClosed = "closed"
)

var (
	errNoDatabase = errors.New("database not initialized")
	// ErrInvalid is returned for a report that cannot be stored; nothing is written.
	ErrInvalid = errors.New("reportcards: invalid report")
	// ErrNotFound is returned for a report that is not there.
	ErrNotFound = errors.New("reportcards: no such report")
)

// Report is one report card. TargetID is the reported member, or a channel posting as itself.
// Actions holds what was done, one line each.
type Report struct {
	ID, ChatID, MessageID, TargetID, CardMessageID int64
	State                                          string
	PingedAt                                       *time.Time
	Actions                                        string
	CreatedAt                                      time.Time
	ClosedAt                                       *time.Time
}

func database(ctx context.Context, what string) (*gorm.DB, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, what)
	}
	return db.DB.WithContext(ctx), nil
}

var forUpdate = clause.Locking{Strength: "UPDATE"}

// Open finds the message's open report, or creates one, and adds the reporter's vote. votes is how
// many different people have reported it, created is true for a new report and voted is false when
// this reporter had already reported it.
func Open(ctx context.Context, chatID, messageID, targetID, reporterID int64) (r Report, votes int, created, voted bool, err error) {
	if chatID == 0 || messageID <= 0 || targetID == 0 || reporterID == 0 {
		return Report{}, 0, false, false, ErrInvalid
	}
	conn, err := database(ctx, "open a report")
	if err != nil {
		return Report{}, 0, false, false, err
	}
	// A report closed between the insert it refused and the read is gone, so try again.
	for range 3 {
		r, votes, created, voted, err = open(conn, chatID, messageID, targetID, reporterID)
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			break
		}
	}
	if err != nil {
		return Report{}, 0, false, false, xenoerrors.Wrapf(err, "open a report in chat %d", chatID)
	}
	return r, votes, created, voted, nil
}

func open(conn *gorm.DB, chatID, messageID, targetID, reporterID int64) (r Report, votes int, created, voted bool, err error) {
	err = conn.Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		fresh := models.ChatReport{
			ChatID: chatID, MessageID: messageID, TargetID: targetID, State: StateOpen, CreatedAt: now,
		}
		// The partial unique index refuses a second open report of the message.
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&fresh)
		if res.Error != nil {
			return res.Error
		}
		created = res.RowsAffected == 1
		// The lock makes reporters of one message take turns, so each counts its own vote.
		var row models.ChatReport
		err := tx.Clauses(forUpdate).Where("chat_id = ? AND message_id = ? AND state = ?", chatID, messageID, StateOpen).
			Take(&row).Error
		if err != nil {
			return err
		}
		res = tx.Clauses(clause.OnConflict{DoNothing: true}).
			Create(&models.ChatReportVote{ReportID: row.ID, UserID: reporterID, CreatedAt: now})
		if res.Error != nil {
			return res.Error
		}
		voted = res.RowsAffected == 1
		var n int64
		if err := tx.Model(&models.ChatReportVote{}).Where("report_id = ?", row.ID).Count(&n).Error; err != nil {
			return err
		}
		r, votes = reportOf(row), int(n)
		return nil
	})
	return r, votes, created, voted, err
}

// SetCard stores the message ID of the report's card.
func SetCard(ctx context.Context, id, cardMessageID int64) error {
	tx, err := database(ctx, "store a report card")
	if err != nil {
		return err
	}
	err = tx.Model(&models.ChatReport{}).Where("id = ?", id).Update("card_message_id", cardMessageID).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "store the card of report %d", id)
	}
	return nil
}

// ClaimPing marks an open report as pinged and is true for the one caller that did it.
func ClaimPing(ctx context.Context, id int64) (bool, error) {
	tx, err := database(ctx, "claim a report ping")
	if err != nil {
		return false, err
	}
	res := tx.Model(&models.ChatReport{}).Where("id = ? AND state = ? AND pinged_at IS NULL", id, StateOpen).
		Update("pinged_at", time.Now().UTC())
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "claim the ping of report %d", id)
	}
	return res.RowsAffected == 1, nil
}

// AddAction appends one line of what was done and returns the report as stored.
func AddAction(ctx context.Context, id int64, line string) (Report, error) {
	conn, err := database(ctx, "add a report action")
	if err != nil {
		return Report{}, err
	}
	var row models.ChatReport
	err = conn.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(forUpdate).Where("id = ?", id).Take(&row).Error; err != nil {
			return err
		}
		if row.Actions != "" {
			line = row.Actions + "\n" + line
		}
		row.Actions = line
		return tx.Model(&models.ChatReport{}).Where("id = ?", id).Update("actions", line).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Report{}, ErrNotFound
	}
	if err != nil {
		return Report{}, xenoerrors.Wrapf(err, "add an action to report %d", id)
	}
	return reportOf(row), nil
}

// Close closes an open report and is true for the one caller that did it.
func Close(ctx context.Context, id int64) (bool, error) {
	tx, err := database(ctx, "close a report")
	if err != nil {
		return false, err
	}
	res := tx.Model(&models.ChatReport{}).Where("id = ? AND state = ?", id, StateOpen).
		Updates(map[string]any{"state": StateClosed, "closed_at": time.Now().UTC()})
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "close report %d", id)
	}
	return res.RowsAffected == 1, nil
}

// GetByCard returns the chat's report with this card message, nil and no error when there is none.
func GetByCard(ctx context.Context, chatID, cardMessageID int64) (*Report, error) {
	if cardMessageID <= 0 {
		return nil, nil
	}
	tx, err := database(ctx, "read a report")
	if err != nil {
		return nil, err
	}
	var rows []models.ChatReport
	err = tx.Where("chat_id = ? AND card_message_id = ?", chatID, cardMessageID).
		Order("id DESC").Limit(1).Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the report of a card in chat %d", chatID)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	r := reportOf(rows[0])
	return &r, nil
}

// DeleteOlderThan removes at most limit reports that are past their time, with their votes, and
// returns how many reports went: an open one created before cutoff, a closed one closed before it.
func DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	conn, err := database(ctx, "delete old reports")
	if err != nil {
		return 0, err
	}
	const past = "((state = ? AND created_at < ?) OR (state = ? AND closed_at < ?))"
	args := []any{StateOpen, cutoff.UTC(), StateClosed, cutoff.UTC()}
	var deleted int64
	err = conn.Transaction(func(tx *gorm.DB) error {
		var ids []int64
		err := tx.Model(&models.ChatReport{}).Where(past, args...).Limit(max(limit, 0)).Pluck("id", &ids).Error
		if err != nil || len(ids) == 0 {
			return err
		}
		// The age is checked again, so a report closed between the two statements stays.
		res := tx.Where("id IN ?", ids).Where(past, args...).Delete(&models.ChatReport{})
		if res.Error != nil {
			return res.Error
		}
		deleted = res.RowsAffected
		// Only the votes of the reports that went: the reports go first, so one that stayed keeps its own.
		kept := tx.Model(&models.ChatReport{}).Select("id").Where("id IN ?", ids)
		return tx.Where("report_id IN ? AND report_id NOT IN (?)", ids, kept).Delete(&models.ChatReportVote{}).Error
	})
	if err != nil {
		return 0, xenoerrors.Wrap(err, "delete the old reports")
	}
	return deleted, nil
}

// Rekey moves a chat's reports to its new ID. The new supergroup numbers its messages anew, so the
// moved reports are closed and lose their card: they can neither swallow a report nor take a press
// there. A zero or unchanged ID does nothing.
func Rekey(ctx context.Context, oldChatID, newChatID int64) error {
	if oldChatID == 0 || newChatID == 0 || oldChatID == newChatID {
		return nil
	}
	conn, err := database(ctx, "move reports")
	if err != nil {
		return err
	}
	err = conn.Transaction(func(tx *gorm.DB) error {
		err := tx.Model(&models.ChatReport{}).Where("chat_id = ? AND state = ?", oldChatID, StateOpen).
			Updates(map[string]any{"state": StateClosed, "closed_at": time.Now().UTC()}).Error
		if err != nil {
			return err
		}
		return tx.Model(&models.ChatReport{}).Where("chat_id = ?", oldChatID).
			Updates(map[string]any{"chat_id": newChatID, "card_message_id": 0}).Error
	})
	if err != nil {
		return xenoerrors.Wrapf(err, "move the reports of chat %d to %d", oldChatID, newChatID)
	}
	return nil
}

// DeleteChatTx deletes a chat's reports and their votes inside the caller's transaction.
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	ids := tx.Model(&models.ChatReport{}).Select("id").Where("chat_id = ?", chatID)
	if err := tx.Where("report_id IN (?)", ids).Delete(&models.ChatReportVote{}).Error; err != nil {
		return err
	}
	return tx.Where("chat_id = ?", chatID).Delete(&models.ChatReport{}).Error
}

func reportOf(r models.ChatReport) Report {
	return Report{
		ID: r.ID, ChatID: r.ChatID, MessageID: r.MessageID, TargetID: r.TargetID, CardMessageID: r.CardMessageID,
		State: r.State, PingedAt: r.PingedAt, Actions: r.Actions, CreatedAt: r.CreatedAt, ClosedAt: r.ClosedAt,
	}
}
