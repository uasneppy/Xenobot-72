package backup

import (
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestImportAppliesTheCommandsLimits holds the parts of DB-06 fixed here: an imported warn limit
// above 100 is stored as 100, and a greeting or rules button whose link the editor refuses is left
// out while the valid ones are kept.
func TestImportAppliesTheCommandsLimits(t *testing.T) {
	chatID := -time.Now().UnixNano()
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.WarnSettings{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.GreetingSettings{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.RulesSettings{})
	})
	if err := db.DB.Create(&models.Chat{ChatId: chatID, ChatName: "t"}).Error; err == nil {
		t.Cleanup(func() { db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{}) })
	}

	if _, err := importWarns(db.DB, chatID, map[string]interface{}{
		"warn_settings": map[string]interface{}{"warn_limit": 5000, "warn_mode": "ban"},
	}, false); err != nil {
		t.Fatalf("importWarns: %v", err)
	}
	var warns models.WarnSettings
	if err := db.DB.Where("chat_id = ?", chatID).First(&warns).Error; err != nil {
		t.Fatalf("read warn settings: %v", err)
	}
	if warns.WarnLimit != 100 {
		t.Fatalf("stored warn limit = %d, want 100", warns.WarnLimit)
	}

	buttons := []interface{}{
		map[string]interface{}{"name": "ok", "url": "https://example.com"},
		map[string]interface{}{"name": "bad", "url": "javascript:alert(1)"},
	}
	if _, err := importGreetings(db.DB, chatID, map[string]interface{}{
		"settings": map[string]interface{}{"welcome_settings": map[string]interface{}{"btns": buttons}},
	}); err != nil {
		t.Fatalf("importGreetings: %v", err)
	}
	var greetings models.GreetingSettings
	if err := db.DB.Where("chat_id = ?", chatID).First(&greetings).Error; err != nil {
		t.Fatalf("read greetings: %v", err)
	}
	if got := greetings.WelcomeSettings.Button; len(got) != 1 || got[0].Url != "https://example.com" {
		t.Fatalf("stored welcome buttons = %+v, want only the https one", got)
	}

	if _, err := importRules(db.DB, chatID, map[string]interface{}{
		"settings": map[string]interface{}{"rules": "be kind", "btns": buttons},
	}); err != nil {
		t.Fatalf("importRules: %v", err)
	}
	var rules models.RulesSettings
	if err := db.DB.Where("chat_id = ?", chatID).First(&rules).Error; err != nil {
		t.Fatalf("read rules: %v", err)
	}
	if len(rules.Buttons) != 1 || rules.Buttons[0].Url != "https://example.com" {
		t.Fatalf("stored rules buttons = %+v, want only the https one", rules.Buttons)
	}
}
