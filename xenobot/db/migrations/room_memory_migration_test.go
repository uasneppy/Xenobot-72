//go:build testtools

package migrations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const roomMemoryMigration = "20261208130000_add_room_memory_and_user_index.sql"

func roomMemoryStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", roomMemoryMigration))
	if err != nil {
		t.Fatalf("resolve the migration path: %v", err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", roomMemoryMigration, err)
	}
	runner := &MigrationRunner{}
	var run []string
	for _, stmt := range runner.splitSQLStatements(cleanSupabaseSQL(string(content))) {
		if strings.TrimSpace(stmt) == "" || isTransactionControlStatement(stmt) {
			continue
		}
		run = append(run, stripSQLComments(stmt))
	}
	return run
}

// TestRoomMemoryMigrationStatements verifies offline what the migration runner sends to PostgreSQL: exactly two
// idempotent statements (the opt-in switch column and the user lookup index), no transaction control and no
// concurrent index build.
func TestRoomMemoryMigrationStatements(t *testing.T) {
	run := roomMemoryStatements(t)
	if len(run) != 2 {
		t.Fatalf("%s gives %d statements, want 2:\n%s", roomMemoryMigration, len(run), strings.Join(run, "\n---\n"))
	}
	if !strings.HasPrefix(run[0], "ALTER TABLE chat_presence") ||
		!strings.Contains(run[0], "ADD COLUMN IF NOT EXISTS room_memory_enabled BOOLEAN NOT NULL DEFAULT false") {
		t.Errorf("statement 1 must add room_memory_enabled with default false, got:\n%s", run[0])
	}
	if !strings.Contains(run[1], "CREATE INDEX IF NOT EXISTS idx_chat_member_memories_user") ||
		!strings.Contains(run[1], "ON chat_member_memories (user_id, chat_id)") {
		t.Errorf("statement 2 must create idx_chat_member_memories_user on (user_id, chat_id), got:\n%s", run[1])
	}
	for i, stmt := range run {
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "BEGIN", "START TRANSACTION", "COMMIT", "ROLLBACK", "REFERENCES"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	if roomMemoryMigration <= companionPresenceUpgradeMigration {
		t.Errorf("%s must sort after %s", roomMemoryMigration, companionPresenceUpgradeMigration)
	}
}

// TestRoomMemoryMigrationPostgres verifies on PostgreSQL that the migration runs twice idempotently over
// pre-existing chat_presence rows, that room_memory_enabled defaults to false for old and new rows, and that
// idx_chat_member_memories_user exists on (user_id, chat_id). PostgreSQL only: it skips locally.
func TestRoomMemoryMigrationPostgres(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the room memory migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the room memory migration test on PostgreSQL")
	}
	database, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open PostgreSQL: %v", err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("get PostgreSQL handle: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, table := range []string{"chat_presence", "chat_member_memories"} {
		if !database.Migrator().HasTable(table) {
			t.Fatalf("table %s is missing: the migration chain must run before this test", table)
		}
	}

	tx := database.Begin()
	if tx.Error != nil {
		t.Fatalf("begin transaction: %v", tx.Error)
	}
	defer func() { _ = tx.Rollback().Error }()

	existingChat := captchaModeChatID(t)
	if err := tx.Exec(`INSERT INTO chat_presence (chat_id) VALUES (?)`, existingChat).Error; err != nil {
		t.Fatalf("insert pre-existing chat_presence row: %v", err)
	}

	stmts := roomMemoryStatements(t)
	for pass := 1; pass <= 2; pass++ {
		for i, stmt := range stmts {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	freshChat := captchaModeChatID(t)
	if err := tx.Exec(`INSERT INTO chat_presence (chat_id) VALUES (?)`, freshChat).Error; err != nil {
		t.Fatalf("insert fresh chat_presence row: %v", err)
	}
	for _, chat := range []int64{existingChat, freshChat} {
		var on bool
		if err := tx.Raw(`SELECT room_memory_enabled FROM chat_presence WHERE chat_id = ?`, chat).Scan(&on).Error; err != nil {
			t.Fatalf("read room_memory_enabled for %d: %v", chat, err)
		}
		if on {
			t.Errorf("chat %d: room_memory_enabled = true, want the default false", chat)
		}
	}

	var indexdef string
	if err := tx.Raw(`SELECT indexdef FROM pg_indexes WHERE indexname = 'idx_chat_member_memories_user'`).Scan(&indexdef).Error; err != nil {
		t.Fatalf("read idx_chat_member_memories_user: %v", err)
	}
	if !strings.Contains(indexdef, "chat_member_memories") || !strings.Contains(indexdef, "(user_id, chat_id)") {
		t.Errorf("idx_chat_member_memories_user = %q, want an index on (user_id, chat_id)", indexdef)
	}
}
