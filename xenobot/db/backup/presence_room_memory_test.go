//go:build testtools

package backup

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	utilscache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// TestBackupPresenceRoomMemory: the Phase 46 room_memory_enabled switch travels in the presence module (omitted
// when off), an import writes it, a reset returns it to false, and a legacy export without the key imports it off.
func TestBackupPresenceRoomMemory(t *testing.T) {
	skipIfNoDb(t)
	utilscache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()
	srcChat := time.Now().UnixNano()
	dstChat := srcChat + 1
	plainChat := srcChat + 2
	for _, c := range []int64{srcChat, dstChat, plainChat} {
		require.NoError(t, chats.EnsureChatInDb(c, fmt.Sprintf("presence_room_memory_%d", c)))
	}
	t.Cleanup(func() {
		for _, c := range []int64{srcChat, dstChat, plainChat} {
			cleanupBackupChat(t, c)
		}
	})
	row := func(chatID int64, on bool) *models.ChatPresence {
		r := showsUpPresenceRow(chatID, false, false, false, false, false, false)
		r.RoomMemoryEnabled = on
		return r
	}

	require.NoError(t, db.DB.Create(row(srcChat, true)).Error)
	exported, err := ExportChatData(srcChat, "src", 1, []string{BackupModulePresence})
	require.NoError(t, err)
	raw, err := exported.ToJSON()
	require.NoError(t, err)
	assert.Contains(t, string(raw), "room_memory_enabled")

	decoded, err := BackupFormatFromJSON(raw)
	require.NoError(t, err)
	_, err = ImportChatDataReport(dstChat, decoded, []string{BackupModulePresence})
	require.NoError(t, err)
	got, err := presence.GetFresh(ctx, dstChat)
	require.NoError(t, err)
	assert.True(t, got.RoomMemoryEnabled, "an import writes the switch")

	// A reset of the presence module removes the row, so the switch reads off again.
	require.NoError(t, ClearModuleData(dstChat, BackupModulePresence))
	got, err = presence.GetFresh(ctx, dstChat)
	require.NoError(t, err)
	assert.False(t, got.RoomMemoryEnabled, "a reset returns the switch to false")

	// A chat with the switch off exports no key.
	require.NoError(t, db.DB.Create(row(plainChat, false)).Error)
	plain, err := ExportChatData(plainChat, "plain", 1, []string{BackupModulePresence})
	require.NoError(t, err)
	plainRaw, err := plain.ToJSON()
	require.NoError(t, err)
	assert.NotContains(t, string(plainRaw), "room_memory_enabled")

	// A legacy export without the key imports the switch as off over a chat that had it on.
	require.NoError(t, db.DB.Model(&models.ChatPresence{}).Where("chat_id = ?", plainChat).Update("room_memory_enabled", true).Error)
	decoded.Data[BackupModulePresence] = map[string]interface{}{"settings": map[string]interface{}{
		"consensus_threshold": 3, "ai_react_mode": "off", "archive_threshold": 5, "archive_emoji_mode": "positive",
		"archive_delivery": "copy",
	}}
	_, err = ImportChatDataReport(plainChat, decoded, []string{BackupModulePresence})
	require.NoError(t, err)
	after, err := presence.GetFresh(ctx, plainChat)
	require.NoError(t, err)
	assert.False(t, after.RoomMemoryEnabled, "a legacy backup without the field imports as false")
}
