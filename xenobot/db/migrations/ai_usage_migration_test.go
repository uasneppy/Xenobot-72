//go:build testtools

package migrations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const aiUsageMigration = "20261226120000_add_ai_usage.sql"

func aiUsageStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", aiUsageMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", aiUsageMigration, err)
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

// TestAIUsageMigrationStatements proves, without a database, what the runner hands to PostgreSQL:
// an idempotent table and index, no transaction control and no foreign key.
func TestAIUsageMigrationStatements(t *testing.T) {
	run := aiUsageStatements(t)
	want := []string{"CREATE TABLE IF NOT EXISTS ai_usage_daily", "CREATE INDEX IF NOT EXISTS idx_ai_usage_daily_day"}
	if len(run) != len(want) {
		t.Fatalf("%s gives %d statements, want %d:\n%s", aiUsageMigration, len(run), len(want), strings.Join(run, "\n---\n"))
	}
	for i, stmt := range run {
		if !strings.HasPrefix(strings.TrimSpace(stmt), want[i]) {
			t.Errorf("statement %d does not start with %q:\n%s", i+1, want[i], stmt)
		}
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "BEGIN", "COMMIT", "ROLLBACK", "REFERENCES"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	if aiUsageMigration <= newcomersMigration {
		t.Errorf("%s must sort after %s", aiUsageMigration, newcomersMigration)
	}
}

// TestAIUsageMigrationDefaults verifies on PostgreSQL that the statements run twice without error,
// that counts default to zero and that a second row of one chat, day, lane and provider adds up
// through the conflict the bot upserts on.
func TestAIUsageMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the AI usage migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the AI usage migration test on PostgreSQL")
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
		for i, stmt := range aiUsageStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	insert := `INSERT INTO ai_usage_daily (chat_id, day, lane, provider) VALUES (?, '2026-12-22', 'brief', 'google')
		ON CONFLICT (chat_id, day, lane, provider) DO UPDATE SET calls = ai_usage_daily.calls + 1
		RETURNING calls, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens`
	var row struct {
		Calls, InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens int64
	}
	chatID := -time.Now().UnixNano()
	for want := int64(0); want < 2; want++ {
		if err := tx.Raw(insert, chatID).Scan(&row).Error; err != nil {
			t.Fatalf("upsert: %v", err)
		}
		if row.Calls != want || row.InputTokens+row.OutputTokens+row.CacheReadTokens+row.CacheWriteTokens != 0 {
			t.Errorf("row = %+v, want %d calls and no tokens", row, want)
		}
	}
}
