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

const showsUpMigration = "20261206120000_add_shows_up.sql"

func showsUpStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", showsUpMigration))
	if err != nil {
		t.Fatalf("resolve the migration path: %v", err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", showsUpMigration, err)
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

// TestShowsUpMigrationStatements proves, without a database, what the Go runner hands to PostgreSQL for
// the Shows Up migration: six idempotent switch columns on chat_presence, the partial index over the groups
// with a ritual on, the reminder table with its unique key and two named CHECKs and its two partial
// indexes, and the media table with its unique key, three named CHECKs and its chat index, in that order,
// with no transaction control, no CONCURRENTLY, no NOT VALID, no top-level ADD CONSTRAINT, no foreign key,
// and a file name that sorts after every Phase 38 migration.
func TestShowsUpMigrationStatements(t *testing.T) {
	run := showsUpStatements(t)
	if len(run) != 12 {
		t.Fatalf("%s gives %d statements, want 12:\n%s", showsUpMigration, len(run), strings.Join(run, "\n---\n"))
	}
	for i, col := range []string{"react_translate", "react_remind", "react_highlight", "media_banter", "ritual_morning", "ritual_night"} {
		if !strings.HasPrefix(run[i], "ALTER TABLE chat_presence") ||
			!strings.Contains(run[i], "ADD COLUMN IF NOT EXISTS "+col+" BOOLEAN NOT NULL DEFAULT FALSE") {
			t.Errorf("statement %d is not the idempotent %s column:\n%s", i+1, col, run[i])
		}
	}
	if !strings.HasPrefix(run[6], "CREATE INDEX IF NOT EXISTS idx_chat_presence_rituals ON chat_presence (chat_id) WHERE ritual_morning OR ritual_night") {
		t.Errorf("statement 7 is not the partial ritual index:\n%s", run[6])
	}
	if !strings.HasPrefix(run[7], "CREATE TABLE IF NOT EXISTS chat_reminders") {
		t.Errorf("statement 8 is not an idempotent CREATE TABLE chat_reminders:\n%s", run[7])
	}
	for _, want := range []string{
		"CONSTRAINT uk_chat_reminders_member_msg UNIQUE (chat_id, user_id, message_id)",
		"CONSTRAINT chk_chat_reminders_state CHECK (state IN ('pending', 'acting'))",
		"CONSTRAINT chk_chat_reminders_attempts CHECK (attempts >= 0)",
	} {
		if !strings.Contains(run[7], want) {
			t.Errorf("the reminder table lacks %q:\n%s", want, run[7])
		}
	}
	if !strings.HasPrefix(run[8], "CREATE INDEX IF NOT EXISTS idx_chat_reminders_due ON chat_reminders (due_at) WHERE state = 'pending'") {
		t.Errorf("statement 9 is not the partial due index:\n%s", run[8])
	}
	if !strings.HasPrefix(run[9], "CREATE INDEX IF NOT EXISTS idx_chat_reminders_acting ON chat_reminders (claimed_at) WHERE state = 'acting'") {
		t.Errorf("statement 10 is not the partial acting index:\n%s", run[9])
	}
	if !strings.HasPrefix(run[10], "CREATE TABLE IF NOT EXISTS chat_presence_media") {
		t.Errorf("statement 11 is not an idempotent CREATE TABLE chat_presence_media:\n%s", run[10])
	}
	for _, want := range []string{
		"CONSTRAINT uk_chat_presence_media_unique UNIQUE (chat_id, file_unique_id)",
		"CONSTRAINT chk_chat_presence_media_kind CHECK (kind IN ('sticker', 'gif'))",
		"CONSTRAINT chk_chat_presence_media_file_id CHECK (char_length(file_id) BETWEEN 1 AND 255)",
		"CONSTRAINT chk_chat_presence_media_unique CHECK (char_length(file_unique_id) BETWEEN 1 AND 64)",
	} {
		if !strings.Contains(run[10], want) {
			t.Errorf("the media table lacks %q:\n%s", want, run[10])
		}
	}
	if !strings.HasPrefix(run[11], "CREATE INDEX IF NOT EXISTS idx_chat_presence_media_chat ON chat_presence_media (chat_id)") {
		t.Errorf("statement 12 is not the media chat index:\n%s", run[11])
	}
	for i, stmt := range run {
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "NOT VALID", "BEGIN", "COMMIT", "ROLLBACK", "ADD CONSTRAINT", "REFERENCES"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	for _, earlier := range []string{remembersMigration, captchaMuteMarkerMigration} {
		if showsUpMigration <= earlier {
			t.Errorf("%s must sort after %s", showsUpMigration, earlier)
		}
	}
}

// TestShowsUpMigrationDefaults verifies on PostgreSQL that the Shows Up migration runs twice without error,
// that a row with only its required columns reads every zero default, that the unique keys and the named
// CHECKs refuse bad rows, that a chat_presence row reads all six new switches off, and that the ritual
// index is partial.
func TestShowsUpMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the shows up migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the shows up migration test on PostgreSQL")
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
		for i, stmt := range showsUpStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	chat := captchaModeChatID(t)
	const insertReminder = `INSERT INTO chat_reminders (chat_id, user_id, message_id, due_at) VALUES (?, ?, ?, NOW())`
	if err := tx.Exec(insertReminder, chat, 7, 1).Error; err != nil {
		t.Fatalf("insert default reminder row: %v", err)
	}
	var rem struct {
		State        string
		ClaimToken   string
		Attempts     int
		ThreadID     int64
		ClaimedAtNil bool
	}
	if err := tx.Raw(`SELECT state, claim_token, attempts, thread_id, claimed_at IS NULL AS claimed_at_nil
		FROM chat_reminders WHERE chat_id = ? AND user_id = 7`, chat).Scan(&rem).Error; err != nil {
		t.Fatalf("read reminder defaults: %v", err)
	}
	if rem.State != "pending" || rem.ClaimToken != "" || rem.Attempts != 0 || rem.ThreadID != 0 || !rem.ClaimedAtNil {
		t.Errorf("reminder defaults = %+v, want pending, empty token, 0, 0, NULL claim", rem)
	}

	const insertMedia = `INSERT INTO chat_presence_media (chat_id, kind, file_id, file_unique_id) VALUES (?, ?, ?, ?)`
	if err := tx.Exec(insertMedia, chat, "sticker", "file-1", "unique-1").Error; err != nil {
		t.Fatalf("insert default media row: %v", err)
	}
	var media struct {
		Label   string
		AddedBy int64
	}
	if err := tx.Raw(`SELECT label, added_by FROM chat_presence_media WHERE chat_id = ?`, chat).Scan(&media).Error; err != nil {
		t.Fatalf("read media defaults: %v", err)
	}
	if media.Label != "" || media.AddedBy != 0 {
		t.Errorf("media defaults = %+v, want an empty label and added_by 0", media)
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

	refused("duplicate member and message", insertReminder, "23505", "uk_chat_reminders_member_msg", chat, 7, 1)
	refused("state x", `UPDATE chat_reminders SET state = 'x' WHERE chat_id = ?`, "23514", "chk_chat_reminders_state", chat)
	refused("attempts -1", `UPDATE chat_reminders SET attempts = -1 WHERE chat_id = ?`, "23514", "chk_chat_reminders_attempts", chat)
	refused("duplicate file_unique_id", insertMedia, "23505", "uk_chat_presence_media_unique", chat, "gif", "file-2", "unique-1")
	refused("kind png", `UPDATE chat_presence_media SET kind = 'png' WHERE chat_id = ?`, "23514", "chk_chat_presence_media_kind", chat)
	refused("empty file_id", `UPDATE chat_presence_media SET file_id = '' WHERE chat_id = ?`, "23514", "chk_chat_presence_media_file_id", chat)
	refused("file_id of 256 characters", `UPDATE chat_presence_media SET file_id = ? WHERE chat_id = ?`, "23514", "chk_chat_presence_media_file_id", strings.Repeat("a", 256), chat)
	refused("empty file_unique_id", `UPDATE chat_presence_media SET file_unique_id = '' WHERE chat_id = ?`, "23514", "chk_chat_presence_media_unique", chat)

	if err := tx.Exec(`INSERT INTO chat_presence (chat_id) VALUES (?)`, chat).Error; err != nil {
		t.Fatalf("insert default presence row: %v", err)
	}
	var sw struct {
		ReactTranslate bool
		ReactRemind    bool
		ReactHighlight bool
		MediaBanter    bool
		RitualMorning  bool
		RitualNight    bool
	}
	if err := tx.Raw(`SELECT react_translate, react_remind, react_highlight, media_banter, ritual_morning, ritual_night
		FROM chat_presence WHERE chat_id = ?`, chat).Scan(&sw).Error; err != nil {
		t.Fatalf("read presence switches: %v", err)
	}
	if sw.ReactTranslate || sw.ReactRemind || sw.ReactHighlight || sw.MediaBanter || sw.RitualMorning || sw.RitualNight {
		t.Errorf("presence switches = %+v, want all false", sw)
	}

	var indexdef string
	if err := tx.Raw(`SELECT indexdef FROM pg_indexes WHERE indexname = 'idx_chat_presence_rituals'`).Scan(&indexdef).Error; err != nil {
		t.Fatalf("read the ritual index: %v", err)
	}
	// This test reads the fully migrated schema, and a later migration (20261208120000, Phase 45) widens the
	// predicate with weekly_digest, so it asserts the part Phase 39 owns: a partial index over both ritual
	// switches. The widened form is held by TestCompanionPresenceUpgradeMigrationPostgres.
	if !strings.Contains(indexdef, "WHERE (ritual_morning OR ritual_night") {
		t.Errorf("idx_chat_presence_rituals = %q, want a partial index WHERE (ritual_morning OR ritual_night ...)", indexdef)
	}
}
