// Package groupplan stores a group's open plans (phase 61): what, which day and when the next line about
// it is due. A worker claims a due row with one conditional update and takes it by its claim token right
// before it sends, so a restart or a second replica never sends a line twice (as xenobot/db/followup does).
//
// Every read and write is a fresh query. The table is never exported or imported; a presence reset, or an
// import that writes Group plans off or turns it on from off, deletes a group's rows (DeleteChatTx). No
// error or log line built here carries a plan's text.
package groupplan

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

const (
	minWhatRunes = 3
	maxWhatRunes = 120
	maxTokenLen  = 32
	dateLayout   = "2006-01-02"
	timeLayout   = "15:04"
)

var (
	// ErrInvalidPlan is returned, before any write, for a plan or a parameter that cannot be stored.
	ErrInvalidPlan = errors.New("groupplan: invalid plan")
	// ErrInvalidToken is returned for an empty or over-long claim token.
	ErrInvalidToken = errors.New("groupplan: invalid claim token")

	errNoDatabase = errors.New("database not initialized")
)

// nonPostgresMu serializes the read-then-write operations on SQLite (unit tests).
var nonPostgresMu sync.Mutex

// Plan is one open plan. Time is "" or HH:MM, Next is models.ChatPlanBefore or models.ChatPlanAfter,
// Sources are the members who took part and Messages the messages it came from.
type Plan struct {
	ID       int64
	ChatID   int64
	ThreadID int64
	What     string
	Date     string
	Time     string
	Sources  []int64
	Messages []int64
	MadeAt   time.Time
	Next     string
	DueAt    time.Time
	// Attempts is how many tries at the next line have failed.
	Attempts int
}

// utcSecond returns t as UTC truncated to the second: SQLite compares times as text.
func utcSecond(t time.Time) time.Time {
	return t.UTC().Truncate(time.Second)
}

func valid(p Plan) bool {
	if n := utf8.RuneCountInString(p.What); n < minWhatRunes || n > maxWhatRunes {
		return false
	}
	if _, err := time.Parse(dateLayout, p.Date); err != nil {
		return false
	}
	if p.Time != "" {
		if _, err := time.Parse(timeLayout, p.Time); err != nil || len(p.Time) != len(timeLayout) {
			return false
		}
	}
	return (p.Next == models.ChatPlanBefore || p.Next == models.ChatPlanAfter) && !p.DueAt.IsZero()
}

func rowOf(chatID int64, p Plan) models.ChatPlan {
	return models.ChatPlan{
		ID: p.ID, ChatID: chatID, ThreadID: p.ThreadID, What: p.What, OnDay: p.Date, AtTime: p.Time,
		SourceIDs: models.Int64Array(p.Sources), MsgIDs: models.Int64Array(p.Messages),
		MadeAt: utcSecond(p.MadeAt), Next: p.Next, DueAt: utcSecond(p.DueAt), State: models.ChatPlanPending,
	}
}

func planOf(row models.ChatPlan) Plan {
	return Plan{
		ID: row.ID, ChatID: row.ChatID, ThreadID: row.ThreadID, What: row.What, Date: row.OnDay, Time: row.AtTime,
		Sources: []int64(row.SourceIDs), Messages: []int64(row.MsgIDs), MadeAt: row.MadeAt, Next: row.Next, DueAt: row.DueAt,
		Attempts: row.Attempts,
	}
}

func plansOf(rows []models.ChatPlan) []Plan {
	plans := make([]Plan, len(rows))
	for i, row := range rows {
		plans[i] = planOf(row)
	}
	return plans
}

func session(ctx context.Context) (*gorm.DB, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "open the group plans")
	}
	return db.DB.WithContext(ctx), nil
}

// lockChat takes the chat's transaction lock on PostgreSQL.
func lockChat(tx *gorm.DB, chatID int64) error {
	if tx.Name() != "postgres" {
		return nil
	}
	return tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", fmt.Sprintf("xenobot:chat_plans:%d", chatID)).Error
}

// write runs fn in one transaction under the chat's lock.
func write(ctx context.Context, what string, chatID int64, fn func(tx *gorm.DB) error) error {
	s, err := session(ctx)
	if err != nil {
		return err
	}
	if s.Name() != "postgres" {
		nonPostgresMu.Lock()
		defer nonPostgresMu.Unlock()
	}
	err = s.Transaction(func(tx *gorm.DB) error {
		if err := lockChat(tx, chatID); err != nil {
			return err
		}
		return fn(tx)
	})
	if err != nil {
		return xenoerrors.Wrapf(err, "%s of chat %d", what, chatID)
	}
	return nil
}

// Open returns the chat's plans, in every state, soonest due first.
func Open(ctx context.Context, chatID int64) ([]Plan, error) {
	s, err := session(ctx)
	if err != nil {
		return nil, err
	}
	var rows []models.ChatPlan
	if err := s.Where("chat_id = ?", chatID).Order("due_at, id").Find(&rows).Error; err != nil {
		return nil, xenoerrors.Wrapf(err, "read the plans of chat %d", chatID)
	}
	return plansOf(rows), nil
}

// Sync makes plans the chat's whole list: a plan with ID 0 is new, a stored plan missing from the list
// is deleted, and a row a worker holds (acting) is left alone. An ID that is no longer stored (taken or
// forgotten since the caller read the list) is not brought back. A plan whose day and time did not change
// keeps its stored Next, DueAt and attempts, whatever the caller passes, so a line a worker took while the
// caller was writing is not sent again. Sources and Messages are stored as given: the caller must remove
// the members and messages forgotten since its read again after Sync.
func Sync(ctx context.Context, chatID int64, plans []Plan) error {
	for _, p := range plans {
		if !valid(p) {
			return ErrInvalidPlan
		}
	}
	return write(ctx, "sync the plans", chatID, func(tx *gorm.DB) error {
		var rows []models.ChatPlan
		if err := tx.Where("chat_id = ?", chatID).Find(&rows).Error; err != nil {
			return err
		}
		stored := make(map[int64]models.ChatPlan, len(rows))
		for _, row := range rows {
			stored[row.ID] = row
		}
		for _, p := range plans {
			row := rowOf(chatID, p)
			if p.ID == 0 {
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
				continue
			}
			old, ok := stored[p.ID]
			if !ok {
				continue
			}
			delete(stored, p.ID)
			columns := []string{"thread_id", "what", "on_day", "at_time", "source_ids", "msg_ids", "made_at"}
			// ClaimDue, Take and Release take no lock, so the line's state read above can be out of date:
			// it is written only for a moved plan, and only Sync, under the lock, changes day and time.
			if row.OnDay != old.OnDay || row.AtTime != old.AtTime {
				columns = append(columns, "next", "due_at", "attempts")
			}
			// Conditional on pending, so a row claimed since the read above is left alone.
			if err := tx.Model(&models.ChatPlan{}).Where("id = ? AND chat_id = ? AND state = ?", p.ID, chatID, models.ChatPlanPending).
				Select(columns).
				Updates(&row).Error; err != nil {
				return err
			}
		}
		for id := range stored {
			if err := tx.Where("id = ? AND chat_id = ? AND state = ?", id, chatID, models.ChatPlanPending).
				Delete(&models.ChatPlan{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func checkToken(token string) error {
	if token == "" || len(token) > maxTokenLen {
		return ErrInvalidToken
	}
	return nil
}

// ClaimDue claims up to limit pending plans due at or before now, lines before a plan first and then oldest
// first, with one conditional update, so each row has one winner. Use a fresh token for every call.
func ClaimDue(ctx context.Context, now time.Time, limit int, token string) ([]Plan, error) {
	if err := checkToken(token); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, ErrInvalidPlan
	}
	s, err := session(ctx)
	if err != nil {
		return nil, err
	}
	at := utcSecond(now)
	err = s.Exec(
		`UPDATE chat_plans SET state = ?, claim_token = ?, claimed_at = ?
		 WHERE id IN (
		   SELECT id FROM chat_plans
		   WHERE state = ? AND due_at <= ?
		   ORDER BY `+claimOrder+` LIMIT ?
		 ) AND state = ?`,
		models.ChatPlanActing, token, at,
		models.ChatPlanPending, at, limit,
		models.ChatPlanPending,
	).Error
	if err != nil {
		return nil, xenoerrors.Wrap(err, "claim due plans")
	}
	var rows []models.ChatPlan
	if err := s.Where("claim_token = ? AND state = ?", token, models.ChatPlanActing).Order(claimOrder).Find(&rows).Error; err != nil {
		return nil, xenoerrors.Wrap(err, "read claimed plans")
	}
	return plansOf(rows), nil
}

// claimOrder puts the lines before a plan ahead of the lines after one: a line before is skipped once it is
// late, a line after may wait for days.
const claimOrder = "CASE next WHEN '" + models.ChatPlanBefore + "' THEN 0 ELSE 1 END, due_at, id"

// held scopes a query to the row while it still carries token in state acting.
func held(tx *gorm.DB, id int64, token string) *gorm.DB {
	return tx.Where("id = ? AND claim_token = ? AND state = ?", id, token, models.ChatPlanActing)
}

// pending is the column set that returns a row to pending with no claim.
func pending(due time.Time) map[string]any {
	return map[string]any{"state": models.ChatPlanPending, "claim_token": "", "claimed_at": nil, "due_at": utcSecond(due)}
}

// Take is called right before the line is sent and reports whether the caller still held the row. Before
// the plan (p.Next is before) the row moves on to the line after it, due at afterDue; the line after it
// deletes the row.
func Take(ctx context.Context, p Plan, token string, afterDue time.Time) (bool, error) {
	if err := checkToken(token); err != nil {
		return false, err
	}
	before := p.Next == models.ChatPlanBefore
	if before && afterDue.IsZero() {
		return false, ErrInvalidPlan
	}
	s, err := session(ctx)
	if err != nil {
		return false, err
	}
	mine := held(s, p.ID, token).Where("next = ?", p.Next)
	var res *gorm.DB
	if before {
		updates := pending(afterDue)
		updates["next"] = models.ChatPlanAfter
		updates["attempts"] = 0
		res = mine.Model(&models.ChatPlan{}).Updates(updates)
	} else {
		res = mine.Delete(&models.ChatPlan{})
	}
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "take a plan of chat %d", p.ChatID)
	}
	return res.RowsAffected == 1, nil
}

// Untake reverses a Take whose line Telegram surely did not receive: the same line is due again at due.
// p is the plan as it was taken. It writes nothing when the plan was changed since, and reports whether
// it wrote.
func Untake(ctx context.Context, p Plan, due time.Time) (bool, error) {
	p.DueAt = due
	if p.ID <= 0 || !valid(p) {
		return false, ErrInvalidPlan
	}
	s, err := session(ctx)
	if err != nil {
		return false, err
	}
	var res *gorm.DB
	if p.Next == models.ChatPlanBefore {
		res = s.Model(&models.ChatPlan{}).
			Where("id = ? AND chat_id = ? AND state = ? AND next = ? AND on_day = ? AND at_time = ?",
				p.ID, p.ChatID, models.ChatPlanPending, models.ChatPlanAfter, p.Date, p.Time).
			Updates(map[string]any{"next": models.ChatPlanBefore, "due_at": utcSecond(due)})
	} else {
		row := rowOf(p.ChatID, p)
		row.Attempts = p.Attempts
		res = s.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	}
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "put back a plan of chat %d", p.ChatID)
	}
	return res.RowsAffected == 1, nil
}

// Release returns a held row to pending, due at due. counted says the try failed and is added to Attempts.
func Release(ctx context.Context, id int64, token string, due time.Time, counted bool) error {
	if err := checkToken(token); err != nil {
		return err
	}
	if due.IsZero() {
		return ErrInvalidPlan
	}
	s, err := session(ctx)
	if err != nil {
		return err
	}
	updates := pending(due)
	if counted {
		updates["attempts"] = gorm.Expr("attempts + 1")
	}
	if err := held(s.Model(&models.ChatPlan{}), id, token).Updates(updates).Error; err != nil {
		return xenoerrors.Wrap(err, "release a plan")
	}
	return nil
}

// ReleaseStale returns rows claimed before cutoff to pending and returns how many.
func ReleaseStale(ctx context.Context, cutoff time.Time) (int64, error) {
	s, err := session(ctx)
	if err != nil {
		return 0, err
	}
	res := s.Model(&models.ChatPlan{}).
		Where("state = ? AND (claimed_at IS NULL OR claimed_at < ?)", models.ChatPlanActing, utcSecond(cutoff)).
		Updates(map[string]any{"state": models.ChatPlanPending, "claim_token": "", "claimed_at": nil})
	if res.Error != nil {
		return 0, xenoerrors.Wrap(res.Error, "release stale plan claims")
	}
	return res.RowsAffected, nil
}

// Drop deletes a held row.
func Drop(ctx context.Context, id int64, token string) error {
	if err := checkToken(token); err != nil {
		return err
	}
	s, err := session(ctx)
	if err != nil {
		return err
	}
	if err := held(s, id, token).Delete(&models.ChatPlan{}).Error; err != nil {
		return xenoerrors.Wrap(err, "drop a plan")
	}
	return nil
}

// DeleteMember removes a member from the chat's plans: a plan nobody else took part in is deleted, any
// other stays without their ID. It returns how many plans it deleted or changed.
func DeleteMember(ctx context.Context, chatID, userID int64) (int64, error) {
	var touched int64
	err := write(ctx, "remove a member from the plans", chatID, func(tx *gorm.DB) error {
		var rows []models.ChatPlan
		if err := tx.Where("chat_id = ?", chatID).Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			if !slices.Contains(row.SourceIDs, userID) {
				continue
			}
			rest := slices.DeleteFunc(slices.Clone(row.SourceIDs), func(id int64) bool { return id == userID })
			q := tx.Model(&models.ChatPlan{}).Where("id = ?", row.ID)
			var res *gorm.DB
			if len(rest) == 0 {
				res = q.Delete(&models.ChatPlan{})
			} else {
				res = q.Update("source_ids", rest)
			}
			if res.Error != nil {
				return res.Error
			}
			touched += res.RowsAffected
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return touched, nil
}

// DeleteMessages deletes every plan that came from one of the messages and returns how many.
func DeleteMessages(ctx context.Context, chatID int64, ids ...int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var deleted int64
	err := write(ctx, "delete the plans of messages", chatID, func(tx *gorm.DB) error {
		var rows []models.ChatPlan
		if err := tx.Where("chat_id = ?", chatID).Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			if !slices.ContainsFunc(row.MsgIDs, func(id int64) bool { return slices.Contains(ids, id) }) {
				continue
			}
			res := tx.Where("id = ?", row.ID).Delete(&models.ChatPlan{})
			if res.Error != nil {
				return res.Error
			}
			deleted += res.RowsAffected
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// DeleteChat deletes every plan of the chat, in every state.
func DeleteChat(ctx context.Context, chatID int64) error {
	return write(ctx, "delete the plans", chatID, func(tx *gorm.DB) error {
		return tx.Where("chat_id = ?", chatID).Delete(&models.ChatPlan{}).Error
	})
}

// DeleteChatTx is DeleteChat inside the caller's transaction (a presence reset or import).
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the plans of a chat")
	}
	err := lockChat(tx, chatID)
	if err == nil {
		err = tx.Where("chat_id = ?", chatID).Delete(&models.ChatPlan{}).Error
	}
	if err != nil {
		return xenoerrors.Wrapf(err, "delete the plans of chat %d", chatID)
	}
	return nil
}

// Delete removes one plan of the chat, in any state.
func Delete(ctx context.Context, chatID, id int64) error {
	return write(ctx, "delete a plan", chatID, func(tx *gorm.DB) error {
		return tx.Where("id = ? AND chat_id = ?", id, chatID).Delete(&models.ChatPlan{}).Error
	})
}
