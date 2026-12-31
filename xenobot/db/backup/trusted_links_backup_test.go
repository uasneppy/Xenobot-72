//go:build testtools

package backup

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestTrustedLinksStayOutOfBackup proves the trusted links are no backup module: a file can
// never widen what another group lets through, and a reset leaves the list alone.
func TestTrustedLinksStayOutOfBackup(t *testing.T) {
	skipIfNoDb(t)

	srcChat := time.Now().UnixNano()
	dstChat := srcChat + 1
	require.NoError(t, chats.EnsureChatInDb(srcChat, "trusted_source"))
	require.NoError(t, chats.EnsureChatInDb(dstChat, "trusted_destination"))
	t.Cleanup(func() {
		cleanupBackupChat(t, srcChat)
		cleanupBackupChat(t, dstChat)
		require.NoError(t, db.DB.Where("chat_id IN ?", []int64{srcChat, dstChat}).Delete(&models.ChatTrustedLink{}).Error)
	})
	require.NoError(t, db.DB.Create(&models.ChatTrustedLink{ChatID: srcChat, Entry: "trusted-sentinel.example"}).Error)
	count := func(chatID int64) (n int64) {
		require.NoError(t, db.DB.Model(&models.ChatTrustedLink{}).Where("chat_id = ?", chatID).Count(&n).Error)
		return n
	}

	exported, err := ExportChatData(srcChat, "source", 42, nil)
	require.NoError(t, err)
	_, err = ExportChatData(srcChat, "source", 42, []string{"trusted_links"})
	assert.Error(t, err, "trusted_links is not a backup module")
	raw, err := exported.ToJSON()
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "trusted-sentinel.example")
	decoded, err := BackupFormatFromJSON(raw)
	require.NoError(t, err)
	require.NoError(t, ImportChatData(dstChat, decoded, nil))
	assert.Zero(t, count(dstChat))
	require.NoError(t, ClearChatData(srcChat, nil))
	assert.EqualValues(t, 1, count(srcChat))
}
