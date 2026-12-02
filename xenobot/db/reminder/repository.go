// Package reminder stores the reminders of the "remind me" reaction command (Phase 39): a member reacted to
// a message with the remind emoji and asked to see it again, in private, the next morning. A row holds IDs
// and a due time, never text. It is unique per member and message, a worker claims a due row with one
// conditional update and takes it (deletes it) by its claim token right before the send, so a restart, a
// second replica or a shutdown can never send a reminder twice.
//
// Every read and write is a fresh query: nothing here is cached. The table is never exported, imported or
// copied; a presence reset, or an import that writes the Remind switch off or turns it on from off, deletes a
// group's rows (DeleteChatTx). No error or log line built here carries anything but IDs.
package reminder

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

const (
	// MaxOpenPerMember is the most open (pending or acting) reminders of one member in one chat.
	MaxOpenPerMember = 5
	// MaxOpenPerChat is the most open reminders of one chat.
	MaxOpenPerChat = 100

	// maxTokenLen is the width of the claim_token column.
	maxTokenLen = 32
)

var (
	// ErrInvalidEntry is returned for an Entry or a parameter that cannot be stored: a chat ID that is not
	// negative, a user or message ID that is not positive, a negative topic ID, a zero due time, or a claim
	// limit or attempt maximum that is not positive.
	ErrInvalidEntry = errors.New("invalid reminder entry")
	// ErrInvalidToken is returned for an empty or over-long claim token. An empty token would match every
	// pending row, which carries an empty token.
	ErrInvalidToken = errors.New("invalid claim token")

	errNoDatabase = errors.New("database not initialized")
)

// Entry is one reminder to store: the message the member reacted to, its topic, the member, and when to
// deliver it.
type Entry struct {
	ChatID    int64
	UserID    int64
	MessageID int64
	ThreadID  int64
	DueAt     time.Time
}

// AddResult is the outcome of Add.
type AddResult int

const (
	// Added means a new pending row was stored.
	Added AddResult = iota
	// Duplicate means the member already has a reminder for that message.
	Duplicate
	// MemberCapped means the member already has MaxOpenPerMember open reminders in the chat.
	MemberCapped
	// ChatCapped means the chat already has MaxOpenPerChat open reminders.
	ChatCapped
)

// utcSecond returns t as UTC truncated to the second: SQLite compares times as text, so mixed offsets or
// fractional digits would mis-order them.
func utcSecond(t time.Time) time.Time {
	return t.UTC().Truncate(time.Second)
}

// validate checks an Entry.
func validate(e Entry) error {
	switch {
	case e.ChatID >= 0, e.UserID <= 0, e.MessageID <= 0, e.ThreadID < 0:
		return ErrInvalidEntry
	case e.DueAt.IsZero():
		return ErrInvalidEntry
	}
	return nil
}

// checkToken refuses an empty or over-long token.
func checkToken(token string) error {
	if token == "" || len(token) > maxTokenLen {
		return ErrInvalidToken
	}
	return nil
}

// Add stores one pending reminder. In one transaction it counts the member's open rows and then the chat's
// open rows (soft caps: two concurrent adds can pass a cap by one) and then inserts, leaving an existing row
// of the same member and message alone. DueAt is stored as UTC at second precision.
func Add(ctx context.Context, e Entry) (AddResult, error) {
	if err := validate(e); err != nil {
		return Added, err
	}
	if db.DB == nil {
		return Added, xenoerrors.Wrap(errNoDatabase, "add a reminder")
	}
	result := Added
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing int64
		if err := tx.Model(&models.ChatReminder{}).
			Where("chat_id = ? AND user_id = ? AND message_id = ?", e.ChatID, e.UserID, e.MessageID).
			Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			result = Duplicate
			return nil
		}
		var member int64
		if err := tx.Model(&models.ChatReminder{}).
			Where("chat_id = ? AND user_id = ?", e.ChatID, e.UserID).Count(&member).Error; err != nil {
			return err
		}
		if member >= MaxOpenPerMember {
			result = MemberCapped
			return nil
		}
		var inChat int64
		if err := tx.Model(&models.ChatReminder{}).Where("chat_id = ?", e.ChatID).Count(&inChat).Error; err != nil {
			return err
		}
		if inChat >= MaxOpenPerChat {
			result = ChatCapped
			return nil
		}
		row := models.ChatReminder{
			ChatID: e.ChatID, UserID: e.UserID, MessageID: e.MessageID, ThreadID: e.ThreadID,
			DueAt: utcSecond(e.DueAt), State: models.ChatReminderPending, CreatedAt: utcSecond(time.Now()),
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
		return Added, xenoerrors.Wrapf(err, "add a reminder in chat %d", e.ChatID)
	}
	return result, nil
}

// NewClaimToken returns a fresh claim token: 16 random bytes as 32 hex characters. Use one token per claim,
// because ClaimDue reads its rows back by token.
func NewClaimToken() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic("reminder.NewClaimToken: crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(buf[:])
}

// ClaimDue claims up to limit pending rows whose due_at is at or before now, oldest first, with one
// conditional UPDATE that sets state acting, the token and claimed_at, and reads back the rows that carry the
// token. The UPDATE re-checks that a row is still pending, so among concurrent callers each row has exactly
// one winner. Use a fresh token for every call.
func ClaimDue(ctx context.Context, now time.Time, limit int, token string) ([]models.ChatReminder, error) {
	if err := checkToken(token); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, ErrInvalidEntry
	}
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "claim due reminders")
	}
	at := utcSecond(now)
	err := db.DB.WithContext(ctx).Exec(
		`UPDATE chat_reminders SET state = ?, claim_token = ?, claimed_at = ?
		 WHERE id IN (
		   SELECT id FROM chat_reminders
		   WHERE state = ? AND due_at <= ?
		   ORDER BY due_at, id LIMIT ?
		 ) AND state = ?`,
		models.ChatReminderActing, token, at,
		models.ChatReminderPending, at, limit,
		models.ChatReminderPending,
	).Error
	if err != nil {
		return nil, xenoerrors.Wrap(err, "claim due reminders")
	}
	var rows []models.ChatReminder
	if err := db.DB.WithContext(ctx).
		Where("claim_token = ? AND state = ?", token, models.ChatReminderActing).
		Order("due_at, id").Find(&rows).Error; err != nil {
		return nil, xenoerrors.Wrap(err, "read claimed reminders")
	}
	return rows, nil
}

// Take deletes the row only while it still carries token in state acting, and reports whether it did. The
// worker takes a row right before it forwards the message, and also to drop a row it will not send: the row
// is gone before the reminder goes out, so nothing that happens after the send (a failed write, a crash) can
// send it twice, and a cancel, a forget, an Off or a stale release that removed or took the row first means
// nothing is sent.
func Take(ctx context.Context, id int64, token string) (bool, error) {
	if err := checkToken(token); err != nil {
		return false, err
	}
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "take a reminder")
	}
	res := db.DB.WithContext(ctx).
		Where("id = ? AND claim_token = ? AND state = ?", id, token, models.ChatReminderActing).
		Delete(&models.ChatReminder{})
	if res.Error != nil {
		return false, xenoerrors.Wrap(res.Error, "take a reminder")
	}
	return res.RowsAffected == 1, nil
}

// Restore puts a taken row back as pending, due at dueAt (UTC, whole seconds), with its ID, message, topic,
// attempts and created_at unchanged and no claim. It is only for a row whose send never happened (a rate
// limit or a pacer refusal). It skips the caps, because it gives back the slot the row held a moment earlier,
// and it writes nothing when the ID or a row of the same member and message exists by now (ON CONFLICT DO
// NOTHING). It reports whether it wrote.
func Restore(ctx context.Context, row models.ChatReminder, dueAt time.Time) (bool, error) {
	if row.ID <= 0 || dueAt.IsZero() {
		return false, ErrInvalidEntry
	}
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "restore a reminder")
	}
	back := models.ChatReminder{
		ID: row.ID, ChatID: row.ChatID, UserID: row.UserID, MessageID: row.MessageID, ThreadID: row.ThreadID,
		DueAt: utcSecond(dueAt), State: models.ChatReminderPending, Attempts: row.Attempts, CreatedAt: row.CreatedAt,
	}
	res := db.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&back)
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "restore a reminder of chat %d", row.ChatID)
	}
	return res.RowsAffected == 1, nil
}

// Release returns the row, while it still carries token in state acting, to pending with the token and the
// claim time cleared and due_at moved to dueAt (UTC, whole seconds) on every release. With countAttempt it
// also adds one attempt, and deletes the row instead when its counted attempts would reach maxAttempts, so
// the last counted failure drops it. Without countAttempt (outside the delivery window, an unreadable member,
// a shutdown) no attempt is counted.
func Release(ctx context.Context, id int64, token string, countAttempt bool, maxAttempts int, dueAt time.Time) error {
	if err := checkToken(token); err != nil {
		return err
	}
	if dueAt.IsZero() || (countAttempt && maxAttempts <= 0) {
		return ErrInvalidEntry
	}
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "release a reminder")
	}
	held := func(tx *gorm.DB) *gorm.DB {
		return tx.Where("id = ? AND claim_token = ? AND state = ?", id, token, models.ChatReminderActing)
	}
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		updates := map[string]any{
			"state":       models.ChatReminderPending,
			"claim_token": "",
			"claimed_at":  nil,
			"due_at":      utcSecond(dueAt),
		}
		if countAttempt {
			if err := held(tx.Model(&models.ChatReminder{})).
				Where("attempts + 1 >= ?", maxAttempts).
				Delete(&models.ChatReminder{}).Error; err != nil {
				return err
			}
			updates["attempts"] = gorm.Expr("attempts + 1")
		}
		return held(tx.Model(&models.ChatReminder{})).Updates(updates).Error
	})
	if err != nil {
		return xenoerrors.Wrap(err, "release a reminder")
	}
	return nil
}

// ReleaseStale returns acting rows claimed before cutoff to pending, with the token and the claim time
// cleared and no attempt counted: the claimer stopped without finishing. It returns how many rows it
// released.
func ReleaseStale(ctx context.Context, cutoff time.Time) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "release stale reminder claims")
	}
	result := db.DB.WithContext(ctx).Model(&models.ChatReminder{}).
		Where("state = ? AND (claimed_at IS NULL OR claimed_at < ?)", models.ChatReminderActing, utcSecond(cutoff)).
		Updates(map[string]any{
			"state":       models.ChatReminderPending,
			"claim_token": "",
			"claimed_at":  nil,
		})
	if result.Error != nil {
		return 0, xenoerrors.Wrap(result.Error, "release stale reminder claims")
	}
	return result.RowsAffected, nil
}

// DeleteOne deletes the member's reminder of one message, pending or acting, and reports whether a row went:
// the member removed the remind reaction, or the confirmation could not be delivered. A worker that holds the
// row finds it gone at Take and sends nothing.
func DeleteOne(ctx context.Context, chatID, userID, messageID int64) (bool, error) {
	if db.DB == nil {
		return false, xenoerrors.Wrap(errNoDatabase, "delete a reminder")
	}
	res := db.DB.WithContext(ctx).
		Where("chat_id = ? AND user_id = ? AND message_id = ?", chatID, userID, messageID).
		Delete(&models.ChatReminder{})
	if res.Error != nil {
		return false, xenoerrors.Wrapf(res.Error, "delete a reminder of chat %d", chatID)
	}
	return res.RowsAffected > 0, nil
}

// DeleteMember deletes every reminder of one member in one chat, pending and acting alike, and returns how
// many rows it deleted. A worker that holds one of them finds it gone at Take.
func DeleteMember(ctx context.Context, chatID, userID int64) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "delete the reminders of a member")
	}
	result := db.DB.WithContext(ctx).
		Where("chat_id = ? AND user_id = ?", chatID, userID).
		Delete(&models.ChatReminder{})
	if result.Error != nil {
		return 0, xenoerrors.Wrapf(result.Error, "delete the reminders of a member of chat %d", chatID)
	}
	return result.RowsAffected, nil
}

// DeleteChat deletes every reminder of one chat, in every state.
func DeleteChat(ctx context.Context, chatID int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the reminders of a chat")
	}
	return DeleteChatTx(db.DB.WithContext(ctx), chatID)
}

// DeleteChatTx is DeleteChat inside the caller's transaction (a presence reset or import).
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if tx == nil {
		return xenoerrors.Wrap(errNoDatabase, "delete the reminders of a chat")
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatReminder{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the reminders of chat %d", chatID)
	}
	return nil
}

// CountChat counts a chat's open reminders, pending and acting alike.
func CountChat(ctx context.Context, chatID int64) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "count the reminders of a chat")
	}
	var n int64
	if err := db.DB.WithContext(ctx).Model(&models.ChatReminder{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
		return 0, xenoerrors.Wrapf(err, "count the reminders of chat %d", chatID)
	}
	return n, nil
}
