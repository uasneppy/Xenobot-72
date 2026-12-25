package logchannels

import (
	"context"
	"errors"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

const (
	cachePrefix       = "log_channel"
	logChannelMissTTL = time.Minute
)

// Categories are the log channel category names /log, /nolog and the settings page accept.
// One more column, cat_other (and its JSON key), stays in the table and the model only for old rows
// and backup exports: nothing ever posted to it, so it is not an accepted name.
const (
	CategorySettings  = "settings"
	CategoryAdmin     = "admin"
	CategoryUser      = "user"
	CategoryAutomated = "automated"
	CategoryReports   = "reports"
	CategoryChat      = "chat"
	CategoryNames     = "names"
	CategoryMessages  = "messages"
)

// AllCategories lists the accepted categories in the order the page and the help show them.
var AllCategories = []string{
	CategorySettings,
	CategoryAdmin,
	CategoryUser,
	CategoryAutomated,
	CategoryReports,
	CategoryChat,
	CategoryNames,
	CategoryMessages,
}

// TurnedOff is told after a write that may have stopped the log from taking names or message texts, so
// that what was stored for them can be deleted. It is set once, at init.
var TurnedOff = func(chatID int64) {}

func invalidate(chatID int64) {
	cache.DeleteCache(cache.CacheKey(cachePrefix, chatID))
}

func Get(chatID int64) *models.LogChannel {
	return GetContext(context.Background(), chatID)
}

func GetContext(ctx context.Context, chatID int64) *models.LogChannel {
	result, err := loadRow(ctx, chatID)
	if err != nil {
		log.Errorf("[LogChannels] Get: %v", err)
		return nil
	}
	if result.LogChannelID == 0 {
		return nil
	}
	return &result
}

// LoadContext returns a chat's log channel row through the same cached log_channel:<chat> read
// the commands make (GetContext), but tells a chat with no linked channel from a failed read: a
// chat with no row is (nil, nil) and any other read error is returned. It creates no database
// row. It is for the settings menu's Log channel page, which must refuse "no log channel" and
// show the cannot-open edit for "could not read" instead of guessing.
func LoadContext(ctx context.Context, chatID int64) (*models.LogChannel, error) {
	result, err := loadRow(ctx, chatID)
	if err != nil {
		return nil, err
	}
	if result.LogChannelID == 0 {
		return nil, nil
	}
	return &result, nil
}

// loadRow is the cached read both GetContext and LoadContext make, under one key, TTL and loader.
// A chat with no row is cached too, as a row with LogChannelID 0, because the log's watchers ask on
// every message; every write drops the key, so a link made afterwards is seen at once. Such a miss is
// kept for logChannelMissTTL only: on two replicas an old answer can be stored after /setlog's drop.
func loadRow(ctx context.Context, chatID int64) (models.LogChannel, error) {
	ttl := func(row models.LogChannel) time.Duration {
		if row.LogChannelID == 0 {
			return logChannelMissTTL
		}
		return cache.CacheTTLLogChannel
	}
	return cache.GetFromCacheOrLoadFor(ctx, cache.CacheKey(cachePrefix, chatID), ttl, func(ctx context.Context) (models.LogChannel, error) {
		var row models.LogChannel
		err := db.GetRecordContext(ctx, &row, models.LogChannel{ChatID: chatID})
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return models.LogChannel{ChatID: chatID}, nil
		}
		if err != nil {
			return models.LogChannel{}, err
		}
		return row, nil
	})
}

// Set links the chat to a log channel. A chat that had another channel keeps its categories except
// messages, which is off by default because it posts members' texts: the new channel has other
// readers, so it is switched on again there or not at all.
func Set(chatID int64, chatName string, logChannelID int64) error {
	if err := chats.EnsureChatInDb(chatID, chatName); err != nil {
		return err
	}
	row := models.LogChannel{
		ChatID:       chatID,
		LogChannelID: logChannelID,
		CatSettings:  true,
		CatAdmin:     true,
		CatUser:      true,
		CatAutomated: true,
		CatReports:   true,
		CatOther:     true,
		CatChat:      true,
		CatNames:     true,
		CatMessages:  false,
	}
	err := db.DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "chat_id"}},
		DoUpdates: append(clause.AssignmentColumns([]string{
			"log_channel_id", "updated_at",
		}), clause.Assignment{
			Column: clause.Column{Name: "cat_messages"},
			Value: gorm.Expr(
				"CASE WHEN log_channels.log_channel_id = excluded.log_channel_id THEN log_channels.cat_messages ELSE ? END", false),
		}),
	}).Create(&row).Error
	if err != nil {
		log.Errorf("[LogChannels] Set: %v", err)
		return err
	}
	invalidate(chatID)
	TurnedOff(chatID)
	return nil
}

func Unset(chatID int64) error {
	result := db.DB.Where("chat_id = ?", chatID).Delete(&models.LogChannel{})
	if result.Error != nil {
		log.Errorf("[LogChannels] Unset: %v", result.Error)
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	invalidate(chatID)
	TurnedOff(chatID)
	return nil
}

type categoryMeta struct {
	column string
	get    func(*models.LogChannel) bool
}

var logCategories = map[string]categoryMeta{
	CategorySettings:  {column: "cat_settings", get: func(s *models.LogChannel) bool { return s.CatSettings }},
	CategoryAdmin:     {column: "cat_admin", get: func(s *models.LogChannel) bool { return s.CatAdmin }},
	CategoryUser:      {column: "cat_user", get: func(s *models.LogChannel) bool { return s.CatUser }},
	CategoryAutomated: {column: "cat_automated", get: func(s *models.LogChannel) bool { return s.CatAutomated }},
	CategoryReports:   {column: "cat_reports", get: func(s *models.LogChannel) bool { return s.CatReports }},
	CategoryChat:      {column: "cat_chat", get: func(s *models.LogChannel) bool { return s.CatChat }},
	CategoryNames:     {column: "cat_names", get: func(s *models.LogChannel) bool { return s.CatNames }},
	CategoryMessages:  {column: "cat_messages", get: func(s *models.LogChannel) bool { return s.CatMessages }},
}

func categoryName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func IsValidCategory(name string) bool {
	_, ok := logCategories[categoryName(name)]
	return ok
}

func categoryColumn(name string) string {
	meta, ok := logCategories[categoryName(name)]
	if !ok {
		return ""
	}
	return meta.column
}

func SetCategory(chatID int64, name string, enabled bool) error {
	col := categoryColumn(name)
	if col == "" {
		return errors.New("unknown log category")
	}
	if Get(chatID) == nil {
		return gorm.ErrRecordNotFound
	}
	err := db.UpdateRecordWithZeroValues(
		&models.LogChannel{},
		models.LogChannel{ChatID: chatID},
		map[string]any{col: enabled},
	)
	if err != nil {
		log.Errorf("[LogChannels] SetCategory: %v", err)
		return err
	}
	invalidate(chatID)
	if !enabled && (col == "cat_names" || col == "cat_messages") {
		TurnedOff(chatID)
	}
	return nil
}

func CategoryEnabled(settings *models.LogChannel, name string) bool {
	if settings == nil {
		return false
	}
	meta, ok := logCategories[categoryName(name)]
	if !ok {
		return false
	}
	return meta.get(settings)
}

func LoadLogChannelStats() (linkedChats int64) {
	return db.CountRows(&models.LogChannel{}, "")
}
