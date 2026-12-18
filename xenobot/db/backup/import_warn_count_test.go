package backup

import (
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestImportClampsWarnCount holds review B2: an import stores a member's num_warns above
// models.WarnCountMax as that number and keeps a count at or below it, and the file is not refused
// over it. Every warn read builds one time per stored warn, so the count must never be the file's
// own number.
func TestImportClampsWarnCount(t *testing.T) {
	chatID := -(time.Now().UnixNano()%1_000_000_000_000 + 4_000_000_000_000)
	base := time.Now().UnixNano()%1_000_000_000 + 8_000_000_000
	huge, over, atCap, small := base, base+1, base+2, base+3
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.Warns{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.WarnSettings{})
		db.DB.Where("user_id IN ?", []int64{huge, over, atCap, small}).Delete(&models.User{})
	})

	if _, err := importWarns(db.DB, chatID, map[string]interface{}{
		"warns": []interface{}{
			map[string]interface{}{"user_id": huge, "num_warns": 2_000_000_000, "warns": []interface{}{"a"}},
			map[string]interface{}{"user_id": over, "num_warns": models.WarnCountMax + 1, "warns": []interface{}{"a"}},
			map[string]interface{}{"user_id": atCap, "num_warns": models.WarnCountMax, "warns": []interface{}{"a"}},
			map[string]interface{}{"user_id": small, "num_warns": 2, "warns": []interface{}{"a", "b"}},
		},
	}, false); err != nil {
		t.Fatalf("importWarns: %v", err)
	}

	now := time.Now()
	for _, c := range []struct {
		name   string
		userID int64
		want   int
	}{
		{"2 billion", huge, models.WarnCountMax},
		{"one above the cap", over, models.WarnCountMax},
		{"at the cap", atCap, models.WarnCountMax},
		{"two", small, 2},
	} {
		var row models.Warns
		if err := db.DB.Where("user_id = ? AND chat_id = ?", c.userID, chatID).First(&row).Error; err != nil {
			t.Fatalf("%s: read the stored row: %v", c.name, err)
		}
		if row.NumWarns != c.want {
			t.Errorf("%s: stored num_warns = %d, want %d", c.name, row.NumWarns, c.want)
		}
		if count, _, times := row.Counted(0, now); count != c.want || len(times) != c.want {
			t.Errorf("%s: the stored row counts %d warns with %d times, want %d of each", c.name, count, len(times), c.want)
		}
	}
}
