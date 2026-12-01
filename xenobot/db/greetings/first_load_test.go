package greetings

import (
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestLoadGreetingSettingsReturnsWhatItStores pins what review finding DB-11 doubted: for a chat
// the bot knows with no greetings row, the first load creates the row and returns the values the
// row holds (GORM reads the goodbye_enabled default back into the struct on Create), so the first
// leave and every later one see the same goodbye switch.
func TestLoadGreetingSettingsReturnsWhatItStores(t *testing.T) {
	chatID := -time.Now().UnixNano()
	t.Cleanup(func() {
		_ = db.DB.Where("chat_id = ?", chatID).Delete(&models.GreetingSettings{}).Error
		_ = db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{}).Error
	})
	if err := db.DB.Create(&models.Chat{ChatId: chatID, ChatName: "t"}).Error; err != nil {
		t.Fatalf("seed chat: %v", err)
	}
	first, err := LoadGreetingSettings(chatID)
	if err != nil {
		t.Fatalf("LoadGreetingSettings: %v", err)
	}
	second, err := LoadGreetingSettings(chatID)
	if err != nil {
		t.Fatalf("LoadGreetingSettings again: %v", err)
	}
	if first.GoodbyeSettings.ShouldGoodbye != second.GoodbyeSettings.ShouldGoodbye {
		t.Fatalf("first load goodbye = %v, stored row goodbye = %v", first.GoodbyeSettings.ShouldGoodbye, second.GoodbyeSettings.ShouldGoodbye)
	}
}
