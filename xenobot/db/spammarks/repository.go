// Package spammarks stores each group's "good" and "bad" message fingerprints (chat_spam_marks,
// Phase 53). Get is always fresh; BadFingerprints goes through the cache and every write drops its
// key. Times are stored in UTC.
package spammarks

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

// The verdicts of a mark.
const (
	VerdictGood = "good"
	VerdictBad  = "bad"
)

const (
	// Lifetime is how long a mark counts.
	Lifetime = 90 * 24 * time.Hour
	// MaxPerChat is how many marks a chat keeps; the oldest go first.
	MaxPerChat = 500

	fingerprintLen = 32
)

var (
	errNoDatabase = errors.New("database not initialized")
	// ErrInvalid is returned for a mark that cannot be stored; nothing is written.
	ErrInvalid = errors.New("spammarks: invalid mark")
	// ErrNotStored marks a failed Set that certainly stored nothing. Without it the mark may have
	// been stored (the commit's answer was lost).
	ErrNotStored = errors.New("spammarks: the mark was not stored")
)

// CacheKey is the cache key of a chat's BadFingerprints. Its prefix is listed in skipLocal.
func CacheKey(chatID int64) string {
	return cache.CacheKey("spam_marks", chatID)
}

func database(ctx context.Context, what string) (*gorm.DB, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, what)
	}
	return db.DB.WithContext(ctx), nil
}

// Set stores the verdict on a fingerprint, replacing an earlier one and starting its life again,
// and drops the chat's oldest marks beyond MaxPerChat.
func Set(ctx context.Context, chatID int64, fingerprint, verdict string, by int64) error {
	if chatID == 0 || len(fingerprint) != fingerprintLen || (verdict != VerdictGood && verdict != VerdictBad) {
		return errors.Join(ErrNotStored, ErrInvalid)
	}
	conn, err := database(ctx, "store a spam mark")
	if err != nil {
		return errors.Join(ErrNotStored, err)
	}
	// Dropped whatever the outcome: a commit whose answer was lost may have stored the mark.
	defer cache.DeleteCache(CacheKey(chatID))
	ran, failed := false, false
	write := func(tx *gorm.DB) error {
		row := models.ChatSpamMark{
			ChatID: chatID, Fingerprint: fingerprint, Verdict: verdict, MarkedBy: by, CreatedAt: time.Now().UTC(),
		}
		upsert := clause.OnConflict{
			Columns:   []clause.Column{{Name: "chat_id"}, {Name: "fingerprint"}},
			DoUpdates: clause.AssignmentColumns([]string{"verdict", "marked_by", "created_at"}),
		}
		if err := tx.Clauses(upsert).Create(&row).Error; err != nil {
			return err
		}
		kept := tx.Model(&models.ChatSpamMark{}).Select("fingerprint").Where("chat_id = ?", chatID).
			Order("created_at DESC, fingerprint").Limit(MaxPerChat)
		newestOver := tx.Model(&models.ChatSpamMark{}).Select("created_at").Where("chat_id = ?", chatID).
			Order("created_at DESC, fingerprint").Offset(MaxPerChat).Limit(1)
		// The age is checked again, so a mark made again while this waited for its row stays.
		return tx.Where("chat_id = ? AND fingerprint NOT IN (?) AND created_at <= (?)", chatID, kept, newestOver).
			Delete(&models.ChatSpamMark{}).Error
	}
	err = conn.Transaction(func(tx *gorm.DB) error {
		ran = true
		err := write(tx)
		failed = err != nil
		return err
	})
	if err != nil {
		err = xenoerrors.Wrapf(err, "store a spam mark of chat %d", chatID)
		// A transaction that never ran, or whose statement failed, was not committed.
		if !ran || failed {
			return errors.Join(ErrNotStored, err)
		}
		return err
	}
	return nil
}

// ClearBad removes a "bad" mark; a "good" one stays. After an error the mark may or may not be there,
// and calling it again is safe.
func ClearBad(ctx context.Context, chatID int64, fingerprint string) error {
	conn, err := database(ctx, "clear a spam mark")
	if err != nil {
		return err
	}
	defer cache.DeleteCache(CacheKey(chatID))
	err = conn.Where("chat_id = ? AND fingerprint = ? AND verdict = ?", chatID, fingerprint, VerdictBad).
		Delete(&models.ChatSpamMark{}).Error
	if err != nil {
		return xenoerrors.Wrapf(err, "clear a spam mark of chat %d", chatID)
	}
	return nil
}

// Get returns the verdict on a fingerprint, "" when there is none or it is older than Lifetime.
func Get(ctx context.Context, chatID int64, fingerprint string) (string, error) {
	tx, err := database(ctx, "read a spam mark")
	if err != nil {
		return "", err
	}
	var verdicts []string
	err = tx.Model(&models.ChatSpamMark{}).
		Where("chat_id = ? AND fingerprint = ? AND created_at > ?", chatID, fingerprint, time.Now().Add(-Lifetime).UTC()).
		Limit(1).Pluck("verdict", &verdicts).Error
	if err != nil {
		return "", xenoerrors.Wrapf(err, "read a spam mark of chat %d", chatID)
	}
	if len(verdicts) == 0 {
		return "", nil
	}
	return verdicts[0], nil
}

// BadFingerprints returns the fingerprints the chat marked as spam that still count, through the
// cache: it is read on every message of every group. The list can be a moment old, so whoever acts
// on a hit reads the mark again with Get.
func BadFingerprints(ctx context.Context, chatID int64) ([]string, error) {
	return cache.GetFromCacheOrLoad(ctx, CacheKey(chatID), cache.DefaultCacheTTL, func(ctx context.Context) ([]string, error) {
		tx, err := database(ctx, "read the spam marks")
		if err != nil {
			return nil, err
		}
		var prints []string
		err = tx.Model(&models.ChatSpamMark{}).
			Where("chat_id = ? AND verdict = ? AND created_at > ?", chatID, VerdictBad, time.Now().Add(-Lifetime).UTC()).
			Pluck("fingerprint", &prints).Error
		if err != nil {
			return nil, xenoerrors.Wrapf(err, "read the spam marks of chat %d", chatID)
		}
		return prints, nil
	})
}

// DeleteOlderThan removes at most limit marks made before cutoff, across all chats, and returns how
// many went.
func DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	tx, err := database(ctx, "delete old spam marks")
	if err != nil {
		return 0, err
	}
	old := tx.Model(&models.ChatSpamMark{}).Select("chat_id, fingerprint").
		Where("created_at < ?", cutoff.UTC()).Limit(max(limit, 0))
	// The age is checked again, so a mark made again between the two reads stays.
	var gone []models.ChatSpamMark
	res := tx.Clauses(clause.Returning{Columns: []clause.Column{{Name: "chat_id"}}}).
		Where("(chat_id, fingerprint) IN (?) AND created_at < ?", old, cutoff.UTC()).Delete(&gone)
	if res.Error != nil {
		return 0, xenoerrors.Wrap(res.Error, "delete the old spam marks")
	}
	dropped := map[int64]bool{}
	for _, mark := range gone {
		if !dropped[mark.ChatID] {
			dropped[mark.ChatID] = true
			cache.DeleteCache(CacheKey(mark.ChatID))
		}
	}
	return res.RowsAffected, nil
}

// Rekey moves a chat's marks to its new ID. A text already marked there keeps that mark. A zero or
// unchanged ID does nothing.
func Rekey(ctx context.Context, oldChatID, newChatID int64) error {
	if oldChatID == 0 || newChatID == 0 || oldChatID == newChatID {
		return nil
	}
	conn, err := database(ctx, "move spam marks")
	if err != nil {
		return err
	}
	defer cache.DeleteCache(CacheKey(oldChatID))
	defer cache.DeleteCache(CacheKey(newChatID))
	err = conn.Transaction(func(tx *gorm.DB) error {
		there := tx.Model(&models.ChatSpamMark{}).Select("fingerprint").Where("chat_id = ?", newChatID)
		if err := tx.Where("chat_id = ? AND fingerprint IN (?)", oldChatID, there).Delete(&models.ChatSpamMark{}).Error; err != nil {
			return err
		}
		return tx.Model(&models.ChatSpamMark{}).Where("chat_id = ?", oldChatID).Update("chat_id", newChatID).Error
	})
	if err != nil {
		return xenoerrors.Wrapf(err, "move the spam marks of chat %d to %d", oldChatID, newChatID)
	}
	return nil
}

// DeleteChatTx deletes a chat's marks inside the caller's transaction. The caller drops CacheKey
// after the commit.
func DeleteChatTx(tx *gorm.DB, chatID int64) error {
	return tx.Where("chat_id = ?", chatID).Delete(&models.ChatSpamMark{}).Error
}
