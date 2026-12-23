// Package followup stores the dated follow-ups of the conversation feature: something a member said
// is coming up on a day, to be asked about once, later. A row is unique per member and day, a worker
// claims a due row with one conditional update and finishes it by its claim token, so a restart, a
// second replica or a shutdown can never make the bot ask twice.
//
// Every read and write is a fresh query: nothing here is cached. The table is never exported or imported;
// a presence reset, or an import that writes the Follow-ups switch off or turns it on from off, deletes a
// group's rows (DeleteChatTx). No error or log line built here carries a row's text.
package followup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

const (
	// MaxWhatRunes is the longest follow-up text, in runes.
	MaxWhatRunes = 120
	// MaxOpenPerMember is the most open (pending or acting) follow-ups of one member in one chat.
	MaxOpenPerMember = 3
	// MaxOpenPerChat is the most open follow-ups of one chat.
	MaxOpenPerChat = 20

	// maxTokenLen is the width of the claim_token column.
	maxTokenLen = 32
	// eventOnLayout is the shape of a follow-up's day.
	eventOnLayout = "2006-01-02"
)

var (
	// ErrInvalidEntry is returned for an Entry or a parameter that cannot be stored: a chat ID that
	// is not negative, a user or message ID that is not positive, a blank or over-long text, a day
	// that is not YYYY-MM-DD, a zero due time, or a claim limit or attempt maximum that is not positive.
	ErrInvalidEntry = errors.New("invalid follow-up entry")
	// ErrInvalidToken is returned for an empty or over-long claim token. An empty token would match
	// every pending row, which carries an empty token.
	ErrInvalidToken = errors.New("invalid claim token")

	errNoDatabase = errors.New("database not initialized")
)

// Entry is one follow-up to store: the member's message, its topic, what is coming up, the local day
// it happens (YYYY-MM-DD in the group's zone) and when to ask about it.
type Entry struct {
	ChatID    int64
	UserID    int64
	MessageID int64
	ThreadID  int64
	What      string
	EventOn   string
	DueAt     time.Time
}

// AddResult is the outcome of Add.
type AddResult int

const (
	// Added means a new pending row was stored.
	Added AddResult = iota
	// Duplicate means the member already has a follow-up for that day.
	Duplicate
	// MemberCapped means the member already has MaxOpenPerMember open follow-ups in the chat.
	MemberCapped
	// ChatCapped means the chat already has MaxOpenPerChat open follow-ups.
	ChatCapped
)

// utcSecond returns t as UTC truncated to the second: SQLite compares times as text, so mixed
// offsets or fractional digits would mis-order them.
func utcSecond(t time.Time) time.Time {
	return t.UTC().Truncate(time.Second)
}

// validate checks an Entry and returns it with its text trimmed.
func validate(e Entry) (Entry, error) {
	e.What = strings.TrimSpace(e.What)
	switch {
	case e.ChatID >= 0, e.UserID <= 0, e.MessageID <= 0:
		return e, ErrInvalidEntry
	case e.What == "", utf8.RuneCountInString(e.What) > MaxWhatRunes:
		return e, ErrInvalidEntry
	case e.DueAt.IsZero():
		return e, ErrInvalidEntry
	}
	if _, err := time.Parse(eventOnLayout, e.EventOn); err != nil {
		return e, ErrInvalidEntry
	}
	return e, nil
}

// checkToken refuses an empty or over-long token.
func checkToken(token string) error {
	if token == "" || len(token) > maxTokenLen {
		return ErrInvalidToken
	}
	return nil
}

// Add stores one pending follow-up. In one transaction it counts the member's open rows and then the
// chat's open rows (soft caps: two concurrent adds can pass a cap by one) and then inserts, leaving an
// existing row of the same member and day alone. DueAt is stored as UTC at second precision.
func Add(ctx context.Context, e Entry) (AddResult, error) {
	e, err := validate(e)
	if err != nil {
		return Added, err
	}
	if db.DB == nil {
		return Added, xenoerrors.Wrap(errNoDatabase, "add a follow-up")
	}
	result := Added
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing int64
		if err := tx.Model(&models.ChatFollowup{}).
			Where("chat_id = ? AND user_id = ? AND event_on = ?", e.ChatID, e.UserID, e.EventOn).
			Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			result = Duplicate
			return nil
		}
		var member int64
		if err := tx.Model(&models.ChatFollowup{}).
			Where("chat_id = ? AND user_id = ?", e.ChatID, e.UserID).Count(&member).Error; err != nil {
			return err
		}
		if member >= MaxOpenPerMember {
			result = MemberCapped
			return nil
		}
		var inChat int64
		if err := tx.Model(&models.ChatFollowup{}).Where("chat_id = ?", e.ChatID).Count(&inChat).Error; err != nil {
			return err
		}
		if inChat >= MaxOpenPerChat {
			result = ChatCapped
			return nil
		}
		row := models.ChatFollowup{
			ChatID: e.ChatID, UserID: e.UserID, MessageID: e.MessageID, ThreadID: e.ThreadID,
			What: e.What, EventOn: e.EventOn, DueAt: utcSecond(e.DueAt),
			State: models.ChatFollowupPending, CreatedAt: utcSecond(time.Now()),
		}
		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if insert.Error != nil {
			return insert.Error
		}
		if insert.RowsAffected == 0 {
			result = Duplicate
		}
		return nil
	})
	if err != nil {
		return Added, xenoerrors.Wrapf(err, "add a follow-up in chat %d", e.ChatID)
	}
	return result, nil
}

// NewClaimToken returns a fresh claim token: 16 random bytes as 32 hex characters. Use one token per
// claim, because ClaimDue reads its rows back by token.
func NewClaimToken() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic("followup.NewClaimToken: crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(buf[:])
}

// ClaimDue claims up to limit pending rows whose due_at is at or before now, oldest first, with one
// conditional UPDATE that sets state acting, the token and claimed_at, and reads back the rows that
// carry the token. The UPDATE re-checks that a row is still pending, so among concurrent callers each
// row has exactly one winner. Use a fresh token for every call.
func ClaimDue(ctx context.Context, now time.Time, limit int, token string) ([]models.ChatFollowup, error) {
	if err := checkToken(token); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, ErrInvalidEntry
	}
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "claim due follow-ups")
	}
	at := utcSecond(now)
	err := db.DB.WithContext(ctx).Exec(
		`UPDATE chat_followups SET state = ?, claim_token = ?, claimed_at = ?
		 WHERE id IN (
		   SELECT id FROM chat_followups
		   WHERE state = ? AND due_at <= ?
		   ORDER BY due_at, id LIMIT ?
		 ) AND state = ?`,
		models.ChatFollowupActing, token, at,
		models.ChatFollowupPending, at, limit,
		models.ChatFollowupPending,
	).Error
	if err != nil {
		return nil, xenoerrors.Wrap(err, "claim due follow-ups")
	}
	var rows []models.ChatFollowup
	if err := db.DB.WithContext(ctx).
		Where("claim_token = ? AND state = ?", token, models.ChatFollowupActing).
		Order("due_at, id").Find(&rows).Error; err != nil {
		return nil, xenoerrors.Wrap(err, "read claimed follow-ups")
	}
	return rows, nil
}

// StillHeld reports whether the row still carries token in state acting: false once a stale release
// handed it to another claimer or a delete removed it.
func StillHeld(ctx context.Context, id int64, token string) (bool, error) {
	if err := checkToken(token); err != nil {
		return false, err
	}
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "check a follow-up claim")
	}
	var n int64
	err := db.DB.WithContext(ctx).Model(&models.ChatFollowup{}).
		Where("id = ? AND claim_token = ? AND state = ?", id, token, models.ChatFollowupActing).
		Count(&n).Error
	if err != nil {
		return false, xenoerrors.Wrap(err, "check a follow-up claim")
	}
	return n > 0, nil
}

// Complete deletes the row only while it still carries token in state acting, so a late completion of
// a claim a stale release took away removes nothing. It is used for a delivered or a dropped row.
func Complete(ctx context.Context, id int64, token string) error {
	if err := checkToken(token); err != nil {
		return err
	}
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "complete a follow-up")
	}
	err := db.DB.WithContext(ctx).
		Where("id = ? AND claim_token = ? AND state = ?", id, token, models.ChatFollowupActing).
		Delete(&models.ChatFollowup{}).Error
	if err != nil {
		return xenoerrors.Wrap(err, "complete a follow-up")
	}
	return nil
}

// Take deletes the row only while it still carries token in state acting, and reports whether it did. The
// worker takes a row right before it sends the line: the row is gone before the line goes out, so nothing
// that happens after the send (a failed write, a crash) can make the bot ask twice, and a delete, a forget or
// a stale release that removed or took the row first means nothing is sent.
func Take(ctx context.Context, id int64, token string) (bool, error) {
	if err := checkToken(token); err != nil {
		return false, err
	}
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "take a follow-up")
	}
	res := db.DB.WithContext(ctx).
		Where("id = ? AND claim_token = ? AND state = ?", id, token, models.ChatFollowupActing).
		Delete(&models.ChatFollowup{})
	if res.Error != nil {
		return false, xenoerrors.Wrap(res.Error, "take a follow-up")
	}
	return res.RowsAffected == 1, nil
}

// Restore puts a taken row back as pending, due at dueAt (UTC, whole seconds), with its ID, message, topic,
// text, day, attempts and created_at unchanged and no claim. It is only for a row whose send never happened
// (a rate limit). It skips the caps, because it gives back the slot the row held a moment earlier, and it
// writes nothing when the ID or a row of the same member and day exists by now (ON CONFLICT DO NOTHING). It
// reports whether it wrote.
func Restore(ctx context.Context, row models.ChatFollowup, dueAt time.Time) (bool, error) {
	if row.ID <= 0 || dueAt.IsZero() {
		return false, ErrInvalidEntry
	}
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "restore a follow-up")
	}
	back := models.ChatFollowup{
		ID: row.ID, ChatID: row.ChatID, UserID: row.UserID, MessageID: row.MessageID, ThreadID: row.ThreadID,
		What: row.What, EventOn: row.EventOn, DueAt: utcSecond(dueAt), State: models.ChatFollowupPending,
		Attempts: row.Attempts, CreatedAt: row.CreatedAt,
	}
	res := db.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&back)
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "restore a follow-up of chat %d", row.ChatID)
	}
	return res.RowsAffected == 1, nil
}

// Release returns the row, while it still carries token in state acting, to pending with the token and
// the claim time cleared and due_at moved to dueAt (UTC, whole seconds) on every release. With
// countAttempt it also adds one attempt, and deletes the row instead when its counted attempts would
// reach maxAttempts, so the third counted failure drops it. Without countAttempt (a rate limit, a
// shutdown) no attempt is counted.
func Release(ctx context.Context, id int64, token string, countAttempt bool, maxAttempts int, dueAt time.Time) error {
	if err := checkToken(token); err != nil {
		return err
	}
	if dueAt.IsZero() || (countAttempt && maxAttempts <= 0) {
		return ErrInvalidEntry
	}
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "release a follow-up")
	}
	held := func(tx *gorm.DB) *gorm.DB {
		return tx.Where("id = ? AND claim_token = ? AND state = ?", id, token, models.ChatFollowupActing)
	}
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		updates := map[string]any{
			"state":       models.ChatFollowupPending,
			"claim_token": "",
			"claimed_at":  nil,
			"due_at":      utcSecond(dueAt),
		}
		if countAttempt {
			if err := held(tx.Model(&models.ChatFollowup{})).
				Where("attempts + 1 >= ?", maxAttempts).
				Delete(&models.ChatFollowup{}).Error; err != nil {
				return err
			}
			updates["attempts"] = gorm.Expr("attempts + 1")
		}
		return held(tx.Model(&models.ChatFollowup{})).Updates(updates).Error
	})
	if err != nil {
		return xenoerrors.Wrap(err, "release a follow-up")
	}
	return nil
}

// ReleaseStale returns acting rows claimed before cutoff to pending, with the token and the claim time
// cleared and no attempt counted: the claimer stopped without finishing. It returns how many rows it
// released.
func ReleaseStale(ctx context.Context, cutoff time.Time) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "release stale follow-up claims")
	}
	result := db.DB.WithContext(ctx).Model(&models.ChatFollowup{}).
		Where("state = ? AND (claimed_at IS NULL OR claimed_at < ?)", models.ChatFollowupActing, utcSecond(cutoff)).
		Updates(map[string]any{
			"state":       models.ChatFollowupPending,
			"claim_token": "",
			"claimed_at":  nil,
		})
	if result.Error != nil {
		return 0, xenoerrors.Wrap(result.Error, "release stale follow-up claims")
	}
	return result.RowsAffected, nil
}

// DeleteMember deletes every follow-up of one member in one chat, pending and acting alike, and
// returns how many rows it deleted. A worker that holds one of them finds it gone at StillHeld.
func DeleteMember(ctx context.Context, chatID, userID int64) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "delete the follow-ups of a member")
	}
	result := db.DB.WithContext(ctx).
		Where("chat_id = ? AND user_id = ?", chatID, userID).
		Delete(&models.ChatFollowup{})
	if result.Error != nil {
		return 0, xenoerrors.Wrapf(result.Error, "delete the follow-ups of a member of chat %d", chatID)
	}
	return result.RowsAffected, nil
}

// DeleteMessage deletes every follow-up made from one message of a chat, in every state, and returns how many.
func DeleteMessage(ctx context.Context, chatID, messageID int64) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "delete the follow-ups of a message")
	}
	result := db.DB.WithContext(ctx).
		Where("chat_id = ? AND message_id = ?", chatID, messageID).
		Delete(&models.ChatFollowup{})
	if result.Error != nil {
		return 0, xenoerrors.Wrapf(result.Error, "delete the follow-ups of a message of chat %d", chatID)
	}
	return result.RowsAffected, nil
}

// DeleteChat deletes every follow-up of one chat, in every state.
func DeleteChat(ctx context.Context, chatID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the follow-ups of a chat")
	}
	return DeleteChatTx(db.DB.WithContext(ctx), chatID)
}

// DeleteChatTx is DeleteChat inside the caller's transaction (a presence reset or import, review WR-03).
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the follow-ups of a chat")
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatFollowup{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the follow-ups of chat %d", chatID)
	}
	return nil
}

// CountChat counts a chat's open follow-ups, pending and acting alike.
func CountChat(ctx context.Context, chatID int64) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "count the follow-ups of a chat")
	}
	var n int64
	if err := db.DB.WithContext(ctx).Model(&models.ChatFollowup{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
		return 0, xenoerrors.Wrapf(err, "count the follow-ups of chat %d", chatID)
	}
	return n, nil
}
