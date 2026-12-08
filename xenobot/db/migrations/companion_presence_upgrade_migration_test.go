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

const companionPresenceUpgradeMigration = "20261208120000_add_companion_presence_upgrade.sql"

func companionPresenceUpgradeStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", companionPresenceUpgradeMigration))
	if err != nil {
		t.Fatalf("resolve the migration path: %v", err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", companionPresenceUpgradeMigration, err)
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

// TestCompanionPresenceUpgradeMigrationStatements verifies offline what the migration runner sends to
// PostgreSQL: 9 idempotent ADD COLUMN IF NOT EXISTS statements on chat_presence, 5 NOT VALID CHECK
// constraints wrapped in duplicate_object DO blocks, and the rebuilt partial index idx_chat_presence_rituals.
func TestCompanionPresenceUpgradeMigrationStatements(t *testing.T) {
	run := companionPresenceUpgradeStatements(t)
	if len(run) != 16 {
		t.Fatalf("%s gives %d statements, want 16:\n%s",
			companionPresenceUpgradeMigration, len(run), strings.Join(run, "\n---\n"))
	}

	wantColumns := []string{
		"ADD COLUMN IF NOT EXISTS active_floor BOOLEAN NOT NULL DEFAULT false",
		"ADD COLUMN IF NOT EXISTS chime_media BOOLEAN NOT NULL DEFAULT false",
		"ADD COLUMN IF NOT EXISTS chime_media_drop BOOLEAN NOT NULL DEFAULT false",
		"ADD COLUMN IF NOT EXISTS ritual_morning_hour SMALLINT NOT NULL DEFAULT 9",
		"ADD COLUMN IF NOT EXISTS ritual_night_hour SMALLINT NOT NULL DEFAULT 22",
		"ADD COLUMN IF NOT EXISTS ritual_thread_id BIGINT NOT NULL DEFAULT 0",
		"ADD COLUMN IF NOT EXISTS weekly_digest BOOLEAN NOT NULL DEFAULT false",
		"ADD COLUMN IF NOT EXISTS digest_weekday SMALLINT NOT NULL DEFAULT 0",
		"ADD COLUMN IF NOT EXISTS digest_hour SMALLINT NOT NULL DEFAULT 20",
	}
	for i, want := range wantColumns {
		if !strings.HasPrefix(run[i], "ALTER TABLE chat_presence") || !strings.Contains(run[i], want) {
			t.Errorf("statement %d must add column (%s), got:\n%s", i+1, want, run[i])
		}
	}

	wantChecks := []struct {
		name string
		expr string
	}{
		{"chk_chat_presence_ritual_morning_hour", "CHECK (ritual_morning_hour BETWEEN 5 AND 12) NOT VALID"},
		{"chk_chat_presence_ritual_night_hour", "CHECK (ritual_night_hour BETWEEN 18 AND 23) NOT VALID"},
		{"chk_chat_presence_ritual_thread_id", "CHECK (ritual_thread_id >= 0) NOT VALID"},
		{"chk_chat_presence_digest_weekday", "CHECK (digest_weekday BETWEEN 0 AND 6) NOT VALID"},
		{"chk_chat_presence_digest_hour", "CHECK (digest_hour IN (9, 12, 18, 20, 21)) NOT VALID"},
	}
	for idx, want := range wantChecks {
		stmt := run[9+idx]
		if !strings.Contains(stmt, "DO $$") ||
			!strings.Contains(stmt, "WHEN duplicate_object THEN NULL") ||
			!strings.Contains(stmt, "ADD CONSTRAINT "+want.name) ||
			!strings.Contains(stmt, want.expr) {
			t.Errorf("statement %d must be duplicate_object-wrapped %s (%s), got:\n%s",
				10+idx, want.name, want.expr, stmt)
		}
	}

	if !strings.HasPrefix(run[14], "DROP INDEX IF EXISTS idx_chat_presence_rituals") {
		t.Errorf("statement 15 must drop idx_chat_presence_rituals, got:\n%s", run[14])
	}
	if !strings.Contains(run[15], "CREATE INDEX IF NOT EXISTS idx_chat_presence_rituals") ||
		!strings.Contains(run[15], "WHERE ritual_morning OR ritual_night OR weekly_digest") {
		t.Errorf("statement 16 must recreate idx_chat_presence_rituals covering weekly_digest, got:\n%s", run[15])
	}

	for i, stmt := range run {
		if strings.Contains(stmt, "chat_presence_media") {
			t.Errorf("statement %d must not touch chat_presence_media", i+1)
		}
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "START TRANSACTION", "COMMIT", "ROLLBACK", "REFERENCES"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	if companionPresenceUpgradeMigration <= chatConversationAuthorityMigration {
		t.Errorf("%s must sort after %s", companionPresenceUpgradeMigration, chatConversationAuthorityMigration)
	}
}

// TestCompanionPresenceUpgradeMigrationPostgres verifies on PostgreSQL that the migration runs twice
// idempotently over pre-existing chat_presence rows, populates defaults, enforces all 5 CHECK constraints,
// and rebuilds idx_chat_presence_rituals to cover weekly_digest.
func TestCompanionPresenceUpgradeMigrationPostgres(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the companion presence upgrade migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the companion presence upgrade migration test on PostgreSQL")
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
		t.Fatal("table chat_presence is missing: the migration chain must run before this test")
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

	stmts := companionPresenceUpgradeStatements(t)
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
			ActiveFloor       bool
			ChimeMedia        bool
			ChimeMediaDrop    bool
			RitualMorningHour int16
			RitualNightHour   int16
			RitualThreadID    int64
			WeeklyDigest      bool
			DigestWeekday     int16
			DigestHour        int16
		}
		if err := tx.Raw(`
			SELECT active_floor, chime_media, chime_media_drop, ritual_morning_hour,
			       ritual_night_hour, ritual_thread_id, weekly_digest, digest_weekday, digest_hour
			FROM chat_presence WHERE chat_id = ?`, chat).Scan(&row).Error; err != nil {
			t.Fatalf("read defaults for %d: %v", chat, err)
		}
		if row.ActiveFloor || row.ChimeMedia || row.ChimeMediaDrop ||
			row.RitualMorningHour != 9 || row.RitualNightHour != 22 || row.RitualThreadID != 0 ||
			row.WeeklyDigest || row.DigestWeekday != 0 || row.DigestHour != 20 {
			t.Errorf("chat %d defaults = %+v, want false/false/false/9/22/0/false/0/20", chat, row)
		}
	}

	for _, tc := range []struct {
		name       string
		stmt       string
		constraint string
	}{
		{"morning hour 4", `UPDATE chat_presence SET ritual_morning_hour = 4 WHERE chat_id = ?`, "chk_chat_presence_ritual_morning_hour"},
		{"morning hour 13", `UPDATE chat_presence SET ritual_morning_hour = 13 WHERE chat_id = ?`, "chk_chat_presence_ritual_morning_hour"},
		{"night hour 17", `UPDATE chat_presence SET ritual_night_hour = 17 WHERE chat_id = ?`, "chk_chat_presence_ritual_night_hour"},
		{"night hour 24", `UPDATE chat_presence SET ritual_night_hour = 24 WHERE chat_id = ?`, "chk_chat_presence_ritual_night_hour"},
		{"thread id -1", `UPDATE chat_presence SET ritual_thread_id = -1 WHERE chat_id = ?`, "chk_chat_presence_ritual_thread_id"},
		{"digest weekday -1", `UPDATE chat_presence SET digest_weekday = -1 WHERE chat_id = ?`, "chk_chat_presence_digest_weekday"},
		{"digest weekday 7", `UPDATE chat_presence SET digest_weekday = 7 WHERE chat_id = ?`, "chk_chat_presence_digest_weekday"},
		{"digest hour 15", `UPDATE chat_presence SET digest_hour = 15 WHERE chat_id = ?`, "chk_chat_presence_digest_hour"},
	} {
		if err := tx.Exec("SAVEPOINT refused_p45").Error; err != nil {
			t.Fatal(err)
		}
		err := tx.Exec(tc.stmt, freshChat).Error
		if err == nil || !strings.Contains(err.Error(), "SQLSTATE 23514") || !strings.Contains(err.Error(), tc.constraint) {
			t.Errorf("%s: err %v, want SQLSTATE 23514 naming %s", tc.name, err, tc.constraint)
		}
		if err := tx.Exec("ROLLBACK TO SAVEPOINT refused_p45").Error; err != nil {
			t.Fatal(err)
		}
	}

	var indexdef string
	if err := tx.Raw(`SELECT indexdef FROM pg_indexes WHERE indexname = 'idx_chat_presence_rituals'`).Scan(&indexdef).Error; err != nil {
		t.Fatalf("read idx_chat_presence_rituals: %v", err)
	}
	if !strings.Contains(indexdef, "weekly_digest") {
		t.Errorf("idx_chat_presence_rituals = %q, want partial index covering weekly_digest", indexdef)
	}
}
