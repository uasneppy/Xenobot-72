//go:build testtools

package migrations

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const correctionsMigration = "20261223120000_add_corrections_and_reports.sql"

func correctionsStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", correctionsMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", correctionsMigration, err)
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

// TestCorrectionsMigrationStatements proves, without a database, what the runner hands to
// PostgreSQL: idempotent statements, no foreign key, no constraint added on its own, no transaction
// control, and a file name sorting after the filter options.
func TestCorrectionsMigrationStatements(t *testing.T) {
	run := correctionsStatements(t)
	if len(run) == 0 {
		t.Fatal("no statements")
	}
	for i, stmt := range run {
		upper := strings.ToUpper(stmt)
		if !strings.Contains(upper, "IF NOT EXISTS") {
			t.Errorf("statement %d is not idempotent:\n%s", i+1, stmt)
		}
		for _, banned := range []string{"CONCURRENTLY", "BEGIN", "COMMIT", "ROLLBACK", "ADD CONSTRAINT", "REFERENCES"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	if correctionsMigration <= filterOptionsMigration {
		t.Errorf("%s must sort after %s", correctionsMigration, filterOptionsMigration)
	}
}

// TestCorrectionsMigrationDefaults verifies on PostgreSQL that the statements run twice without
// error, that the new columns read their defaults and that the checks and the one-open-report index
// refuse what they must.
func TestCorrectionsMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the corrections migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the corrections migration test on PostgreSQL")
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

	// Two statements alter tables of earlier migrations.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS ai_spam_settings (id BIGSERIAL PRIMARY KEY, chat_id BIGINT NOT NULL UNIQUE)`,
		`CREATE TABLE IF NOT EXISTS report_chat_settings (id BIGSERIAL PRIMARY KEY, chat_id BIGINT NOT NULL UNIQUE)`,
		// On the migrated database the row's chat must exist; the transaction is rolled back.
		`ALTER TABLE ai_spam_settings DROP CONSTRAINT IF EXISTS fk_ai_spam_settings_chat`,
		`ALTER TABLE report_chat_settings DROP CONSTRAINT IF EXISTS fk_report_chat_settings_chat`,
	} {
		if err := tx.Exec(stmt).Error; err != nil {
			t.Fatalf("prepare: %v", err)
		}
	}
	for pass := 1; pass <= 2; pass++ {
		for i, stmt := range correctionsStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	chatID := -time.Now().UnixNano()
	var modes struct{ Practice, Improve bool }
	if err := tx.Raw(`INSERT INTO ai_spam_settings (chat_id) VALUES (?) RETURNING practice, improve`, chatID).Scan(&modes).Error; err != nil {
		t.Fatalf("insert AI spam row: %v", err)
	}
	if modes.Practice || modes.Improve {
		t.Errorf("AI spam defaults = %+v, want both off", modes)
	}
	var pingAfter int
	if err := tx.Raw(`INSERT INTO report_chat_settings (chat_id) VALUES (?) RETURNING ping_after`, chatID).Scan(&pingAfter).Error; err != nil {
		t.Fatalf("insert report settings: %v", err)
	}
	if pingAfter != 1 {
		t.Errorf("ping_after defaults to %d, want 1", pingAfter)
	}

	const report = `INSERT INTO chat_reports (chat_id, message_id, target_id) VALUES (?, 5, 1)`
	if err := tx.Exec(report, chatID).Error; err != nil {
		t.Fatalf("insert report: %v", err)
	}
	// refused runs the statement under a savepoint and wants the named violation.
	refused := func(code, constraint, stmt string, args ...any) {
		t.Helper()
		if err := tx.SavePoint("sp").Error; err != nil {
			t.Fatal(err)
		}
		err := tx.Exec(stmt, args...).Error
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != code || pgErr.ConstraintName != constraint {
			t.Errorf("%s: err %v, want %s on %s", stmt, err, code, constraint)
		}
		if err := tx.RollbackTo("sp").Error; err != nil {
			t.Fatal(err)
		}
	}
	refused("23505", "uk_chat_reports_open", report, chatID)
	refused("23514", "chk_chat_reports_state", `UPDATE chat_reports SET state = 'x' WHERE chat_id = ?`, chatID)
	refused("23514", "chk_report_chat_settings_ping_after", `UPDATE report_chat_settings SET ping_after = 6 WHERE chat_id = ?`, chatID)
	refused("23514", "chk_report_chat_settings_ping_after", `UPDATE report_chat_settings SET ping_after = 0 WHERE chat_id = ?`, chatID)
	refused("23514", "chk_chat_spam_marks_verdict",
		`INSERT INTO chat_spam_marks (chat_id, fingerprint, verdict) VALUES (?, repeat('a', 32), 'ugly')`, chatID)
	refused("23514", "chk_chat_mod_evidence_label",
		`INSERT INTO chat_mod_evidence (record_id, chat_id, label, expires_at) VALUES (1, ?, 'ugly', NOW())`, chatID)

	// A closed report leaves the message free to be reported again.
	if err := tx.Exec(`UPDATE chat_reports SET state = 'closed' WHERE chat_id = ?`, chatID).Error; err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := tx.Exec(report, chatID).Error; err != nil {
		t.Errorf("a new report after closing: %v", err)
	}
}
