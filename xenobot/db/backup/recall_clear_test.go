//go:build testtools

package backup

import (
	"context"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
)

// TestBackupResetClearsRecallAndKnowledge proves the presence reset deletes both Phase 50
// stores, and that no backup module carries them (the mask stays 22 modules).
func TestBackupResetClearsRecallAndKnowledge(t *testing.T) {
	ctx := context.Background()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 5_000_000_000_000)
	t.Cleanup(func() {
		_ = recall.DeleteChat(ctx, chatID)
		_ = knowledgebase.DeleteChat(ctx, chatID)
	})

	if _, _, err := recall.Insert(ctx, chatID, recall.Chunk{
		FirstMsgID: 10, LastMsgID: 10, MsgIDs: []int64{10}, UserIDs: []int64{7}, Text: "Alice: hi",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := knowledgebase.Add(ctx, chatID, "Guide", []byte("doc text"), 1); err != nil {
		t.Fatal(err)
	}

	if err := ClearChatData(chatID, []string{BackupModulePresence}); err != nil {
		t.Fatalf("ClearChatData presence: %v", err)
	}
	if got, err := recall.Candidates(ctx, chatID, 10); err != nil || len(got) != 0 {
		t.Fatalf("recall chunks after reset = %+v, %v, want none", got, err)
	}
	if docs, err := knowledgebase.List(ctx, chatID); err != nil || len(docs) != 0 {
		t.Fatalf("knowledge docs after reset = %+v, %v, want none", docs, err)
	}

	for _, m := range AllExportableModules() {
		if m == "recall" || m == "knowledge" || m == "knowledgebase" {
			t.Fatalf("backup module %q exports a Phase 50 store", m)
		}
	}
	if len(AllExportableModules()) != 22 {
		t.Fatalf("exportable modules = %d, want the unchanged 22", len(AllExportableModules()))
	}
}
