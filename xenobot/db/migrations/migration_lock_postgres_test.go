package migrations

import (
	"os"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestMigrationLockHoldsOnOneConnection holds DB-03: the migration lock is a session lock on a
// dedicated connection, so a second runner waits for it even while the first runner's pool hands
// out and recycles other connections, and the release frees it at once. It needs
// XENOBOT_TEST_DATABASE=true and DATABASE_URL (PostgreSQL only).
func TestMigrationLockHoldsOnOneConnection(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the migration lock test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the migration lock test on PostgreSQL")
	}
	open := func() *gorm.DB {
		database, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatalf("open PostgreSQL: %v", err)
		}
		sqlDB, err := database.DB()
		if err != nil {
			t.Fatalf("get PostgreSQL handle: %v", err)
		}
		// No idle connection survives, so a lock taken through the pool would be lost.
		sqlDB.SetMaxIdleConns(0)
		t.Cleanup(func() { _ = sqlDB.Close() })
		return database
	}
	first := &MigrationRunner{db: open()}
	second := &MigrationRunner{db: open()}

	release, err := first.acquireMigrationLock()
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	// Churn the first runner's pool while it holds the lock.
	for range 5 {
		if err := first.db.Exec("SELECT 1").Error; err != nil {
			t.Fatalf("pool query: %v", err)
		}
	}

	got := make(chan func(), 1)
	go func() {
		r, err := second.acquireMigrationLock()
		if err != nil {
			t.Errorf("second acquire: %v", err)
			got <- func() {}
			return
		}
		got <- r
	}()
	select {
	case r := <-got:
		r()
		t.Fatal("the second runner took the lock while the first still held it")
	case <-time.After(300 * time.Millisecond):
	}

	release()
	select {
	case r := <-got:
		r()
	case <-time.After(5 * time.Second):
		t.Fatal("the second runner did not get the lock after the release")
	}
}
