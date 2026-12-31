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

	"github.com/uasneppy/Xenobot-72/xenobot/utils/holidays"
)

const holidaysMigration = "20270103120000_add_holidays.sql"

func holidaysStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", holidaysMigration))
	if err != nil {
		t.Fatalf("resolve the migration path: %v", err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", holidaysMigration, err)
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

// TestHolidaysMigrationStatements verifies offline what the runner sends: two idempotent columns, the country
// one with its named check inline, and the partial index.
func TestHolidaysMigrationStatements(t *testing.T) {
	run := holidaysStatements(t)
	if len(run) != 3 {
		t.Fatalf("%s gives %d statements, want 3:\n%s", holidaysMigration, len(run), strings.Join(run, "\n---\n"))
	}
	for i, want := range [][]string{
		{"ADD COLUMN IF NOT EXISTS holidays_enabled BOOLEAN NOT NULL DEFAULT false"},
		{"ADD COLUMN IF NOT EXISTS holiday_country VARCHAR(2) NOT NULL DEFAULT ''", "CONSTRAINT chk_chat_presence_holiday_country"},
		{"CREATE INDEX IF NOT EXISTS idx_chat_presence_holidays", "WHERE holidays_enabled"},
	} {
		for _, part := range want {
			if !strings.Contains(run[i], part) {
				t.Errorf("statement %d lacks %q:\n%s", i+1, part, run[i])
			}
		}
	}
	for _, code := range holidays.Countries {
		if !strings.Contains(run[1], "'"+code+"'") {
			t.Errorf("the check does not allow %q", code)
		}
	}
}

// TestHolidaysMigrationPostgres verifies on PostgreSQL that the migration runs twice over an existing row and that
// the named check refuses an unknown country. PostgreSQL only: it skips locally.
func TestHolidaysMigrationPostgres(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the holidays migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the holidays migration test on PostgreSQL")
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

	chat := captchaModeChatID(t)
	if err := tx.Exec(`INSERT INTO chat_presence (chat_id) VALUES (?)`, chat).Error; err != nil {
		t.Fatalf("insert a chat_presence row: %v", err)
	}
	for pass := 1; pass <= 2; pass++ {
		for i, stmt := range holidaysStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}
	var clean int64
	if err := tx.Raw(`SELECT count(*) FROM chat_presence WHERE chat_id = ? AND NOT holidays_enabled AND holiday_country = ''`, chat).Scan(&clean).Error; err != nil || clean != 1 {
		t.Fatalf("defaults: %d rows, %v", clean, err)
	}
	if err := tx.Exec(`UPDATE chat_presence SET holiday_country = 'ua' WHERE chat_id = ?`, chat).Error; err != nil {
		t.Fatalf("a known country: %v", err)
	}
	err = tx.Exec(`UPDATE chat_presence SET holiday_country = 'xx' WHERE chat_id = ?`, chat).Error
	if err == nil || !strings.Contains(err.Error(), "chk_chat_presence_holiday_country") {
		t.Errorf("an unknown country: got %v, want the named check", err)
	}
}
