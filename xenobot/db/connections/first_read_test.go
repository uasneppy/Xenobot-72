package connections

import (
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestGetChatConnectionSettingWritesNothing: a read of a chat with no row returns what the column
// default stores (review finding DB-02) and leaves no row, because anyone can name any chat in
// /connect and the rows were never pruned.
func TestGetChatConnectionSettingWritesNothing(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}
	chatID := -time.Now().UnixNano()
	t.Cleanup(func() {
		_ = db.DB.Where("chat_id = ?", chatID).Delete(&models.ConnectionChatSettings{}).Error
		_ = db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{}).Error
	})

	first := GetChatConnectionSetting(chatID)
	var rows, chatRows int64
	db.DB.Model(&models.ConnectionChatSettings{}).Where("chat_id = ?", chatID).Count(&rows)
	db.DB.Model(&models.Chat{}).Where("chat_id = ?", chatID).Count(&chatRows)
	if rows != 0 || chatRows != 0 {
		t.Fatalf("a read stored %d settings rows and %d chats rows, want none", rows, chatRows)
	}

	if err := createChatConnectionSetting(chatID); err != nil {
		t.Fatalf("create the row: %v", err)
	}
	if stored := GetChatConnectionSetting(chatID); stored.ID == 0 || stored.AllowConnect != first.AllowConnect {
		t.Fatalf("read without a row = %v, the column default stores %+v", first.AllowConnect, stored)
	}
}
