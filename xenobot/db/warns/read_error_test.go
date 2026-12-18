package warns

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
)

// memberWarnsKeys lists the cache keys of the member's warns in the chat.
func memberWarnsKeys(mr *miniredis.Miniredis, userID, chatID int64) []string {
	want := "warns:" + strconv.FormatInt(userID, 10) + ":" + strconv.FormatInt(chatID, 10)
	var keys []string
	for _, key := range mr.Keys() {
		if strings.Contains(key, want) {
			keys = append(keys, key)
		}
	}
	return keys
}

// TestFailedWarnsReadIsNotCachedAsZero pins review B32: a read of a member's warns that fails
// answers no warns for that one call and caches nothing, so the next read shows the stored warns.
// Before the fix the failed read was cached as an empty row for the whole warn TTL, and /warns
// and the AI spam check saw a member with warns as clean until it ran out.
func TestFailedWarnsReadIsNotCachedAsZero(t *testing.T) {
	skipIfNoDb(t)
	mr := useMiniredisCache(t)
	ctx := context.Background()
	chatID := -time.Now().UnixNano()
	userID := time.Now().UnixNano()%1_000_000_000 + 8_000_000_000
	if err := chats.EnsureChatInDb(chatID, "warns-read-error"); err != nil {
		t.Fatalf("EnsureChatInDb() error = %v", err)
	}
	if err := user.EnsureUserInDb(userID, "warns-read-error", "Reader"); err != nil {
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

	now := time.Now()
	for _, reason := range []string{"first", "second"} {
		if _, _, err := WarnUserAt(ctx, userID, chatID, reason, now); err != nil {
			t.Fatalf("WarnUserAt(%q) error = %v", reason, err)
		}
	}

	failing := true
	name := "test:fail_warns_read_" + t.Name()
	err := db.DB.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		if failing && tx.Statement != nil && tx.Statement.Table == (models.Warns{}).TableName() {
			_ = tx.AddError(errors.New("database is down"))
		}
	})
	if err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() {
		if err := db.DB.Callback().Query().Remove(name); err != nil {
			t.Errorf("remove callback: %v", err)
		}
	})

	if count, reasons := GetWarnsAt(ctx, userID, chatID, now); count != 0 || len(reasons) != 0 {
		t.Fatalf("GetWarnsAt() while the read fails = %d warns %v, want none for this call", count, reasons)
	}
	if keys := memberWarnsKeys(mr, userID, chatID); len(keys) != 0 {
		t.Fatalf("cache keys after a failed read = %v, want none", keys)
	}

	failing = false
	if count, reasons := GetWarnsAt(ctx, userID, chatID, now); count != 2 || len(reasons) != 2 {
		t.Fatalf("GetWarnsAt() after the failed read = %d warns %v, want the 2 stored warns (a zero was cached)", count, reasons)
	}
	if keys := memberWarnsKeys(mr, userID, chatID); len(keys) != 1 {
		t.Fatalf("cache keys after a good read = %v, want the member's one key", keys)
	}

	// The warn limit counts from WarnUserAt, which reads the row in its own transaction.
	count, _, err := WarnUserAt(ctx, userID, chatID, "third", now)
	if err != nil || count != 3 {
		t.Fatalf("WarnUserAt() after the failed read = %d, %v; want 3 warns", count, err)
	}
}
