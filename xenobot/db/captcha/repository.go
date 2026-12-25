package captcha

import (
	"context"
	"errors"
	"fmt"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

var (
	ErrInvalidCaptchaMode   = errors.New("INVALID_CAPTCHA_MODE")
	ErrInvalidTimeout       = errors.New("INVALID_TIMEOUT_RANGE")
	ErrInvalidFailureAction = errors.New("INVALID_FAILURE_ACTION")
	ErrInvalidMaxAttempts   = errors.New("INVALID_MAX_ATTEMPTS")
	ErrNoActiveCaptcha      = errors.New("NO_ACTIVE_CAPTCHA")
	ErrCaptchaDisabled      = errors.New("CAPTCHA_DISABLED")
)

func GetCaptchaSettings(chatID int64) (*models.CaptchaSettings, error) {
	return GetCaptchaSettingsContext(context.Background(), chatID)
}

func GetCaptchaSettingsContext(ctx context.Context, chatID int64) (*models.CaptchaSettings, error) {
	return cache.GetFromCacheOrLoad(ctx, cache.CacheKey("captcha_settings", chatID), cache.CacheTTLCaptchaSettings, func(ctx context.Context) (*models.CaptchaSettings, error) {
		return GetCaptchaSettingsFresh(ctx, chatID)
	})
}

// GetCaptchaSettingsFresh is the same read without the cache. A chat without a row gets the defaults, off.
func GetCaptchaSettingsFresh(ctx context.Context, chatID int64) (*models.CaptchaSettings, error) {
	settings := &models.CaptchaSettings{}
	err := db.GetRecordContext(ctx, settings, map[string]any{"chat_id": chatID})

	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &models.CaptchaSettings{
			ChatID:        chatID,
			Enabled:       false,
			CaptchaMode:   "math",
			Timeout:       2,
			FailureAction: "kick",
			MaxAttempts:   3,
		}, nil
	}

	if err != nil {
		log.Errorf("[Database][GetCaptchaSettings]: %v", err)
		return nil, err
	}

	return settings, nil
}

func SetCaptchaEnabled(chatID int64, enabled bool) error {
	updates := map[string]any{
		"chat_id": chatID,
		"enabled": enabled,
	}

	err := db.DB.Where("chat_id = ?", chatID).Assign(updates).FirstOrCreate(&models.CaptchaSettings{}).Error
	if err != nil {
		log.Errorf("[Database][SetCaptchaEnabled]: %v", err)
		return err
	}

	cache.DeleteCache(cache.CacheKey("captcha_settings", chatID))

	return nil
}

// SetCaptchaMode stores a group's captcha mode: math, text or turnstile (the Turnstile web
// captcha). Any other value returns ErrInvalidCaptchaMode before a write, and a stored value
// is checked again by chk_captcha_mode.
func SetCaptchaMode(chatID int64, mode string) error {
	if mode != "math" && mode != "text" && mode != "turnstile" {
		return ErrInvalidCaptchaMode
	}

	updates := map[string]any{
		"chat_id":      chatID,
		"captcha_mode": mode,
	}

	err := db.DB.Where("chat_id = ?", chatID).Assign(updates).FirstOrCreate(&models.CaptchaSettings{}).Error
	if err != nil {
		log.Errorf("[Database][SetCaptchaMode]: %v", err)
		return err
	}

	cache.DeleteCache(cache.CacheKey("captcha_settings", chatID))

	return nil
}

func SetCaptchaTimeout(chatID int64, timeout int) error {
	if timeout < 1 || timeout > 10 {
		return ErrInvalidTimeout
	}

	updates := map[string]any{
		"chat_id": chatID,
		"timeout": timeout,
	}

	err := db.DB.Where("chat_id = ?", chatID).Assign(updates).FirstOrCreate(&models.CaptchaSettings{}).Error
	if err != nil {
		log.Errorf("[Database][SetCaptchaTimeout]: %v", err)
		return err
	}

	cache.DeleteCache(cache.CacheKey("captcha_settings", chatID))

	return nil
}

func SetCaptchaMaxAttempts(chatID int64, maxAttempts int) error {
	if maxAttempts < 1 || maxAttempts > 10 {
		return ErrInvalidMaxAttempts
	}

	err := db.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "chat_id"}},
		DoUpdates: clause.Assignments(map[string]any{"max_attempts": maxAttempts}),
	}).Create(&models.CaptchaSettings{ChatID: chatID, MaxAttempts: maxAttempts}).Error
	if err != nil {
		log.Errorf("[Database][SetCaptchaMaxAttempts]: %v", err)
		return err
	}

	cache.DeleteCache(cache.CacheKey("captcha_settings", chatID))
	return nil
}

func SetCaptchaFailureAction(chatID int64, action string) error {
	if action != "kick" && action != "ban" && action != "mute" {
		return ErrInvalidFailureAction
	}

	updates := map[string]any{
		"chat_id":        chatID,
		"failure_action": action,
	}

	err := db.DB.Where("chat_id = ?", chatID).Assign(updates).FirstOrCreate(&models.CaptchaSettings{}).Error
	if err != nil {
		log.Errorf("[Database][SetCaptchaFailureAction]: %v", err)
		return err
	}

	cache.DeleteCache(cache.CacheKey("captcha_settings", chatID))

	return nil
}

func CreateCaptchaAttemptPreMessage(userID, chatID int64, answer string, timeout int) (*models.CaptchaAttempts, error) {
	return createCaptchaAttemptPreMessage(userID, chatID, answer, timeout, false)
}

func CreateCaptchaAttemptPreMessageIfEnabled(userID, chatID int64, answer string, timeout int) (*models.CaptchaAttempts, error) {
	return createCaptchaAttemptPreMessage(userID, chatID, answer, timeout, true)
}

func createCaptchaAttemptPreMessage(userID, chatID int64, answer string, timeout int, requireEnabled bool) (*models.CaptchaAttempts, error) {
	attempt := &models.CaptchaAttempts{
		UserID:       userID,
		ChatID:       chatID,
		Answer:       answer,
		Attempts:     0,
		MessageID:    0,
		RefreshCount: 0,
		// PostgreSQL keeps timestamps to the microsecond. The in-memory attempt carries the same
		// value the row will hold, so a timer comparing the two never reads a rounding as a change.
		ExpiresAt: time.Now().UTC().Add(time.Duration(timeout) * time.Minute).Truncate(time.Microsecond),
	}

	err := db.DB.Transaction(func(tx *gorm.DB) error {
		if tx.Name() == "postgres" {
			lockKey := fmt.Sprintf("%d:%d", chatID, userID)
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", lockKey).Error; err != nil {
				return err
			}
		}
		if requireEnabled {
			var settings models.CaptchaSettings
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("chat_id = ?", chatID).
				First(&settings).Error
			if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && !settings.Enabled) {
				return ErrCaptchaDisabled
			}
			if err != nil {
				return err
			}
		}

		var previous models.CaptchaAttempts
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ? AND chat_id = ?", userID, chatID).
			Order("id DESC").
			First(&previous).Error
		if err == nil {
			attempt.PreviousMessageID = previous.MessageID
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// Remove dependent messages explicitly as well as relying on the
		// production foreign-key cascade; SQLite test schemas may not enforce it.
		if err := tx.Where("user_id = ? AND chat_id = ?", userID, chatID).
			Delete(&models.StoredMessages{}).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ? AND chat_id = ?", userID, chatID).Delete(&models.CaptchaAttempts{}).Error; err != nil {
			return err
		}

		if err := tx.Create(attempt).Error; err != nil {
			return err
		}
		return nil
	})

	if err != nil {
		log.Errorf("[Database][CreateCaptchaAttemptPreMessage]: %v", err)
		return nil, err
	}
	// Invalidate only after commit: inside the transaction a concurrent reader
	// could reload "no pending attempt" before the insert is visible and cache it.
	cache.DeleteCache(captchaPendingCacheKey(chatID))
	return attempt, nil
}

const captchaPendingCacheTTL = 2 * time.Minute

func captchaPendingCacheKey(chatID int64) string {
	return cache.CacheKey("captcha_pending", chatID)
}

// HasPendingCaptchaAttemptsContext reports whether the chat has any unexpired
// captcha attempt. A stale true is harmless (callers fall through to the
// per-user query); a false is invalidated by every attempt creation.
func HasPendingCaptchaAttemptsContext(ctx context.Context, chatID int64) (bool, error) {
	return cache.GetFromCacheOrLoad(ctx, captchaPendingCacheKey(chatID), captchaPendingCacheTTL, func(ctx context.Context) (bool, error) {
		var ids []uint
		err := db.DB.WithContext(ctx).Model(&models.CaptchaAttempts{}).
			Where("chat_id = ? AND expires_at > ?", chatID, time.Now()).
			Limit(1).Pluck("id", &ids).Error
		if err != nil {
			log.Errorf("[Database][HasPendingCaptchaAttempts]: %v", err)
			return false, err
		}
		return len(ids) > 0, nil
	})
}

func UpdateCaptchaAttemptMessageID(attemptID uint, messageID int64) error {
	result := db.DB.Model(&models.CaptchaAttempts{}).Where("id = ?", attemptID).Update("message_id", messageID)
	if result.Error != nil {
		log.Errorf("[Database][UpdateCaptchaAttemptMessageID]: %v", result.Error)
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNoActiveCaptcha
	}
	return nil
}

// MoveCaptchaChallenge points an attempt at the message that now shows its question. False means that
// the attempt ended or moved on meanwhile.
func MoveCaptchaChallenge(attemptID uint, expectedMessageID int64, expectedRefreshCount int, newMessageID int64) (bool, error) {
	result := db.DB.Model(&models.CaptchaAttempts{}).
		Where("id = ? AND message_id = ? AND refresh_count = ?", attemptID, expectedMessageID, expectedRefreshCount).
		Update("message_id", newMessageID)
	if result.Error != nil {
		log.Errorf("[Database][MoveCaptchaChallenge]: %v", result.Error)
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

// SetCaptchaAttemptDelivered stores the message and the new end of an attempt whose challenge was
// posted late. False means that the attempt ended meanwhile or already has a challenge.
func SetCaptchaAttemptDelivered(attemptID uint, messageID int64, expiresAt time.Time) (bool, error) {
	result := db.DB.Model(&models.CaptchaAttempts{}).
		Where("id = ? AND message_id = 0 AND expires_at > ?", attemptID, time.Now()).
		Updates(map[string]any{"message_id": messageID, "expires_at": expiresAt})
	if result.Error != nil {
		log.Errorf("[Database][SetCaptchaAttemptDelivered]: %v", result.Error)
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

func GetCaptchaAttempt(userID, chatID int64) (*models.CaptchaAttempts, error) {
	attempt := &models.CaptchaAttempts{}
	err := db.DB.Where("user_id = ? AND chat_id = ? AND expires_at > ?",
		userID, chatID, time.Now()).First(attempt).Error

	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}

	if err != nil {
		log.Errorf("[Database][GetCaptchaAttempt]: %v", err)
		return nil, err
	}

	return attempt, nil
}

func GetCaptchaAttemptIncludingExpired(userID, chatID int64) (*models.CaptchaAttempts, error) {
	attempt := &models.CaptchaAttempts{}
	err := db.DB.Where("user_id = ? AND chat_id = ?", userID, chatID).
		Order("id DESC").
		First(attempt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		log.Errorf("[Database][GetCaptchaAttemptIncludingExpired]: %v", err)
		return nil, err
	}
	return attempt, nil
}

func GetCaptchaAttemptByID(attemptID uint) (*models.CaptchaAttempts, error) {
	attempt := &models.CaptchaAttempts{}
	err := db.DB.First(attempt, attemptID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		log.Errorf("[Database][GetCaptchaAttemptByID]: %v", err)
		return nil, err
	}
	return attempt, nil
}

// IncrementCaptchaAttempts counts a wrong answer and, in the same statement, replaces the answer and
// raises the refresh count, so no other button of the old question counts or passes any more.
func IncrementCaptchaAttempts(
	attemptID uint,
	userID, chatID int64,
	expectedAnswer string,
	expectedMessageID int64,
	expectedRefreshCount int,
	newAnswer string,
) (*models.CaptchaAttempts, error) {
	result := db.DB.Model(&models.CaptchaAttempts{}).
		Where(
			"id = ? AND user_id = ? AND chat_id = ? AND answer = ? AND message_id = ? AND refresh_count = ? AND expires_at > ?",
			attemptID,
			userID,
			chatID,
			expectedAnswer,
			expectedMessageID,
			expectedRefreshCount,
			time.Now(),
		).
		Updates(map[string]any{
			"attempts":      gorm.Expr("attempts + 1"),
			"answer":        newAnswer,
			"refresh_count": gorm.Expr("COALESCE(refresh_count, 0) + 1"),
		})
	if result.Error != nil {
		log.Errorf("[Database][IncrementCaptchaAttempts]: %v", result.Error)
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrNoActiveCaptcha
	}

	attempt := &models.CaptchaAttempts{}
	if err := db.DB.First(attempt, attemptID).Error; err != nil {
		log.Errorf("[Database][IncrementCaptchaAttempts:Reload]: %v", err)
		return nil, err
	}
	return attempt, nil
}

func DeleteCaptchaAttempt(userID, chatID int64) error {
	return db.DB.Transaction(func(tx *gorm.DB) error {
		var ids []uint
		if err := tx.Model(&models.CaptchaAttempts{}).
			Where("user_id = ? AND chat_id = ?", userID, chatID).
			Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if err := tx.Where("id IN ?", ids).Delete(&models.CaptchaAttempts{}).Error; err != nil {
			return err
		}
		return tx.Where("attempt_id IN ?", ids).Delete(&models.StoredMessages{}).Error
	})
}

func DeleteCaptchaAttemptByIDAtomic(attemptID uint, userID, chatID int64) (bool, error) {
	deleted, err := deleteCaptchaAttemptAtomic(
		attemptID,
		false,
		0,
		0,
		"id = ? AND user_id = ? AND chat_id = ?",
		attemptID,
		userID,
		chatID,
	)
	if err != nil {
		log.Errorf("[Database][DeleteCaptchaAttemptByIDAtomic]: %v", err)
	}
	return deleted, err
}

func CompleteCaptchaAttemptAtomic(
	attemptID uint,
	userID, chatID int64,
	answer string,
	expectedMessageID int64,
	expectedRefreshCount int,
) (bool, error) {
	deleted, err := deleteCaptchaAttemptAtomic(
		attemptID,
		true,
		userID,
		chatID,
		"id = ? AND user_id = ? AND chat_id = ? AND answer = ? AND message_id = ? AND refresh_count = ? AND expires_at > ?",
		attemptID,
		userID,
		chatID,
		answer,
		expectedMessageID,
		expectedRefreshCount,
		time.Now(),
	)
	if err != nil {
		log.Errorf("[Database][CompleteCaptchaAttemptAtomic]: %v", err)
	}
	return deleted, err
}

func ReleaseCaptchaAttemptAtomic(attemptID uint, userID, chatID int64) (bool, error) {
	deleted, err := deleteCaptchaAttemptAtomic(
		attemptID,
		true,
		userID,
		chatID,
		"id = ? AND user_id = ? AND chat_id = ?",
		attemptID,
		userID,
		chatID,
	)
	if err != nil {
		log.Errorf("[Database][ReleaseCaptchaAttemptAtomic]: %v", err)
	}
	return deleted, err
}

func deleteCaptchaAttemptAtomic(
	attemptID uint,
	scheduleUnmute bool,
	userID, chatID int64,
	where string,
	args ...any,
) (bool, error) {
	var deleted bool
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		var gone []models.CaptchaAttempts
		result := tx.Clauses(clause.Returning{Columns: []clause.Column{{Name: "created_at"}}}).Where(where, args...).Delete(&gone)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		deleted = true
		if err := tx.Where("attempt_id = ?", attemptID).Delete(&models.StoredMessages{}).Error; err != nil {
			return err
		}
		if scheduleUnmute {
			if len(gone) == 0 {
				return errors.New("the deleted captcha attempt was not returned")
			}
			return createMutedUser(tx, userID, chatID, time.Now().UTC(), ChallengeMuteUntil(gone[0].CreatedAt))
		}
		return nil
	})
	if err != nil {
		deleted = false
	}
	return deleted, err
}

func DeleteAllCaptchaAttempts(chatID int64) error {
	return db.DB.Transaction(func(tx *gorm.DB) error {
		var ids []uint
		if err := tx.Model(&models.CaptchaAttempts{}).Where("chat_id = ?", chatID).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if err := tx.Where("id IN ?", ids).Delete(&models.CaptchaAttempts{}).Error; err != nil {
			return err
		}
		return tx.Where("attempt_id IN ?", ids).Delete(&models.StoredMessages{}).Error
	})
}

func UpdateCaptchaAttemptOnRefreshByID(
	attemptID uint,
	expectedAnswer string,
	expectedMessageID int64,
	expectedRefreshCount int,
	newAnswer string,
	newMessageID int64,
) (*models.CaptchaAttempts, error) {
	updates := map[string]any{
		"answer":        newAnswer,
		"message_id":    newMessageID,
		"refresh_count": gorm.Expr("COALESCE(refresh_count, 0) + 1"),
	}
	result := db.DB.Model(&models.CaptchaAttempts{}).
		Where(
			"id = ? AND answer = ? AND message_id = ? AND refresh_count = ? AND expires_at > ?",
			attemptID,
			expectedAnswer,
			expectedMessageID,
			expectedRefreshCount,
			time.Now(),
		).
		Updates(updates)
	if result.Error != nil {
		log.Errorf("[Database][UpdateCaptchaAttemptOnRefreshByID:Update]: %v", result.Error)
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, nil
	}

	attempt := &models.CaptchaAttempts{}
	err := db.DB.First(attempt, attemptID).Error
	if err != nil {
		log.Errorf("[Database][UpdateCaptchaAttemptOnRefreshByID:Reload]: %v", err)
		return nil, err
	}
	return attempt, nil
}

func StoreMessageForCaptcha(userID, chatID int64, attemptID uint, messageType int, content, fileID, caption string) error {
	storedMsg := &models.StoredMessages{
		UserID:      userID,
		ChatID:      chatID,
		AttemptID:   attemptID,
		MessageType: messageType,
		Content:     content,
		FileID:      fileID,
		Caption:     caption,
	}

	err := db.DB.Create(storedMsg).Error
	if err != nil {
		log.Errorf("[Database][StoreMessageForCaptcha]: %v", err)
		return err
	}

	return nil
}

func GetStoredMessagesForAttempt(attemptID uint) ([]*models.StoredMessages, error) {
	var messages []*models.StoredMessages
	err := db.DB.Where("attempt_id = ?", attemptID).Order("created_at ASC").Find(&messages).Error
	if err != nil {
		log.Errorf("[Database][GetStoredMessagesForAttempt]: %v", err)
		return nil, err
	}
	return messages, nil
}

func GetStoredMessagesForUser(userID, chatID int64) ([]*models.StoredMessages, error) {
	var messages []*models.StoredMessages
	err := db.DB.Where("user_id = ? AND chat_id = ?", userID, chatID).Order("created_at ASC").Find(&messages).Error
	if err != nil {
		log.Errorf("[Database][GetStoredMessagesForUser]: %v", err)
		return nil, err
	}
	return messages, nil
}

func DeleteStoredMessagesForAttempt(attemptID uint) error {
	result := db.DB.Where("attempt_id = ?", attemptID).Delete(&models.StoredMessages{})
	if result.Error != nil {
		log.Errorf("[Database][DeleteStoredMessagesForAttempt]: %v", result.Error)
		return result.Error
	}

	if result.RowsAffected > 0 {
		log.Debugf("[Database][DeleteStoredMessagesForAttempt]: Deleted %d stored messages for attempt %d", result.RowsAffected, attemptID)
	}

	return nil
}

func DeleteStoredMessagesForUser(userID, chatID int64) error {
	result := db.DB.Where("user_id = ? AND chat_id = ?", userID, chatID).Delete(&models.StoredMessages{})
	if result.Error != nil {
		log.Errorf("[Database][DeleteStoredMessagesForUser]: %v", result.Error)
		return result.Error
	}

	if result.RowsAffected > 0 {
		log.Debugf("[Database][DeleteStoredMessagesForUser]: Deleted %d stored messages for user %d in chat %d", result.RowsAffected, userID, chatID)
	}

	return nil
}

func CountStoredMessagesForAttempt(attemptID uint) (int64, error) {
	var count int64
	err := db.DB.Model(&models.StoredMessages{}).Where("attempt_id = ?", attemptID).Count(&count).Error
	if err != nil {
		log.Errorf("[Database][CountStoredMessagesForAttempt]: %v", err)
		return 0, err
	}
	return count, nil
}

func GetExpiredCaptchaAttempts() ([]*models.CaptchaAttempts, error) {
	var attempts []*models.CaptchaAttempts
	err := db.DB.Where("expires_at < ?", time.Now()).Find(&attempts).Error
	if err != nil {
		log.Errorf("[Database][GetExpiredCaptchaAttempts]: %v", err)
		return nil, err
	}
	return attempts, nil
}

func GetAllPendingCaptchaAttempts() ([]*models.CaptchaAttempts, error) {
	var attempts []*models.CaptchaAttempts
	err := db.DB.Find(&attempts).Error
	if err != nil {
		log.Errorf("[Database][GetAllPendingCaptchaAttempts]: %v", err)
		return nil, err
	}
	return attempts, nil
}

func GetCaptchaAttemptsForChat(chatID int64) ([]*models.CaptchaAttempts, error) {
	var attempts []*models.CaptchaAttempts
	if err := db.DB.Where("chat_id = ?", chatID).Find(&attempts).Error; err != nil {
		log.Errorf("[Database][GetCaptchaAttemptsForChat]: %v", err)
		return nil, err
	}
	return attempts, nil
}

func DeleteCaptchaAttemptsByIDs(ids []uint) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var deleted int64
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		result := tx.Where("id IN ?", ids).Delete(&models.CaptchaAttempts{})
		if result.Error != nil {
			return result.Error
		}
		deleted = result.RowsAffected
		return tx.Where("attempt_id IN ?", ids).Delete(&models.StoredMessages{}).Error
	})
	if err != nil {
		log.Errorf("[Database][DeleteCaptchaAttemptsByIDs]: %v", err)
		return 0, err
	}
	return deleted, nil
}

// challengeMuteSpan is far past any captcha and inside Telegram's 366 days, over which a mute has no
// end date.
const challengeMuteSpan = 300 * 24 * time.Hour

// ChallengeMuteUntil is the until_date of the challenge mute of an attempt created at createdAt: the
// marker that tells it from a mute anyone else places meanwhile, which has another end date or none.
func ChallengeMuteUntil(createdAt time.Time) int64 {
	return createdAt.Add(challengeMuteSpan).Unix()
}

// ChallengeMuteCreatedAt is when the attempt behind a scheduled unmute was created. ok is false for a
// row that is not about a challenge mute: a failure mute ends within days of its unmute.
func ChallengeMuteCreatedAt(row *models.CaptchaMutedUsers) (createdAt time.Time, ok bool) {
	until := time.Unix(row.MuteUntil, 0)
	if row.MuteUntil == 0 || until.Sub(row.UnmuteAt) < challengeMuteSpan/2 {
		return time.Time{}, false
	}
	return until.Add(-challengeMuteSpan), true
}

// CreateMutedUser schedules the unmute of a captcha mute that has no end date marker. A row already
// there is overwritten, its marker cleared.
func CreateMutedUser(userID, chatID int64, unmuteAt time.Time) error {
	return createMutedUser(db.DB, userID, chatID, unmuteAt, 0)
}

// CreateMutedUserWithMarker schedules the unmute of a captcha mute (challenge or failure) sent with
// until_date = muteUntil, the marker the unmute paths match before they lift it.
func CreateMutedUserWithMarker(userID, chatID int64, unmuteAt time.Time, muteUntil int64) error {
	return createMutedUser(db.DB, userID, chatID, unmuteAt, muteUntil)
}

func createMutedUser(database *gorm.DB, userID, chatID int64, unmuteAt time.Time, muteUntil int64) error {
	mutedUser := &models.CaptchaMutedUsers{
		UserID:    userID,
		ChatID:    chatID,
		UnmuteAt:  unmuteAt,
		MuteUntil: muteUntil,
	}
	return database.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "chat_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"unmute_at", "mute_until"}),
	}).Create(mutedUser).Error
}

func GetUsersToUnmute() ([]*models.CaptchaMutedUsers, error) {
	var users []*models.CaptchaMutedUsers
	err := db.DB.Where("unmute_at < ?", time.Now()).Find(&users).Error
	return users, err
}

func GetMutedUsersForChat(chatID int64) ([]*models.CaptchaMutedUsers, error) {
	var users []*models.CaptchaMutedUsers
	err := db.DB.Where("chat_id = ?", chatID).Find(&users).Error
	return users, err
}

func GetMutedUser(userID, chatID int64) (*models.CaptchaMutedUsers, error) {
	var user models.CaptchaMutedUsers
	err := db.DB.Where("user_id = ? AND chat_id = ?", userID, chatID).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &user, err
}

func DeleteMutedUserIfUnchanged(id uint, unmuteAt time.Time) (bool, error) {
	result := db.DB.Where("id = ? AND unmute_at = ?", id, unmuteAt).Delete(&models.CaptchaMutedUsers{})
	return result.RowsAffected == 1, result.Error
}

func DeleteMutedUser(userID, chatID int64) error {
	return db.DB.Where("user_id = ? AND chat_id = ?", userID, chatID).Delete(&models.CaptchaMutedUsers{}).Error
}

func DeleteMutedUsersByIDs(ids []uint) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	result := db.DB.Delete(&models.CaptchaMutedUsers{}, ids)
	return result.RowsAffected, result.Error
}

func LoadCaptchaStats() (enabledChats, pendingAttempts, mutedUsers int64) {
	enabledChats = db.CountRows(&models.CaptchaSettings{}, "enabled = ?", true)
	pendingAttempts = db.CountRows(&models.CaptchaAttempts{}, "expires_at > ?", time.Now())
	mutedUsers = db.CountRows(&models.CaptchaMutedUsers{}, "unmute_at > ?", time.Now())
	return
}
