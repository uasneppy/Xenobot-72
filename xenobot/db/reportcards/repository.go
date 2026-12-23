// Package reportcards stores the report cards and who reported (chat_reports, chat_report_votes,
// Phase 53). Every read is fresh and never cached. Times are stored in UTC.
package reportcards

import (
	"context"
	"errors"
	"slices"
	"strings"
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
// Actions holds what was done, one "action<tab>line" each; Lines reads the lines.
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

// Read returns the report and who reported it, oldest first. A report that is not there is
// ErrNotFound.
func Read(ctx context.Context, id int64) (Report, []int64, error) {
	tx, err := database(ctx, "read a report")
	if err != nil {
		return Report{}, nil, err
	}
	var row models.ChatReport
	var reporters []int64
	err = tx.Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Report{}, nil, ErrNotFound
	}
	if err == nil {
		err = tx.Model(&models.ChatReportVote{}).Where("report_id = ?", id).
			Order("created_at, user_id").Pluck("user_id", &reporters).Error
	}
	if err != nil {
		return Report{}, nil, xenoerrors.Wrapf(err, "read report %d", id)
	}
	return reportOf(row), reporters, nil
}

// Claim takes one action of an open report for one caller: it appends the line under the action's
// name and, with closes, closes the report. It is false when the report is closed or the action was
// already taken.
func Claim(ctx context.Context, id int64, action, line string, closes bool) (bool, error) {
	won := false
	err := change(ctx, id, func(_ *gorm.DB, row *models.ChatReport, fields map[string]any) error {
		if row.State != StateOpen || (Report{Actions: row.Actions}).Did(action) {
			return nil
		}
		won = true
		entry := action + "\t" + line
		if row.Actions != "" {
			entry = row.Actions + "\n" + entry
		}
		fields["actions"] = entry
		if closes {
			fields["state"], fields["closed_at"] = StateClosed, time.Now().UTC()
		}
		return nil
	})
	return won && err == nil, err
}

// Release gives back an action whose effect did not happen: its line goes and, with reopen, the
// report it closed opens again, both in one transaction. While the message has a newer open report
// the old one stays closed.
func Release(ctx context.Context, id int64, action string, reopen bool) error {
	return change(ctx, id, func(tx *gorm.DB, row *models.ChatReport, fields map[string]any) error {
		var kept []string
		for _, a := range splitActions(row.Actions) {
			if a.action != action {
				kept = append(kept, a.action+"\t"+a.line)
			}
		}
		fields["actions"] = strings.Join(kept, "\n")
		if !reopen || row.State != StateClosed {
			return nil
		}
		// A savepoint: the partial unique index refuses a second open report of the message.
		refused := tx.Transaction(func(sp *gorm.DB) error {
			return sp.Model(&models.ChatReport{}).Where("id = ?", row.ID).
				Updates(map[string]any{"state": StateOpen, "closed_at": nil}).Error
		})
		if refused == nil {
			return nil
		}
		var newer int64
		err := tx.Model(&models.ChatReport{}).
			Where("chat_id = ? AND message_id = ? AND state = ?", row.ChatID, row.MessageID, StateOpen).
			Count(&newer).Error
		if err != nil || newer == 0 {
			return refused
		}
		return nil
	})
}

// ReleasePing gives back the ping of a report whose message was certainly not sent.
func ReleasePing(ctx context.Context, id int64) error {
	tx, err := database(ctx, "give back a report ping")
	if err != nil {
		return err
	}
	if err := tx.Model(&models.ChatReport{}).Where("id = ?", id).Update("pinged_at", nil).Error; err != nil {
		return xenoerrors.Wrapf(err, "give back the ping of report %d", id)
	}
	return nil
}

// change locks the report's row, lets edit say which columns to write, and writes them.
func change(
	ctx context.Context, id int64, edit func(tx *gorm.DB, row *models.ChatReport, fields map[string]any) error,
) error {
	conn, err := database(ctx, "change a report")
	if err != nil {
		return err
	}
	err = conn.Transaction(func(tx *gorm.DB) error {
		var row models.ChatReport
		if err := tx.Clauses(forUpdate).Where("id = ?", id).Take(&row).Error; err != nil {
			return err
		}
		fields := map[string]any{}
		if err := edit(tx, &row, fields); err != nil {
			return err
		}
		if len(fields) == 0 {
			return nil
		}
		return tx.Model(&models.ChatReport{}).Where("id = ?", id).Updates(fields).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return xenoerrors.Wrapf(err, "change report %d", id)
	}
	return nil
}

type actionLine struct{ action, line string }

func splitActions(stored string) []actionLine {
	var out []actionLine
	for entry := range strings.SplitSeq(stored, "\n") {
		if action, line, ok := strings.Cut(entry, "\t"); ok {
			out = append(out, actionLine{action, line})
		}
	}
	return out
}

// Lines are the card's lines of what was done, in order.
func (r Report) Lines() []string {
	var out []string
	for _, a := range splitActions(r.Actions) {
		out = append(out, a.line)
	}
	return out
}

// Did reports whether an action was taken on the report.
func (r Report) Did(action string) bool {
	return slices.ContainsFunc(splitActions(r.Actions), func(a actionLine) bool { return a.action == action })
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
