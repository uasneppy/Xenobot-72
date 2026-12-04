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

const chatConversationAuthorityMigration = "20261207120000_add_chat_conversation_authority.sql"

func chatConversationAuthorityStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", chatConversationAuthorityMigration))
	if err != nil {
		t.Fatalf("resolve the migration path: %v", err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", chatConversationAuthorityMigration, err)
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

// TestChatConversationAuthorityMigrationStatements proves, without a database, what the Go runner
// hands to PostgreSQL: drop the named audience check, drop any legacy audience checks, add the
// widened audience check (0..3) as NOT VALID, and add trust_level (0..1) idempotently, sorting
// after 20261206120000_add_shows_up.sql.
func TestChatConversationAuthorityMigrationStatements(t *testing.T) {
	run := chatConversationAuthorityStatements(t)
	if len(run) != 4 {
		t.Fatalf("%s gives %d statements, want 4:\n%s",
			chatConversationAuthorityMigration, len(run), strings.Join(run, "\n---\n"))
	}
	drop, legacy, addAudience, addTrust := run[0], run[1], run[2], run[3]
	if !strings.Contains(drop, "DROP CONSTRAINT IF EXISTS chk_chat_conversations_audience") {
		t.Errorf("statement 1 must drop chk_chat_conversations_audience, got:\n%s", drop)
	}
	if !strings.Contains(legacy, "pg_constraint") || !strings.Contains(legacy, "audience") || !strings.Contains(legacy, "DROP CONSTRAINT") {
		t.Errorf("statement 2 must drop any other audience check, got:\n%s", legacy)
	}
	if strings.Contains(legacy, "duplicate_object") {
		t.Errorf("statement 2 must not be wrapped by duplicate_object, got:\n%s", legacy)
	}
	if !strings.Contains(addAudience, "BETWEEN 0 AND 3") || !strings.Contains(addAudience, "NOT VALID") {
		t.Errorf("statement 3 must add chk_chat_conversations_audience BETWEEN 0 AND 3 NOT VALID, got:\n%s", addAudience)
	}
	if !strings.Contains(addAudience, "duplicate_object") {
		t.Errorf("statement 3 should arrive wrapped by duplicate_object rewrite, got:\n%s", addAudience)
	}
	if !strings.HasPrefix(addTrust, "ALTER TABLE chat_conversations") ||
		!strings.Contains(addTrust, "ADD COLUMN IF NOT EXISTS trust_level SMALLINT NOT NULL DEFAULT 0") ||
		!strings.Contains(addTrust, "CONSTRAINT chk_chat_conversations_trust_level CHECK (trust_level BETWEEN 0 AND 1)") {
		t.Errorf("statement 4 must add trust_level column + inline check, got:\n%s", addTrust)
	}
	if chatConversationAuthorityMigration <= showsUpMigration {
		t.Errorf("%s must sort after %s", chatConversationAuthorityMigration, showsUpMigration)
	}
}

// TestChatConversationAuthorityMigrationConstraint verifies on PostgreSQL that the migration runs
// idempotently, accepts audience 0..3 and trust_level 0..1, and rejects out-of-range values with SQLSTATE 23514.
func TestChatConversationAuthorityMigrationConstraint(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the chat authority migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the chat authority migration test on PostgreSQL")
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
	if !database.Migrator().HasTable("chat_conversations") {
		t.Fatal("table chat_conversations is missing: the migration chain must run before this test")
	}

	tx := database.Begin()
	if tx.Error != nil {
		t.Fatalf("begin transaction: %v", tx.Error)
	}
	defer func() { _ = tx.Rollback().Error }()

	run := chatConversationAuthorityStatements(t)
	for pass := 1; pass <= 2; pass++ {
		for i, stmt := range run {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	for _, audience := range []int{0, 1, 2, 3} {
		chat := captchaModeChatID(t)
		if err := tx.Exec(`INSERT INTO chat_conversations (chat_id, audience) VALUES (?, ?)`, chat, audience).Error; err != nil {
			t.Errorf("audience %d must be accepted, got: %v", audience, err)
		}
	}
	for _, trust := range []int{0, 1} {
		chat := captchaModeChatID(t)
		if err := tx.Exec(`INSERT INTO chat_conversations (chat_id, trust_level) VALUES (?, ?)`, chat, trust).Error; err != nil {
			t.Errorf("trust_level %d must be accepted, got: %v", trust, err)
		}
	}
	for _, tc := range []struct {
		name       string
		stmt       string
		constraint string
	}{
		{"audience 4", `INSERT INTO chat_conversations (chat_id, audience) VALUES (?, 4)`, "chk_chat_conversations_audience"},
		{"audience -1", `INSERT INTO chat_conversations (chat_id, audience) VALUES (?, -1)`, "chk_chat_conversations_audience"},
		{"trust_level 2", `INSERT INTO chat_conversations (chat_id, trust_level) VALUES (?, 2)`, "chk_chat_conversations_trust_level"},
		{"trust_level -1", `INSERT INTO chat_conversations (chat_id, trust_level) VALUES (?, -1)`, "chk_chat_conversations_trust_level"},
	} {
		if err := tx.Exec("SAVEPOINT refused_authority").Error; err != nil {
			t.Fatal(err)
		}
		err := tx.Exec(tc.stmt, captchaModeChatID(t)).Error
		if err == nil || !strings.Contains(err.Error(), "SQLSTATE 23514") || !strings.Contains(err.Error(), tc.constraint) {
			t.Errorf("%s: err %v, want 23514 naming %s", tc.name, err, tc.constraint)
		}
		if err := tx.Exec("ROLLBACK TO SAVEPOINT refused_authority").Error; err != nil {
			t.Fatal(err)
		}
	}
}
