//go:build testtools

package backup

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/filteropts"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestBlacklistsBackupCarriesCatchDisguised: the blacklists module carries the switch, leaves it out
// while it is off, an import replaces it and a reset deletes the row.
func TestBlacklistsBackupCarriesCatchDisguised(t *testing.T) {
	ctx := context.Background()
	chatID := -time.Now().UnixNano()
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatFilterOptions{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{})
	})
	modules := []string{BackupModuleBlacklists}
	export := func() *BackupFormat {
		t.Helper()
		data, err := ExportChatData(chatID, "chat", 1, modules)
		if err != nil {
			t.Fatalf("export: %v", err)
		}
		// An import reads a file, so give it the decoded JSON.
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var file BackupFormat
		if err := json.Unmarshal(raw, &file); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return &file
	}
	stored := func(step string, want bool) {
		t.Helper()
		got, err := filteropts.Get(ctx, chatID)
		if err != nil || got.CatchDisguised != want {
			t.Errorf("%s: options = %+v, %v, want CatchDisguised %v", step, got, err, want)
		}
	}

	off := export()
	if moduleFieldPresent(off.Data[BackupModuleBlacklists], "catch_disguised") {
		t.Errorf("an export of a group with the switch off carries the field")
	}
	if err := filteropts.SetCatchDisguised(ctx, chatID, true, 1); err != nil {
		t.Fatalf("set: %v", err)
	}
	on := export()
	if !moduleFieldPresent(on.Data[BackupModuleBlacklists], "catch_disguised") {
		t.Errorf("an export of a group with the switch on lacks the field")
	}

	stored("before the import", true) // fills the cache
	if err := ImportChatData(chatID, off, modules); err != nil {
		t.Fatalf("import off: %v", err)
	}
	stored("an import without the field replaces it", false)
	if err := ImportChatData(chatID, on, modules); err != nil {
		t.Fatalf("import on: %v", err)
	}
	stored("an import with the field replaces it", true)

	if err := ClearChatData(chatID, modules); err != nil {
		t.Fatalf("reset: %v", err)
	}
	stored("after a reset", false)
	var rows int64
	db.DB.Model(&models.ChatFilterOptions{}).Where("chat_id = ?", chatID).Count(&rows)
	if rows != 0 {
		t.Errorf("a reset left %d option rows", rows)
	}
}
