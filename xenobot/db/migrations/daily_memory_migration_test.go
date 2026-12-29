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

const dailyMemoryMigration = "20270101120000_add_daily_memory.sql"

func dailyMemoryStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", dailyMemoryMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", dailyMemoryMigration, err)
	}
	runner := &MigrationRunner{}
	var run []string
	for _, stmt := range runner.splitSQLStatements(cleanSupabaseSQL(string(content))) {
		if strings.TrimSpace(stmt) == "" || isTransactionControlStatement(stmt) {
			continue
		}
		run = append(run, strings.TrimSpace(stripSQLComments(stmt)))
	}
	return run
}

// TestDailyMemoryMigrationStatements proves, without a database, what the runner hands to PostgreSQL for
// the daily memory: only idempotent columns, tables and indexes, with named constraints and nothing that
// needs to run outside a transaction.
func TestDailyMemoryMigrationStatements(t *testing.T) {
	run := dailyMemoryStatements(t)
	if len(run) != 14 {
		t.Fatalf("%s gives %d statements, want 14:\n%s", dailyMemoryMigration, len(run), strings.Join(run, "\n---\n"))
	}
	all := strings.Join(run, "\n")
	for _, want := range []string{
		"ADD COLUMN IF NOT EXISTS days_enabled BOOLEAN NOT NULL DEFAULT FALSE",
		"ADD COLUMN IF NOT EXISTS days_writer VARCHAR(16) NOT NULL DEFAULT ''",
		"ADD COLUMN IF NOT EXISTS plans_enabled BOOLEAN NOT NULL DEFAULT FALSE",
		"ADD COLUMN IF NOT EXISTS ritual_memory BOOLEAN NOT NULL DEFAULT FALSE",
		"CONSTRAINT uk_chat_days_date UNIQUE (chat_id, kind, day)",
		"CONSTRAINT chk_chat_day_points_text",
		"CONSTRAINT pk_chat_day_links PRIMARY KEY (point_id, kind, ref)",
		"CONSTRAINT pk_chat_memory_optouts PRIMARY KEY (chat_id, user_id)",
		"ON chat_day_links (ref) WHERE kind = 'a'",
		"ON chat_plans (due_at) WHERE state = 'pending'",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("%s lacks %q", dailyMemoryMigration, want)
		}
	}
	for i, stmt := range run {
		if !strings.Contains(stmt, "IF NOT EXISTS") {
			t.Errorf("statement %d is not idempotent:\n%s", i+1, stmt)
		}
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "NOT VALID", "BEGIN", "COMMIT", "ROLLBACK", "ADD CONSTRAINT", "REFERENCES"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	if dailyMemoryMigration <= "20261231110000_add_federation_ban_records.sql" {
		t.Errorf("%s must sort after the migrations before it", dailyMemoryMigration)
	}
}

// TestDailyMemoryMigrationDefaults verifies on PostgreSQL that the statements run twice, rows with only
// their keys read the defaults, and the constraints refuse what they name.
func TestDailyMemoryMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the daily memory migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the daily memory migration test on PostgreSQL")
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
		for i, stmt := range dailyMemoryStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}
	exec := func(stmt string, args ...any) {
		t.Helper()
		if err := tx.Exec(stmt, args...).Error; err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	chat := captchaModeChatID(t)

	exec(`INSERT INTO chat_conversations (chat_id, provider) VALUES (?, 'anthropic')`, chat)
	exec(`INSERT INTO chat_presence (chat_id) VALUES (?)`, chat)
	var switches struct {
		DaysEnabled  bool
		DaysWriter   string
		PlansEnabled bool
		RitualMemory bool
	}
	if err := tx.Raw(`SELECT c.days_enabled, c.days_writer, p.plans_enabled, p.ritual_memory FROM chat_conversations c JOIN chat_presence p ON p.chat_id = c.chat_id WHERE c.chat_id = ?`, chat).Scan(&switches).Error; err != nil {
		t.Fatalf("read switches: %v", err)
	}
	if switches.DaysEnabled || switches.DaysWriter != "" || switches.PlansEnabled || switches.RitualMemory {
		t.Errorf("switch defaults = %+v, want all off and no writer", switches)
	}

	exec(`INSERT INTO chat_days (chat_id, kind, day) VALUES (?, 'day', '2026-12-25')`, chat)
	var day struct {
		Days      int
		Mood      string
		Messages  int
		LastLogID int64
	}
	if err := tx.Raw(`SELECT days, mood, messages, last_log_id FROM chat_days WHERE chat_id = ?`, chat).Scan(&day).Error; err != nil {
		t.Fatalf("read day defaults: %v", err)
	}
	if day.Days != 1 || day.Mood != "" || day.Messages != 0 || day.LastLogID != 0 {
		t.Errorf("day defaults = %+v", day)
	}
	exec(`INSERT INTO chat_day_points (chat_id, day_id, text) VALUES (?, 1, ?)`, chat, strings.Repeat("є", 200))
	exec(`INSERT INTO chat_day_links (point_id, chat_id, kind, ref) VALUES (1, ?, 'a', 5)`, chat)
	exec(`INSERT INTO chat_memory_optouts (chat_id, user_id) VALUES (?, 5)`, chat)
	exec(`INSERT INTO chat_plans (chat_id, what, on_day, next, due_at) VALUES (?, 'hike', '2027-01-02', 'before', NOW())`, chat)
	var plan struct {
		State     string
		AtTime    string
		SourceIds string
		Attempts  int
	}
	if err := tx.Raw(`SELECT state, at_time, source_ids, attempts FROM chat_plans WHERE chat_id = ?`, chat).Scan(&plan).Error; err != nil {
		t.Fatalf("read plan defaults: %v", err)
	}
	if plan.State != "pending" || plan.AtTime != "" || plan.SourceIds != "[]" || plan.Attempts != 0 {
		t.Errorf("plan defaults = %+v", plan)
	}

	refused := func(name, stmt, sqlstate, constraint string, args ...any) {
		t.Helper()
		if err := tx.Exec("SAVEPOINT refused_days").Error; err != nil {
			t.Fatal(err)
		}
		err := tx.Exec(stmt, args...).Error
		if err == nil || !strings.Contains(err.Error(), "SQLSTATE "+sqlstate) || !strings.Contains(err.Error(), constraint) {
			t.Errorf("%s: err %v, want %s naming %s", name, err, sqlstate, constraint)
		}
		if err := tx.Exec("ROLLBACK TO SAVEPOINT refused_days").Error; err != nil {
			t.Fatal(err)
		}
	}
	refused("a second day of one date", `INSERT INTO chat_days (chat_id, kind, day) VALUES (?, 'day', '2026-12-25')`, "23505", "uk_chat_days_date", chat)
	refused("an unknown kind", `INSERT INTO chat_days (chat_id, kind, day) VALUES (?, 'week', '2026-12-25')`, "23514", "chk_chat_days_kind", chat)
	refused("a point of 201 characters", `INSERT INTO chat_day_points (chat_id, day_id, text) VALUES (?, 1, ?)`, "23514", "chk_chat_day_points_text", chat, strings.Repeat("є", 201))
	refused("an empty point", `INSERT INTO chat_day_points (chat_id, day_id, text) VALUES (?, 1, '')`, "23514", "chk_chat_day_points_text", chat)
	refused("a second link", `INSERT INTO chat_day_links (point_id, chat_id, kind, ref) VALUES (1, ?, 'a', 5)`, "23505", "pk_chat_day_links", chat)
	refused("a second opt-out", `INSERT INTO chat_memory_optouts (chat_id, user_id) VALUES (?, 5)`, "23505", "pk_chat_memory_optouts", chat)
	refused("a plan of two letters", `INSERT INTO chat_plans (chat_id, what, on_day, next, due_at) VALUES (?, 'ab', '2027-01-02', 'before', NOW())`, "23514", "chk_chat_plans_what", chat)
	refused("an unknown next line", `INSERT INTO chat_plans (chat_id, what, on_day, next, due_at) VALUES (?, 'hike', '2027-01-02', 'later', NOW())`, "23514", "chk_chat_plans_next", chat)
}
