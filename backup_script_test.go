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

// runBackupScript runs the backup script in dir with a fake pg_dump that records its arguments
// (one a line) and the PGPASSWORD it was given. args is nil when pg_dump was never run.
func runBackupScript(t *testing.T, dir, address string) (args []string, password, output string, failed bool) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("bash is required to run the backup script: %v", err)
	}
	script, err := filepath.Abs(filepath.Join("scripts", "backup_database.sh"))
	if err != nil {
		t.Fatalf("resolve the script path: %v", err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatalf("create the stub directory: %v", err)
	}
	stub := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$RECORD/args\"\nprintf '%s' \"${PGPASSWORD-<unset>}\" > \"$RECORD/password\"\necho 'SELECT 1;'\n"
	if err := os.WriteFile(filepath.Join(bin, "pg_dump"), []byte(stub), 0o700); err != nil { // #nosec G306 -- the stub must be executable
		t.Fatalf("write the pg_dump stub: %v", err)
	}
	record := t.TempDir()
	cmd := exec.Command(bash, script) // #nosec G204 -- fixed repository script
	cmd.Dir = dir
	cmd.Env = []string{
		"DATABASE_URL=" + address,
		"RECORD=" + record,
		"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
	out, err := cmd.CombinedOutput()
	if raw, readErr := os.ReadFile(filepath.Join(record, "args")); readErr == nil { // #nosec G304 -- test directory
		args = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		got, readErr := os.ReadFile(filepath.Join(record, "password")) // #nosec G304 -- test directory
		if readErr != nil {
			t.Fatalf("read the recorded password: %v", readErr)
		}
		password = string(got)
	}
	return args, password, string(out), err != nil
}

// TestBackupScriptKeepsThePasswordOffTheCommandLine proves that pg_dump gets the address without
// its password, as an argument, and the decoded password in PGPASSWORD.
func TestBackupScriptKeepsThePasswordOffTheCommandLine(t *testing.T) {
	for _, tc := range []struct {
		name, address, wantArg, wantPassword string
	}{
		{"plain", "postgresql://bot:s3cret@db.example:5432/xenobot", "postgresql://bot@db.example:5432/xenobot", "s3cret"},
		{"percent encoded", "postgres://bot:p%40ss%3Aw%2Frd%25%5Cn%20+@db/xenobot", "postgres://bot@db/xenobot", `p@ss:w/rd%\n +`},
		{"raw at sign and colon", "postgres://bot:a@b:c@db/xenobot", "postgres://bot@db/xenobot", "a@b:c"},
		{"no password", "postgres://bot@db:5432/xenobot?sslmode=require", "postgres://bot@db:5432/xenobot?sslmode=require", "<unset>"},
		{"no user", "postgres://db/xenobot", "postgres://db/xenobot", "<unset>"},
		{"password only", "postgres://:s3cret@db/xenobot", "postgres://db/xenobot", "s3cret"},
		{"IPv6 host and parameters", "postgres://bot:s3cret@[::1]:5433/xenobot?sslmode=verify-full&connect_timeout=5", "postgres://bot@[::1]:5433/xenobot?sslmode=verify-full&connect_timeout=5", "s3cret"},
		{"password parameter", "postgres://bot@db/xenobot?sslmode=require&password=s3%26cret&connect_timeout=5", "postgres://bot@db/xenobot?sslmode=require&connect_timeout=5", "s3&cret"},
		{"parameter beats userinfo", "postgres://bot:old@db/xenobot?pass%77ord=new", "postgres://bot@db/xenobot", "new"},
		{"keyword form without a password", "host=db dbname=xenobot", "host=db dbname=xenobot", "<unset>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args, password, output, failed := runBackupScript(t, t.TempDir(), tc.address)
			if failed {
				t.Fatalf("the backup script failed:\n%s", output)
			}
			if len(args) != 1 || args[0] != tc.wantArg {
				t.Errorf("pg_dump arguments = %q, want only %q", args, tc.wantArg)
			}
			if password != tc.wantPassword {
				t.Errorf("PGPASSWORD = %q, want %q", password, tc.wantPassword)
			}
		})
	}
}

// TestBackupScriptRefusesAnAddressItCannotSplit proves that pg_dump is not run, and the address is
// not printed, when the password cannot be told apart from the rest.
func TestBackupScriptRefusesAnAddressItCannotSplit(t *testing.T) {
	for name, address := range map[string]string{
		"raw question mark": "postgres://bot:s3cr?et@db/xenobot",
		"raw slash":         "postgres://bot:s3cr/et@db/xenobot",
		"keyword form":      "host=db user=bot password=s3cret dbname=xenobot",
	} {
		t.Run(name, func(t *testing.T) {
			args, _, output, failed := runBackupScript(t, t.TempDir(), address)
			if !failed || args != nil {
				t.Errorf("failed %v, pg_dump arguments %q, want a refusal before pg_dump", failed, args)
			}
			if strings.Contains(output, "s3cr") {
				t.Errorf("the refusal printed the password:\n%s", output)
			}
		})
	}
}

// TestBackupScriptKeepsDumpsPrivate proves that the folder and the dumps are readable by their
// owner alone, also when an earlier run left them open.
func TestBackupScriptKeepsDumpsPrivate(t *testing.T) {
	dir := t.TempDir()
	backups := filepath.Join(dir, "backups")
	if err := os.Mkdir(backups, 0o750); err != nil {
		t.Fatalf("create the backup folder: %v", err)
	}
	old := filepath.Join(backups, "pre_migration_old.sql.gz")
	if err := os.WriteFile(old, []byte("x"), 0o600); err != nil {
		t.Fatalf("write an earlier dump: %v", err)
	}
	for path, mode := range map[string]os.FileMode{backups: 0o755, old: 0o644} {
		if err := os.Chmod(path, mode); err != nil { // #nosec G302 -- the test opens them on purpose
			t.Fatalf("chmod %s: %v", path, err)
		}
	}
	if _, _, output, failed := runBackupScript(t, dir, "postgres://bot:s3cret@db/xenobot"); failed {
		t.Fatalf("the backup script failed:\n%s", output)
	}
	dumps, err := filepath.Glob(filepath.Join(backups, "*.sql.gz"))
	if err != nil || len(dumps) != 2 {
		t.Fatalf("dumps = %v (err %v), want two", dumps, err)
	}
	for _, path := range append(dumps, backups) {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s has mode %v, want no access for others", path, info.Mode().Perm())
		}
	}
}
