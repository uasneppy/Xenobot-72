package migrations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const chatPresenceSpeakingMigration = "20261204120000_add_presence_speaking.sql"

// TestChatPresenceSpeakingMigrationStatements proves, without a database, what the Go runner hands to
// PostgreSQL for the speaking migration: five idempotent ALTER TABLE chat_presence statements with their
// named CHECKs inline (the two modes and the two text limits; the boolean has none), every column NOT NULL
// with a zero-meaning default, no transaction control, no CONCURRENTLY, no NOT VALID, no top-level ADD
// CONSTRAINT, no foreign key, and a file name that sorts after the member memories migration.
func TestChatPresenceSpeakingMigrationStatements(t *testing.T) {
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", chatPresenceSpeakingMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", chatPresenceSpeakingMigration, err)
	}
	runner := &MigrationRunner{}
	var run []string
	for _, stmt := range runner.splitSQLStatements(cleanSupabaseSQL(string(content))) {
		if strings.TrimSpace(stmt) == "" || isTransactionControlStatement(stmt) {
			continue
		}
		run = append(run, stripSQLComments(stmt))
	}
	if len(run) != 5 {
		t.Fatalf("%s gives %d statements, want 5:\n%s", chatPresenceSpeakingMigration, len(run), strings.Join(run, "\n---\n"))
	}
	wantColumns := []string{"chime_mode", "tone", "voice_match", "chime_topics", "character_card"}
	wantConstraints := []string{
		"chk_chat_presence_chime_mode", "chk_chat_presence_tone", "",
		"chk_chat_presence_chime_topics", "chk_chat_presence_character_card",
	}
	for i, stmt := range run {
		if !strings.HasPrefix(stmt, "ALTER TABLE chat_presence") || !strings.Contains(stmt, "ADD COLUMN IF NOT EXISTS "+wantColumns[i]+" ") {
			t.Errorf("statement %d is not an idempotent ADD COLUMN of %s:\n%s", i+1, wantColumns[i], stmt)
		}
		if !strings.Contains(stmt, "NOT NULL DEFAULT") {
			t.Errorf("statement %d must be NOT NULL with a default:\n%s", i+1, stmt)
		}
		if wantConstraints[i] != "" && !strings.Contains(stmt, "CONSTRAINT "+wantConstraints[i]+" ") {
			t.Errorf("statement %d must carry constraint %s inline:\n%s", i+1, wantConstraints[i], stmt)
		}
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "NOT VALID", "BEGIN", "COMMIT", "ROLLBACK", "ADD CONSTRAINT", "REFERENCES"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	if chatPresenceSpeakingMigration <= "20261203120000_add_member_memories.sql" {
		t.Errorf("%s must sort after the member memories migration", chatPresenceSpeakingMigration)
	}
}
