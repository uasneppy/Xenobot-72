package warns

import (
	"context"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
)

// TestStoredHugeWarnCountIsReadAndHealed holds review B2 for a row that is already stored: a member
// whose num_warns is far above models.WarnCountMax (a backup import from before the import clamped it)
// is read as WarnCountMax warns without building a time per stored warn, and the next warn write
// stores the capped number plus the new warn.
func TestStoredHugeWarnCountIsReadAndHealed(t *testing.T) {
	skipIfNoDb(t)
	ctx := context.Background()
	chatID := -time.Now().UnixNano()
	userID := time.Now().UnixNano()%1_000_000_000 + 9_000_000_000
	if err := chats.EnsureChatInDb(chatID, "warn-count-cap"); err != nil {
		t.Fatalf("EnsureChatInDb() error = %v", err)
	}
	if err := user.EnsureUserInDb(userID, "warn-count-cap", "Cap"); err != nil {
		t.Fatalf("EnsureUserInDb() error = %v", err)
	}
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.Warns{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.WarnSettings{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{})
		db.DB.Where("user_id = ?", userID).Delete(&models.User{})
		cache.DeleteCache(cache.CacheKey("warn_settings", chatID))
		cache.DeleteCache(cache.CacheKey("warns", userID, chatID))
	})
	if err := db.DB.Create(&models.Warns{
		UserId: userID, ChatId: chatID, NumWarns: 2_000_000_000, Reasons: models.StringArray{"imported"},
	}).Error; err != nil {
		t.Fatalf("seed the huge row: %v", err)
	}
	cache.DeleteCache(cache.CacheKey("warns", userID, chatID))

	now := time.Now()
	if count, reasons := GetWarnsAt(ctx, userID, chatID, now); count != models.WarnCountMax || len(reasons) != 1 {
		t.Fatalf("GetWarnsAt = %d warns, %d reasons; want %d and 1", count, len(reasons), models.WarnCountMax)
	}

	count, reasons, err := WarnUserAt(ctx, userID, chatID, "next", now)
	if err != nil {
		t.Fatalf("WarnUserAt() error = %v", err)
	}
	if count != models.WarnCountMax+1 || len(reasons) != 2 {
		t.Fatalf("WarnUserAt = %d warns, %d reasons; want %d and 2", count, len(reasons), models.WarnCountMax+1)
	}
	row := storedWarns(t, userID, chatID)
	if row.NumWarns != models.WarnCountMax+1 || len(row.WarnTimes) != models.WarnCountMax+1 {
		t.Fatalf("stored row = %d warns, %d times; want %d of each", row.NumWarns, len(row.WarnTimes), models.WarnCountMax+1)
	}
}
