package migrations

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestMigrationsRunOnTheLockConnection holds the follow-up to DB-03: with a pool of one connection
// the lock's dedicated connection is the only one, so every query of the run must go through it.
// Before the fix the run waited for a second connection for ever.
func TestMigrationsRunOnTheLockConnection(t *testing.T) {
	database := newMetadataTestDB(t)
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("db handle: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "20990101000000_t.sql"), []byte("CREATE TABLE lock_conn_probe (id INTEGER);"), 0o600); err != nil {
		t.Fatalf("write migration: %v", err)
	}

	conn, err := sqlDB.Conn(context.Background())
	if err != nil {
		t.Fatalf("conn: %v", err)
	}
	defer func() { _ = conn.Close() }()

	runner := &MigrationRunner{db: bindToConn(database, conn), migrationsPath: dir}
	files, err := runner.getMigrationFiles()
	if err != nil {
		t.Fatalf("files: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- runner.runMigrationFiles(files) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runMigrationFiles: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run waited for a second connection while the lock connection was held")
	}
	if !migrationApplied(t, runner, "20990101000000_t.sql") {
		t.Fatal("the migration was not recorded")
	}

	// The original handle must still use the pool once the lock connection is closed.
	_ = conn.Close()
	var n int64
	if err := database.Raw("SELECT COUNT(*) FROM lock_conn_probe").Scan(&n).Error; err != nil {
		t.Fatalf("the pooled handle was left on the closed lock connection: %v", err)
	}
}
