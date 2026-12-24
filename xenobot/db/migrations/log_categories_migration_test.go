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

const logCategoriesMigration = "20261231100000_add_log_categories.sql"

func logCategoriesStatements(t *testing.T) []string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", logCategoriesMigration)) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", logCategoriesMigration, err)
	}
	runner := &MigrationRunner{}
	var run []string
	for _, stmt := range runner.splitSQLStatements(cleanSupabaseSQL(string(content))) {
		if strings.TrimSpace(stmt) == "" || isTransactionControlStatement(stmt) {
			continue
		}
		run = append(run, strings.TrimSuffix(strings.Join(strings.Fields(stripSQLComments(stmt)), " "), ";"))
	}
	return run
}

// TestLogCategoriesMigrationStatements proves, without a database, that the migration is three
// idempotent columns, with messages off by default, sorting after the newest migration before it.
func TestLogCategoriesMigrationStatements(t *testing.T) {
	want := []string{
		"ALTER TABLE log_channels ADD COLUMN IF NOT EXISTS cat_chat BOOLEAN NOT NULL DEFAULT TRUE",
		"ALTER TABLE log_channels ADD COLUMN IF NOT EXISTS cat_names BOOLEAN NOT NULL DEFAULT TRUE",
		"ALTER TABLE log_channels ADD COLUMN IF NOT EXISTS cat_messages BOOLEAN NOT NULL DEFAULT FALSE",
	}
	got := logCategoriesStatements(t)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("statements =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if logCategoriesMigration <= "20261230120000_add_ai_review.sql" {
		t.Errorf("%s must sort after the AI review migration", logCategoriesMigration)
	}
}

// TestLogCategoriesMigrationDefaults runs the statements a second time on PostgreSQL and checks that
// a row written without the new columns (one that existed before) logs chat and names and not messages.
func TestLogCategoriesMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") || os.Getenv("DATABASE_URL") == "" {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the log categories migration test on PostgreSQL")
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
		for i, stmt := range logCategoriesStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	chatID, now := captchaModeChatID(t), time.Now().UTC()
	if err := tx.Exec(`INSERT INTO chats (chat_id, chat_name, language, is_inactive, created_at, updated_at)
		VALUES (?, 'log categories test', 'en', FALSE, ?, ?)`, chatID, now, now).Error; err != nil {
		t.Fatalf("insert the chat: %v", err)
	}
	var row struct {
		CatChat     bool
		CatNames    bool
		CatMessages bool
	}
	if err := tx.Raw(`INSERT INTO log_channels (chat_id, log_channel_id, created_at, updated_at) VALUES (?, -1, ?, ?)
		RETURNING cat_chat, cat_names, cat_messages`, chatID, now, now).Scan(&row).Error; err != nil {
		t.Fatalf("insert a row without the columns: %v", err)
	}
	if !row.CatChat || !row.CatNames || row.CatMessages {
		t.Errorf("defaults = %+v, want chat and names on, messages off", row)
	}
}
