package notes

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestNotesSettingsReadFaultFailsPrivate holds DB-05: a failed read of a chat's notes settings is
// answered as private (a note goes behind the private button, never into the group) and is not
// cached, so the next read, once the database answers, sees the stored switch.
func TestNotesSettingsReadFaultFailsPrivate(t *testing.T) {
	chatID := -time.Now().UnixNano()
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.NotesSettings{})
		cache.DeleteCache(cache.CacheKey("notes_settings", chatID))
	})
	cache.DeleteCache(cache.CacheKey("notes_settings", chatID))

	name := fmt.Sprintf("notes-test:fail-settings-reads:%d", -chatID)
	if err := db.DB.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == (models.NotesSettings{}).TableName() {
			_ = tx.AddError(errors.New("notes settings read failed"))
		}
	}); err != nil {
		t.Fatalf("register the failing read: %v", err)
	}
	during := getNotesSettings(chatID)
	if err := db.DB.Callback().Query().Remove(name); err != nil {
		t.Fatalf("remove the failing read: %v", err)
	}
	if !during.Private {
		t.Fatal("a failed settings read was answered as not private")
	}

	if err := db.DB.Create(&models.NotesSettings{ChatId: chatID, Private: false}).Error; err != nil {
		t.Fatalf("store the switch: %v", err)
	}
	if after := getNotesSettings(chatID); after.Private {
		t.Fatal("the failed read was cached: the stored switch (off) is not seen")
	}
}
