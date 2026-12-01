package backup

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/disabling"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestImportReactionsTakeTheCommandsLimits proves that a reactions import keeps only what /addreaction and the
// Reactions page accept (DB-06): a lower-cased keyword of at most 100 code points, an emoji Telegram takes as a
// reaction, one row per keyword and at most 100 rows. A duplicate keyword no longer aborts the whole import.
func TestImportReactionsTakeTheCommandsLimits(t *testing.T) {
	skipIfNoDb(t)
	chatID := time.Now().UnixNano()
	require.NoError(t, chats.EnsureChatInDb(chatID, "import_reactions"))
	t.Cleanup(func() { cleanupBackupChat(t, chatID) })

	bkp := NewBackupFormat(chatID, "x", 1, []string{BackupModuleReactions})
	bkp.Data[BackupModuleReactions] = map[string]any{"reactions": []any{
		map[string]any{"keyword": "Hello", "emoji": "❤️"},
		map[string]any{"keyword": "HELLO", "emoji": "👍"},
		map[string]any{"keyword": strings.Repeat("k", 101), "emoji": "👍"},
		map[string]any{"keyword": "laugh", "emoji": "😂"},
		map[string]any{"keyword": "fire", "emoji": "🔥"},
	}}
	report, err := ImportChatDataReport(chatID, bkp, nil)
	require.NoError(t, err)
	assert.Equal(t, 3, report.Skipped, "entries left out")

	var rows []models.Reactions
	require.NoError(t, db.DB.Where("chat_id = ?", chatID).Order("keyword").Find(&rows).Error)
	got := make([]string, 0, len(rows))
	for _, r := range rows {
		got = append(got, r.Keyword+"="+r.Emoji)
	}
	assert.Equal(t, []string{"fire=🔥", "hello=❤"}, got)

	t.Run("cap", func(t *testing.T) {
		list := make([]any, 0, 105)
		for i := range 105 {
			list = append(list, map[string]any{"keyword": fmt.Sprintf("w%03d", i), "emoji": "👍"})
		}
		bkp := NewBackupFormat(chatID, "x", 1, []string{BackupModuleReactions})
		bkp.Data[BackupModuleReactions] = map[string]any{"reactions": list}
		report, err := ImportChatDataReport(chatID, bkp, nil)
		require.NoError(t, err)
		assert.Equal(t, 5, report.Skipped)
		var n int64
		require.NoError(t, db.DB.Model(&models.Reactions{}).Where("chat_id = ?", chatID).Count(&n).Error)
		assert.Equal(t, int64(100), n)
		var last int64
		require.NoError(t, db.DB.Model(&models.Reactions{}).Where("chat_id = ? AND keyword = ?", chatID, "w099").Count(&last).Error)
		assert.Equal(t, int64(1), last, "the first 100 are kept")
	})
}

// TestImportDropsDuplicateKeys proves that approvals, locks and disabled commands listed twice import with the
// first row kept and the repeat counted, where the unique key used to abort the whole import (DB-06).
func TestImportDropsDuplicateKeys(t *testing.T) {
	skipIfNoDb(t)
	chatID := time.Now().UnixNano()
	require.NoError(t, chats.EnsureChatInDb(chatID, "import_dupes"))
	t.Cleanup(func() { cleanupBackupChat(t, chatID) })

	modules := []string{BackupModuleApprovals, BackupModuleLocks, BackupModuleDisabling}
	bkp := NewBackupFormat(chatID, "x", 1, modules)
	bkp.Data[BackupModuleApprovals] = map[string]any{"approved_users": []any{
		map[string]any{"user_id": 11}, map[string]any{"user_id": 11}, map[string]any{"user_id": 12},
	}}
	bkp.Data[BackupModuleLocks] = map[string]any{"locks": []any{
		map[string]any{"lock_type": "url", "locked": true},
		map[string]any{"lock_type": "url", "locked": false},
	}}
	bkp.Data[BackupModuleDisabling] = map[string]any{"commands": []any{
		map[string]any{"command": "rules", "disabled": true},
		map[string]any{"command": "rules", "disabled": true},
	}}
	report, err := ImportChatDataReport(chatID, bkp, nil)
	require.NoError(t, err)
	assert.Equal(t, 3, report.Skipped)

	var users []int64
	require.NoError(t, db.DB.Model(&models.ApprovedUsers{}).Where("chat_id = ?", chatID).Pluck("user_id", &users).Error)
	sort.Slice(users, func(i, j int) bool { return users[i] < users[j] })
	assert.Equal(t, []int64{11, 12}, users)
	var locks []models.LockSettings
	require.NoError(t, db.DB.Where("chat_id = ?", chatID).Find(&locks).Error)
	require.Len(t, locks, 1)
	assert.True(t, locks[0].Locked, "the first lock row is kept")
	var cmds []string
	require.NoError(t, db.DB.Model(&models.DisableSettings{}).Where("chat_id = ?", chatID).Pluck("command", &cmds).Error)
	assert.Equal(t, []string{"rules"}, cmds)
}

// TestDisableAfterImportOfAnEnabledRow proves that /disable's write disables a command whose imported row says
// it is not disabled (an exported row omits the omitempty key exactly when it is false). DisableCMD used to do
// nothing on the existing row while the command replied that it was disabled (DB-06).
func TestDisableAfterImportOfAnEnabledRow(t *testing.T) {
	skipIfNoDb(t)
	chatID := time.Now().UnixNano()
	require.NoError(t, chats.EnsureChatInDb(chatID, "import_disabled"))
	t.Cleanup(func() { cleanupBackupChat(t, chatID) })

	bkp := NewBackupFormat(chatID, "x", 1, []string{BackupModuleDisabling})
	bkp.Data[BackupModuleDisabling] = map[string]any{"commands": []any{map[string]any{"command": "rules"}}}
	_, err := ImportChatDataReport(chatID, bkp, nil)
	require.NoError(t, err)
	assert.NotContains(t, disabling.GetChatDisabledCMDs(chatID), "rules", "the imported row is not disabled")

	require.NoError(t, disabling.DisableCMD(chatID, "rules"))
	assert.Contains(t, disabling.GetChatDisabledCMDs(chatID), "rules")
	assert.True(t, disabling.IsCommandDisabled(chatID, "rules"))
}
