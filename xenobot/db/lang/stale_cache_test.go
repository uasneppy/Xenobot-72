package lang

import (
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	gocache "github.com/eko/gocache/lib/v4/cache"
	"github.com/eko/gocache/lib/v4/marshaler"
	gocache_store "github.com/eko/gocache/store/redis/v4"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	utilsCache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// langMiniredis puts a miniredis-backed cache in front of the repositories until the test ends.
func langMiniredis(t *testing.T) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	manager := gocache.New[any](gocache_store.NewRedis(client))
	previousMarshal, previousManager, previousClient := utilsCache.GetCacheState()
	utilsCache.SetCacheState(marshaler.New(manager), manager, client)
	previousConfig := config.AppConfig
	cfg := config.Config{}
	if previousConfig != nil {
		cfg = *previousConfig
	}
	cfg.DisableCache = false
	config.AppConfig = &cfg
	cache.ResetLocalForTest()
	t.Cleanup(func() {
		config.AppConfig = previousConfig
		cache.ResetLocalForTest()
		_ = client.Close()
		utilsCache.SetCacheState(previousMarshal, previousManager, previousClient)
	})
}

// TestChangeGroupLanguageIgnoresStaleCache holds DB-01 for /lang: the cached chat row can be
// stale on another replica, so a change to the language that stale row already shows is still
// written to the database.
func TestChangeGroupLanguageIgnoresStaleCache(t *testing.T) {
	skipIfNoDb(t)
	langMiniredis(t)
	chatID := -time.Now().UnixNano()
	t.Cleanup(func() {
		_ = db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{}).Error
		cache.DeleteCache(cache.CacheKey("chat_lang", chatID))
		cache.DeleteCache(cache.CacheKey("chat_settings", chatID))
		cache.DeleteCache(cache.CacheKey("chat", chatID))
	})

	if err := ChangeGroupLanguage(chatID, "en"); err != nil {
		t.Fatalf("ChangeGroupLanguage(en): %v", err)
	}
	_ = chats.GetChatSettings(chatID) // warm the cached chat row with "en"
	// Another replica stores "ru" and its DeleteCache never reaches this replica's local layer.
	if err := db.DB.Model(&models.Chat{}).Where("chat_id = ?", chatID).Update("language", "ru").Error; err != nil {
		t.Fatalf("simulate another replica's write: %v", err)
	}

	if err := ChangeGroupLanguage(chatID, "en"); err != nil {
		t.Fatalf("ChangeGroupLanguage(en) again: %v", err)
	}
	var row models.Chat
	if err := db.DB.Where("chat_id = ?", chatID).First(&row).Error; err != nil {
		t.Fatalf("read chat row: %v", err)
	}
	if row.Language != "en" {
		t.Fatalf("stored language = %q, want en (the write was lost to a stale cache)", row.Language)
	}
}
