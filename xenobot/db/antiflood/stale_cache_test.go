//go:build testtools

package antiflood

import (
	"context"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestFloodSettersIgnoreStaleCache proves DB-01: a writer never decides "already stored" from the
// cached settings. The cache is warmed, another replica's write is simulated straight in the table
// (no DeleteCache), and the setter asked for the cached value must still write it.
func TestFloodSettersIgnoreStaleCache(t *testing.T) {
	skipIfNoDb(t)
	floodTimedMiniredis(t)
	ctx := context.Background()

	fresh := func(t *testing.T) int64 {
		t.Helper()
		chatID := -time.Now().UnixNano()
		t.Cleanup(func() {
			db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{})
			cache.DeleteCache(cache.CacheKey("antiflood", chatID))
		})
		return chatID
	}
	warm := func(t *testing.T, chatID int64) {
		t.Helper()
		if _, err := GetAntifloodSettingsCachedContext(ctx, chatID); err != nil {
			t.Fatalf("warm the cache: %v", err)
		}
	}
	behind := func(t *testing.T, chatID int64, column string, value any) {
		t.Helper()
		if err := db.DB.Model(&models.AntifloodSettings{}).Where("chat_id = ?", chatID).
			Update(column, value).Error; err != nil {
			t.Fatalf("simulate another replica's write: %v", err)
		}
	}

	t.Run("limit", func(t *testing.T) {
		chatID := fresh(t)
		if err := SetFlood(chatID, 5); err != nil {
			t.Fatal(err)
		}
		warm(t, chatID)
		behind(t, chatID, "flood_limit", 10)
		if err := SetFlood(chatID, 5); err != nil {
			t.Fatal(err)
		}
		row, _ := floodTimedRow(t, chatID)
		if row.Limit != 5 {
			t.Fatalf("stored limit = %d, want 5 (the write was lost to a stale cache)", row.Limit)
		}
		got, err := GetAntifloodSettingsCachedContext(ctx, chatID)
		if err != nil || got.Limit != 5 {
			t.Fatalf("cached read after the write = %+v, %v; want limit 5", got, err)
		}
	})

	t.Run("action", func(t *testing.T) {
		chatID := fresh(t)
		if err := SetFloodMode(chatID, "ban"); err != nil {
			t.Fatal(err)
		}
		warm(t, chatID)
		behind(t, chatID, "action", "kick")
		if err := SetFloodMode(chatID, "ban"); err != nil {
			t.Fatal(err)
		}
		if row, _ := floodTimedRow(t, chatID); row.Action != "ban" {
			t.Fatalf("stored action = %q, want ban", row.Action)
		}
	})

	t.Run("delete switch", func(t *testing.T) {
		chatID := fresh(t)
		if err := SetFloodMsgDel(chatID, true); err != nil {
			t.Fatal(err)
		}
		warm(t, chatID)
		behind(t, chatID, "delete_antiflood_message", false)
		if err := SetFloodMsgDel(chatID, true); err != nil {
			t.Fatal(err)
		}
		if row, _ := floodTimedRow(t, chatID); !row.DeleteAntifloodMessage {
			t.Fatal("stored delete switch = false, want true")
		}
	})
}
