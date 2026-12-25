// Package newcomers remembers who just joined a group, and the group's rules about them.
//
// A member without a row counts as trusted, so turning a rule on touches nobody already there.
// Rows are written only while a rule that asks who is new is on (Settings.NeedsRows).
package newcomers

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

const (
	// TrustAge and TrustMessages are what a newcomer needs, both of them, to become trusted.
	TrustAge      = 24 * time.Hour
	TrustMessages = 5
	// Retention is how long a row is kept after trust, or after joining for a member who never
	// earned it. A member older than that is trusted.
	Retention = 30 * 24 * time.Hour
	// joinSlack is how far apart the two updates of one join can date it. Only a join later than the
	// recorded one by more than this is a rejoin.
	joinSlack = 5 * time.Second

	// RepeatOff, RepeatDelete and RepeatDeleteMute are the values of Settings.RepeatAction.
	RepeatOff        = 0
	RepeatDelete     = 1
	RepeatDeleteMute = 2
)

var (
	// ErrInvalidValue reports a setting outside its range.
	ErrInvalidValue = errors.New("invalid newcomer setting")

	errNoDatabase = errors.New("database not initialized")
)

// Settings is a group's newcomer, repeat and reaction rules; the zero value is a chat with no row.
type Settings struct {
	NoLinks       bool `msgpack:"l"`
	NoForwards    bool `msgpack:"f"`
	NoMedia       bool `msgpack:"m"`
	NoMentions    bool `msgpack:"n"`
	AIOnlyRisky   bool `msgpack:"a"`
	ReactionGuard bool `msgpack:"r"`
	RepeatAction  int  `msgpack:"p"`
}

// NeedsRows reports whether any rule asks who is new. Deleting a repeated message does not; muting
// the accounts that posted it does.
func (s Settings) NeedsRows() bool {
	return s.NoLinks || s.NoForwards || s.NoMedia || s.NoMentions || s.AIOnlyRisky || s.ReactionGuard ||
		s.RepeatAction == RepeatDeleteMute
}

// CacheKey is the cache key of a chat's settings. Its prefix is listed in skipLocal.
func CacheKey(chatID int64) string {
	return cache.CacheKey("newcomer_settings", chatID)
}

// Get returns the chat's settings through the cache. It creates nothing and returns its error.
func Get(ctx context.Context, chatID int64) (Settings, error) {
	return cache.GetFromCacheOrLoad(ctx, CacheKey(chatID), cache.DefaultCacheTTL, func(ctx context.Context) (Settings, error) {
		return GetFresh(ctx, chatID)
	})
}

// GetFresh is Get without the cache.
func GetFresh(ctx context.Context, chatID int64) (Settings, error) {
	if db.DB == nil {
		return Settings{}, xenoerrors.Wrap(errNoDatabase, "read newcomer settings")
	}
	s, err := read(db.DB.WithContext(ctx), chatID)
	if err != nil {
		return Settings{}, xenoerrors.Wrapf(err, "read the newcomer settings of chat %d", chatID)
	}
	return s, nil
}

func read(tx *gorm.DB, chatID int64) (Settings, error) {
	var rows []models.ChatNewcomerSettings
	if err := tx.Where("chat_id = ?", chatID).Limit(1).Find(&rows).Error; err != nil || len(rows) == 0 {
		return Settings{}, err
	}
	r := rows[0]
	return Settings{
		NoLinks: r.NoLinks, NoForwards: r.NoForwards, NoMedia: r.NoMedia, NoMentions: r.NoMentions,
		AIOnlyRisky: r.AIOnlyRisky, ReactionGuard: r.ReactionGuard, RepeatAction: r.RepeatAction,
	}, nil
}

// nonPostgresWriteMu serializes writes on SQLite (unit tests), which has no advisory locks.
var nonPostgresWriteMu sync.Mutex

func lockWrites() func() {
	if db.DB != nil && db.DB.Name() != "postgres" {
		nonPostgresWriteMu.Lock()
		return nonPostgresWriteMu.Unlock
	}
	return func() {}
}

// lockChat makes a settings change and a join of one chat take turns on PostgreSQL, so no join
// writes a row behind the change that deleted them all. Joins share the lock with each other.
func lockChat(tx *gorm.DB, chatID int64, shared bool) error {
	if tx.Name() != "postgres" {
		return nil
	}
	fn := "pg_advisory_xact_lock"
	if shared {
		fn = "pg_advisory_xact_lock_shared"
	}
	return tx.Exec("SELECT "+fn+"(hashtextextended(?, 0))", fmt.Sprintf("xenobot:chat_newcomers:%d", chatID)).Error
}

// write runs fn in a transaction that holds the chat's lock.
func write(ctx context.Context, chatID int64, shared bool, what string, fn func(tx *gorm.DB) error) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, what)
	}
	unlock := lockWrites()
	defer unlock()
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockChat(tx, chatID, shared); err != nil {
			return err
		}
		return fn(tx)
	})
	if err != nil {
		return xenoerrors.Wrapf(err, "%s of chat %d", what, chatID)
	}
	return nil
}

// Set reads the chat's settings, lets change alter them and writes them, in one transaction. When
// the result asks nothing about who is new, or the settings before it did not, the chat's rows are
// deleted with it: members who joined earlier are never caught.
func Set(ctx context.Context, chatID, by int64, change func(*Settings)) (Settings, error) {
	if change == nil {
		return Settings{}, ErrInvalidValue
	}
	var next Settings
	err := write(ctx, chatID, false, "write the newcomer settings", func(tx *gorm.DB) error {
		old, err := read(tx, chatID)
		if err != nil {
			return err
		}
		next = old
		change(&next)
		return replaceTx(tx, chatID, by, old, next)
	})
	if err != nil {
		return Settings{}, err
	}
	cache.DeleteCache(CacheKey(chatID))
	return next, nil
}

// ReplaceTx is Set for a caller that already has a transaction (a backup import or reset): next
// replaces the chat's settings. The caller drops CacheKey after it commits.
func ReplaceTx(tx *gorm.DB, chatID, by int64, next Settings) error {
	if err := lockChat(tx, chatID, false); err != nil {
		return err
	}
	old, err := read(tx, chatID)
	if err != nil {
		return err
	}
	return replaceTx(tx, chatID, by, old, next)
}

func replaceTx(tx *gorm.DB, chatID, by int64, old, next Settings) error {
	if next.RepeatAction < RepeatOff || next.RepeatAction > RepeatDeleteMute {
		return ErrInvalidValue
	}
	err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "chat_id"}}, UpdateAll: true}).
		Create(&models.ChatNewcomerSettings{
			ChatID: chatID, NoLinks: next.NoLinks, NoForwards: next.NoForwards, NoMedia: next.NoMedia,
			NoMentions: next.NoMentions, AIOnlyRisky: next.AIOnlyRisky, ReactionGuard: next.ReactionGuard,
			RepeatAction: next.RepeatAction, UpdatedBy: by, UpdatedAt: time.Now().UTC(),
		}).Error
	if err != nil {
		return err
	}
	if old.NeedsRows() && next.NeedsRows() {
		return nil
	}
	return tx.Where("chat_id = ?", chatID).Delete(&models.ChatNewcomer{}).Error
}

// Joined records that the member joined at at; a rejoin starts over. A later or repeated copy of the
// recorded join, however late it arrives, only moves joined_at up to the latest date seen, so that a
// leave from before a quick rejoin cannot delete the row (Delete). It writes nothing while no rule asks
// who is new.
func Joined(ctx context.Context, chatID, userID int64, at time.Time) error {
	return write(ctx, chatID, true, "record a join", func(tx *gorm.DB) error {
		s, err := read(tx, chatID)
		if err != nil || !s.NeedsRows() {
			return err
		}
		err = tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "chat_id"}, {Name: "user_id"}},
			Where:     clause.Where{Exprs: []clause.Expression{gorm.Expr("chat_newcomers.joined_at < ?", at.Add(-joinSlack).UTC())}},
			UpdateAll: true,
		}).Create(&models.ChatNewcomer{ChatID: chatID, UserID: userID, JoinedAt: at.UTC()}).Error
		if err != nil {
			return err
		}
		return tx.Model(&models.ChatNewcomer{}).Where("chat_id = ? AND user_id = ? AND joined_at < ?", chatID, userID, at.UTC()).
			UpdateColumn("joined_at", at.UTC()).Error
	})
}

// member scopes a statement to one member's row.
func member(ctx context.Context, chatID, userID int64) (*gorm.DB, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "newcomer row")
	}
	return db.DB.WithContext(ctx).Model(&models.ChatNewcomer{}).Where("chat_id = ? AND user_id = ?", chatID, userID), nil
}

// CountClean counts one message no filter touched and sets trusted_at once the member has both
// TrustAge and TrustMessages. One conditional update: a message counts once however often and
// wherever it arrives (message IDs only grow), and a trusted member's row is never written.
func CountClean(ctx context.Context, chatID, userID, messageID int64, now time.Time) error {
	q, err := member(ctx, chatID, userID)
	if err != nil {
		return err
	}
	err = q.Where("trusted_at IS NULL AND last_message_id < ?", messageID).UpdateColumns(map[string]any{
		"clean_messages":  gorm.Expr("clean_messages + 1"),
		"last_message_id": messageID,
		"wrote":           true,
		"trusted_at": gorm.Expr("CASE WHEN clean_messages + 1 >= ? AND joined_at <= ? THEN ? ELSE trusted_at END",
			TrustMessages, now.Add(-TrustAge).UTC(), now.UTC()),
	}).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "count a message of user %d in chat %d", userID, chatID)
	}
	return nil
}

// Unclean takes back what a member's messages earned when a filter later removes one that may have
// been counted: the count starts over and the trust it gave goes. With none of their messages counted
// the member also counts as never having written. Trust an admin gave stays.
func Unclean(ctx context.Context, chatID, userID, messageID int64) error {
	q, err := member(ctx, chatID, userID)
	if err != nil {
		return err
	}
	err = q.Where("last_message_id >= ? AND (trusted_at IS NULL OR clean_messages >= ?)", messageID, TrustMessages).
		UpdateColumns(map[string]any{"clean_messages": 0, "trusted_at": nil, "wrote": false}).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "take back the count of user %d in chat %d", userID, chatID)
	}
	return nil
}

// Trust makes the member trusted at once, on an admin's word. A member without a row already is.
// The count is cleared: that is what tells this trust from one the messages earned, which Unclean may
// take back.
func Trust(ctx context.Context, chatID, userID int64, now time.Time) error {
	q, err := member(ctx, chatID, userID)
	if err != nil {
		return err
	}
	if err := q.UpdateColumns(map[string]any{"trusted_at": now.UTC(), "clean_messages": 0}).Error; err != nil {
		return xenoerrors.Wrapf(err, "trust user %d in chat %d", userID, chatID)
	}
	return nil
}

// Delete forgets the member who left at left. Updates are handled side by side, so a leave can come
// after the rejoin that followed it: a row that did not join before the leave stays, because a member
// without one is trusted. Dates are whole seconds, so a rejoin in the leave's own second stays too.
func Delete(ctx context.Context, chatID, userID int64, left time.Time) error {
	q, err := member(ctx, chatID, userID)
	if err != nil {
		return err
	}
	if err := q.Where("joined_at < ?", left.UTC()).Delete(&models.ChatNewcomer{}).Error; err != nil {
		return xenoerrors.Wrapf(err, "delete the newcomer row of user %d in chat %d", userID, chatID)
	}
	return nil
}

// State reports whether the member is still new and whether a message of theirs has been counted.
// No row, a trusted member and one who joined more than Retention ago are not new.
func State(ctx context.Context, chatID, userID int64) (isNew, wrote bool, err error) {
	q, err := member(ctx, chatID, userID)
	if err != nil {
		return false, false, err
	}
	var rows []models.ChatNewcomer
	if err := q.Limit(1).Find(&rows).Error; err != nil {
		return false, false, xenoerrors.Wrapf(err, "read the newcomer row of user %d in chat %d", userID, chatID)
	}
	if len(rows) == 0 {
		return false, false, nil
	}
	r, age := rows[0], time.Since(rows[0].JoinedAt)
	trusted := r.TrustedAt != nil || age >= Retention || (r.CleanMessages >= TrustMessages && age >= TrustAge)
	return !trusted, r.Wrote, nil
}

// DeleteOlderThan deletes up to limit rows trusted before cutoff, or never trusted and joined
// before it, and returns how many.
func DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	if db.DB == nil {
		return 0, xenoerrors.Wrap(errNoDatabase, "delete old newcomer rows")
	}
	tx := db.DB.WithContext(ctx)
	cutoff = cutoff.UTC()
	const expired = "trusted_at < ? OR (trusted_at IS NULL AND joined_at < ?)"
	old := tx.Model(&models.ChatNewcomer{}).Select("chat_id", "user_id").Where(expired, cutoff, cutoff).Limit(max(limit, 0))
	// The condition is repeated outside: a row rewritten by a rejoin meanwhile stays.
	res := tx.Where("(chat_id, user_id) IN (?)", old).Where(expired, cutoff, cutoff).Delete(&models.ChatNewcomer{})
	if res.Error != nil {
		return 0, xenoerrors.Wrap(res.Error, "delete the old newcomer rows")
	}
	return res.RowsAffected, nil
}

// DeleteChatTx drops the chat's settings and rows inside the caller's transaction. The caller drops
// CacheKey after it commits.
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	if err := lockChat(tx, chatID, false); err != nil {
		return err
	}
	if err := tx.Where("chat_id = ?", chatID).Delete(&models.ChatNewcomer{}).Error; err != nil {
		return err
	}
	return tx.Where("chat_id = ?", chatID).Delete(&models.ChatNewcomerSettings{}).Error
}

// DeleteChat drops the chat's settings and rows.
func DeleteChat(ctx context.Context, chatID int64) error {
	err := write(ctx, chatID, false, "delete the newcomer data", func(tx *gorm.DB) error {
		return DeleteChatTx(tx, chatID)
	})
	if err != nil {
		return err
	}
	cache.DeleteCache(CacheKey(chatID))
	return nil
}
