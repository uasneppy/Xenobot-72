package migrations

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const lockdownGroupAlertMigration = "20261230110000_add_lockdown_group_alert.sql"

func lockdownGroupAlertStatements(t *testing.T) []string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", lockdownGroupAlertMigration)) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", lockdownGroupAlertMigration, err)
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

// TestLockdownGroupAlertMigrationStatements proves, without a database, what the runner hands to
// PostgreSQL: each of the two checks is dropped before it is added again with 'group', because an add over
// the old check would change nothing and say nothing.
func TestLockdownGroupAlertMigrationStatements(t *testing.T) {
	run := lockdownGroupAlertStatements(t)
	if len(run) != 4 {
		t.Fatalf("%s gives %d statements, want 4:\n%s", lockdownGroupAlertMigration, len(run), strings.Join(run, "\n---\n"))
	}
	for i, want := range []struct{ table, name, column string }{
		{"chat_lockdown_alerts", "chk_chat_lockdown_alert_dest", "dest"},
		{"chat_lockdown_ban_runs", "chk_chat_lockdown_ban_run_dest", "card_dest"},
	} {
		drop, add := run[2*i], run[2*i+1]
		if !strings.Contains(drop, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT IF EXISTS %s", want.table, want.name)) {
			t.Errorf("statement %d must drop %s, got:\n%s", 2*i+1, want.name, drop)
		}
		if !strings.Contains(add, "ADD CONSTRAINT "+want.name) || !strings.Contains(add, "duplicate_object") ||
			!strings.Contains(add, fmt.Sprintf("CHECK (%s IN ('staff', 'log', 'group')) NOT VALID", want.column)) {
			t.Errorf("statement %d must add %s with the group, got:\n%s", 2*i+2, want.name, add)
		}
	}
}

// TestLockdownGroupAlertMigrationConstraint runs the migration twice on PostgreSQL and checks that both
// columns take the three destinations and refuse any other with SQLSTATE 23514.
func TestLockdownGroupAlertMigrationConstraint(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") || os.Getenv("DATABASE_URL") == "" {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the lockdown group alert migration test on PostgreSQL")
	}
	database, err := gorm.Open(postgres.Open(os.Getenv("DATABASE_URL")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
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
		for i, stmt := range lockdownGroupAlertStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	var lockdownID int64
	chat := captchaModeChatID(t)
	if err := tx.Raw(`INSERT INTO chat_lockdowns (chat_id, started_by, pre_permissions, locked_permissions, state)
		VALUES (?, 1, '{}', '{}', 'active') RETURNING id`, chat).Scan(&lockdownID).Error; err != nil {
		t.Fatalf("insert a lockdown: %v", err)
	}
	for _, column := range []struct{ insert, name string }{
		{`INSERT INTO chat_lockdown_alerts (lockdown_id, chat_id, kind, dest, dest_chat_id) VALUES (?, ?, 'alert', ?, -1)`, "chk_chat_lockdown_alert_dest"},
		{`INSERT INTO chat_lockdown_ban_runs (lockdown_id, chat_id, started_by, state, card_dest) VALUES (?, ?, 1, 'done', ?)`, "chk_chat_lockdown_ban_run_dest"},
	} {
		for _, dest := range []string{"staff", "log", "group"} {
			if err := tx.Exec(column.insert, lockdownID, chat, dest).Error; err != nil {
				t.Fatalf("%s must accept %q: %v", column.name, dest, err)
			}
		}
		if err := tx.Exec("SAVEPOINT refused").Error; err != nil {
			t.Fatal(err)
		}
		err := tx.Exec(column.insert, lockdownID, chat, "other").Error
		if err == nil || !strings.Contains(err.Error(), "SQLSTATE 23514") || !strings.Contains(err.Error(), column.name) {
			t.Errorf("destination other: err %v, want 23514 naming %s", err, column.name)
		}
		if err := tx.Exec("ROLLBACK TO SAVEPOINT refused").Error; err != nil {
			t.Fatal(err)
		}
	}
}
