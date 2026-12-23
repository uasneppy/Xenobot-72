//go:build testtools

package migrations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const blacklistMatchModeMigration = "20261230100000_add_blacklist_match_mode.sql"

// blacklistMatchModeStatement is the one statement the runner hands to PostgreSQL.
func blacklistMatchModeStatement(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", blacklistMatchModeMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", blacklistMatchModeMigration, err)
	}
	runner := &MigrationRunner{}
	var run []string
	for _, stmt := range runner.splitSQLStatements(cleanSupabaseSQL(string(content))) {
		if strings.TrimSpace(stmt) == "" || isTransactionControlStatement(stmt) {
			continue
		}
		run = append(run, strings.Join(strings.Fields(stripSQLComments(stmt)), " "))
	}
	if len(run) != 1 {
		t.Fatalf("%s gives %d statements, want 1:\n%s", blacklistMatchModeMigration, len(run), strings.Join(run, "\n---\n"))
	}
	return run[0]
}

// TestBlacklistMatchModeMigrationStatements proves, without a database, that the migration is one
// idempotent column whose default is the old meaning, with its check inline, and that it sorts after the
// newest migration before it.
func TestBlacklistMatchModeMigrationStatements(t *testing.T) {
	const want = "ALTER TABLE blacklists ADD COLUMN IF NOT EXISTS match_mode SMALLINT NOT NULL DEFAULT 0 " +
		"CONSTRAINT chk_blacklists_match_mode CHECK (match_mode = 0 OR match_mode BETWEEN 4 AND 7)"
	if got := strings.TrimSuffix(blacklistMatchModeStatement(t), ";"); got != want {
		t.Errorf("statement = %s\nwant %s", got, want)
	}
	if blacklistMatchModeMigration <= "20261228120000_add_slang_proposals.sql" {
		t.Errorf("%s must sort after the slang proposals", blacklistMatchModeMigration)
	}
}

// TestBlacklistMatchModeMigrationDefaults proves on PostgreSQL that the statement runs a second time, that a
// row written without the column (an older replica's) reads 0, and that only the modes an entry can have are
// stored.
func TestBlacklistMatchModeMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the blacklist match mode migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the blacklist match mode migration test on PostgreSQL")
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

	tx := database.Begin()
	if tx.Error != nil {
		t.Fatalf("begin transaction: %v", tx.Error)
	}
	defer func() { _ = tx.Rollback().Error }()
	if err := tx.Exec(blacklistMatchModeStatement(t)).Error; err != nil {
		t.Fatalf("second run: %v", err)
	}

	chatID, now := captchaModeChatID(t), time.Now().UTC()
	if err := tx.Exec(`INSERT INTO chats (chat_id, chat_name, language, is_inactive, created_at, updated_at)
		VALUES (?, 'match mode test', 'en', FALSE, ?, ?)`, chatID, now, now).Error; err != nil {
		t.Fatalf("insert the chat: %v", err)
	}
	mode := -1
	if err := tx.Raw(`INSERT INTO blacklists (chat_id, word, created_at, updated_at) VALUES (?, 'probe', ?, ?)
		RETURNING match_mode`, chatID, now, now).Scan(&mode).Error; err != nil {
		t.Fatalf("insert a row without the column: %v", err)
	}
	if mode != 0 {
		t.Errorf("match_mode defaults to %d, want 0", mode)
	}
	for value := -1; value <= 8; value++ {
		if err := tx.Exec("SAVEPOINT mode_probe").Error; err != nil {
			t.Fatalf("savepoint: %v", err)
		}
		err := tx.Exec("UPDATE blacklists SET match_mode = ? WHERE chat_id = ?", value, chatID).Error
		if rollbackErr := tx.Exec("ROLLBACK TO SAVEPOINT mode_probe").Error; rollbackErr != nil {
			t.Fatalf("roll back to savepoint: %v", rollbackErr)
		}
		switch valid := value == 0 || (value >= 4 && value <= 7); {
		case valid && err != nil:
			t.Errorf("match_mode %d must be accepted, got %v", value, err)
		case !valid && (err == nil || !strings.Contains(err.Error(), "SQLSTATE 23514") || !strings.Contains(err.Error(), "chk_blacklists_match_mode")):
			t.Errorf("match_mode %d failed with %v, want SQLSTATE 23514 naming chk_blacklists_match_mode", value, err)
		}
	}
}
