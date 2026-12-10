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

const longMemoryMigration = "20261211120000_add_summaries_and_lorebook.sql"

func longMemoryStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", longMemoryMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", longMemoryMigration, err)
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

// TestLongMemoryMigrationStatements proves, without a database, what the runner hands to
// PostgreSQL for Phase 49: an idempotent summaries_enabled boolean column on chat_presence,
// idempotent chat_topic_summaries and chat_lorebook tables with their named keys and CHECKs, no
// transaction control, no CONCURRENTLY, no NOT VALID, no top-level ADD CONSTRAINT, no foreign key,
// and a file name sorting after the avoid_phrases migration.
func TestLongMemoryMigrationStatements(t *testing.T) {
	run := longMemoryStatements(t)
	if len(run) != 3 {
		t.Fatalf("%s gives %d statements, want 3:\n%s", longMemoryMigration, len(run), strings.Join(run, "\n---\n"))
	}
	if !strings.HasPrefix(run[0], "ALTER TABLE chat_presence") ||
		!strings.Contains(run[0], "ADD COLUMN IF NOT EXISTS summaries_enabled BOOLEAN NOT NULL DEFAULT FALSE") {
		t.Errorf("statement 1 is not the idempotent summaries_enabled column:\n%s", run[0])
	}
	if !strings.HasPrefix(run[1], "CREATE TABLE IF NOT EXISTS chat_topic_summaries") {
		t.Errorf("statement 2 is not an idempotent CREATE TABLE chat_topic_summaries:\n%s", run[1])
	}
	for _, want := range []string{
		"CONSTRAINT pk_chat_topic_summaries PRIMARY KEY (chat_id, thread_id)",
		"CONSTRAINT chk_chat_topic_summaries_summary CHECK (char_length(summary) <= 1500)",
	} {
		if !strings.Contains(run[1], want) {
			t.Errorf("chat_topic_summaries lacks %q:\n%s", want, run[1])
		}
	}
	if !strings.HasPrefix(run[2], "CREATE TABLE IF NOT EXISTS chat_lorebook") {
		t.Errorf("statement 3 is not an idempotent CREATE TABLE chat_lorebook:\n%s", run[2])
	}
	for _, want := range []string{
		"CONSTRAINT chk_chat_lorebook_title",
		"CONSTRAINT chk_chat_lorebook_logic",
		"CONSTRAINT chk_chat_lorebook_content",
		"CONSTRAINT chk_chat_lorebook_chance_pct",
		"CONSTRAINT chk_chat_lorebook_sticky",
		"CONSTRAINT chk_chat_lorebook_cooldown",
		"CONSTRAINT chk_chat_lorebook_delay",
		"CONSTRAINT uk_chat_lorebook_title UNIQUE (chat_id, title)",
	} {
		if !strings.Contains(run[2], want) {
			t.Errorf("chat_lorebook lacks %q:\n%s", want, run[2])
		}
	}
	for i, stmt := range run {
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "NOT VALID", "BEGIN", "COMMIT", "ROLLBACK", "ADD CONSTRAINT", "REFERENCES"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	if longMemoryMigration <= avoidPhrasesMigration {
		t.Errorf("%s must sort after %s", longMemoryMigration, avoidPhrasesMigration)
	}
}

// TestLongMemoryMigrationDefaults verifies on PostgreSQL that the Phase 49 statements run twice
// without error, rows with only their required keys read every default, and each CHECK and unique
// constraint fails with SQLSTATE 23514 or 23505 naming the constraint.
func TestLongMemoryMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the long memory migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the long memory migration test on PostgreSQL")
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
		for i, stmt := range longMemoryStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	chat := captchaModeChatID(t)
	if err := tx.Exec(`INSERT INTO chat_presence (chat_id) VALUES (?)`, chat).Error; err != nil {
		t.Fatalf("insert default presence row: %v", err)
	}
	var summariesOn bool
	if err := tx.Raw(`SELECT summaries_enabled FROM chat_presence WHERE chat_id = ?`, chat).Scan(&summariesOn).Error; err != nil {
		t.Fatalf("read summaries_enabled: %v", err)
	}
	if summariesOn {
		t.Error("summaries_enabled default = true, want false")
	}

	if err := tx.Exec(`INSERT INTO chat_topic_summaries (chat_id) VALUES (?)`, chat).Error; err != nil {
		t.Fatalf("insert default summary row: %v", err)
	}
	var sum struct {
		ThreadID  int64
		Summary   string
		LastLogID int64
	}
	if err := tx.Raw(`SELECT thread_id, summary, last_log_id FROM chat_topic_summaries WHERE chat_id = ?`, chat).Scan(&sum).Error; err != nil {
		t.Fatalf("read summary defaults: %v", err)
	}
	if sum.ThreadID != 0 || sum.Summary != "" || sum.LastLogID != 0 {
		t.Errorf("summary defaults = %+v, want 0/empty/0", sum)
	}

	if err := tx.Exec(`INSERT INTO chat_lorebook (chat_id, title, content) VALUES (?, 'bunker', 'voice room')`, chat).Error; err != nil {
		t.Fatalf("insert default lorebook row: %v", err)
	}
	var lb struct {
		Keys          string
		SecondaryKeys string
		Logic         int
		Always        bool
		ChancePct     int
		Sticky        int
		Cooldown      int
		Delay         int
		Enabled       bool
		CreatedBy     int64
	}
	if err := tx.Raw(`SELECT keys, secondary_keys, logic, always, chance_pct, sticky, cooldown, delay, enabled, created_by
		FROM chat_lorebook WHERE chat_id = ? AND title = 'bunker'`, chat).Scan(&lb).Error; err != nil {
		t.Fatalf("read lorebook defaults: %v", err)
	}
	if lb.Keys != "" || lb.SecondaryKeys != "" || lb.Logic != 0 || lb.Always ||
		lb.ChancePct != 100 || lb.Sticky != 0 || lb.Cooldown != 0 || lb.Delay != 0 || !lb.Enabled || lb.CreatedBy != 0 {
		t.Errorf("lorebook defaults = %+v", lb)
	}

	refused := func(name, stmt, sqlstate, constraint string, args ...any) {
		t.Helper()
		if err := tx.Exec("SAVEPOINT refused_lm").Error; err != nil {
			t.Fatal(err)
		}
		err := tx.Exec(stmt, args...).Error
		if err == nil || !strings.Contains(err.Error(), "SQLSTATE "+sqlstate) || !strings.Contains(err.Error(), constraint) {
			t.Errorf("%s: err %v, want %s naming %s", name, err, sqlstate, constraint)
		}
		if err := tx.Exec("ROLLBACK TO SAVEPOINT refused_lm").Error; err != nil {
			t.Fatal(err)
		}
	}

	refused("summary 1501 chars", `UPDATE chat_topic_summaries SET summary = ? WHERE chat_id = ?`, "23514", "chk_chat_topic_summaries_summary", strings.Repeat("a", 1501), chat)
	refused("duplicate lorebook title", `INSERT INTO chat_lorebook (chat_id, title, content) VALUES (?, 'bunker', 'other')`, "23505", "uk_chat_lorebook_title", chat)
	refused("empty title", `INSERT INTO chat_lorebook (chat_id, title, content) VALUES (?, '', 'x')`, "23514", "chk_chat_lorebook_title", chat)
	refused("title 41 chars", `INSERT INTO chat_lorebook (chat_id, title, content) VALUES (?, ?, 'x')`, "23514", "chk_chat_lorebook_title", chat, strings.Repeat("t", 41))
	refused("logic 3", `UPDATE chat_lorebook SET logic = 3 WHERE chat_id = ?`, "23514", "chk_chat_lorebook_logic", chat)
	refused("empty content", `UPDATE chat_lorebook SET content = '' WHERE chat_id = ?`, "23514", "chk_chat_lorebook_content", chat)
	refused("content 1001 chars", `UPDATE chat_lorebook SET content = ? WHERE chat_id = ?`, "23514", "chk_chat_lorebook_content", strings.Repeat("c", 1001), chat)
	refused("chance 0", `UPDATE chat_lorebook SET chance_pct = 0 WHERE chat_id = ?`, "23514", "chk_chat_lorebook_chance_pct", chat)
	refused("chance 101", `UPDATE chat_lorebook SET chance_pct = 101 WHERE chat_id = ?`, "23514", "chk_chat_lorebook_chance_pct", chat)
	refused("sticky 51", `UPDATE chat_lorebook SET sticky = 51 WHERE chat_id = ?`, "23514", "chk_chat_lorebook_sticky", chat)
	refused("cooldown 51", `UPDATE chat_lorebook SET cooldown = 51 WHERE chat_id = ?`, "23514", "chk_chat_lorebook_cooldown", chat)
	refused("delay 51", `UPDATE chat_lorebook SET delay = 51 WHERE chat_id = ?`, "23514", "chk_chat_lorebook_delay", chat)
}
