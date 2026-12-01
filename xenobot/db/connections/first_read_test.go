package connections

import (
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestGetChatConnectionSettingReturnsWhatItStores pins what review finding DB-02 doubted: GORM reads the
// column default back into the struct on Create, so the first read of a chat with no
// row creates it, and what it returns is what was stored, so the first /connect and every later
// one are judged on the same value.
func TestGetChatConnectionSettingReturnsWhatItStores(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}
	chatID := -time.Now().UnixNano()
	t.Cleanup(func() {
		_ = db.DB.Where("chat_id = ?", chatID).Delete(&models.ConnectionChatSettings{}).Error
		_ = db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{}).Error
	})

	first := GetChatConnectionSetting(chatID)
	var stored models.ConnectionChatSettings
	if err := db.DB.Where("chat_id = ?", chatID).First(&stored).Error; err != nil {
		t.Fatalf("read the created row: %v", err)
	}
	if first.AllowConnect != stored.AllowConnect {
		t.Fatalf("first read returned AllowConnect=%v, the row stores %v", first.AllowConnect, stored.AllowConnect)
	}
	if second := GetChatConnectionSetting(chatID); second.AllowConnect != first.AllowConnect {
		t.Fatalf("second read = %v, first read = %v; want the same", second.AllowConnect, first.AllowConnect)
	}
}
