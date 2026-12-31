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

const adminGuardMigration = "20270102120000_add_admin_guard.sql"

func adminGuardStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", adminGuardMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", adminGuardMigration, err)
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

// TestAdminGuardMigrationStatements proves, without a database, what the runner hands to
// PostgreSQL: two idempotent tables with no foreign key and no transaction control, in a file
// whose name sorts after the daily memory.
func TestAdminGuardMigrationStatements(t *testing.T) {
	run := adminGuardStatements(t)
	want := []string{
		"CREATE TABLE IF NOT EXISTS chat_admin_guard (",
		"CREATE TABLE IF NOT EXISTS chat_admin_guard_pauses (",
	}
	if len(run) != len(want) {
		t.Fatalf("%s gives %d statements, want %d:\n%s", adminGuardMigration, len(run), len(want), strings.Join(run, "\n---\n"))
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
	if adminGuardMigration <= dailyMemoryMigration {
		t.Errorf("%s must sort after %s", adminGuardMigration, dailyMemoryMigration)
	}
}

// TestAdminGuardMigrationDefaults verifies on PostgreSQL that the statements run twice without
// error, that rows written with their keys alone read off and zero, and that one admin has one
// pause in a chat.
func TestAdminGuardMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the admin guard migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the admin guard migration test on PostgreSQL")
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
		for i, stmt := range adminGuardStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	chatID := -time.Now().UnixNano()
	var guard struct {
		Enabled   bool
		UpdatedBy int64
		UpdatedAt time.Time
	}
	if err := tx.Raw(`INSERT INTO chat_admin_guard (chat_id) VALUES (?) RETURNING *`, chatID).Scan(&guard).Error; err != nil {
		t.Fatalf("insert the switch: %v", err)
	}
	if guard.Enabled || guard.UpdatedBy != 0 || guard.UpdatedAt.IsZero() {
		t.Errorf("switch defaults = %+v", guard)
	}
	const insertPause = `INSERT INTO chat_admin_guard_pauses (chat_id, user_id) VALUES (?, 1) RETURNING removed, created_at`
	var pause struct {
		Removed   int
		CreatedAt time.Time
	}
	if err := tx.Raw(insertPause, chatID).Scan(&pause).Error; err != nil {
		t.Fatalf("insert the pause: %v", err)
	}
	if pause.Removed != 0 || pause.CreatedAt.IsZero() {
		t.Errorf("pause defaults = %+v", pause)
	}
	var pgErr *pgconn.PgError
	if err := tx.Exec(insertPause, chatID).Error; !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Errorf("second pause of one admin = %v, want a unique violation", err)
	}
}
