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

const avoidPhrasesMigration = "20261210120000_add_avoid_phrases.sql"

func avoidPhrasesStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", avoidPhrasesMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", avoidPhrasesMigration, err)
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

// TestAvoidPhrasesMigrationStatements proves, without a database, what the runner hands to PostgreSQL:
// one idempotent ADD COLUMN with its named CHECK inline, NOT NULL with an empty default, no transaction
// control, no CONCURRENTLY, no NOT VALID, no top-level ADD CONSTRAINT, no foreign key, and a file name
// that sorts after the previous presence migration.
func TestAvoidPhrasesMigrationStatements(t *testing.T) {
	run := avoidPhrasesStatements(t)
	if len(run) != 1 {
		t.Fatalf("%s gives %d statements, want 1:\n%s", avoidPhrasesMigration, len(run), strings.Join(run, "\n---\n"))
	}
	stmt := run[0]
	if !strings.HasPrefix(stmt, "ALTER TABLE chat_presence") || !strings.Contains(stmt, "ADD COLUMN IF NOT EXISTS avoid_phrases TEXT") {
		t.Errorf("not an idempotent ADD COLUMN of avoid_phrases:\n%s", stmt)
	}
	if !strings.Contains(stmt, "NOT NULL DEFAULT ''") {
		t.Errorf("must be NOT NULL with an empty default:\n%s", stmt)
	}
	if !strings.Contains(stmt, "CONSTRAINT chk_chat_presence_avoid_phrases CHECK (char_length(avoid_phrases) <= 1600)") {
		t.Errorf("must carry the named 1600 character check inline:\n%s", stmt)
	}
	upper := strings.ToUpper(stmt)
	for _, banned := range []string{"CONCURRENTLY", "NOT VALID", "BEGIN", "COMMIT", "ROLLBACK", "ADD CONSTRAINT", "REFERENCES"} {
		if strings.Contains(upper, banned) {
			t.Errorf("statement contains %s", banned)
		}
	}
	if avoidPhrasesMigration <= "20261209130000_add_birthday_set_unix.sql" {
		t.Errorf("%s must sort after the birthday set_unix migration", avoidPhrasesMigration)
	}
}

// TestAvoidPhrasesMigrationDefaults proves, on PostgreSQL only, that the statement runs twice without
// error, that the column defaults to the empty string and that 1601 characters are refused with
// SQLSTATE 23514 naming the check while 1600 are accepted.
func TestAvoidPhrasesMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the avoid phrases migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the avoid phrases migration test on PostgreSQL")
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
	if !database.Migrator().HasTable("chat_presence") {
		t.Fatal("table chat_presence is missing: the migration chain must run before this test")
	}
	tx := database.Begin()
	if tx.Error != nil {
		t.Fatalf("begin transaction: %v", tx.Error)
	}
	defer func() { _ = tx.Rollback().Error }()

	for pass := 1; pass <= 2; pass++ {
		for i, stmt := range avoidPhrasesStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}
	chat := captchaModeChatID(t)
	if err := tx.Exec(`INSERT INTO chat_presence (chat_id) VALUES (?)`, chat).Error; err != nil {
		t.Fatalf("insert with only chat_id: %v", err)
	}
	var got string
	if err := tx.Raw(`SELECT avoid_phrases FROM chat_presence WHERE chat_id = ?`, chat).Scan(&got).Error; err != nil {
		t.Fatalf("read default: %v", err)
	}
	if got != "" {
		t.Errorf("avoid_phrases default = %q, want empty", got)
	}
	update := func(n int) error {
		// A refused statement aborts the transaction in PostgreSQL, so it runs behind a savepoint.
		if err := tx.Exec("SAVEPOINT bad_avoid").Error; err != nil {
			t.Fatalf("savepoint: %v", err)
		}
		err := tx.Exec(`UPDATE chat_presence SET avoid_phrases = ? WHERE chat_id = ?`, strings.Repeat("x", n), chat).Error
		if rollbackErr := tx.Exec("ROLLBACK TO SAVEPOINT bad_avoid").Error; rollbackErr != nil {
			t.Fatalf("roll back to savepoint: %v", rollbackErr)
		}
		return err
	}
	if err := update(1600); err != nil {
		t.Errorf("1600 characters must be accepted, got: %v", err)
	}
	if err := update(1601); err == nil {
		t.Error("1601 characters were accepted by the database")
	} else if !strings.Contains(err.Error(), "SQLSTATE 23514") || !strings.Contains(err.Error(), "chk_chat_presence_avoid_phrases") {
		t.Errorf("1601 characters failed with %v, want SQLSTATE 23514 naming chk_chat_presence_avoid_phrases", err)
	}
}
