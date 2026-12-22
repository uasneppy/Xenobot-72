package reports

import (
	"context"
	"errors"
	"slices"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
)

func GetChatReportSettings(chatID int64) (reportsrc *models.ReportChatSettings) {
	reportsrc = &models.ReportChatSettings{}
	err := db.GetRecord(reportsrc, models.ReportChatSettings{ChatId: chatID})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if err := chats.EnsureChatInDb(chatID, ""); err != nil {
			log.Errorf("[Database] GetChatReportSettings: Failed to ensure chat exists for %d: %v", chatID, err)
			return &models.ReportChatSettings{ChatId: chatID, Enabled: true, Status: true}
		}

		reportsrc = &models.ReportChatSettings{ChatId: chatID, Enabled: true, Status: true}
		err := db.CreateRecord(reportsrc)
		if err != nil {
			log.Error(err)
		}
	} else if err != nil {
		reportsrc = &models.ReportChatSettings{ChatId: chatID, Enabled: true, Status: true}
		log.Error(err)
	}
	return
}

// LoadChatStatusContext reads whether reports are on for a chat with one plain SELECT. Unlike
// GetChatReportSettings it creates no chats or report row and returns the read error instead of
// hiding it; a chat with no row reads as on, the model default. The table is uncached.
func LoadChatStatusContext(ctx context.Context, chatID int64) (bool, error) {
	var settings models.ReportChatSettings
	err := db.DB.WithContext(ctx).Select("status").Where("chat_id = ?", chatID).Take(&settings).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return settings.Status, nil
}

func SetChatReportStatus(chatID int64, pref bool) error {
	GetChatReportSettings(chatID)
	err := db.UpdateRecordWithZeroValues(&models.ReportChatSettings{}, models.ReportChatSettings{ChatId: chatID}, map[string]any{
		"enabled": pref,
		"status":  pref,
	})
	if err != nil {
		log.Errorf("[Database] SetChatReportStatus: %v", err)
	}
	return err
}

// The bounds of the ping threshold; DefaultPingAfter mentions the admins at the first report.
const (
	DefaultPingAfter = 1
	MaxPingAfter     = 5
)

// ErrPingAfter is returned for a threshold outside 1 to 5; nothing is written.
var ErrPingAfter = errors.New("reports: ping threshold out of range")

// PingAfter reads how many different people must report a message before the admins are mentioned,
// with one plain SELECT that creates no row. A chat with no row reads DefaultPingAfter.
func PingAfter(ctx context.Context, chatID int64) (int, error) {
	var settings models.ReportChatSettings
	err := db.DB.WithContext(ctx).Select("ping_after").Where("chat_id = ?", chatID).Take(&settings).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DefaultPingAfter, nil
	}
	if err != nil {
		return 0, err
	}
	return settings.PingAfter, nil
}

// SetPingAfter writes the threshold with one column-targeted upsert; a new row has reports on.
func SetPingAfter(ctx context.Context, chatID int64, n int) error {
	if n < DefaultPingAfter || n > MaxPingAfter {
		return ErrPingAfter
	}
	if err := chats.EnsureChatInDb(chatID, ""); err != nil {
		return err
	}
	return db.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "chat_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"ping_after", "updated_at"}),
	}).Create(&models.ReportChatSettings{ChatId: chatID, Enabled: true, Status: true, PingAfter: n}).Error
}

func BlockReportUser(chatId, userId int64) error {
	err := updateReportBlockList(chatId, userId, true)
	if err != nil {
		log.Errorf("[Database] BlockReportUser: %v", err)
	}
	return err
}

func UnblockReportUser(chatId, userId int64) error {
	err := updateReportBlockList(chatId, userId, false)
	if err != nil {
		log.Errorf("[Database] UnblockReportUser: %v", err)
	}
	return err
}

func updateReportBlockList(chatId, userId int64, block bool) error {
	GetChatReportSettings(chatId)

	return db.DB.Transaction(func(tx *gorm.DB) error {
		var chat models.Chat
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id").
			Where("chat_id = ?", chatId).
			Take(&chat).Error; err != nil {
			return err
		}

		var settings models.ReportChatSettings
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("chat_id = ?", chatId).
			Take(&settings).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			settings = models.ReportChatSettings{ChatId: chatId, Enabled: true, Status: true}
			if err := tx.Create(&settings).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}

		if block {
			if slices.Contains(settings.BlockedList, userId) {
				return nil
			}
			settings.BlockedList = append(settings.BlockedList, userId)
		} else {
			settings.BlockedList = slices.DeleteFunc(settings.BlockedList, func(blockedId int64) bool {
				return blockedId == userId
			})
		}

		return tx.Model(&settings).Update("blocked_list", settings.BlockedList).Error
	})
}

func GetUserReportSettings(userId int64) (reportsrc *models.ReportUserSettings) {
	reportsrc = &models.ReportUserSettings{}
	err := db.GetRecord(reportsrc, models.ReportUserSettings{UserId: userId})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if err := user.EnsureUserInDb(userId, "", ""); err != nil {
			log.Errorf("[Database] GetUserReportSettings: Failed to ensure user exists for %d: %v", userId, err)
			return &models.ReportUserSettings{UserId: userId, Enabled: true, Status: true}
		}

		reportsrc = &models.ReportUserSettings{UserId: userId, Enabled: true, Status: true}
		err := db.CreateRecord(reportsrc)
		if err != nil {
			log.Error(err)
		}
	} else if err != nil {
		reportsrc = &models.ReportUserSettings{UserId: userId, Enabled: true, Status: true}
		log.Error(err)
	}

	return
}

func SetUserReportSettings(userID int64, pref bool) error {
	GetUserReportSettings(userID)
	err := db.UpdateRecordWithZeroValues(&models.ReportUserSettings{}, models.ReportUserSettings{UserId: userID}, map[string]any{
		"enabled": pref,
		"status":  pref,
	})
	if err != nil {
		log.Errorf("[Database] SetUserReportSettings: %v", err)
	}
	return err
}

func LoadReportStats() (uRCount, gRCount int64) {
	err := db.DB.Model(&models.ReportUserSettings{}).Where("enabled = ?", true).Count(&uRCount).Error
	if err != nil {
		log.Errorf("[Database] LoadReportStats (users): %v", err)
	}

	err = db.DB.Model(&models.ReportChatSettings{}).Where("enabled = ?", true).Count(&gRCount).Error
	if err != nil {
		log.Errorf("[Database] LoadReportStats (chats): %v", err)
	}

	return
}
