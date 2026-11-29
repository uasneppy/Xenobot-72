package migrations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const captchaMuteMarkerMigration = "20261205120000_add_captcha_mute_marker.sql"

// TestCaptchaMuteMarkerMigrationStatements proves, without a database, what the Go runner hands to
// PostgreSQL for the captcha mute marker (MAL-02): one idempotent ADD COLUMN of mute_until, NOT NULL
// with a zero default, no transaction control or CONCURRENTLY, and a name that sorts after the
// presence speaking migration.
func TestCaptchaMuteMarkerMigrationStatements(t *testing.T) {
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", captchaMuteMarkerMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", captchaMuteMarkerMigration, err)
	}
	runner := &MigrationRunner{}
	var run []string
	for _, stmt := range runner.splitSQLStatements(cleanSupabaseSQL(string(content))) {
		if strings.TrimSpace(stmt) == "" || isTransactionControlStatement(stmt) {
			continue
		}
		run = append(run, stripSQLComments(stmt))
	}
	if len(run) != 1 {
		t.Fatalf("%s gives %d statements, want 1:\n%s", captchaMuteMarkerMigration, len(run), strings.Join(run, "\n---\n"))
	}
	stmt := run[0]
	if !strings.HasPrefix(stmt, "ALTER TABLE captcha_muted_users") || !strings.Contains(stmt, "ADD COLUMN IF NOT EXISTS mute_until BIGINT NOT NULL DEFAULT 0") {
		t.Errorf("statement is not the idempotent ADD COLUMN of mute_until:\n%s", stmt)
	}
	upper := strings.ToUpper(stmt)
	for _, banned := range []string{"CONCURRENTLY", "BEGIN", "COMMIT", "ROLLBACK", "ADD CONSTRAINT", "REFERENCES"} {
		if strings.Contains(upper, banned) {
			t.Errorf("statement contains %s", banned)
		}
	}
	if captchaMuteMarkerMigration <= "20261204120000_add_presence_speaking.sql" {
		t.Errorf("%s must sort after the presence speaking migration", captchaMuteMarkerMigration)
	}
}
