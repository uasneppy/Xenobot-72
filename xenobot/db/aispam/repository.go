package aispam

import (
	"context"
	"errors"
	"fmt"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// Mode is what the AI spam filter does in a chat.
type Mode int

const (
	// ModeOff judges nothing.
	ModeOff Mode = iota
	// ModePractice judges and deletes nothing.
	ModePractice
	// ModeOn judges and deletes.
	ModeOn
)

// effectiveEnabled is whether the filter may act: practice wins over a stored enabled flag, which an
// older replica can set beside it.
func effectiveEnabled(s *models.AISpamSettings) bool { return s.Enabled && !s.Practice }

// IsAISpamEnabled reports whether the AI spam filter is on for the chat.
// A missing row means disabled.
func IsAISpamEnabled(chatID int64) bool {
	return IsAISpamEnabledContext(context.Background(), chatID)
}

func IsAISpamEnabledContext(ctx context.Context, chatID int64) bool {
	settings, err := getAISpamSettingsCachedContext(ctx, chatID)
	if err != nil {
		log.Errorf("[Database] IsAISpamEnabled: %v - %d", err, chatID)
		return false
	}
	return effectiveEnabled(settings)
}

// LoadEnabledContext reads whether the AI spam filter is on for the chat through the same cached
// getter, and the same ai_spam_settings:<chat> key, as IsAISpamEnabledContext, but returns the
// read error instead of hiding it as off. A chat with no row reads as off and no row is created.
func LoadEnabledContext(ctx context.Context, chatID int64) (bool, error) {
	settings, err := getAISpamSettingsCachedContext(ctx, chatID)
	if err != nil {
		return false, err
	}
	return effectiveEnabled(settings), nil
}

// SetAISpamEnabled turns the filter on or off for the chat; either ends practice.
func SetAISpamEnabled(chatID int64, enabled bool) error {
	mode := ModeOff
	if enabled {
		mode = ModeOn
	}
	return SetMode(context.Background(), chatID, mode)
}

// SetMode stores the chat's mode: practice as enabled=false and practice=true.
func SetMode(ctx context.Context, chatID int64, mode Mode) error {
	if mode < ModeOff || mode > ModeOn {
		return fmt.Errorf("aispam: unknown mode %d", mode)
	}
	return upsert(ctx, models.AISpamSettings{ChatID: chatID, Enabled: mode == ModeOn, Practice: mode == ModePractice},
		"enabled", "practice")
}

// SetImprove turns the longer keeping of marked texts on or off.
func SetImprove(ctx context.Context, chatID int64, on bool) error {
	return upsert(ctx, models.AISpamSettings{ChatID: chatID, Improve: on}, "improve")
}

// SetLearnCorrections turns the sending of the admins' earlier decisions on or off.
func SetLearnCorrections(ctx context.Context, chatID int64, on bool) error {
	return upsert(ctx, models.AISpamSettings{ChatID: chatID, LearnCorrections: on}, "learn_corrections")
}

// upsert writes only the named columns of the chat's row and drops the cached settings.
func upsert(ctx context.Context, row models.AISpamSettings, columns ...string) error {
	err := db.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "chat_id"}},
		DoUpdates: clause.AssignmentColumns(append(columns, "updated_at")),
	}).Create(&row).Error
	if err != nil {
		log.Errorf("[Database] AI spam settings %v: %v - %d", columns, err, row.ChatID)
		return err
	}
	cache.DeleteCache(cache.CacheKey("ai_spam_settings", row.ChatID))
	return nil
}

// Settings are the switches of a chat's AI spam row. Enabled is true only in ModeOn.
type Settings struct {
	Enabled, DeleteImages, VoiceChecks, Practice, Improve, LearnCorrections, AbuseAlerts bool
}

// Mode is the chat's mode; practice wins.
func (s Settings) Mode() Mode {
	switch {
	case s.Practice:
		return ModePractice
	case s.Enabled:
		return ModeOn
	default:
		return ModeOff
	}
}

// LoadSettings reads the switches through the same cached getter and ai_spam_settings:<chat> key as
// IsAISpamEnabled. A chat with no row, or a cached value of an earlier build without the newer
// fields, reads them off.
func LoadSettings(ctx context.Context, chatID int64) (Settings, error) {
	settings, err := getAISpamSettingsCachedContext(ctx, chatID)
	if err != nil {
		return Settings{}, err
	}
	return switchesOf(settings), nil
}

// LoadSettingsFresh reads the switches from the database, for a write that must not rest on a
// cached value. A chat with no row reads them off.
func LoadSettingsFresh(ctx context.Context, chatID int64) (Settings, error) {
	settings := &models.AISpamSettings{}
	err := db.GetRecordContext(ctx, settings, models.AISpamSettings{ChatID: chatID})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	return switchesOf(settings), nil
}

func switchesOf(settings *models.AISpamSettings) Settings {
	return Settings{
		Enabled: effectiveEnabled(settings), DeleteImages: settings.DeleteImages, VoiceChecks: settings.VoiceChecks,
		Practice: settings.Practice, Improve: settings.Improve, LearnCorrections: settings.LearnCorrections,
		AbuseAlerts: settings.AbuseAlerts,
	}
}

// SetDeleteImages turns the deletion of new members' spam pictures on or off, leaving the filter's
// own switch as it is.
func SetDeleteImages(ctx context.Context, chatID int64, on bool) error {
	return upsert(ctx, models.AISpamSettings{ChatID: chatID, DeleteImages: on}, "delete_images")
}

// SetAbuseAlerts turns the abuse alerts on or off, leaving the filter's other switches as they are.
func SetAbuseAlerts(ctx context.Context, chatID int64, on bool) error {
	return upsert(ctx, models.AISpamSettings{ChatID: chatID, AbuseAlerts: on}, "abuse_alerts")
}

// SetVoiceChecks turns the checking of new members' voice messages on or off, leaving the filter's own
// switch as it is.
func SetVoiceChecks(ctx context.Context, chatID int64, on bool) error {
	return upsert(ctx, models.AISpamSettings{ChatID: chatID, VoiceChecks: on}, "voice_checks")
}

func getAISpamSettingsCachedContext(ctx context.Context, chatID int64) (*models.AISpamSettings, error) {
	return cache.GetFromCacheOrLoad(ctx, cache.CacheKey("ai_spam_settings", chatID), cache.CacheTTLAISpam,
		func(ctx context.Context) (*models.AISpamSettings, error) {
			settings := &models.AISpamSettings{}
			err := db.GetRecordContext(ctx, settings, models.AISpamSettings{ChatID: chatID})
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return &models.AISpamSettings{ChatID: chatID}, nil
			}
			if err != nil {
				return nil, err
			}
			return settings, nil
		})
}

func LoadAISpamStats() (enabledChats int64) {
	return db.CountRows(&models.AISpamSettings{}, "enabled = ? AND practice = ?", true, false)
}
