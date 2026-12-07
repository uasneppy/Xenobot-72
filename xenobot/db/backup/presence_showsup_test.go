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

// showsUpKeys are the JSON keys of the six Phase 39 switches in PresencePortableBackup.
var showsUpKeys = []string{"react_translate", "react_remind", "react_highlight", "media_banter", "ritual_morning", "ritual_night"}

// showsUpPresenceRow is a valid chat_presence row with the given Shows Up switches.
func showsUpPresenceRow(chatID int64, translate, remind, highlight, media, morning, night bool) *models.ChatPresence {
	return &models.ChatPresence{
		ChatID: chatID, ConsensusThreshold: 3, AIReactMode: presence.AIReactModeOff, ArchiveThreshold: 5,
		ArchiveEmojiMode: presence.ArchiveEmojiModePositive, ArchiveDelivery: presence.ArchiveDeliveryCopy,
		ReactTranslate: translate, ReactRemind: remind, ReactHighlight: highlight, MediaBanter: media,
		RitualMorning: morning, RitualNight: night,
		RitualMorningHour: presence.DefaultRitualMorningHour, RitualNightHour: presence.DefaultRitualNightHour,
		DigestHour: presence.DefaultDigestHour,
	}
}

// TestBackupPresenceShowsUp: the six Shows Up switches travel in the presence module, omitted when off, and an
// import writes them; no reminder and no sticker or GIF is ever exported.
func TestBackupPresenceShowsUp(t *testing.T) {
	skipIfNoDb(t)
	utilscache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()
	srcChat := time.Now().UnixNano()
	dstChat := srcChat + 1
	plainChat := srcChat + 2
	for _, c := range []int64{srcChat, dstChat, plainChat} {
		require.NoError(t, chats.EnsureChatInDb(c, fmt.Sprintf("presence_showsup_%d", c)))
	}
	t.Cleanup(func() {
		for _, c := range []int64{srcChat, dstChat, plainChat} {
			db.DB.Where("chat_id = ?", c).Delete(&models.ChatReminder{})
			db.DB.Where("chat_id = ?", c).Delete(&models.ChatPresenceMedia{})
			cleanupBackupChat(t, c)
		}
	})

	require.NoError(t, db.DB.Create(showsUpPresenceRow(srcChat, true, true, true, true, true, true)).Error)
	require.NoError(t, db.DB.Create(&models.ChatReminder{
		ChatID: srcChat, UserID: 5, MessageID: 11, DueAt: time.Now().UTC().Truncate(time.Second),
		State: models.ChatReminderPending, CreatedAt: time.Now().UTC().Truncate(time.Second),
	}).Error)
	require.NoError(t, db.DB.Create(&models.ChatPresenceMedia{
		ChatID: srcChat, Kind: presence.MediaKindSticker, FileID: "sentinel-file-id", FileUniqueID: "sentinel-unique",
		CreatedAt: time.Now().UTC().Truncate(time.Second),
	}).Error)
	exported, err := ExportChatData(srcChat, "src", 1, []string{BackupModulePresence})
	require.NoError(t, err)
	raw, err := exported.ToJSON()
	require.NoError(t, err)
	for _, key := range showsUpKeys {
		assert.Contains(t, string(raw), key)
	}
	for _, leak := range []string{"sentinel-file-id", "sentinel-unique", "message_id", "due_at"} {
		assert.NotContains(t, string(raw), leak, "a reminder or a media item was exported")
	}
	decoded, err := BackupFormatFromJSON(raw)
	require.NoError(t, err)
	_, err = ImportChatDataReport(dstChat, decoded, []string{BackupModulePresence})
	require.NoError(t, err)
	got, err := presence.GetFresh(ctx, dstChat)
	require.NoError(t, err)
	assert.True(t, got.ReactTranslate)
	assert.True(t, got.ReactRemind)
	assert.True(t, got.ReactHighlight)
	assert.True(t, got.MediaBanter)
	assert.True(t, got.RitualMorning)
	assert.True(t, got.RitualNight)
	var copied int64
	require.NoError(t, db.DB.Model(&models.ChatPresenceMedia{}).Where("chat_id = ?", dstChat).Count(&copied).Error)
	assert.Equal(t, int64(0), copied, "an import copied a sticker or GIF")

	// A chat that never set them exports none of the keys, so an old file and a new default file match.
	require.NoError(t, db.DB.Create(showsUpPresenceRow(plainChat, false, false, false, false, false, false)).Error)
	plain, err := ExportChatData(plainChat, "plain", 1, []string{BackupModulePresence})
	require.NoError(t, err)
	plainRaw, err := plain.ToJSON()
	require.NoError(t, err)
	for _, key := range showsUpKeys {
		assert.NotContains(t, string(plainRaw), key)
	}
}

// TestShowsUpReset: /reset of the presence module deletes the group's reminders and its stickers and GIFs, and an
// import keeps the reminders in step with the Remind switch it writes (Phase 39, the Phase 38 WR-03 parity).
func TestShowsUpReset(t *testing.T) {
	skipIfNoDb(t)
	utilscache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()
	base := -(time.Now().UnixNano()%1_000_000_000 + 4_000_000_000_000)
	next := int64(0)
	newChat := func(t *testing.T, remind bool) int64 {
		t.Helper()
		next++
		c := base - next
		require.NoError(t, chats.EnsureChatInDb(c, fmt.Sprintf("showsup_reset_%d", -c)))
		t.Cleanup(func() {
			db.DB.Where("chat_id = ?", c).Delete(&models.ChatReminder{})
			db.DB.Where("chat_id = ?", c).Delete(&models.ChatPresenceMedia{})
			cleanupBackupChat(t, c)
		})
		require.NoError(t, db.DB.Create(showsUpPresenceRow(c, false, remind, false, true, false, false)).Error)
		return c
	}
	seed := func(t *testing.T, c int64) {
		t.Helper()
		now := time.Now().UTC().Truncate(time.Second)
		require.NoError(t, db.DB.Create(&models.ChatReminder{
			ChatID: c, UserID: 5, MessageID: 11, DueAt: now, State: models.ChatReminderPending, CreatedAt: now,
		}).Error)
		require.NoError(t, db.DB.Create(&models.ChatPresenceMedia{
			ChatID: c, Kind: presence.MediaKindGIF, FileID: "file-1", FileUniqueID: "unique-1", CreatedAt: now,
		}).Error)
	}
	count := func(t *testing.T, model any, c int64) int64 {
		t.Helper()
		var n int64
		require.NoError(t, db.DB.Model(model).Where("chat_id = ?", c).Count(&n).Error)
		return n
	}
	backupOf := func(t *testing.T, remind bool) *BackupFormat {
		t.Helper()
		src := newChat(t, remind)
		exported, err := ExportChatData(src, "src", 1, []string{BackupModulePresence})
		require.NoError(t, err)
		raw, err := exported.ToJSON()
		require.NoError(t, err)
		decoded, err := BackupFormatFromJSON(raw)
		require.NoError(t, err)
		return decoded
	}

	t.Run("a reset deletes the reminders and the stickers and GIFs", func(t *testing.T) {
		c := newChat(t, true)
		seed(t, c)
		require.NoError(t, ClearChatData(c, []string{BackupModulePresence}))
		got, err := presence.GetFresh(ctx, c)
		require.NoError(t, err)
		assert.False(t, got.ReactRemind)
		assert.False(t, got.MediaBanter)
		assert.Equal(t, int64(0), count(t, &models.ChatReminder{}, c), "reminders survived the reset")
		assert.Equal(t, int64(0), count(t, &models.ChatPresenceMedia{}, c), "media survived the reset")
	})

	t.Run("an import that turns Remind on from off deletes the reminders", func(t *testing.T) {
		on := backupOf(t, true)
		c := newChat(t, false)
		seed(t, c)
		_, err := ImportChatDataReport(c, on, []string{BackupModulePresence})
		require.NoError(t, err)
		got, err := presence.GetFresh(ctx, c)
		require.NoError(t, err)
		assert.True(t, got.ReactRemind)
		assert.Equal(t, int64(0), count(t, &models.ChatReminder{}, c), "stale reminders came back with the switch")
		assert.Equal(t, int64(1), count(t, &models.ChatPresenceMedia{}, c), "an import touched the media")
	})

	t.Run("an import that keeps Remind on keeps the reminders", func(t *testing.T) {
		on := backupOf(t, true)
		c := newChat(t, true)
		seed(t, c)
		_, err := ImportChatDataReport(c, on, []string{BackupModulePresence})
		require.NoError(t, err)
		assert.Equal(t, int64(1), count(t, &models.ChatReminder{}, c))
	})

	t.Run("an import that writes Remind off deletes the reminders", func(t *testing.T) {
		off := backupOf(t, false)
		c := newChat(t, true)
		seed(t, c)
		_, err := ImportChatDataReport(c, off, []string{BackupModulePresence})
		require.NoError(t, err)
		got, err := presence.GetFresh(ctx, c)
		require.NoError(t, err)
		assert.False(t, got.ReactRemind)
		assert.Equal(t, int64(0), count(t, &models.ChatReminder{}, c))
		assert.Equal(t, int64(1), count(t, &models.ChatPresenceMedia{}, c), "an import touched the media")
	})

	t.Run("an import without presence settings changes nothing", func(t *testing.T) {
		on := backupOf(t, true)
		on.Data[BackupModulePresence] = map[string]interface{}{} // decodeModuleData accepts a map only; no "settings" key
		c := newChat(t, false)
		seed(t, c)
		_, err := ImportChatDataReport(c, on, []string{BackupModulePresence})
		require.NoError(t, err)
		assert.Equal(t, int64(1), count(t, &models.ChatReminder{}, c))
		assert.Equal(t, int64(1), count(t, &models.ChatPresenceMedia{}, c))
	})
}
