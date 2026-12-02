package backup

import (
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestAdminImportBlacklistModeStaysEffective holds DB-04: the admin module's legacy blacklist mode
// sets every word only to a plain action, with seconds 0, so a timed mode with no duration never
// turns the words inert, and a plain mode never leaves a stale duration behind. The admin reset
// clears the seconds with the action.
func TestAdminImportBlacklistModeStaysEffective(t *testing.T) {
	chatID := -time.Now().UnixNano()
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.BlacklistSettings{})
	})
	if err := db.DB.Create(&models.Chat{ChatId: chatID, ChatName: "t"}).Error; err == nil {
		t.Cleanup(func() { db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{}) })
	}
	seed := func(t *testing.T) {
		t.Helper()
		db.DB.Where("chat_id = ?", chatID).Delete(&models.BlacklistSettings{})
		for _, word := range []string{"spam", "scam"} {
			if err := db.DB.Create(&models.BlacklistSettings{ChatId: chatID, Word: word, Action: "tban", ActionSecs: 86400}).Error; err != nil {
				t.Fatalf("seed blacklist word: %v", err)
			}
		}
	}
	rows := func(t *testing.T) []models.BlacklistSettings {
		t.Helper()
		var out []models.BlacklistSettings
		if err := db.DB.Where("chat_id = ?", chatID).Find(&out).Error; err != nil {
			t.Fatalf("read blacklist words: %v", err)
		}
		return out
	}
	importMode := func(t *testing.T, mode string) {
		t.Helper()
		if _, err := importAdmin(db.DB, chatID, map[string]interface{}{"blacklist_mode": mode}); err != nil {
			t.Fatalf("importAdmin(%q): %v", mode, err)
		}
	}

	seed(t)
	importMode(t, "tmute")
	for _, row := range rows(t) {
		if row.Action != "tban" || row.ActionSecs != 86400 {
			t.Fatalf("after a timed mode with no duration, word %q = %s/%d, want tban/86400 unchanged", row.Word, row.Action, row.ActionSecs)
		}
	}

	importMode(t, "Ban")
	for _, row := range rows(t) {
		if row.Action != "ban" || row.ActionSecs != 0 {
			t.Fatalf("after mode ban, word %q = %s/%d, want ban/0", row.Word, row.Action, row.ActionSecs)
		}
	}

	seed(t)
	if _, err := clearAdmin(db.DB, chatID); err != nil {
		t.Fatalf("clearAdmin: %v", err)
	}
	for _, row := range rows(t) {
		if row.Action != "warn" || row.ActionSecs != 0 {
			t.Fatalf("after the admin reset, word %q = %s/%d, want warn/0", row.Word, row.Action, row.ActionSecs)
		}
	}
}
