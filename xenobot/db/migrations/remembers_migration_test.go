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

const remembersMigration = "20261205120000_add_remembers.sql"

func remembersStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", remembersMigration))
	if err != nil {
		t.Fatalf("resolve the migration path: %v", err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", remembersMigration, err)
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

// TestRemembersMigrationStatements proves, without a database, what the Go runner hands to PostgreSQL
// for the Remembers migration: two idempotent switch columns on chat_presence, the lore table with its
// named primary key and items CHECK, the follow-up table with its unique key and four named CHECKs, and
// the two partial indexes, in that order, with no transaction control, no CONCURRENTLY, no NOT VALID, no
// top-level ADD CONSTRAINT, no foreign key, and a file name that sorts after the speaking migration.
func TestRemembersMigrationStatements(t *testing.T) {
	run := remembersStatements(t)
	if len(run) != 6 {
		t.Fatalf("%s gives %d statements, want 6:\n%s", remembersMigration, len(run), strings.Join(run, "\n---\n"))
	}
	for i, col := range []string{"lore_enabled", "followups_enabled"} {
		if !strings.HasPrefix(run[i], "ALTER TABLE chat_presence") ||
			!strings.Contains(run[i], "ADD COLUMN IF NOT EXISTS "+col+" BOOLEAN NOT NULL DEFAULT FALSE") {
			t.Errorf("statement %d is not the idempotent %s column:\n%s", i+1, col, run[i])
		}
	}
	if !strings.HasPrefix(run[2], "CREATE TABLE IF NOT EXISTS chat_group_lore") {
		t.Errorf("statement 3 is not an idempotent CREATE TABLE chat_group_lore:\n%s", run[2])
	}
	for _, want := range []string{
		"CONSTRAINT pk_chat_group_lore PRIMARY KEY (chat_id)",
		"CONSTRAINT chk_chat_group_lore_items CHECK (char_length(items) <= 4000)",
	} {
		if !strings.Contains(run[2], want) {
			t.Errorf("the lore table lacks %q:\n%s", want, run[2])
		}
	}
	if !strings.HasPrefix(run[3], "CREATE TABLE IF NOT EXISTS chat_followups") {
		t.Errorf("statement 4 is not an idempotent CREATE TABLE chat_followups:\n%s", run[3])
	}
	for _, want := range []string{
		"CONSTRAINT uk_chat_followups_member_day UNIQUE (chat_id, user_id, event_on)",
		"CONSTRAINT chk_chat_followups_state",
		"CONSTRAINT chk_chat_followups_attempts",
		"CONSTRAINT chk_chat_followups_what",
		"CONSTRAINT chk_chat_followups_event_on",
	} {
		if !strings.Contains(run[3], want) {
			t.Errorf("the follow-up table lacks %q:\n%s", want, run[3])
		}
	}
	if !strings.HasPrefix(run[4], "CREATE INDEX IF NOT EXISTS idx_chat_followups_due ON chat_followups (due_at) WHERE state = 'pending'") {
		t.Errorf("statement 5 is not the partial due index:\n%s", run[4])
	}
	if !strings.HasPrefix(run[5], "CREATE INDEX IF NOT EXISTS idx_chat_followups_acting ON chat_followups (claimed_at) WHERE state = 'acting'") {
		t.Errorf("statement 6 is not the partial acting index:\n%s", run[5])
	}
	for i, stmt := range run {
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "NOT VALID", "BEGIN", "COMMIT", "ROLLBACK", "ADD CONSTRAINT", "REFERENCES"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	if remembersMigration <= chatPresenceSpeakingMigration {
		t.Errorf("%s must sort after %s", remembersMigration, chatPresenceSpeakingMigration)
	}
}

// TestRemembersMigrationDefaults verifies on PostgreSQL that the Remembers migration runs twice without
// error, that a row with only its key reads every zero default, that the unique key and the named
// CHECKs refuse bad rows, and that a chat_presence row reads both new switches off.
func TestRemembersMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the remembers migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the remembers migration test on PostgreSQL")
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
		for i, stmt := range remembersStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	chat := captchaModeChatID(t)
	if err := tx.Exec(`INSERT INTO chat_group_lore (chat_id) VALUES (?)`, chat).Error; err != nil {
		t.Fatalf("insert default lore row: %v", err)
	}
	var lore struct {
		Items     string
		LastLogID int64
	}
	if err := tx.Raw(`SELECT items, last_log_id FROM chat_group_lore WHERE chat_id = ?`, chat).Scan(&lore).Error; err != nil {
		t.Fatalf("read lore defaults: %v", err)
	}
	if lore.Items != "" || lore.LastLogID != 0 {
		t.Errorf("lore defaults = %+v, want empty items and last_log_id 0", lore)
	}

	const insertFollowup = `INSERT INTO chat_followups (chat_id, user_id, message_id, what, event_on, due_at)
		VALUES (?, ?, ?, ?, ?, NOW())`
	if err := tx.Exec(insertFollowup, chat, 7, 1, "a thing", "2026-12-24").Error; err != nil {
		t.Fatalf("insert default follow-up row: %v", err)
	}
	var fu struct {
		State        string
		ClaimToken   string
		Attempts     int
		ThreadID     int64
		ClaimedAtNil bool
	}
	if err := tx.Raw(`SELECT state, claim_token, attempts, thread_id, claimed_at IS NULL AS claimed_at_nil
		FROM chat_followups WHERE chat_id = ? AND user_id = 7`, chat).Scan(&fu).Error; err != nil {
		t.Fatalf("read follow-up defaults: %v", err)
	}
	if fu.State != "pending" || fu.ClaimToken != "" || fu.Attempts != 0 || fu.ThreadID != 0 || !fu.ClaimedAtNil {
		t.Errorf("follow-up defaults = %+v, want pending, empty token, 0, 0, NULL claim", fu)
	}

	refused := func(name, stmt, sqlstate, constraint string, args ...any) {
		t.Helper()
		if err := tx.Exec("SAVEPOINT refused").Error; err != nil {
			t.Fatal(err)
		}
		err := tx.Exec(stmt, args...).Error
		if err == nil || !strings.Contains(err.Error(), "SQLSTATE "+sqlstate) || !strings.Contains(err.Error(), constraint) {
			t.Errorf("%s: err %v, want %s naming %s", name, err, sqlstate, constraint)
		}
		if err := tx.Exec("ROLLBACK TO SAVEPOINT refused").Error; err != nil {
			t.Fatal(err)
		}
	}

	refused("duplicate member and day", insertFollowup, "23505", "uk_chat_followups_member_day", chat, 7, 2, "another", "2026-12-24")
	refused("state x", `UPDATE chat_followups SET state = 'x' WHERE chat_id = ?`, "23514", "chk_chat_followups_state", chat)
	refused("attempts -1", `UPDATE chat_followups SET attempts = -1 WHERE chat_id = ?`, "23514", "chk_chat_followups_attempts", chat)
	refused("empty what", `UPDATE chat_followups SET what = '' WHERE chat_id = ?`, "23514", "chk_chat_followups_what", chat)
	refused("event_on of 8 characters", `UPDATE chat_followups SET event_on = '2026-1-1' WHERE chat_id = ?`, "23514", "chk_chat_followups_event_on", chat)
	refused("lore items of 4001 characters", `UPDATE chat_group_lore SET items = ? WHERE chat_id = ?`, "23514", "chk_chat_group_lore_items", strings.Repeat("a", 4001), chat)

	if err := tx.Exec(`INSERT INTO chat_presence (chat_id) VALUES (?)`, chat).Error; err != nil {
		t.Fatalf("insert default presence row: %v", err)
	}
	var sw struct {
		LoreEnabled      bool
		FollowupsEnabled bool
	}
	if err := tx.Raw(`SELECT lore_enabled, followups_enabled FROM chat_presence WHERE chat_id = ?`, chat).Scan(&sw).Error; err != nil {
		t.Fatalf("read presence switches: %v", err)
	}
	if sw.LoreEnabled || sw.FollowupsEnabled {
		t.Errorf("presence switches = %+v, want both false", sw)
	}
}
