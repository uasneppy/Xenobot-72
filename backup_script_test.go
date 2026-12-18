package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestBackupScriptNeverPrintsTheDatabaseAddress runs scripts/backup_database.sh in an empty
// directory with a stub pg_dump and proves that its output never holds the value of DATABASE_URL,
// which carries the database password: the restore hint names the variable instead. bash and gzip
// are part of every runner image CI uses (ubuntu), so a missing one fails the test.
func TestBackupScriptNeverPrintsTheDatabaseAddress(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("bash is required to run the backup script: %v", err)
	}
	script, err := filepath.Abs(filepath.Join("scripts", "backup_database.sh"))
	if err != nil {
		t.Fatalf("resolve the script path: %v", err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o750); err != nil {
		t.Fatalf("create the stub directory: %v", err)
	}
	stub := "#!/bin/sh\necho 'SELECT 1;'\n"
	if err := os.WriteFile(filepath.Join(bin, "pg_dump"), []byte(stub), 0o700); err != nil { // #nosec G306 -- the stub must be executable
		t.Fatalf("write the pg_dump stub: %v", err)
	}

	const password = "s3cret-pass"
	const address = "postgresql://xenobot:" + password + "@db.example:5432/xenobot"
	cmd := exec.Command(bash, script) // #nosec G204 -- fixed repository script
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"DATABASE_URL="+address,
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the backup script failed: %v\n%s", err, out)
	}
	output := string(out)
	if strings.Contains(output, password) || strings.Contains(output, address) {
		t.Errorf("the backup script printed the database address:\n%s", output)
	}
	if !strings.Contains(output, `psql "$DATABASE_URL"`) {
		t.Errorf("the restore hint does not name the variable:\n%s", output)
	}
	dumps, err := filepath.Glob(filepath.Join(dir, "backups", "pre_migration_*.sql.gz"))
	if err != nil || len(dumps) != 1 {
		t.Errorf("dumps in backups/ = %v (err %v), want one", dumps, err)
	}
}

// TestBackupFolderIsIgnored proves that the folder scripts/backup_database.sh writes its dumps to
// is ignored by git and left out of the Docker build context.
func TestBackupFolderIsIgnored(t *testing.T) {
	for file, want := range map[string]string{".gitignore": "/backups/", ".dockerignore": "backups/"} {
		content, err := os.ReadFile(file) // #nosec G304 -- fixed repository file
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		found := false
		for _, line := range strings.Split(string(content), "\n") {
			if strings.TrimSpace(line) == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%s has no line %q: a database dump could be committed or sent to a Docker build", file, want)
		}
	}
}
