//go:build testtools

package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	utilscache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

func TestBackupLorebook(t *testing.T) {
	skipIfNoDb(t)
	utilscache.SetupTestMemoryMarshaler(t)

	ctx := context.Background()
	srcChat := time.Now().UnixNano()
	dstChat := srcChat + 1
	require.NoError(t, chats.EnsureChatInDb(srcChat, "lorebook_src"))
	require.NoError(t, chats.EnsureChatInDb(dstChat, "lorebook_dst"))
	t.Cleanup(func() {
		cleanupBackupChat(t, srcChat)
		cleanupBackupChat(t, dstChat)
	})

	// Seed source chat with two entries (including Cyrillic, secondary keys, timing, always, disabled).
	res, err := lorebook.Add(ctx, srcChat, lorebook.Entry{
		Title:         "Bunker",
		Keys:          []string{"bunker", "бункер"},
		SecondaryKeys: []string{"door"},
		Logic:         lorebook.LogicAll,
		ChancePct:     75,
		Sticky:        5,
		Cooldown:      10,
		Delay:         2,
		Content:       "Below sector 7",
		Always:        true,
		Enabled:       false,
	}, 42)
	require.NoError(t, err)
	require.Equal(t, lorebook.Added, res)

	res, err = lorebook.Add(ctx, srcChat, lorebook.Entry{
		Title:     "Alpha",
		Keys:      []string{"alpha"},
		Logic:     lorebook.LogicNotAny,
		ChancePct: 100,
		Content:   "First fact",
		Enabled:   true,
	}, 42)
	require.NoError(t, err)
	require.Equal(t, lorebook.Added, res)

	// Prime destination cache with a stale entry so we verify replacement + cache drop.
	_, err = lorebook.Add(ctx, dstChat, lorebook.Entry{
		Title: "Stale", Content: "old", ChancePct: 100, Enabled: true,
	}, 1)
	require.NoError(t, err)
	primed, err := lorebook.Get(ctx, dstChat)
	require.NoError(t, err)
	require.Len(t, primed.Entries, 1)

	exported, err := ExportChatData(srcChat, "src", 42, nil)
	require.NoError(t, err)
	assert.Contains(t, exported.Modules, BackupModuleLorebook)
	lbRaw, err := json.Marshal(exported.Data[BackupModuleLorebook])
	require.NoError(t, err)
	for _, forbidden := range []string{`"id"`, "created_by", "updated_at", "updated_unix"} {
		assert.NotContains(t, string(lbRaw), forbidden)
	}

	// Verify export ordering preserves ID ascending (Bunker first, Alpha second).
	var lbPayload LorebookBackup
	require.NoError(t, json.Unmarshal(lbRaw, &lbPayload))
	require.Len(t, lbPayload.Entries, 2)
	assert.Equal(t, "Bunker", lbPayload.Entries[0].Title)
	assert.Equal(t, "Alpha", lbPayload.Entries[1].Title)

	raw, err := exported.ToJSON()
	require.NoError(t, err)
	decoded, err := BackupFormatFromJSON(raw)
	require.NoError(t, err)

	report, err := ImportChatDataReport(dstChat, decoded, []string{BackupModuleLorebook})
	require.NoError(t, err)
	assert.Equal(t, 0, report.Skipped)

	dstBook, err := lorebook.Get(ctx, dstChat)
	require.NoError(t, err)
	require.Len(t, dstBook.Entries, 2)
	assert.Equal(t, "Bunker", dstBook.Entries[0].Title)
	assert.Equal(t, []string{"bunker", "бункер"}, dstBook.Entries[0].Keys)
	assert.Equal(t, []string{"door"}, dstBook.Entries[0].SecondaryKeys)
	assert.Equal(t, lorebook.LogicAll, dstBook.Entries[0].Logic)
	assert.Equal(t, 75, dstBook.Entries[0].ChancePct)
	assert.Equal(t, 5, dstBook.Entries[0].Sticky)
	assert.Equal(t, 10, dstBook.Entries[0].Cooldown)
	assert.Equal(t, 2, dstBook.Entries[0].Delay)
	assert.Equal(t, "Below sector 7", dstBook.Entries[0].Content)
	assert.True(t, dstBook.Entries[0].Always)
	assert.False(t, dstBook.Entries[0].Enabled)
	assert.Equal(t, "Alpha", dstBook.Entries[1].Title)
	assert.Equal(t, lorebook.LogicNotAny, dstBook.Entries[1].Logic)
	assert.True(t, dstBook.Entries[1].Enabled)

	// Tampered import: 2000-rune content, 12 keys, duplicate title (case-insensitive), plus >50 cap are skipped and counted.
	keys12 := make([]string, 12)
	for i := range keys12 {
		keys12[i] = fmt.Sprintf("key%02d", i)
	}
	tampered := NewBackupFormat(dstChat, "dst", 1, []string{BackupModuleLorebook})
	entries := make([]LorebookEntryBackup, 0, 56)
	entries = append(entries,
		LorebookEntryBackup{Title: "BadContent", Content: strings.Repeat("a", 2000), ChancePct: 100, Enabled: true},
		LorebookEntryBackup{Title: "BadKeys", Keys: keys12, Content: "ok", ChancePct: 100, Enabled: true},
		LorebookEntryBackup{Title: "KeepOne", Content: "first", ChancePct: 100, Enabled: true},
		LorebookEntryBackup{Title: "keepone", Content: "dup", ChancePct: 100, Enabled: true},
	)
	for i := 0; i < 51; i++ {
		entries = append(entries, LorebookEntryBackup{
			Title: fmt.Sprintf("Cap%02d", i), Content: "ok", ChancePct: 100, Enabled: true,
		})
	}
	tampered.Data[BackupModuleLorebook] = LorebookBackup{Entries: entries}
	tamperedRaw, err := tampered.ToJSON()
	require.NoError(t, err)
	tamperedDecoded, err := BackupFormatFromJSON(tamperedRaw)
	require.NoError(t, err)

	tamperedReport, err := ImportChatDataReport(dstChat, tamperedDecoded, []string{BackupModuleLorebook})
	require.NoError(t, err)
	// Skipped: BadContent (1) + BadKeys (1) + dup keepone (1) + 2 over MaxEntries(50) [KeepOne + Cap00..Cap48 = 50 kept, Cap49..Cap50 skipped] = 5.
	assert.Equal(t, 5, tamperedReport.Skipped)

	afterTamper, err := lorebook.Get(ctx, dstChat)
	require.NoError(t, err)
	assert.Len(t, afterTamper.Entries, lorebook.MaxEntries)
	assert.Equal(t, "KeepOne", afterTamper.Entries[0].Title)

	// Old export without lorebook leaves existing entries untouched.
	oldExport := NewBackupFormat(dstChat, "old", 1, []string{BackupModuleRules})
	oldExport.Data[BackupModuleRules] = map[string]interface{}{"settings": map[string]interface{}{"rules": "keep"}}
	oldRaw, err := oldExport.ToJSON()
	require.NoError(t, err)
	oldDecoded, err := BackupFormatFromJSON(oldRaw)
	require.NoError(t, err)
	require.NoError(t, ImportChatData(dstChat, oldDecoded, nil))

	stillThere, err := lorebook.Get(ctx, dstChat)
	require.NoError(t, err)
	assert.Len(t, stillThere.Entries, lorebook.MaxEntries)

	// Reset deletes entries and drops cache.
	require.NoError(t, ClearChatData(dstChat, nil))
	var count int64
	require.NoError(t, db.DB.Model(&models.ChatLorebookEntry{}).Where("chat_id = ?", dstChat).Count(&count).Error)
	assert.EqualValues(t, 0, count)
	afterReset, err := lorebook.Get(ctx, dstChat)
	require.NoError(t, err)
	assert.Empty(t, afterReset.Entries)
}
