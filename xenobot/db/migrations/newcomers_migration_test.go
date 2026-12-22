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

const newcomersMigration = "20261224130000_add_newcomers.sql"

func newcomersStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", newcomersMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", newcomersMigration, err)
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

// TestNewcomersMigrationStatements proves, without a database, what the runner hands to
// PostgreSQL: idempotent tables and index, no transaction control, sorted after the last file.
func TestNewcomersMigrationStatements(t *testing.T) {
	run := newcomersStatements(t)
	want := []string{
		"CREATE TABLE IF NOT EXISTS chat_newcomer_settings",
		"CREATE TABLE IF NOT EXISTS chat_newcomers",
		"CREATE INDEX IF NOT EXISTS idx_chat_newcomers_joined",
	}
	if len(run) != len(want) {
		t.Fatalf("%s gives %d statements, want %d:\n%s", newcomersMigration, len(run), len(want), strings.Join(run, "\n---\n"))
	}
	for i, stmt := range run {
		if !strings.HasPrefix(strings.TrimSpace(stmt), want[i]) {
			t.Errorf("statement %d does not start with %q:\n%s", i+1, want[i], stmt)
		}
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "BEGIN", "COMMIT", "ROLLBACK", "REFERENCES"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	if newcomersMigration <= "20261224122000_add_record_overturned.sql" {
		t.Errorf("%s must sort after the moderation records' files", newcomersMigration)
	}
}

// TestNewcomersMigrationDefaults verifies on PostgreSQL that the statements run twice without
// error, that rows written with their keys alone read off and untrusted, and that the repeat
// action is bounded.
func TestNewcomersMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the newcomers migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the newcomers migration test on PostgreSQL")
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

	for pass := 1; pass <= 2; pass++ {
		for i, stmt := range newcomersStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	chatID := -time.Now().UnixNano()
	var settings struct {
		NoLinks      bool
		RepeatAction int
		UpdatedAt    time.Time
	}
	if err := tx.Raw(`INSERT INTO chat_newcomer_settings (chat_id) VALUES (?) RETURNING *`, chatID).Scan(&settings).Error; err != nil {
		t.Fatalf("insert settings: %v", err)
	}
	if settings.NoLinks || settings.RepeatAction != 0 || settings.UpdatedAt.IsZero() {
		t.Errorf("settings defaults = %+v", settings)
	}
	var row struct {
		CleanMessages int
		LastMessageID int64
		Wrote         bool
		TrustedAt     *time.Time
	}
	if err := tx.Raw(`INSERT INTO chat_newcomers (chat_id, user_id, joined_at) VALUES (?, 1, NOW()) RETURNING *`, chatID).Scan(&row).Error; err != nil {
		t.Fatalf("insert a member: %v", err)
	}
	if row.CleanMessages != 0 || row.LastMessageID != 0 || row.Wrote || row.TrustedAt != nil {
		t.Errorf("member defaults = %+v", row)
	}
	// Last: the failure aborts the transaction.
	err = tx.Exec(`UPDATE chat_newcomer_settings SET repeat_action = 3 WHERE chat_id = ?`, chatID).Error
	if err == nil || !strings.Contains(err.Error(), "chk_chat_newcomer_settings_repeat") {
		t.Errorf("repeat_action 3: err = %v, want the check's violation", err)
	}
}
