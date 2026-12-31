//go:build testtools

package backup

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/adminguard"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestAdminGuardStaysOutOfBackup: the admin guard's switch and pauses are neither exported,
// imported nor reset, so no admin can turn it off or end a pause that way.
func TestAdminGuardStaysOutOfBackup(t *testing.T) {
	skipIfNoDb(t)

	srcChat := -time.Now().UnixNano()
	dstChat := srcChat - 1
	require.NoError(t, chats.EnsureChatInDb(srcChat, "guard_source"))
	require.NoError(t, chats.EnsureChatInDb(dstChat, "guard_destination"))
	t.Cleanup(func() {
		cleanupBackupChat(t, srcChat)
		cleanupBackupChat(t, dstChat)
		chatIDs := []int64{srcChat, dstChat}
		require.NoError(t, db.DB.Where("chat_id IN ?", chatIDs).Delete(&models.ChatAdminGuard{}).Error)
		require.NoError(t, db.DB.Where("chat_id IN ?", chatIDs).Delete(&models.ChatAdminGuardPause{}).Error)
	})
	ctx := context.Background()
	require.NoError(t, adminguard.SetEnabled(ctx, srcChat, true, 42))
	added, err := adminguard.AddPause(ctx, adminguard.Pause{ChatID: srcChat, UserID: 987654321, Removed: 10})
	require.NoError(t, err)
	require.True(t, added)

	exported, err := ExportChatData(srcChat, "source", 42, nil)
	require.NoError(t, err)
	for _, name := range []string{"chat_admin_guard", "chat_admin_guard_pauses", "admin_guard", "adminguard"} {
		_, err = ExportChatData(srcChat, "source", 42, []string{name})
		assert.Error(t, err, "%s is not a backup module", name)
	}
	raw, err := exported.ToJSON()
	require.NoError(t, err)
	for _, name := range []string{"admin_guard", "987654321"} {
		assert.NotContains(t, string(raw), name, "the export file holds nothing of the admin guard")
	}
	decoded, err := BackupFormatFromJSON(raw)
	require.NoError(t, err)
	require.NoError(t, ImportChatData(dstChat, decoded, nil))
	state, err := adminguard.GetFresh(ctx, dstChat)
	require.NoError(t, err)
	assert.Equal(t, adminguard.State{}, state, "an import turns nothing on")

	require.NoError(t, ClearChatData(srcChat, nil))
	state, err = adminguard.GetFresh(ctx, srcChat)
	require.NoError(t, err)
	assert.Equal(t, adminguard.State{Enabled: true}, state, "a reset keeps the switch")
	pauses, err := adminguard.ListPauses(ctx, srcChat)
	require.NoError(t, err)
	require.Len(t, pauses, 1, "a reset keeps the pause")
	assert.Equal(t, int64(987654321), pauses[0].UserID)
}
