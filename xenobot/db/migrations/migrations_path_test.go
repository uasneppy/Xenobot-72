package migrations

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
)

// TestMigrationRunnerAcceptsAnUncleanPath holds DB-08: a MIGRATIONS_PATH written as "./dir" or
// "dir/" still lets the runner apply the files it lists from it, instead of refusing every pending
// migration as an unsafe path.
func TestMigrationRunnerAcceptsAnUncleanPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "20990101000000_noop.sql"), []byte("SELECT 1;"), 0o600); err != nil {
		t.Fatal(err)
	}
	previous := config.AppConfig
	t.Cleanup(func() { config.AppConfig = previous })
	cfg := config.Config{}
	if previous != nil {
		cfg = *previous
	}
	for _, configured := range []string{dir + "/", dir + "/./", dir + "/sub/.."} {
		cfg.MigrationsPath = configured
		config.AppConfig = &cfg
		runner := NewMigrationRunner(nil)
		files, err := runner.getMigrationFiles()
		if err != nil || len(files) != 1 {
			t.Fatalf("getMigrationFiles(%q) = %v, %v; want one file", configured, files, err)
		}
		if err := runner.validateMigrationPath(files[0]); err != nil {
			t.Fatalf("MIGRATIONS_PATH %q: the listed file was refused: %v", configured, err)
		}
	}
}

