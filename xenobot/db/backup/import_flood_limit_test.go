package backup

import (
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestImportClampsFloodLimit holds review B1: a flood limit /setflood would refuse is never stored
// by an import. The antiflood module and the admin module's antiflood settings both store it as the
// nearest limit the command accepts (models.ClampFloodLimit) and the file is not refused over it,
// because the flood counter sizes its list of message IDs by the stored limit.
func TestImportClampsFloodLimit(t *testing.T) {
	chatID := -(time.Now().UnixNano()%1_000_000_000_000 + 3_000_000_000_000)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{})
	})

	stored := func(t *testing.T) int {
		t.Helper()
		var row models.AntifloodSettings
		if err := db.DB.Where("chat_id = ?", chatID).First(&row).Error; err != nil {
			t.Fatalf("read antiflood settings: %v", err)
		}
		return row.Limit
	}

	cases := []struct {
		name  string
		limit int
		want  int
	}{
		{"huge", 1_000_000_000_000, models.FloodLimitMax},
		{"just above the highest", 101, models.FloodLimitMax},
		{"negative", -5, 0},
		{"below the lowest", 2, models.FloodLimitMin},
		{"in range", 50, 50},
		{"off", 0, 0},
	}
	for _, c := range cases {
		t.Run("antiflood module/"+c.name, func(t *testing.T) {
			if _, err := importAntiflood(db.DB, chatID, map[string]interface{}{
				"settings": map[string]interface{}{"limit": c.limit, "action": "mute"},
			}); err != nil {
				t.Fatalf("importAntiflood(limit %d): %v", c.limit, err)
			}
			if got := stored(t); got != c.want {
				t.Fatalf("stored flood limit = %d, want %d", got, c.want)
			}
		})
		t.Run("admin module/"+c.name, func(t *testing.T) {
			if _, err := importAdmin(db.DB, chatID, map[string]interface{}{
				"antiflood_settings": map[string]interface{}{"limit": c.limit, "action": "mute"},
			}); err != nil {
				t.Fatalf("importAdmin(limit %d): %v", c.limit, err)
			}
			if got := stored(t); got != c.want {
				t.Fatalf("stored flood limit = %d, want %d", got, c.want)
			}
		})
	}
}
