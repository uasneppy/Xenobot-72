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
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// TestBackupPresenceSlang: only the Group slang switch travels; an import keeps waiting suggestions only while
// Lore and Group slang stay on, and a reset deletes every row, refused terms included.
func TestBackupPresenceSlang(t *testing.T) {
	skipIfNoDb(t)
	ctx := context.Background()
	src := time.Now().UnixNano()
	dst := src + 1
	require.NoError(t, chats.EnsureChatInDb(src, "slang_src"))
	require.NoError(t, chats.EnsureChatInDb(dst, "slang_dst"))
	t.Cleanup(func() {
		cleanupBackupChat(t, src)
		cleanupBackupChat(t, dst)
		db.DB.Where("chat_id IN ?", []int64{src, dst}).Delete(&models.ChatSlangProposal{})
	})
	seed := func(chat int64) {
		db.DB.Where("chat_id = ?", chat).Delete(&models.ChatSlangProposal{})
		require.NoError(t, db.DB.Create(&[]models.ChatSlangProposal{
			{ChatID: chat, Term: "waitingsecret", TermKey: "waitingsecret", Meaning: "never exported", State: models.SlangNew, CreatedAt: time.Now()},
			{ChatID: chat, Term: "refusedsecret", TermKey: "refusedsecret", Meaning: "never exported", State: models.SlangNever, CreatedAt: time.Now()},
		}).Error)
	}
	states := func(chat int64) []string {
		var got []string
		require.NoError(t, db.DB.Model(&models.ChatSlangProposal{}).Where("chat_id = ?", chat).Order("state").Pluck("state", &got).Error)
		return got
	}
	export := func() *BackupFormat {
		exported, err := ExportChatData(src, "slang_src", 1, []string{BackupModulePresence})
		require.NoError(t, err)
		raw, err := exported.ToJSON()
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "secret")
		decoded, err := BackupFormatFromJSON(raw)
		require.NoError(t, err)
		return decoded
	}

	seed(src)
	require.NoError(t, presence.SetLoreEnabled(ctx, src, true, 1))
	require.NoError(t, presence.SetSlangEnabled(ctx, src, true, 1))
	on := export()

	// Turned on by the import: the waiting suggestions start clean, the refused term stays.
	seed(dst)
	require.NoError(t, ImportChatData(dst, on, nil))
	got, err := presence.GetFresh(ctx, dst)
	require.NoError(t, err)
	assert.True(t, got.SlangEnabled)
	assert.Equal(t, []string{models.SlangNever}, states(dst))

	// Kept on: the waiting suggestions stay.
	seed(dst)
	require.NoError(t, ImportChatData(dst, on, nil))
	assert.Equal(t, []string{models.SlangNever, models.SlangNew}, states(dst))

	// Turned off: the waiting ones go.
	require.NoError(t, presence.SetSlangEnabled(ctx, src, false, 1))
	require.NoError(t, ImportChatData(dst, export(), nil))
	assert.Equal(t, []string{models.SlangNever}, states(dst))

	// A reset deletes every row.
	seed(dst)
	require.NoError(t, ClearChatData(dst, []string{BackupModulePresence}))
	assert.Empty(t, states(dst))
}
