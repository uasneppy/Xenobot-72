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

const modRecordsMigration = "20261221120000_add_mod_records.sql"

func modRecordsStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", modRecordsMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", modRecordsMigration, err)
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

// TestModRecordsMigrationStatements proves, without a database, what the runner hands to
// PostgreSQL for the moderation record: the idempotent table and its three indexes, no
// CHECK, no foreign key, no transaction control, and a file name sorting after the recall
// migration.
func TestModRecordsMigrationStatements(t *testing.T) {
	run := modRecordsStatements(t)
	if len(run) != 4 {
		t.Fatalf("%s gives %d statements, want 4:\n%s", modRecordsMigration, len(run), strings.Join(run, "\n---\n"))
	}
	if !strings.HasPrefix(run[0], "CREATE TABLE IF NOT EXISTS chat_mod_records") {
		t.Errorf("statement 1 is not an idempotent CREATE TABLE chat_mod_records:\n%s", run[0])
	}
	for i, want := range []string{
		"CREATE INDEX IF NOT EXISTS idx_chat_mod_records_target ON chat_mod_records (chat_id, target_id, created_at DESC)",
		"CREATE INDEX IF NOT EXISTS idx_chat_mod_records_member ON chat_mod_records (target_id, created_at DESC)",
		"CREATE INDEX IF NOT EXISTS idx_chat_mod_records_created ON chat_mod_records (created_at)",
	} {
		if !strings.Contains(run[i+1], want) {
			t.Errorf("statement %d lacks %q:\n%s", i+2, want, run[i+1])
		}
	}
	for i, stmt := range run {
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "CHECK", "BEGIN", "COMMIT", "ROLLBACK", "ADD CONSTRAINT", "REFERENCES"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	if modRecordsMigration <= recallMigration {
		t.Errorf("%s must sort after %s", modRecordsMigration, recallMigration)
	}
}

// TestModRecordsMigrationDefaults verifies on PostgreSQL that the statements run twice
// without error, a row with no values reads every default, and reason holds 500 characters
// and no more.
func TestModRecordsMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the mod records migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the mod records migration test on PostgreSQL")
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
		for i, stmt := range modRecordsStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	var row struct {
		ID           int64
		ChatID       int64
		TargetID     int64
		TargetIsChat bool
		ActorKind    string
		ActorID      int64
		Action       string
		Source       string
		Practice     bool
		Reason       string
		UntilAt      *time.Time
		MessageID    int64
		CorrectedBy  int64
		CorrectedAt  *time.Time
		CreatedAt    time.Time
	}
	if err := tx.Raw(`INSERT INTO chat_mod_records DEFAULT VALUES RETURNING *`).Scan(&row).Error; err != nil {
		t.Fatalf("insert default row: %v", err)
	}
	if row.ID <= 0 || row.ChatID != 0 || row.TargetID != 0 || row.TargetIsChat || row.ActorKind != "" || row.ActorID != 0 ||
		row.Action != "" || row.Source != "" || row.Practice || row.Reason != "" || row.UntilAt != nil ||
		row.MessageID != 0 || row.CorrectedBy != 0 || row.CorrectedAt != nil || row.CreatedAt.IsZero() {
		t.Errorf("defaults = %+v", row)
	}

	if err := tx.Exec(`UPDATE chat_mod_records SET reason = ? WHERE id = ?`, strings.Repeat("я", 500), row.ID).Error; err != nil {
		t.Errorf("a 500-character reason was refused: %v", err)
	}
	err = tx.Exec(`UPDATE chat_mod_records SET reason = ? WHERE id = ?`, strings.Repeat("я", 501), row.ID).Error
	if err == nil || !strings.Contains(err.Error(), "SQLSTATE 22001") {
		t.Errorf("a 501-character reason: err %v, want SQLSTATE 22001", err)
	}
}
