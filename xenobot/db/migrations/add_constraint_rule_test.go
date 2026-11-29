package migrations

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// psqlRules is the Perl file scripts/migrate_psql.sh applies its shared migration rules with.
const psqlRules = "../../../scripts/migrate_psql_rules.pl"

// runPsqlRules runs scripts/migrate_psql_rules.pl in mode with sql on standard input. Perl is part of
// every runner image CI uses (ubuntu), so a missing perl fails the test rather than skipping it.
func runPsqlRules(t *testing.T, mode, sql string) (string, error) {
	t.Helper()
	perl, err := exec.LookPath("perl")
	if err != nil {
		t.Fatalf("perl is required to compare the psql migration rules: %v", err)
	}
	cmd := exec.Command(perl, psqlRules, mode) // #nosec G204 -- fixed script, test input on stdin
	cmd.Stdin = strings.NewReader(sql)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil && stderr.Len() > 0 {
		return string(out), &psqlRulesError{msg: stderr.String(), err: err}
	}
	return string(out), err
}

type psqlRulesError struct {
	msg string
	err error
}

func (e *psqlRulesError) Error() string { return strings.TrimSpace(e.msg) + ": " + e.err.Error() }

func goAddConstraintStatements(sql string) []string {
	var out []string
	for _, m := range addConstraintMatches(sql) {
		out = append(out, sql[m[0]:m[1]])
	}
	return out
}

func psqlAddConstraintStatements(t *testing.T, sql string) []string {
	t.Helper()
	raw, err := runPsqlRules(t, "matches", sql)
	if err != nil {
		t.Fatalf("migrate_psql_rules.pl matches: %v", err)
	}
	var out []string
	for _, s := range strings.Split(raw, "\x00") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// TestAddConstraintRuleMatchesPsql holds the Go runner and scripts/migrate_psql.sh to one ADD CONSTRAINT
// rule (DB-09): for every file in migrations/ and for the edge cases below, the statements the runner
// wraps in a duplicate-tolerant DO block are exactly the ones the psql script's rule wraps, and the two
// rewrites produce the same text.
func TestAddConstraintRuleMatchesPsql(t *testing.T) {
	files, err := filepath.Glob("../../../migrations/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no migration files found: %v", err)
	}
	total := 0
	for _, file := range files {
		content, err := os.ReadFile(file) // #nosec G304 -- repository migration files
		if err != nil {
			t.Fatal(err)
		}
		sql := string(content)
		goStmts := goAddConstraintStatements(sql)
		psqlStmts := psqlAddConstraintStatements(t, sql)
		if !slices.Equal(goStmts, psqlStmts) {
			t.Errorf("%s: runner wraps %d statements, psql script %d\nrunner: %q\npsql:   %q",
				filepath.Base(file), len(goStmts), len(psqlStmts), goStmts, psqlStmts)
			continue
		}
		total += len(goStmts)
		wrapped, err := runPsqlRules(t, "wrap", sql)
		if err != nil {
			t.Fatalf("%s: migrate_psql_rules.pl wrap: %v", filepath.Base(file), err)
		}
		if wrapped != wrapAddConstraints(sql) {
			t.Errorf("%s: the psql rewrite differs from the runner's", filepath.Base(file))
		}
	}
	if total == 0 {
		t.Fatal("no ADD CONSTRAINT statement was wrapped in any migration")
	}

	cases := []struct {
		name string
		sql  string
		want []string
	}{
		{"plain", "ALTER TABLE t ADD CONSTRAINT c CHECK (x > 0);", []string{"ALTER TABLE t ADD CONSTRAINT c CHECK (x > 0);"}},
		{"lower case, multi-line", "alter table t\nadd constraint c\nunique (x);", []string{"alter table t\nadd constraint c\nunique (x);"}},
		{"ONLY is not wrapped", "ALTER TABLE ONLY t ADD CONSTRAINT c CHECK (x > 0);", nil},
		{"indented is not wrapped", "  ALTER TABLE t ADD CONSTRAINT c CHECK (x > 0);", nil},
		{"mid-line is not wrapped", "SELECT 1; ALTER TABLE t ADD CONSTRAINT c CHECK (x > 0);", nil},
		{"inside a line comment", "-- ALTER TABLE t ADD CONSTRAINT c CHECK (x > 0);\nSELECT 1;", nil},
		{"inside a block comment", "/*\nALTER TABLE t ADD CONSTRAINT c CHECK (x > 0);\n*/\nSELECT 1;", nil},
		{"inside a dollar block", "DO $$\nBEGIN\nALTER TABLE t ADD CONSTRAINT c CHECK (x > 0);\nEND $$;", nil},
		{"inside a tagged dollar block", "DO $body$\nBEGIN\nALTER TABLE t ADD CONSTRAINT c CHECK (x > 0);\nEND $body$;", nil},
		{"inside a string", "SELECT '\nALTER TABLE t ADD CONSTRAINT c CHECK (x > 0);\n';", nil},
		{"after a comment naming $$", "-- hand-written DO $$ blocks\nALTER TABLE t ADD CONSTRAINT c UNIQUE (x);\n-- end $$\n",
			[]string{"ALTER TABLE t ADD CONSTRAINT c UNIQUE (x);"}},
		{"vertical tab is not a space", "ALTER\vTABLE t ADD CONSTRAINT c UNIQUE (x);", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			goStmts := goAddConstraintStatements(tc.sql)
			if !slices.Equal(goStmts, tc.want) {
				t.Errorf("runner wraps %q, want %q", goStmts, tc.want)
			}
			if psqlStmts := psqlAddConstraintStatements(t, tc.sql); !slices.Equal(psqlStmts, tc.want) {
				t.Errorf("psql script wraps %q, want %q", psqlStmts, tc.want)
			}
			if wrapped := strings.Contains(cleanSupabaseSQL(tc.sql), "WHEN duplicate_object"); wrapped != (len(tc.want) > 0) {
				t.Errorf("cleanSupabaseSQL wrapped = %v, want %v", wrapped, len(tc.want) > 0)
			}
		})
	}
}

// TestPsqlScriptRefusesTransactionStatements holds the psql script's check to the runner's refusal
// (DB-09): a top-level START TRANSACTION, END, ROLLBACK or ABORT is refused by both, while BEGIN and
// COMMIT (stripped by both) and the BEGIN ... END of a PL/pgSQL body pass.
func TestPsqlScriptRefusesTransactionStatements(t *testing.T) {
	cases := []struct {
		name    string
		sql     string
		refused bool
	}{
		{"start transaction", "START TRANSACTION;\nCREATE TABLE t (id int);", true},
		{"end", "CREATE TABLE t (id int);\nEND;", true},
		{"end work", "CREATE TABLE t (id int);\nend work;", true},
		{"end transaction after a comment", "-- done\nEND TRANSACTION;", true},
		{"rollback", "CREATE TABLE t (id int);\nROLLBACK;", true},
		{"rollback work", "ROLLBACK WORK;", true},
		{"abort", "ABORT;", true},
		{"abort transaction", "abort transaction;", true},
		{"begin and commit", "BEGIN;\nCREATE TABLE t (id int);\nCOMMIT;", false},
		{"plpgsql end", "CREATE FUNCTION f() RETURNS trigger AS $$\nBEGIN\n  RETURN NEW;\nEND;\n$$ LANGUAGE plpgsql;", false},
		{"do block end", "DO $$\nBEGIN\n  PERFORM 1;\nEND;\n$$;", false},
		{"end in a comment", "-- END;\nCREATE TABLE t (id int);", false},
		{"end in a string", "SELECT 'END;';", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runPsqlRules(t, "check", tc.sql)
			if (err != nil) != tc.refused {
				t.Errorf("psql check refused = %v (%v), want %v", err != nil, err, tc.refused)
			}
			runnerRefused := false
			for _, stmt := range (&MigrationRunner{}).splitSQLStatements(cleanSupabaseSQL(tc.sql)) {
				if isRefusedTransactionStatement(stmt) {
					runnerRefused = true
				}
			}
			if runnerRefused != tc.refused {
				t.Errorf("runner refused = %v, want %v", runnerRefused, tc.refused)
			}
		})
	}

	files, err := filepath.Glob("../../../migrations/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no migration files found: %v", err)
	}
	for _, file := range files {
		content, err := os.ReadFile(file) // #nosec G304 -- repository migration files
		if err != nil {
			t.Fatal(err)
		}
		if _, err := runPsqlRules(t, "check", string(content)); err != nil {
			t.Errorf("%s: psql check refuses an applied migration: %v", filepath.Base(file), err)
		}
	}
}
