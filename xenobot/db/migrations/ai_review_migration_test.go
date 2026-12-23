//go:build testtools

package migrations

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const aiReviewMigration = "20261230120000_add_ai_review.sql"

func aiReviewStatements(t *testing.T) []string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", aiReviewMigration)) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", aiReviewMigration, err)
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

// TestAIReviewMigrationStatements proves, without a database, that the migration is two idempotent columns
// with an empty default and one idempotent index, and that it sorts after the newest migration before it.
func TestAIReviewMigrationStatements(t *testing.T) {
	want := []string{
		"ALTER TABLE chat_mod_records ADD COLUMN IF NOT EXISTS ai_category VARCHAR(16) NOT NULL DEFAULT ''",
		"ALTER TABLE chat_mod_records ADD COLUMN IF NOT EXISTS ai_certainty VARCHAR(8) NOT NULL DEFAULT ''",
		"CREATE INDEX IF NOT EXISTS idx_chat_mod_records_chat ON chat_mod_records (chat_id, created_at DESC, id DESC)",
	}
	if got := aiReviewStatements(t); !slices.Equal(got, want) {
		t.Errorf("statements:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if aiReviewMigration <= lockdownGroupAlertMigration {
		t.Errorf("%s must sort after %s", aiReviewMigration, lockdownGroupAlertMigration)
	}
}

// TestAIReviewMigrationDefaults proves on PostgreSQL that the statements run a second time and that a row
// written without the columns, an older replica's, reads both empty.
func TestAIReviewMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") || os.Getenv("DATABASE_URL") == "" {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the AI review migration test on PostgreSQL")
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
	for i, stmt := range aiReviewStatements(t) {
		if err := tx.Exec(stmt).Error; err != nil {
			t.Fatalf("second run: statement %d failed: %v", i+1, err)
		}
	}
	var row struct{ AICategory, AICertainty string }
	if err := tx.Raw(`INSERT INTO chat_mod_records DEFAULT VALUES
		RETURNING ai_category AS ai_category, ai_certainty AS ai_certainty`).Scan(&row).Error; err != nil {
		t.Fatalf("insert a row without the columns: %v", err)
	}
	if row.AICategory != "" || row.AICertainty != "" {
		t.Errorf("defaults = %+v, want both empty", row)
	}
	if err := tx.Exec(`UPDATE chat_mod_records SET ai_category = 'link_spam', ai_certainty = 'unsure'`).Error; err != nil {
		t.Errorf("the longest values were refused: %v", err)
	}
}
