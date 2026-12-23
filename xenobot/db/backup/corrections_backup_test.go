//go:build testtools

package backup

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reportcards"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	utilscache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// TestCorrectionsStayOutOfBackup: evidence, marks and reports are neither exported nor imported, and a
// reset deletes the chat's own and leaves the moderation records.
func TestCorrectionsStayOutOfBackup(t *testing.T) {
	skipIfNoDb(t)
	utilscache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()
	src := time.Now().UnixNano()
	dst, neighbour := src+1, src+2
	print := strings.Repeat("a", 32)
	require.NoError(t, chats.EnsureChatInDb(src, "corrections_source"))
	require.NoError(t, chats.EnsureChatInDb(dst, "corrections_destination"))

	tables := []any{
		&models.ChatModEvidence{}, &models.ChatSpamMark{}, &models.ChatReport{}, &models.ChatModRecord{},
	}
	count := func(model any, chatID int64) int64 {
		var n int64
		require.NoError(t, db.DB.Model(model).Where("chat_id = ?", chatID).Count(&n).Error)
		return n
	}
	var reportIDs []int64
	t.Cleanup(func() {
		require.NoError(t, db.DB.Where("report_id IN ?", reportIDs).Delete(&models.ChatReportVote{}).Error)
		for _, model := range tables {
			require.NoError(t, db.DB.Where("chat_id IN ?", []int64{src, dst, neighbour}).Delete(model).Error)
		}
		cleanupBackupChat(t, src)
		cleanupBackupChat(t, dst)
	})
	for _, chatID := range []int64{src, neighbour} {
		recordID, err := modrecords.Add(ctx, modrecords.Record{
			ChatID: chatID, TargetID: 7001, ActorKind: modrecords.ActorAI,
			Action: modrecords.ActionDelete, Source: modrecords.SourceAISpam,
		})
		require.NoError(t, err)
		require.NoError(t, modevidence.Put(ctx, modevidence.Evidence{
			RecordID: recordID, ChatID: chatID, Text: "SENTINEL-evidence", ExpiresAt: time.Now().Add(time.Hour),
		}))
		require.NoError(t, spammarks.Set(ctx, chatID, print, spammarks.VerdictBad, 42))
		report, _, _, _, err := reportcards.Open(ctx, chatID, 5, 7001, 7002)
		require.NoError(t, err)
		_, err = reportcards.Claim(ctx, report.ID, "warn", "SENTINEL-action", false)
		require.NoError(t, err)
		reportIDs = append(reportIDs, report.ID)
	}
	votes := func(reportID int64) int64 {
		var n int64
		require.NoError(t, db.DB.Model(&models.ChatReportVote{}).Where("report_id = ?", reportID).Count(&n).Error)
		return n
	}

	exported, err := ExportChatData(src, "source", 42, nil)
	require.NoError(t, err)
	raw, err := exported.ToJSON()
	require.NoError(t, err)
	for _, secret := range []string{"SENTINEL-evidence", "SENTINEL-action", print} {
		assert.NotContains(t, string(raw), secret)
	}
	decoded, err := BackupFormatFromJSON(raw)
	require.NoError(t, err)
	require.NoError(t, ImportChatData(dst, decoded, nil))
	for _, model := range tables {
		assert.Zero(t, count(model, dst), "an import creates no %T", model)
	}

	marked, err := spammarks.BadFingerprints(ctx, src)
	require.NoError(t, err)
	assert.Equal(t, []string{print}, marked)
	require.NoError(t, ClearChatData(src, nil))
	marked, err = spammarks.BadFingerprints(ctx, src)
	require.NoError(t, err)
	assert.Empty(t, marked, "a reset drops the cached marks too")
	assert.Zero(t, count(&models.ChatModEvidence{}, src), "evidence")
	assert.Zero(t, count(&models.ChatSpamMark{}, src), "marks")
	assert.Zero(t, count(&models.ChatReport{}, src), "reports")
	assert.Zero(t, votes(reportIDs[0]), "votes")
	assert.EqualValues(t, 1, count(&models.ChatModRecord{}, src), "a reset keeps the records")
	for _, model := range tables {
		assert.EqualValues(t, 1, count(model, neighbour), "another chat's %T", model)
	}
	assert.EqualValues(t, 1, votes(reportIDs[1]))
}

// TestReportsBackupCarriesPingAfter: the reports module carries the threshold, leaves it out at its
// default, and an import or a reset always stores one of 1 to 5.
func TestReportsBackupCarriesPingAfter(t *testing.T) {
	skipIfNoDb(t)
	chatID := -time.Now().UnixNano()
	require.NoError(t, chats.EnsureChatInDb(chatID, "ping_after"))
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ReportChatSettings{})
		cleanupBackupChat(t, chatID)
	})
	modules := []string{BackupModuleReports}
	require.NoError(t, db.DB.Create(&models.ReportChatSettings{ChatId: chatID, Enabled: true, Status: true}).Error)
	export := func() *BackupFormat {
		t.Helper()
		data, err := ExportChatData(chatID, "chat", 1, modules)
		require.NoError(t, err)
		raw, err := json.Marshal(data)
		require.NoError(t, err)
		var file BackupFormat
		require.NoError(t, json.Unmarshal(raw, &file))
		return &file
	}
	stored := func() int {
		t.Helper()
		var row models.ReportChatSettings
		require.NoError(t, db.DB.Where("chat_id = ?", chatID).Take(&row).Error)
		return row.PingAfter
	}
	carried := func(file *BackupFormat) string {
		raw, err := json.Marshal(file.Data[BackupModuleReports])
		require.NoError(t, err)
		return string(raw)
	}

	plain := export()
	assert.NotContains(t, carried(plain), "ping_after", "the default is left out")
	require.NoError(t, db.DB.Model(&models.ReportChatSettings{}).Where("chat_id = ?", chatID).Update("ping_after", 4).Error)
	four := export()
	assert.Contains(t, carried(four), `"ping_after":4`)

	require.NoError(t, ImportChatData(chatID, plain, modules))
	assert.Equal(t, 1, stored(), "a file without the field")
	require.NoError(t, ImportChatData(chatID, four, modules))
	assert.Equal(t, 4, stored())
	for value, want := range map[int]int{9: 5, -2: 1, 0: 1} {
		file := export()
		file.Data[BackupModuleReports] = map[string]any{"settings": map[string]any{"enabled": true, "ping_after": value}}
		require.NoError(t, ImportChatData(chatID, file, modules))
		assert.Equal(t, want, stored(), "imported %d", value)
	}

	require.NoError(t, ImportChatData(chatID, four, modules))
	require.NoError(t, ClearChatData(chatID, modules))
	assert.Equal(t, 1, stored(), "after a reset")
}
