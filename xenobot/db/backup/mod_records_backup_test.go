//go:build testtools

package backup

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
)

// TestModRecordsStayOutOfBackup: the moderation records are neither exported, imported nor reset.
func TestModRecordsStayOutOfBackup(t *testing.T) {
	skipIfNoDb(t)

	srcChat := time.Now().UnixNano()
	dstChat := srcChat + 1
	require.NoError(t, chats.EnsureChatInDb(srcChat, "modrecords_source"))
	require.NoError(t, chats.EnsureChatInDb(dstChat, "modrecords_destination"))
	t.Cleanup(func() {
		cleanupBackupChat(t, srcChat)
		cleanupBackupChat(t, dstChat)
		require.NoError(t, db.DB.Where("chat_id IN ?", []int64{srcChat, dstChat}).Delete(&models.ChatModRecord{}).Error)
	})
	_, err := modrecords.Add(context.Background(), modrecords.Record{
		ChatID: srcChat, TargetID: 7001, ActorKind: modrecords.ActorAdmin, ActorID: 42,
		Action: modrecords.ActionBan, Source: modrecords.SourceCommand, Reason: "SENTINEL-record-reason",
	})
	require.NoError(t, err)

	count := func(chatID int64) int64 {
		var n int64
		require.NoError(t, db.DB.Model(&models.ChatModRecord{}).Where("chat_id = ?", chatID).Count(&n).Error)
		return n
	}

	exported, err := ExportChatData(srcChat, "source", 42, nil)
	require.NoError(t, err)
	for _, name := range []string{"chat_mod_records", "mod_records", "modrecords", "history"} {
		_, err = ExportChatData(srcChat, "source", 42, []string{name})
		assert.Error(t, err, "%s is not a backup module", name)
	}
	raw, err := exported.ToJSON()
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "SENTINEL-record-reason", "the export file holds no record")
	decoded, err := BackupFormatFromJSON(raw)
	require.NoError(t, err)
	require.NoError(t, ImportChatData(dstChat, decoded, nil))
	assert.Zero(t, count(dstChat), "an import creates no record")

	require.NoError(t, ClearChatData(srcChat, nil))
	assert.EqualValues(t, 1, count(srcChat), "a reset keeps the records")
}
