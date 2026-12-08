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

const birthdaySetUnixMigration = "20261209130000_add_birthday_set_unix.sql"

func birthdaySetUnixStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", birthdaySetUnixMigration))
	if err != nil {
		t.Fatalf("resolve the migration path: %v", err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", birthdaySetUnixMigration, err)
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

// TestBirthdaySetUnixMigrationStatements verifies offline that the migration is one idempotent ADD COLUMN with a zero
// default, no transaction control, and that it sorts after the migration that created the table.
func TestBirthdaySetUnixMigrationStatements(t *testing.T) {
	run := birthdaySetUnixStatements(t)
	if len(run) != 1 {
		t.Fatalf("%s gives %d statements, want 1:\n%s", birthdaySetUnixMigration, len(run), strings.Join(run, "\n---\n"))
	}
	stmt := run[0]
	if !strings.HasPrefix(stmt, "ALTER TABLE chat_member_birthdays") ||
		!strings.Contains(stmt, "ADD COLUMN IF NOT EXISTS set_unix BIGINT NOT NULL DEFAULT 0") {
		t.Errorf("the statement must add set_unix BIGINT NOT NULL DEFAULT 0 idempotently, got:\n%s", stmt)
	}
	if birthdaySetUnixMigration <= communityMigration {
		t.Errorf("%s must sort after %s", birthdaySetUnixMigration, communityMigration)
	}
}

// TestBirthdaySetUnixMigrationPostgres verifies on PostgreSQL that the statement runs twice, that a row written before
// it reads 0 and that a row written with a value keeps it. PostgreSQL only: it skips locally.
func TestBirthdaySetUnixMigrationPostgres(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the birthday set_unix migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the birthday set_unix migration test on PostgreSQL")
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
	if !database.Migrator().HasTable("chat_member_birthdays") {
		t.Fatalf("table chat_member_birthdays is missing: the migration chain must run before this test")
	}
	tx := database.Begin()
	if tx.Error != nil {
		t.Fatalf("begin transaction: %v", tx.Error)
	}
	defer func() { _ = tx.Rollback().Error }()

	chat := captchaModeChatID(t)
	for pass := 1; pass <= 2; pass++ {
		for i, stmt := range birthdaySetUnixStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}
	if err := tx.Exec(`INSERT INTO chat_member_birthdays (chat_id, user_id, birth_month, birth_day) VALUES (?, 1, 3, 14)`, chat).Error; err != nil {
		t.Fatalf("insert a row that omits set_unix: %v", err)
	}
	if err := tx.Exec(`INSERT INTO chat_member_birthdays (chat_id, user_id, birth_month, birth_day, set_unix) VALUES (?, 2, 3, 14, 1234567890)`, chat).Error; err != nil {
		t.Fatalf("insert a row with set_unix: %v", err)
	}
	var got []int64
	if err := tx.Raw(`SELECT set_unix FROM chat_member_birthdays WHERE chat_id = ? ORDER BY user_id`, chat).Scan(&got).Error; err != nil {
		t.Fatalf("read set_unix: %v", err)
	}
	if len(got) != 2 || got[0] != 0 || got[1] != 1234567890 {
		t.Errorf("set_unix = %v, want [0 1234567890]", got)
	}
}
