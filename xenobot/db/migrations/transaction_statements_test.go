package migrations

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRefusedTransactionStatements holds DB-09: the runner refuses a top-level START TRANSACTION,
// END or ROLLBACK, which scripts/migrate_psql.sh would pass to psql (or refuses itself), while a
// PL/pgSQL END inside a function body is untouched and no applied migration file holds a refused
// statement.
func TestRefusedTransactionStatements(t *testing.T) {
	runner := &MigrationRunner{}
	for _, stmt := range []string{"ROLLBACK", "rollback work", "END", "end transaction", "START TRANSACTION", "-- note\nABORT"} {
		if !isRefusedTransactionStatement(stmt) {
			t.Errorf("%q is not refused", stmt)
		}
	}
	for _, stmt := range []string{"BEGIN", "COMMIT", "CREATE TABLE t (id int)", "ALTER TABLE t ADD COLUMN x int"} {
		if isRefusedTransactionStatement(stmt) {
			t.Errorf("%q is refused", stmt)
		}
	}

	body := "CREATE FUNCTION f() RETURNS trigger AS $$\nBEGIN\n  RETURN NEW;\nEND;\n$$ LANGUAGE plpgsql;\n"
	for _, stmt := range runner.splitSQLStatements(body) {
		if isRefusedTransactionStatement(stmt) {
			t.Fatalf("the PL/pgSQL END of a function body was refused: %q", stmt)
		}
	}

	files, err := filepath.Glob(filepath.Join("..", "..", "..", "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("list migration files: %v (%d files)", err, len(files))
	}
	for _, file := range files {
		content, err := os.ReadFile(file) // #nosec G304 - test reads the repository's own migrations
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range runner.splitSQLStatements(cleanSupabaseSQL(string(content))) {
			if isRefusedTransactionStatement(stmt) {
				t.Errorf("%s holds a refused top-level statement %q", filepath.Base(file), transactionStatementWord(stmt))
			}
		}
	}
}
