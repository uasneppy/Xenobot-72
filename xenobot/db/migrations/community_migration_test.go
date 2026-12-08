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

const communityMigration = "20261209120000_add_birthdays_and_milestones.sql"

func communityStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", communityMigration))
	if err != nil {
		t.Fatalf("resolve the migration path: %v", err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", communityMigration, err)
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

// TestCommunityMigrationStatements verifies offline what the migration runner sends to PostgreSQL: exactly ten
// idempotent statements (four columns, the hour check, the partial index, three tables and the date index), no
// transaction control, no concurrent index build and no foreign key.
func TestCommunityMigrationStatements(t *testing.T) {
	run := communityStatements(t)
	if len(run) != 10 {
		t.Fatalf("%s gives %d statements, want 10:\n%s", communityMigration, len(run), strings.Join(run, "\n---\n"))
	}
	if !strings.HasPrefix(run[0], "ALTER TABLE chat_presence") ||
		!strings.Contains(run[0], "ADD COLUMN IF NOT EXISTS birthdays_enabled BOOLEAN NOT NULL DEFAULT false") {
		t.Errorf("statement 1 must add birthdays_enabled with default false, got:\n%s", run[0])
	}
	var hourChecks, birthdayIndex, tables, dateIndex int
	for _, stmt := range run {
		if strings.Contains(stmt, "chk_chat_presence_birthday_hour") && strings.Contains(stmt, "duplicate_object") {
			hourChecks++
		}
		if strings.Contains(stmt, "CREATE INDEX IF NOT EXISTS idx_chat_presence_birthdays") && strings.Contains(stmt, "WHERE birthdays_enabled") {
			birthdayIndex++
		}
		if strings.Contains(stmt, "CREATE INDEX IF NOT EXISTS idx_chat_member_birthdays_day") {
			dateIndex++
		}
	}
	for _, name := range []string{"chat_member_birthdays", "chat_milestones", "chat_member_activity"} {
		for _, stmt := range run {
			if strings.HasPrefix(stmt, "CREATE TABLE IF NOT EXISTS "+name+" ") || strings.HasPrefix(stmt, "CREATE TABLE IF NOT EXISTS "+name+"(") {
				tables++
			}
		}
	}
	if hourChecks != 1 || birthdayIndex != 1 || dateIndex != 1 || tables != 3 {
		t.Errorf("want 1 hour check, 1 partial birthdays index, 1 date index and 3 tables, got %d, %d, %d and %d", hourChecks, birthdayIndex, dateIndex, tables)
	}
	for i, stmt := range run {
		upper := strings.ToUpper(stmt)
		banned := []string{"CONCURRENTLY", "START TRANSACTION", "COMMIT", "ROLLBACK", "REFERENCES"}
		for _, word := range banned {
			if strings.Contains(upper, word) {
				t.Errorf("statement %d contains %s", i+1, word)
			}
		}
		// The hand-written DO block legitimately contains BEGIN; a top-level BEGIN does not belong.
		if strings.HasPrefix(strings.TrimSpace(upper), "BEGIN") {
			t.Errorf("statement %d is a top-level BEGIN", i+1)
		}
	}
	if communityMigration <= roomMemoryMigration {
		t.Errorf("%s must sort after %s", communityMigration, roomMemoryMigration)
	}
}

// TestCommunityMigrationPostgres verifies on PostgreSQL that the migration runs twice idempotently over a
// pre-existing chat_presence row, that the switches default to false and the hour to 9, and that the named
// checks and keys of the three new tables refuse what they must. PostgreSQL only: it skips locally.
func TestCommunityMigrationPostgres(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the community migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the community migration test on PostgreSQL")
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
		t.Fatalf("table chat_presence is missing: the migration chain must run before this test")
	}

	tx := database.Begin()
	if tx.Error != nil {
		t.Fatalf("begin transaction: %v", tx.Error)
	}
	defer func() { _ = tx.Rollback().Error }()

	existingChat := captchaModeChatID(t)
	if err := tx.Exec(`INSERT INTO chat_presence (chat_id) VALUES (?)`, existingChat).Error; err != nil {
		t.Fatalf("insert pre-existing chat_presence row: %v", err)
	}

	stmts := communityStatements(t)
	for pass := 1; pass <= 2; pass++ {
		for i, stmt := range stmts {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	freshChat := captchaModeChatID(t)
	if err := tx.Exec(`INSERT INTO chat_presence (chat_id) VALUES (?)`, freshChat).Error; err != nil {
		t.Fatalf("insert fresh chat_presence row: %v", err)
	}
	for _, chat := range []int64{existingChat, freshChat} {
		var row struct {
			BirthdaysEnabled   bool
			BirthdayHour       int
			MilestonesEnabled  bool
			WelcomeBackEnabled bool
		}
		q := `SELECT birthdays_enabled AS birthdays_enabled, birthday_hour AS birthday_hour, milestones_enabled AS milestones_enabled, welcome_back_enabled AS welcome_back_enabled FROM chat_presence WHERE chat_id = ?`
		if err := tx.Raw(q, chat).Scan(&row).Error; err != nil {
			t.Fatalf("read the new columns for %d: %v", chat, err)
		}
		if row.BirthdaysEnabled || row.MilestonesEnabled || row.WelcomeBackEnabled || row.BirthdayHour != 9 {
			t.Errorf("chat %d: got %+v, want every switch false and hour 9", chat, row)
		}
	}

	// refused runs one statement in a savepoint, so a refusal does not abort the surrounding transaction.
	refused := func(name, sqlText, sqlstate, constraint string, args ...any) {
		t.Helper()
		if err := tx.Exec("SAVEPOINT community_probe").Error; err != nil {
			t.Fatalf("%s: savepoint: %v", name, err)
		}
		err := tx.Exec(sqlText, args...).Error
		if rbErr := tx.Exec("ROLLBACK TO SAVEPOINT community_probe").Error; rbErr != nil {
			t.Fatalf("%s: rollback to savepoint: %v", name, rbErr)
		}
		if err == nil {
			t.Errorf("%s: statement succeeded, want SQLSTATE %s", name, sqlstate)
			return
		}
		if !strings.Contains(err.Error(), "SQLSTATE "+sqlstate) || !strings.Contains(err.Error(), constraint) {
			t.Errorf("%s: got %v, want SQLSTATE %s naming %s", name, err, sqlstate, constraint)
		}
	}

	refused("birthday_hour 13", `UPDATE chat_presence SET birthday_hour = 13 WHERE chat_id = ?`, "23514", "chk_chat_presence_birthday_hour", freshChat)
	refused("birthday_hour 5", `UPDATE chat_presence SET birthday_hour = 5 WHERE chat_id = ?`, "23514", "chk_chat_presence_birthday_hour", freshChat)
	if err := tx.Exec(`UPDATE chat_presence SET birthday_hour = 0 WHERE chat_id = ?`, freshChat).Error; err != nil {
		t.Errorf("birthday_hour 0 must be accepted (it reads as 9): %v", err)
	}

	member := captchaModeChatID(t)
	refused("birthday 02-30", `INSERT INTO chat_member_birthdays (chat_id, user_id, birth_month, birth_day) VALUES (?, 1, 2, 30)`, "23514", "chk_chat_member_birthdays_date", member)
	refused("birthday 13-01", `INSERT INTO chat_member_birthdays (chat_id, user_id, birth_month, birth_day) VALUES (?, 1, 13, 1)`, "23514", "chk_chat_member_birthdays_month", member)
	if err := tx.Exec(`INSERT INTO chat_member_birthdays (chat_id, user_id, birth_month, birth_day) VALUES (?, 1, 2, 29)`, member).Error; err != nil {
		t.Fatalf("02-29 must be accepted: %v", err)
	}
	refused("birthday duplicate", `INSERT INTO chat_member_birthdays (chat_id, user_id, birth_month, birth_day) VALUES (?, 1, 3, 4)`, "23505", "pk_chat_member_birthdays", member)
	refused("milestone -1", `INSERT INTO chat_milestones (chat_id, high_water) VALUES (?, -1)`, "23514", "chk_chat_milestones_high_water", member)
	refused("activity -1", `INSERT INTO chat_member_activity (chat_id, user_id, active_days) VALUES (?, 1, -1)`, "23514", "chk_chat_member_activity_days", member)
}
