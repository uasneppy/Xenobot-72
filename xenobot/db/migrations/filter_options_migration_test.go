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

const filterOptionsMigration = "20261222120000_add_filter_options.sql"

func filterOptionsStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", filterOptionsMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", filterOptionsMigration, err)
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

// TestFilterOptionsMigrationStatements proves, without a database, what the runner hands to
// PostgreSQL: an idempotent table and an idempotent column, no constraint added on its own, no
// transaction control, and a file name sorting after the moderation record.
func TestFilterOptionsMigrationStatements(t *testing.T) {
	run := filterOptionsStatements(t)
	want := []string{
		"CREATE TABLE IF NOT EXISTS chat_filter_options",
		"ALTER TABLE ai_spam_settings ADD COLUMN IF NOT EXISTS delete_images BOOLEAN NOT NULL DEFAULT FALSE",
	}
	if len(run) != len(want) {
		t.Fatalf("%s gives %d statements, want %d:\n%s", filterOptionsMigration, len(run), len(want), strings.Join(run, "\n---\n"))
	}
	for i, stmt := range run {
		if !strings.HasPrefix(strings.TrimSpace(stmt), want[i]) {
			t.Errorf("statement %d does not start with %q:\n%s", i+1, want[i], stmt)
		}
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "BEGIN", "COMMIT", "ROLLBACK", "ADD CONSTRAINT", "REFERENCES"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	if filterOptionsMigration <= modRecordsMigration {
		t.Errorf("%s must sort after %s", filterOptionsMigration, modRecordsMigration)
	}
}

// TestFilterOptionsMigrationDefaults verifies on PostgreSQL that the statements run twice without
// error and that a row and a filter switch written with the key alone read off.
func TestFilterOptionsMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the filter options migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the filter options migration test on PostgreSQL")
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

	// The second statement alters the AI spam table of an earlier migration.
	if err := tx.Exec(`CREATE TABLE IF NOT EXISTS ai_spam_settings (id BIGSERIAL PRIMARY KEY, chat_id BIGINT NOT NULL UNIQUE)`).Error; err != nil {
		t.Fatalf("prepare ai_spam_settings: %v", err)
	}
	// On the migrated database the row's chat must exist; the test is about the default, and the transaction is rolled back.
	if err := tx.Exec(`ALTER TABLE ai_spam_settings DROP CONSTRAINT IF EXISTS fk_ai_spam_settings_chat`).Error; err != nil {
		t.Fatalf("drop the chat foreign key: %v", err)
	}
	for pass := 1; pass <= 2; pass++ {
		for i, stmt := range filterOptionsStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	chatID := -time.Now().UnixNano()
	var row struct {
		CatchDisguised bool
		UpdatedBy      int64
		UpdatedAt      time.Time
	}
	if err := tx.Raw(`INSERT INTO chat_filter_options (chat_id) VALUES (?) RETURNING *`, chatID).Scan(&row).Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	if row.CatchDisguised || row.UpdatedBy != 0 || row.UpdatedAt.IsZero() {
		t.Errorf("defaults = %+v", row)
	}
	var deleteImages bool
	if err := tx.Raw(`INSERT INTO ai_spam_settings (chat_id) VALUES (?) RETURNING delete_images`, chatID).Scan(&deleteImages).Error; err != nil {
		t.Fatalf("insert AI spam row: %v", err)
	}
	if deleteImages {
		t.Errorf("delete_images defaults to true, want false")
	}
}
