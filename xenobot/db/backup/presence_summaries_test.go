package backup

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
)

func TestBackupPresenceSummaries(t *testing.T) {
	skipIfNoDb(t)
	ctx := context.Background()
	srcChat := time.Now().UnixNano()
	dstChat := srcChat + 1
	require.NoError(t, chats.EnsureChatInDb(srcChat, "summaries_src"))
	require.NoError(t, chats.EnsureChatInDb(dstChat, "summaries_dst"))
	t.Cleanup(func() {
		cleanupBackupChat(t, srcChat)
		cleanupBackupChat(t, dstChat)
		_ = topicsummary.DeleteChat(ctx, srcChat)
		_ = topicsummary.DeleteChat(ctx, dstChat)
	})

	require.NoError(t, presence.SetSummariesEnabled(ctx, srcChat, true, 1))
	const secretSummary = "Private rolling summary sentinel never exported"
	applied, err := topicsummary.ReplaceIf(ctx, srcChat, 7, topicsummary.Summary{}, secretSummary, 42)
	require.NoError(t, err)
	require.True(t, applied)

	// Export includes the boolean switch, never the summary rows themselves.
	exported, err := ExportChatData(srcChat, "summaries_src", 1, []string{BackupModulePresence})
	require.NoError(t, err)
	raw, err := exported.ToJSON()
	require.NoError(t, err)
	assert.NotContains(t, string(raw), secretSummary, "topic summaries must never be exported")
	assert.Contains(t, string(raw), `"summaries_enabled": true`)

	// Destination starts with switch off and stale summary row: importing on-from-off deletes leftover summaries.
	_, err = topicsummary.ReplaceIf(ctx, dstChat, 3, topicsummary.Summary{}, "Stale destination summary", 10)
	require.NoError(t, err)
	decoded, err := BackupFormatFromJSON(raw)
	require.NoError(t, err)
	require.NoError(t, ImportChatData(dstChat, decoded, nil))

	gotPres, err := presence.GetFresh(ctx, dstChat)
	require.NoError(t, err)
	assert.True(t, gotPres.SummariesEnabled)
	gotSum, err := topicsummary.Get(ctx, dstChat, 3)
	require.NoError(t, err)
	assert.Empty(t, gotSum.Text)

	// Keeping summaries on keeps newly written summaries.
	_, err = topicsummary.ReplaceIf(ctx, dstChat, 3, topicsummary.Summary{}, "Kept summary", 15)
	require.NoError(t, err)
	require.NoError(t, ImportChatData(dstChat, decoded, nil))
	gotSum, err = topicsummary.Get(ctx, dstChat, 3)
	require.NoError(t, err)
	assert.Equal(t, "Kept summary", gotSum.Text)

	// Importing with switch off deletes stored summaries.
	require.NoError(t, presence.SetSummariesEnabled(ctx, srcChat, false, 1))
	exportedOff, err := ExportChatData(srcChat, "summaries_src", 1, []string{BackupModulePresence})
	require.NoError(t, err)
	rawOff, err := exportedOff.ToJSON()
	require.NoError(t, err)
	decodedOff, err := BackupFormatFromJSON(rawOff)
	require.NoError(t, err)
	require.NoError(t, ImportChatData(dstChat, decodedOff, nil))

	gotPres, err = presence.GetFresh(ctx, dstChat)
	require.NoError(t, err)
	assert.False(t, gotPres.SummariesEnabled)
	gotSum, err = topicsummary.Get(ctx, dstChat, 3)
	require.NoError(t, err)
	assert.Empty(t, gotSum.Text)

	// Reset clears topic summaries as well.
	require.NoError(t, presence.SetSummariesEnabled(ctx, dstChat, true, 1))
	_, err = topicsummary.ReplaceIf(ctx, dstChat, 5, topicsummary.Summary{}, "Reset target", 20)
	require.NoError(t, err)
	require.NoError(t, ClearChatData(dstChat, []string{BackupModulePresence}))
	gotSum, err = topicsummary.Get(ctx, dstChat, 5)
	require.NoError(t, err)
	assert.Empty(t, gotSum.Text)
}
