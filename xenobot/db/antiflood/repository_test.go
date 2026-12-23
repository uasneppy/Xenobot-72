//go:build testtools

package antiflood

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	utilsCache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

func TestAntifloodReadDeadlineDoesNotRetryDatabase(t *testing.T) {
	utilsCache.SetupTestMemoryMarshaler(t)
	original := db.DB
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	db.DB = database
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = original; _ = sqlDB.Close() })
	sqlDB.SetMaxOpenConns(1)
	connection, err := sqlDB.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := connection.Close(); err != nil {
			t.Error(err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := GetAntifloodSettingsCachedContext(ctx, -1005); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("read error = %v, want deadline exceeded", err)
	}
	if waits := sqlDB.Stats().WaitCount; waits != 1 {
		t.Fatalf("database connection waits = %d, want one query without a fallback retry", waits)
	}
}

func TestFloodSettersPropagateReadFailure(t *testing.T) {
	original := db.DB
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	db.DB = database
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = original; _ = sqlDB.Close() })
	want := errors.New("database read unavailable")
	if err := database.Callback().Query().Before("gorm:query").Register("test:read_failure", func(tx *gorm.DB) {
		_ = tx.AddError(want)
	}); err != nil {
		t.Fatal(err)
	}
	for name, set := range map[string]func() error{
		"disable": func() error { return SetFlood(-1001, 0) },
		"mode":    func() error { return SetFloodMode(-1001, "mute") },
		"delete":  func() error { return SetFloodMsgDel(-1001, false) },
	} {
		t.Run(name, func(t *testing.T) {
			if err := set(); !errors.Is(err, want) {
				t.Fatalf("setter error = %v, want %v", err, want)
			}
		})
	}
}

func skipIfNoDb(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}
}

func TestSetFloodMsgDelZeroValueBoolean(t *testing.T) {
	skipIfNoDb(t)

	chatID := time.Now().UnixNano()

	t.Cleanup(func() {
		if err := db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{}).Error; err != nil {
			t.Fatalf("cleanup failed: %v", err)
		}
	})

	if err := SetFloodMsgDel(chatID, true); err != nil {
		t.Fatalf("SetFloodMsgDel(true) failed: %v", err)
	}

	var settings models.AntifloodSettings
	if err := db.DB.Where("chat_id = ?", chatID).First(&settings).Error; err != nil {
		t.Fatalf("expected record to exist after SetFloodMsgDel(true), got error: %v", err)
	}
	if !settings.DeleteAntifloodMessage {
		t.Fatalf("expected DeleteAntifloodMessage=true, got false")
	}

	// Now set to false — this was the bug: zero value was silently skipped
	if err := SetFloodMsgDel(chatID, false); err != nil {
		t.Fatalf("SetFloodMsgDel(false) failed: %v", err)
	}

	if err := db.DB.Where("chat_id = ?", chatID).First(&settings).Error; err != nil {
		t.Fatalf("query error after SetFloodMsgDel(false): %v", err)
	}
	if settings.DeleteAntifloodMessage {
		t.Fatalf("expected DeleteAntifloodMessage=false after update, got true")
	}
}

func TestSetFloodZeroValueLimit(t *testing.T) {
	skipIfNoDb(t)

	chatID := time.Now().UnixNano()

	t.Cleanup(func() {
		if err := db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{}).Error; err != nil {
			t.Fatalf("cleanup failed: %v", err)
		}
	})

	if err := SetFlood(chatID, 5); err != nil {
		t.Fatalf("SetFlood(5) failed: %v", err)
	}

	var settings models.AntifloodSettings
	if err := db.DB.Where("chat_id = ?", chatID).First(&settings).Error; err != nil {
		t.Fatalf("expected record after SetFlood(5), got error: %v", err)
	}
	if settings.Limit != 5 {
		t.Fatalf("expected Limit=5, got %d", settings.Limit)
	}

	// Set limit to 0 (disable) — this was the bug: zero value was silently skipped
	if err := SetFlood(chatID, 0); err != nil {
		t.Fatalf("SetFlood(0) failed: %v", err)
	}

	if err := db.DB.Where("chat_id = ?", chatID).First(&settings).Error; err != nil {
		t.Fatalf("query error after SetFlood(0): %v", err)
	}
	if settings.Limit != 0 {
		t.Fatalf("expected Limit=0 after disabling flood, got %d", settings.Limit)
	}
}

func TestSetFloodMode(t *testing.T) {
	skipIfNoDb(t)

	t.Run("creates record with valid mode", func(t *testing.T) {
		chatID := time.Now().UnixNano()
		t.Cleanup(func() {
			if err := db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{}).Error; err != nil {
				t.Fatalf("cleanup failed: %v", err)
			}
		})

		if err := SetFloodMode(chatID, "ban"); err != nil {
			t.Fatalf("SetFloodMode failed: %v", err)
		}

		var settings models.AntifloodSettings
		if err := db.DB.Where("chat_id = ?", chatID).First(&settings).Error; err != nil {
			t.Fatalf("expected record to exist, got error: %v", err)
		}
		if settings.Action != "ban" {
			t.Fatalf("expected action=ban, got %s", settings.Action)
		}
	})

	t.Run("updates existing record", func(t *testing.T) {
		chatID := time.Now().UnixNano()
		t.Cleanup(func() {
			if err := db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{}).Error; err != nil {
				t.Fatalf("cleanup failed: %v", err)
			}
		})

		if err := SetFloodMode(chatID, "kick"); err != nil {
			t.Fatalf("initial SetFloodMode failed: %v", err)
		}
		if err := SetFloodMode(chatID, "warn"); err != nil {
			t.Fatalf("update SetFloodMode failed: %v", err)
		}

		var settings models.AntifloodSettings
		if err := db.DB.Where("chat_id = ?", chatID).First(&settings).Error; err != nil {
			t.Fatalf("query error: %v", err)
		}
		if settings.Action != "warn" {
			t.Fatalf("expected action=warn, got %s", settings.Action)
		}
	})

	t.Run("no-op when mode matches existing", func(t *testing.T) {
		chatID := time.Now().UnixNano()
		t.Cleanup(func() {
			if err := db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{}).Error; err != nil {
				t.Fatalf("cleanup failed: %v", err)
			}
		})

		if err := SetFloodMode(chatID, "tban"); err != nil {
			t.Fatalf("initial SetFloodMode failed: %v", err)
		}
		if err := SetFloodMode(chatID, "tban"); err != nil {
			t.Fatalf("no-op SetFloodMode failed: %v", err)
		}

		var settings models.AntifloodSettings
		if err := db.DB.Where("chat_id = ?", chatID).First(&settings).Error; err != nil {
			t.Fatalf("query error: %v", err)
		}
		if settings.Action != "tban" {
			t.Fatalf("expected action=tban, got %s", settings.Action)
		}
	})

	t.Run("default mode no-op does not create record", func(t *testing.T) {
		chatID := time.Now().UnixNano()
		t.Cleanup(func() {
			if err := db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{}).Error; err != nil {
				t.Fatalf("cleanup failed: %v", err)
			}
		})

		// The default action is a mute of one hour; on a fresh chat this should be a no-op
		if err := SetFloodActionContext(context.Background(), chatID, models.FloodDefaultAction, models.FloodDefaultSecs); err != nil {
			t.Fatalf("SetFloodActionContext failed: %v", err)
		}

		var count int64
		if err := db.DB.Model(&models.AntifloodSettings{}).Where("chat_id = ?", chatID).Count(&count).Error; err != nil {
			t.Fatalf("count query failed: %v", err)
		}
		if count != 0 {
			t.Fatalf("expected no record for default mode no-op, got count=%d", count)
		}
	})

	t.Run("rejects invalid mode", func(t *testing.T) {
		chatID := time.Now().UnixNano()
		t.Cleanup(func() {
			if err := db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{}).Error; err != nil {
				t.Fatalf("cleanup failed: %v", err)
			}
		})

		err := SetFloodMode(chatID, "invalid")
		if err == nil {
			t.Fatalf("expected error for invalid mode, got nil")
		}
	})
}

// TestSetFloodModeOnFreshChatStoredLimit pins what the first write on a chat with no antiflood
// row stores (D-27, research Pitfall 2). FirstOrCreate inserts a new row from the model, and the
// model's flood_limit default of 5 applies because the insert leaves the limit at its Go zero
// value, so an admin who only picks an action on an unconfigured chat also turns antiflood on at
// 5 messages. The repository is not changed here: the commands and the settings page both show
// the row read back after the write (applyFloodMode), never an assumed limit.
//
// The same test pins that an endless mute somebody picks is a choice and is stored too. It used to be
// a no-op on a chat with no row, because the default said mute as well; the default is now a mute of
// one hour, and the choice would be lost when antiflood is turned on (2026-12-23, phases 57-60).
func TestSetFloodModeOnFreshChatStoredLimit(t *testing.T) {
	skipIfNoDb(t)

	chatID := time.Now().UnixNano()
	muteChatID := chatID + 1
	t.Cleanup(func() {
		if err := db.DB.Where("chat_id IN ?", []int64{chatID, muteChatID}).Delete(&models.AntifloodSettings{}).Error; err != nil {
			t.Fatalf("cleanup failed: %v", err)
		}
	})

	ctx := context.Background()
	if err := SetFloodModeContext(ctx, chatID, "ban"); err != nil {
		t.Fatalf("SetFloodModeContext(ban) failed: %v", err)
	}
	stored, err := GetAntifloodSettingsContext(ctx, chatID)
	if err != nil {
		t.Fatalf("uncached read failed: %v", err)
	}
	if stored.Action != "ban" {
		t.Fatalf("stored action = %q, want ban", stored.Action)
	}
	if stored.Limit != 5 {
		t.Fatalf("stored flood_limit after a first mode write = %d, want the model default 5", stored.Limit)
	}

	if err := SetFloodModeContext(ctx, muteChatID, "mute"); err != nil {
		t.Fatalf("SetFloodModeContext(mute) failed: %v", err)
	}
	row, exists, err := GetFloodFreshContext(ctx, muteChatID)
	if err != nil || !exists || row.Action != "mute" || row.ActionSecs != 0 || row.Limit != 5 {
		t.Fatalf("after a Mute write on a fresh chat the row = %+v, exists %v, %v, want an endless mute at 5", row, exists, err)
	}
}

// TestSetFloodMsgDelOnFreshChatStoredLimit pins the same first-write side effect for the delete
// switch (D-27): turning "delete flood messages" on for a chat with no row inserts the row with
// the model's flood_limit default of 5, so it also turns antiflood on at 5 messages. The
// repository is not changed; applyFloodDelete reports the stored row so the page and the
// command show the real limit.
func TestSetFloodMsgDelOnFreshChatStoredLimit(t *testing.T) {
	skipIfNoDb(t)

	chatID := time.Now().UnixNano()
	t.Cleanup(func() {
		if err := db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{}).Error; err != nil {
			t.Fatalf("cleanup failed: %v", err)
		}
	})

	ctx := context.Background()
	if err := SetFloodMsgDelContext(ctx, chatID, true); err != nil {
		t.Fatalf("SetFloodMsgDelContext(true) failed: %v", err)
	}
	stored, err := GetAntifloodSettingsContext(ctx, chatID)
	if err != nil {
		t.Fatalf("uncached read failed: %v", err)
	}
	if !stored.DeleteAntifloodMessage {
		t.Fatalf("stored delete_antiflood_message = false, want true")
	}
	if stored.Limit != 5 {
		t.Fatalf("stored flood_limit after a first delete write = %d, want the model default 5", stored.Limit)
	}
	if stored.Action != "tmute" || stored.ActionSecs != 3600 {
		t.Fatalf("stored action = %q for %d s, want the default mute of one hour", stored.Action, stored.ActionSecs)
	}
}

func TestLoadAntifloodStats(t *testing.T) {
	skipIfNoDb(t)

	t.Run("empty table returns zero", func(t *testing.T) {
		if err := db.DB.Where("1 = 1").Delete(&models.AntifloodSettings{}).Error; err != nil {
			t.Fatalf("cleanup failed: %v", err)
		}

		count := LoadAntifloodStats()
		if count != 0 {
			t.Fatalf("expected 0 for empty table, got %d", count)
		}
	})

	t.Run("counts only enabled chats", func(t *testing.T) {
		chat1 := time.Now().UnixNano()
		chat2 := chat1 + 1
		chat3 := chat1 + 2

		t.Cleanup(func() {
			if err := db.DB.Where("chat_id IN ?", []int64{chat1, chat2, chat3}).Delete(&models.AntifloodSettings{}).Error; err != nil {
				t.Fatalf("cleanup failed: %v", err)
			}
		})

		if err := SetFlood(chat1, 5); err != nil {
			t.Fatalf("SetFlood failed: %v", err)
		}
		if err := SetFloodMode(chat1, "ban"); err != nil {
			t.Fatalf("SetFloodMode failed: %v", err)
		}

		// chat2: disabled (limit = 0) — must create record with non-zero limit first
		if err := SetFlood(chat2, 5); err != nil {
			t.Fatalf("SetFlood failed: %v", err)
		}
		if err := SetFlood(chat2, 0); err != nil {
			t.Fatalf("SetFlood failed: %v", err)
		}
		if err := SetFloodMode(chat2, "mute"); err != nil {
			t.Fatalf("SetFloodMode failed: %v", err)
		}

		if err := SetFlood(chat3, 10); err != nil {
			t.Fatalf("SetFlood failed: %v", err)
		}
		if err := SetFloodMode(chat3, "kick"); err != nil {
			t.Fatalf("SetFloodMode failed: %v", err)
		}

		count := LoadAntifloodStats()
		if count != 2 {
			t.Fatalf("expected 2 enabled chats, got %d", count)
		}
	})

	t.Run("all disabled returns zero", func(t *testing.T) {
		chat1 := time.Now().UnixNano()
		chat2 := chat1 + 1

		t.Cleanup(func() {
			if err := db.DB.Where("chat_id IN ?", []int64{chat1, chat2}).Delete(&models.AntifloodSettings{}).Error; err != nil {
				t.Fatalf("cleanup failed: %v", err)
			}
		})

		// Create records with non-zero limit first, then set to 0.
		// SetFlood(chat, 0) on a fresh chat is a no-op because the default limit is 0.
		if err := SetFlood(chat1, 5); err != nil {
			t.Fatalf("SetFlood failed: %v", err)
		}
		if err := SetFlood(chat1, 0); err != nil {
			t.Fatalf("SetFlood failed: %v", err)
		}
		if err := SetFloodMode(chat1, "mute"); err != nil {
			t.Fatalf("SetFloodMode failed: %v", err)
		}

		if err := SetFlood(chat2, 5); err != nil {
			t.Fatalf("SetFlood failed: %v", err)
		}
		if err := SetFlood(chat2, 0); err != nil {
			t.Fatalf("SetFlood failed: %v", err)
		}
		if err := SetFloodMode(chat2, "ban"); err != nil {
			t.Fatalf("SetFloodMode failed: %v", err)
		}

		count := LoadAntifloodStats()
		if count != 0 {
			t.Fatalf("expected 0 for all disabled, got %d", count)
		}
	})
}

func TestSetFloodActionPreserveOffAndGetFresh(t *testing.T) {
	skipIfNoDb(t)
	utilsCache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()

	t.Run("unconfigured chat stays off (Limit == 0) and drops cache", func(t *testing.T) {
		chatID := -time.Now().UnixNano() - 101
		t.Cleanup(func() {
			db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{})
		})

		got, exists, err := GetFloodFreshContext(ctx, chatID)
		if err != nil {
			t.Fatalf("GetFloodFreshContext: %v", err)
		}
		if exists || got.Limit != 0 || got.Action != "tmute" || got.ActionSecs != 3600 {
			t.Fatalf("GetFloodFreshContext(empty) = %+v, exists=%v", got, exists)
		}
		var n int64
		if err := db.DB.Model(&models.AntifloodSettings{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("GetFloodFreshContext created %d rows", n)
		}

		// Prime cache with default (Limit 0, a mute of one hour).
		_ = GetFloodContext(ctx, chatID)

		if err := SetFloodActionPreserveOffContext(ctx, chatID, "tmute", 3600); err != nil {
			t.Fatalf("SetFloodActionPreserveOffContext: %v", err)
		}
		cached := GetFloodContext(ctx, chatID)
		if cached.Limit != 0 || cached.Action != "tmute" || cached.ActionSecs != 3600 || cached.DeleteAntifloodMessage {
			t.Fatalf("after preserve-off write (cached) = %+v, want Limit=0 tmute/3600 Delete=false", cached)
		}
		fresh, exists, err := GetFloodFreshContext(ctx, chatID)
		if err != nil || !exists {
			t.Fatalf("GetFloodFreshContext after write = %+v, exists=%v, err=%v", fresh, exists, err)
		}
		if fresh.Limit != 0 || fresh.Action != "tmute" || fresh.ActionSecs != 3600 || fresh.DeleteAntifloodMessage {
			t.Fatalf("after preserve-off write (fresh) = %+v, want Limit=0 tmute/3600 Delete=false", fresh)
		}
	})

	t.Run("existing chat preserves flood_limit and delete_antiflood_message", func(t *testing.T) {
		chatID := -time.Now().UnixNano() - 202
		t.Cleanup(func() {
			db.DB.Where("chat_id = ?", chatID).Delete(&models.AntifloodSettings{})
		})

		if err := SetFloodContext(ctx, chatID, 7); err != nil {
			t.Fatalf("SetFloodContext: %v", err)
		}
		if err := SetFloodMsgDelContext(ctx, chatID, true); err != nil {
			t.Fatalf("SetFloodMsgDelContext: %v", err)
		}
		// Prime cache.
		_ = GetFloodContext(ctx, chatID)

		if err := SetFloodActionPreserveOffContext(ctx, chatID, "tban", 7200); err != nil {
			t.Fatalf("SetFloodActionPreserveOffContext: %v", err)
		}
		got := GetFloodContext(ctx, chatID)
		if got.Limit != 7 || !got.DeleteAntifloodMessage || got.Action != "tban" || got.ActionSecs != 7200 {
			t.Fatalf("after preserve-off update = %+v, want Limit=7 Delete=true tban/7200", got)
		}
	})
}

// TestFirstLimitMutesForAnHour holds what a group gets that turns antiflood on without ever choosing
// an action: a mute of one hour. A stored action stays, a stored endless mute included, also when
// antiflood was off, and a chat with no row reads as that default without a row being made.
func TestFirstLimitMutesForAnHour(t *testing.T) {
	skipIfNoDb(t)
	ctx := context.Background()
	base := time.Now().UnixNano()
	fresh, muted, off := base, base+1, base+2
	t.Cleanup(func() {
		db.DB.Where("chat_id IN ?", []int64{fresh, muted, off}).Delete(&models.AntifloodSettings{})
	})

	unset, exists, err := GetFloodFreshContext(ctx, fresh)
	if err != nil || exists || unset.Limit != 0 || unset.Action != "tmute" || unset.ActionSecs != 3600 {
		t.Fatalf("an unset chat reads %+v, exists %v, %v, want off with a mute of one hour", unset, exists, err)
	}
	if got := GetFloodContext(ctx, fresh); got.Limit != 0 || got.Action != "tmute" || got.ActionSecs != 3600 {
		t.Fatalf("the cached default = %+v, want off with a mute of one hour", got)
	}

	// Endless mutes stored before the default changed: with antiflood on, and with it off.
	for chatID, limit := range map[int64]int{muted: 7, off: 0} {
		if err := SetFloodActionPreserveOffContext(ctx, chatID, "mute", 0); err != nil {
			t.Fatalf("seed: %v", err)
		}
		if err := SetFloodContext(ctx, chatID, limit); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	for _, c := range []struct {
		name   string
		chatID int64
		action string
		secs   int
	}{
		{"never chosen", fresh, "tmute", 3600},
		{"a stored mute, on", muted, "mute", 0},
		{"a stored mute, off", off, "mute", 0},
	} {
		if err := SetFloodContext(ctx, c.chatID, 5); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		row, exists, err := GetFloodFreshContext(ctx, c.chatID)
		if err != nil || !exists || row.Limit != 5 || row.Action != c.action || row.ActionSecs != c.secs {
			t.Errorf("%s: row = %+v, exists %v, %v, want limit 5 with %s %d", c.name, row, exists, err, c.action, c.secs)
		}
	}
}
