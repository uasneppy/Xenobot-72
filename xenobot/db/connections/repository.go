package connections

import (
	"errors"
	"fmt"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
)

// ToggleAllowConnect stores whether members may connect to the chat, creating the settings row of a
// chat that has none.
func ToggleAllowConnect(chatID int64, pref bool) error {
	err := createChatConnectionSetting(chatID)
	if err == nil {
		err = db.UpdateRecordWithZeroValues(&models.ConnectionChatSettings{}, models.ConnectionChatSettings{ChatId: chatID}, map[string]any{"allow_connect": pref})
	}
	if err != nil {
		log.Errorf("[Database] ToggleAllowConnect: %d - %v", chatID, err)
	}
	return err
}

func createChatConnectionSetting(chatID int64) error {
	if err := chats.EnsureChatInDb(chatID, ""); err != nil {
		return err
	}
	return db.DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "chat_id"}}, DoNothing: true}).
		Create(&models.ConnectionChatSettings{ChatId: chatID}).Error
}

// GetChatConnectionSetting reads the chat's connection settings. A chat with no row gets the column
// default (members may connect) and no row is written: anyone can name any chat in /connect. A
// failed read says members may not connect.
func GetChatConnectionSetting(chatID int64) *models.ConnectionChatSettings {
	settings := &models.ConnectionChatSettings{}
	err := db.GetRecord(settings, models.ConnectionChatSettings{ChatId: chatID})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &models.ConnectionChatSettings{ChatId: chatID, AllowConnect: true}
	}
	if err != nil {
		log.Errorf("[Database] GetChatConnectionSetting: %d - %v", chatID, err)
		return &models.ConnectionChatSettings{ChatId: chatID, AllowConnect: false}
	}
	return settings
}

func getUserConnectionSetting(userID int64) (connectionSrc *models.ConnectionSettings) {
	connectionSrc = &models.ConnectionSettings{}
	err := db.GetRecord(connectionSrc, models.ConnectionSettings{UserId: userID})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		connectionSrc = &models.ConnectionSettings{UserId: userID, Connected: false}
	} else if err != nil {
		connectionSrc = &models.ConnectionSettings{UserId: userID, Connected: false}
		log.Errorf("[Database] getUserConnectionSetting: %d - %v", userID, err)
	}

	return connectionSrc
}

func Connection(UserID int64) *models.ConnectionSettings {
	return getUserConnectionSetting(UserID)
}

func ConnectId(UserID, chatID int64) error {
	if chatID == 0 {
		err := fmt.Errorf("invalid chat ID %d", chatID)
		log.WithField("userID", UserID).Warningf("[Database] ConnectId: %v", err)
		return err
	}
	if err := chats.EnsureChatInDb(chatID, ""); err != nil {
		return err
	}
	if err := user.EnsureUserInDb(UserID, "", ""); err != nil {
		return err
	}

	connection := &models.ConnectionSettings{UserId: UserID, ChatId: chatID, Connected: true}
	err := db.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"chat_id", "connected", "updated_at"}),
	}).Create(connection).Error
	if err != nil {
		log.Errorf("[Database] ConnectId: %v - %d", err, chatID)
	}
	return err
}

func DisconnectId(UserID int64) error {
	err := db.DB.Model(&models.ConnectionSettings{}).
		Where("user_id = ?", UserID).
		Update("connected", false).Error
	if err != nil {
		log.Errorf("[Database] DisconnectId: %v - %d", err, UserID)
	}
	return err
}

func LoadConnectionStats() (connectedUsers, connectedChats int64) {
	err := db.DB.Model(&models.ConnectionChatSettings{}).Where("allow_connect = ?", true).Count(&connectedChats).Error
	if err != nil {
		log.Error(err)
		return
	}

	err = db.DB.Model(&models.ConnectionSettings{}).Where("connected = ?", true).Count(&connectedUsers).Error
	if err != nil {
		log.Error(err)
		return
	}

	return
}
