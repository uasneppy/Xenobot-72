//go:build testtools

package migrations

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const slangMigration = "20261228120000_add_slang_proposals.sql"

func slangStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", slangMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", slangMigration, err)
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

// TestSlangMigrationStatements: what the runner hands to PostgreSQL is the two idempotent statements of
// group slang, and the file sorts last among its predecessors.
func TestSlangMigrationStatements(t *testing.T) {
	run := slangStatements(t)
	if len(run) != 2 {
		t.Fatalf("%s gives %d statements, want 2", slangMigration, len(run))
	}
	if !strings.Contains(run[0], "ADD COLUMN IF NOT EXISTS slang_enabled BOOLEAN NOT NULL DEFAULT FALSE") {
		t.Errorf("statement 1 is not the idempotent slang_enabled column:\n%s", run[0])
	}
	if !strings.HasPrefix(run[1], "CREATE TABLE IF NOT EXISTS chat_slang_proposals") ||
		!strings.Contains(run[1], "CONSTRAINT uk_chat_slang_proposals_term UNIQUE (chat_id, term_key)") ||
		strings.Contains(strings.ToUpper(run[1]), "REFERENCES") {
		t.Errorf("statement 2 is not the idempotent table:\n%s", run[1])
	}
	if slangMigration <= aiUsageMigration {
		t.Errorf("%s must sort after %s", slangMigration, aiUsageMigration)
	}
}

// TestSlangMigrationDefaults verifies on PostgreSQL that the statements run twice, a row with only its
// required columns is a waiting one, and the checks and the unique key hold.
func TestSlangMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the slang migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the slang migration test on PostgreSQL")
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
		for i, stmt := range slangStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}
	chat := captchaModeChatID(t)
	const insert = `INSERT INTO chat_slang_proposals (chat_id, term, term_key, meaning) VALUES (?, ?, ?, ?)`
	if err := tx.Exec(insert, chat, "kvitka", "kvitka", "a flower pot").Error; err != nil {
		t.Fatalf("insert default row: %v", err)
	}
	var state string
	if err := tx.Raw(`SELECT state FROM chat_slang_proposals WHERE chat_id = ?`, chat).Scan(&state).Error; err != nil {
		t.Fatal(err)
	}
	if state != "new" {
		t.Errorf("state default = %q, want new", state)
	}
	refusals := []struct {
		name, constraint, code, sql string
		args                        []any
	}{
		{"duplicate key", "uk_chat_slang_proposals_term", "23505", insert, []any{chat, "Kvitka", "kvitka", "another one"}},
		{"short meaning", "chk_chat_slang_proposals_meaning", "23514", insert, []any{chat, "other", "other", "no"}},
		{"short term", "chk_chat_slang_proposals_term", "23514", insert, []any{chat, "x", "x", "a meaning"}},
		{"bad state", "chk_chat_slang_proposals_state", "23514",
			`INSERT INTO chat_slang_proposals (chat_id, term, term_key, meaning, state) VALUES (?, 'ab', 'ab', 'a meaning', 'maybe')`,
			[]any{chat}},
	}
	for _, r := range refusals {
		if err := tx.SavePoint("before_refusal").Error; err != nil {
			t.Fatal(err)
		}
		err := tx.Exec(r.sql, r.args...).Error
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != r.code || pgErr.ConstraintName != r.constraint {
			t.Errorf("%s: err = %v, want %s on %s", r.name, err, r.code, r.constraint)
		}
		if err := tx.RollbackTo("before_refusal").Error; err != nil {
			t.Fatal(err)
		}
	}
}
