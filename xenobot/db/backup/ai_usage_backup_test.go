//go:build testtools

package backup

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestAIUsageStaysOutOfBackup: the usage counts are neither exported, imported nor reset.
func TestAIUsageStaysOutOfBackup(t *testing.T) {
	skipIfNoDb(t)

	srcChat := time.Now().UnixNano()
	dstChat := srcChat + 1
	require.NoError(t, chats.EnsureChatInDb(srcChat, "aiusage_source"))
	require.NoError(t, chats.EnsureChatInDb(dstChat, "aiusage_destination"))
	t.Cleanup(func() {
		cleanupBackupChat(t, srcChat)
		cleanupBackupChat(t, dstChat)
		require.NoError(t, db.DB.Where("chat_id IN ?", []int64{srcChat, dstChat}).Delete(&models.ChatAIUsage{}).Error)
	})
	ctx := context.Background()
	require.NoError(t, aiusage.Add(ctx, time.Now(), []aiusage.Row{
		{ChatID: srcChat, Lane: aiusage.LaneBrief, Provider: "google", Calls: 987654, Input: 123456},
	}))
	calls := func(chatID int64) int {
		rows, err := aiusage.Sum(ctx, chatID, time.Now().AddDate(0, 0, -1))
		require.NoError(t, err)
		return len(rows)
	}

	exported, err := ExportChatData(srcChat, "source", 42, nil)
	require.NoError(t, err)
	for _, name := range []string{"ai_usage_daily", "ai_usage", "usage"} {
		_, err = ExportChatData(srcChat, "source", 42, []string{name})
		assert.Error(t, err, "%s is not a backup module", name)
	}
	raw, err := exported.ToJSON()
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "987654", "the export file holds no usage")
	decoded, err := BackupFormatFromJSON(raw)
	require.NoError(t, err)
	require.NoError(t, ImportChatData(dstChat, decoded, nil))
	assert.Zero(t, calls(dstChat), "an import creates no usage")

	require.NoError(t, ClearChatData(srcChat, nil))
	assert.Equal(t, 1, calls(srcChat), "a reset keeps the usage")
}
