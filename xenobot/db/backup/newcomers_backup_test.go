//go:build testtools

package backup

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
)

// TestNewcomersBackup: the rules travel, who joined does not; an import or reset that turns the last
// row-needing rule off drops the rows, and one that turns the first on starts with none.
func TestNewcomersBackup(t *testing.T) {
	ctx := context.Background()
	source, target := -time.Now().UnixNano(), -time.Now().UnixNano()-1
	t.Cleanup(func() {
		for _, chatID := range []int64{source, target} {
			require.NoError(t, newcomers.DeleteChat(ctx, chatID))
		}
	})
	_, err := newcomers.Set(ctx, source, 7, func(s *newcomers.Settings) { s.NoMedia = true; s.RepeatAction = 1 })
	require.NoError(t, err)
	require.NoError(t, newcomers.Joined(ctx, source, 11, time.Now()))

	exported, err := ExportChatData(source, "src", 1, []string{BackupModuleNewcomers})
	require.NoError(t, err)
	data, ok := exported.Data[BackupModuleNewcomers].(*NewcomersBackup)
	require.True(t, ok)
	require.NotNil(t, data.Settings)
	assert.Zero(t, data.Settings.UpdatedBy)

	rows := func(chatID int64) (n int64) {
		require.NoError(t, db.DB.Model(&models.ChatNewcomer{}).Where("chat_id = ?", chatID).Count(&n).Error)
		return n
	}
	stale := func() {
		require.NoError(t, db.DB.Create(&models.ChatNewcomer{ChatID: target, UserID: 12, JoinedAt: time.Now().UTC()}).Error)
	}
	raw, err := exported.ToJSON()
	require.NoError(t, err)
	exported, err = BackupFormatFromJSON(raw)
	require.NoError(t, err)

	stale()
	require.NoError(t, ImportChatData(target, exported, []string{BackupModuleNewcomers}))
	got, err := newcomers.Get(ctx, target)
	require.NoError(t, err)
	assert.Equal(t, newcomers.Settings{NoMedia: true, RepeatAction: 1}, got)
	assert.Zero(t, rows(target), "turning the first rule on starts with no rows")
	assert.EqualValues(t, 1, rows(source))

	require.NoError(t, newcomers.Joined(ctx, target, 13, time.Now()))
	require.NoError(t, ImportChatData(target, exported, []string{BackupModuleNewcomers}))
	assert.EqualValues(t, 1, rows(target), "rules that stay on keep the rows")

	require.NoError(t, ClearChatData(target, []string{BackupModuleNewcomers}))
	got, err = newcomers.Get(ctx, target)
	require.NoError(t, err)
	assert.Equal(t, newcomers.Settings{}, got)
	assert.Zero(t, rows(target))
}
