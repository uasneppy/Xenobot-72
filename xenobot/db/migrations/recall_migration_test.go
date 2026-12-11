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

const recallMigration = "20261212120000_add_recall_and_knowledge.sql"

func recallStatements(t *testing.T) []string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations", recallMigration))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read %s: %v", recallMigration, err)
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

// TestRecallMigrationStatements proves, without a database, what the runner hands to
// PostgreSQL for Phase 50: the two idempotent owner-switch columns, the idempotent recall
// and knowledge tables with their named keys and CHECKs, the two scan indexes, no
// transaction control, no CONCURRENTLY, no extension statement, and a file name sorting
// after the summaries migration.
func TestRecallMigrationStatements(t *testing.T) {
	run := recallStatements(t)
	if len(run) != 7 {
		t.Fatalf("%s gives %d statements, want 7:\n%s", recallMigration, len(run), strings.Join(run, "\n---\n"))
	}
	for i := 0; i < 2; i++ {
		if !strings.HasPrefix(run[i], "ALTER TABLE chat_conversations") {
			t.Errorf("statement %d is not an idempotent chat_conversations column:\n%s", i+1, run[i])
		}
	}
	if !strings.Contains(run[0], "ADD COLUMN IF NOT EXISTS recall_enabled BOOLEAN NOT NULL DEFAULT FALSE") {
		t.Errorf("statement 1 lacks the recall_enabled column:\n%s", run[0])
	}
	if !strings.Contains(run[1], "ADD COLUMN IF NOT EXISTS captions_enabled BOOLEAN NOT NULL DEFAULT FALSE") {
		t.Errorf("statement 2 lacks the captions_enabled column:\n%s", run[1])
	}
	if !strings.HasPrefix(run[2], "CREATE TABLE IF NOT EXISTS chat_recall_chunks") {
		t.Errorf("statement 3 is not an idempotent CREATE TABLE chat_recall_chunks:\n%s", run[2])
	}
	for _, want := range []string{
		"CONSTRAINT chk_chat_recall_chunks_text",
		"CONSTRAINT chk_chat_recall_chunks_embedding",
		"CONSTRAINT uk_chat_recall_chunks_range UNIQUE (chat_id, thread_id, first_msg_id, last_msg_id)",
	} {
		if !strings.Contains(run[2], want) {
			t.Errorf("chat_recall_chunks lacks %q:\n%s", want, run[2])
		}
	}
	if !strings.Contains(run[3], "CREATE INDEX IF NOT EXISTS idx_chat_recall_chunks_chat_id") {
		t.Errorf("statement 4 is not the recall scan index:\n%s", run[3])
	}
	if !strings.HasPrefix(run[4], "CREATE TABLE IF NOT EXISTS chat_kb_docs") {
		t.Errorf("statement 5 is not an idempotent CREATE TABLE chat_kb_docs:\n%s", run[4])
	}
	for _, want := range []string{
		"CONSTRAINT chk_chat_kb_docs_title",
		"CONSTRAINT chk_chat_kb_docs_bytes",
	} {
		if !strings.Contains(run[4], want) {
			t.Errorf("chat_kb_docs lacks %q:\n%s", want, run[4])
		}
	}
	if !strings.HasPrefix(run[5], "CREATE TABLE IF NOT EXISTS chat_kb_chunks") {
		t.Errorf("statement 6 is not an idempotent CREATE TABLE chat_kb_chunks:\n%s", run[5])
	}
	for _, want := range []string{
		"CONSTRAINT chk_chat_kb_chunks_text",
		"CONSTRAINT chk_chat_kb_chunks_embedding",
	} {
		if !strings.Contains(run[5], want) {
			t.Errorf("chat_kb_chunks lacks %q:\n%s", want, run[5])
		}
	}
	if !strings.Contains(run[6], "CREATE INDEX IF NOT EXISTS idx_chat_kb_chunks_chat_doc") {
		t.Errorf("statement 7 is not the knowledge scan index:\n%s", run[6])
	}
	for i, stmt := range run {
		upper := strings.ToUpper(stmt)
		for _, banned := range []string{"CONCURRENTLY", "NOT VALID", "BEGIN", "COMMIT", "ROLLBACK", "ADD CONSTRAINT", "REFERENCES", "CREATE EXTENSION"} {
			if strings.Contains(upper, banned) {
				t.Errorf("statement %d contains %s", i+1, banned)
			}
		}
	}
	if recallMigration <= "20261211120000_add_summaries_and_lorebook.sql" {
		t.Errorf("%s must sort after the summaries migration", recallMigration)
	}
}

// TestRecallMigrationDefaults verifies on PostgreSQL that the Phase 50 statements run twice
// without error, rows with only their keys read every default, and each CHECK and unique
// constraint fails with SQLSTATE 23514 or 23505 naming the constraint.
func TestRecallMigrationDefaults(t *testing.T) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("XENOBOT_TEST_DATABASE")), "true") {
		t.Skip("set XENOBOT_TEST_DATABASE=true and DATABASE_URL to run the recall migration test on PostgreSQL")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is required to run the recall migration test on PostgreSQL")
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
		for i, stmt := range recallStatements(t) {
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatalf("pass %d: statement %d failed: %v", pass, i+1, err)
			}
		}
	}

	chat := captchaModeChatID(t)
	if err := tx.Exec(`INSERT INTO chat_conversations (chat_id, provider) VALUES (?, 'anthropic') ON CONFLICT (chat_id) DO NOTHING`, chat).Error; err != nil {
		t.Fatalf("insert default conversation row: %v", err)
	}
	var sw struct {
		RecallEnabled   bool
		CaptionsEnabled bool
	}
	if err := tx.Raw(`SELECT recall_enabled, captions_enabled FROM chat_conversations WHERE chat_id = ?`, chat).Scan(&sw).Error; err != nil {
		t.Fatalf("read switch columns: %v", err)
	}
	if sw.RecallEnabled || sw.CaptionsEnabled {
		t.Errorf("switch defaults = %+v, want both false", sw)
	}

	if err := tx.Exec(`INSERT INTO chat_recall_chunks (chat_id) VALUES (?)`, chat).Error; err != nil {
		t.Fatalf("insert default recall row: %v", err)
	}
	var rc struct {
		ThreadID   int64
		FirstMsgID int64
		LastMsgID  int64
		MsgIDs     string
		Text       string
		Embedding  []byte
	}
	if err := tx.Raw(`SELECT thread_id, first_msg_id, last_msg_id, msg_ids, text, embedding FROM chat_recall_chunks WHERE chat_id = ?`, chat).Scan(&rc).Error; err != nil {
		t.Fatalf("read recall defaults: %v", err)
	}
	if rc.ThreadID != 0 || rc.FirstMsgID != 0 || rc.LastMsgID != 0 || rc.MsgIDs != "[]" || rc.Text != "" || len(rc.Embedding) != 0 {
		t.Errorf("recall defaults = %+v, want zeroes and empty embedding", rc)
	}

	if err := tx.Exec(`INSERT INTO chat_kb_docs (chat_id, title, bytes) VALUES (?, 'guide', 5)`, chat).Error; err != nil {
		t.Fatalf("insert default knowledge doc: %v", err)
	}
	var doc struct {
		AddedBy int64
	}
	if err := tx.Raw(`SELECT added_by FROM chat_kb_docs WHERE chat_id = ?`, chat).Scan(&doc).Error; err != nil {
		t.Fatalf("read knowledge doc defaults: %v", err)
	}
	if doc.AddedBy != 0 {
		t.Errorf("knowledge doc defaults = %+v, want added_by 0", doc)
	}

	if err := tx.Exec(`INSERT INTO chat_kb_chunks (chat_id, doc_id) VALUES (?, 1)`, chat).Error; err != nil {
		t.Fatalf("insert default knowledge chunk: %v", err)
	}
	var kc struct {
		Seq       int
		Text      string
		Embedding []byte
	}
	if err := tx.Raw(`SELECT seq, text, embedding FROM chat_kb_chunks WHERE chat_id = ?`, chat).Scan(&kc).Error; err != nil {
		t.Fatalf("read knowledge chunk defaults: %v", err)
	}
	if kc.Seq != 0 || kc.Text != "" || len(kc.Embedding) != 0 {
		t.Errorf("knowledge chunk defaults = %+v, want zeroes and empty embedding", kc)
	}

	refused := func(name, stmt, sqlstate, constraint string, args ...any) {
		t.Helper()
		if err := tx.Exec("SAVEPOINT refused_rec").Error; err != nil {
			t.Fatal(err)
		}
		err := tx.Exec(stmt, args...).Error
		if err == nil || !strings.Contains(err.Error(), "SQLSTATE "+sqlstate) || !strings.Contains(err.Error(), constraint) {
			t.Errorf("%s: err %v, want %s naming %s", name, err, sqlstate, constraint)
		}
		if err := tx.Exec("ROLLBACK TO SAVEPOINT refused_rec").Error; err != nil {
			t.Fatal(err)
		}
	}

	refused("recall text 1201 chars", `UPDATE chat_recall_chunks SET text = ? WHERE chat_id = ?`, "23514", "chk_chat_recall_chunks_text", strings.Repeat("a", 1201), chat)
	refused("recall embedding 3076 bytes", `UPDATE chat_recall_chunks SET embedding = ? WHERE chat_id = ?`, "23514", "chk_chat_recall_chunks_embedding", make([]byte, 3076), chat)
	refused("duplicate recall range", `INSERT INTO chat_recall_chunks (chat_id) VALUES (?)`, "23505", "uk_chat_recall_chunks_range", chat)
	refused("empty kb title", `INSERT INTO chat_kb_docs (chat_id, title, bytes) VALUES (?, '', 5)`, "23514", "chk_chat_kb_docs_title", chat)
	refused("kb title 41 chars", `INSERT INTO chat_kb_docs (chat_id, title, bytes) VALUES (?, ?, 5)`, "23514", "chk_chat_kb_docs_title", chat, strings.Repeat("t", 41))
	refused("kb bytes 0", `INSERT INTO chat_kb_docs (chat_id, title, bytes) VALUES (?, 'x', 0)`, "23514", "chk_chat_kb_docs_bytes", chat)
	refused("kb bytes 204801", `INSERT INTO chat_kb_docs (chat_id, title, bytes) VALUES (?, 'x', 204801)`, "23514", "chk_chat_kb_docs_bytes", chat)
	refused("kb chunk text 2001 chars", `INSERT INTO chat_kb_chunks (chat_id, doc_id, text) VALUES (?, 1, ?)`, "23514", "chk_chat_kb_chunks_text", chat, strings.Repeat("c", 2001))
}
