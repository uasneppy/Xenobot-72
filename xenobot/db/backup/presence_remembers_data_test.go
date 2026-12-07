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
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	utilscache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// TestBackupPresenceRemembersData: /reset and /import of the presence module keep the lore and the
// follow-ups in step with the Remembers switches, as the Settings page does (review WR-03), and neither table
// is ever exported or imported.
func TestBackupPresenceRemembersData(t *testing.T) {
	skipIfNoDb(t)
	utilscache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()
	base := -(time.Now().UnixNano()%1_000_000_000 + 3_000_000_000_000)
	next := int64(0)
	newChat := func(t *testing.T, lore, followups bool) int64 {
		t.Helper()
		next++
		c := base - next
		require.NoError(t, chats.EnsureChatInDb(c, fmt.Sprintf("remembers_data_%d", -c)))
		t.Cleanup(func() {
			db.DB.Where("chat_id = ?", c).Delete(&models.ChatGroupLore{})
			db.DB.Where("chat_id = ?", c).Delete(&models.ChatFollowup{})
			cleanupBackupChat(t, c)
		})
		require.NoError(t, db.DB.Create(&models.ChatPresence{
			ChatID: c, ConsensusThreshold: 3, AIReactMode: presence.AIReactModeOff, ArchiveThreshold: 5,
			ArchiveEmojiMode: presence.ArchiveEmojiModePositive, ArchiveDelivery: presence.ArchiveDeliveryCopy,
			LoreEnabled: lore, FollowupsEnabled: followups,
			RitualMorningHour: presence.DefaultRitualMorningHour, RitualNightHour: presence.DefaultRitualNightHour,
			DigestHour: presence.DefaultDigestHour,
		}).Error)
		return c
	}
	seedData := func(t *testing.T, c int64) {
		t.Helper()
		now := time.Now().UTC().Truncate(time.Second)
		require.NoError(t, db.DB.Create(&models.ChatGroupLore{ChatID: c, Items: "Fridays are quiz night", LastLogID: 77, UpdatedAt: now}).Error)
		require.NoError(t, db.DB.Create(&models.ChatFollowup{
			ChatID: c, UserID: 5, MessageID: 11, What: "has an exam", EventOn: "2026-12-04",
			DueAt: now, State: models.ChatFollowupPending, CreatedAt: now,
		}).Error)
	}
	followups := func(t *testing.T, c int64) int64 {
		t.Helper()
		var n int64
		require.NoError(t, db.DB.Model(&models.ChatFollowup{}).Where("chat_id = ?", c).Count(&n).Error)
		return n
	}
	loreRows := func(t *testing.T, c int64) int64 {
		t.Helper()
		var n int64
		require.NoError(t, db.DB.Model(&models.ChatGroupLore{}).Where("chat_id = ?", c).Count(&n).Error)
		return n
	}
	backupOf := func(t *testing.T, lore, followups bool) *BackupFormat {
		t.Helper()
		src := newChat(t, lore, followups)
		exported, err := ExportChatData(src, "src", 1, []string{BackupModulePresence})
		require.NoError(t, err)
		raw, err := exported.ToJSON()
		require.NoError(t, err)
		decoded, err := BackupFormatFromJSON(raw)
		require.NoError(t, err)
		return decoded
	}

	t.Run("a reset deletes the lore and the follow-ups with the switches", func(t *testing.T) {
		c := newChat(t, true, true)
		seedData(t, c)
		require.NoError(t, ClearChatData(c, []string{BackupModulePresence}))
		got, err := presence.GetFresh(ctx, c)
		require.NoError(t, err)
		assert.False(t, got.LoreEnabled)
		assert.False(t, got.FollowupsEnabled)
		assert.Equal(t, int64(0), loreRows(t, c), "the lore row survived the reset")
		assert.Equal(t, int64(0), followups(t, c), "follow-ups survived the reset")
	})

	t.Run("an import that turns the switches on from off starts clean", func(t *testing.T) {
		on := backupOf(t, true, true)
		c := newChat(t, false, false)
		seedData(t, c)
		_, err := ImportChatDataReport(c, on, []string{BackupModulePresence})
		require.NoError(t, err)
		got, err := presence.GetFresh(ctx, c)
		require.NoError(t, err)
		assert.True(t, got.LoreEnabled)
		assert.True(t, got.FollowupsEnabled)
		lore, err := grouplore.Get(ctx, c)
		require.NoError(t, err)
		assert.Empty(t, lore.Items, "stale lore came back with the switch")
		assert.Equal(t, int64(77), lore.LastLogID, "the last read log ID was lowered")
		assert.Equal(t, int64(0), followups(t, c), "stale follow-ups came back with the switch")
	})

	t.Run("an import that keeps the switches on keeps the data", func(t *testing.T) {
		on := backupOf(t, true, true)
		c := newChat(t, true, true)
		seedData(t, c)
		_, err := ImportChatDataReport(c, on, []string{BackupModulePresence})
		require.NoError(t, err)
		lore, err := grouplore.Get(ctx, c)
		require.NoError(t, err)
		assert.Equal(t, []string{"Fridays are quiz night"}, lore.Items)
		assert.Equal(t, int64(1), followups(t, c))
	})

	t.Run("an import that writes the switches off deletes the data", func(t *testing.T) {
		off := backupOf(t, false, false)
		c := newChat(t, true, true)
		seedData(t, c)
		_, err := ImportChatDataReport(c, off, []string{BackupModulePresence})
		require.NoError(t, err)
		assert.Equal(t, int64(0), loreRows(t, c))
		assert.Equal(t, int64(0), followups(t, c))
	})

	t.Run("an import without presence settings changes nothing", func(t *testing.T) {
		on := backupOf(t, true, true)
		on.Data[BackupModulePresence] = map[string]interface{}{} // decodeModuleData accepts a map only; no "settings" key
		c := newChat(t, false, false)
		seedData(t, c)
		_, err := ImportChatDataReport(c, on, []string{BackupModulePresence})
		require.NoError(t, err)
		assert.Equal(t, int64(1), loreRows(t, c))
		assert.Equal(t, int64(1), followups(t, c))
	})
}
