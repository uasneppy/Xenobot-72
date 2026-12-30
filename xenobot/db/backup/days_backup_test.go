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
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/groupplan"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	utilscache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// TestDaysStayOutOfBackup: no export, import or reset reads or writes a daily memory or the owner's Daily
// memory switch, so an old backup file can never delete years (P61-13). Only the Group plans and morning
// memory switches travel, and turning plans off deletes the plans.
func TestDaysStayOutOfBackup(t *testing.T) {
	skipIfNoDb(t)
	utilscache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()
	base := -(time.Now().UnixNano()%1_000_000_000 + 6_200_000_000_000)
	next := int64(0)
	newChat := func(t *testing.T, plans, ritual bool) int64 {
		t.Helper()
		next++
		c := base - next
		require.NoError(t, chats.EnsureChatInDb(c, fmt.Sprintf("days_backup_%d", -c)))
		t.Cleanup(func() {
			for _, m := range []any{&models.ChatDayLink{}, &models.ChatDayPoint{}, &models.ChatDay{}, &models.ChatPlan{}, &models.ChatConversation{}} {
				db.DB.Where("chat_id = ?", c).Delete(m)
			}
			cleanupBackupChat(t, c)
		})
		require.NoError(t, presence.SetPlansEnabled(ctx, c, plans, 1))
		require.NoError(t, presence.SetRitualMemory(ctx, c, ritual, 1))
		return c
	}
	seed := func(t *testing.T, c int64) {
		t.Helper()
		require.NoError(t, chatconv.SetDays(ctx, c, true, chatconv.ProviderAnthropic, 1))
		basis, err := daymem.BasisOf(ctx, c, "2026-12-24")
		require.NoError(t, err)
		_, ok, err := daymem.Close(ctx, c, "2026-12-24", basis, 7, 20, "calm", []daymem.Point{{Text: "a point", About: []int64{5}}})
		require.NoError(t, err)
		require.True(t, ok)
		require.NoError(t, groupplan.Sync(ctx, c, []groupplan.Plan{{
			What: "board games", Date: "2027-01-02", MadeAt: time.Now(), Next: models.ChatPlanBefore, DueAt: time.Now().Add(time.Hour),
		}}))
	}
	kept := func(t *testing.T, c int64) {
		t.Helper()
		days, err := daymem.Recent(ctx, c, "2026-01-01")
		require.NoError(t, err)
		require.Len(t, days, 1)
		require.Len(t, days[0].Points, 1)
		assert.Equal(t, []int64{5}, days[0].Points[0].About)
		conv, err := chatconv.GetFresh(ctx, c)
		require.NoError(t, err)
		assert.True(t, conv.DaysEnabled)
		assert.Equal(t, chatconv.ProviderAnthropic, conv.DaysWriter)
	}
	plans := func(t *testing.T, c int64) int {
		t.Helper()
		got, err := groupplan.Open(ctx, c)
		require.NoError(t, err)
		return len(got)
	}
	fileOf := func(t *testing.T, c int64, modules []string) *BackupFormat {
		t.Helper()
		exported, err := ExportChatData(c, "src", 1, modules)
		require.NoError(t, err)
		raw, err := exported.ToJSON()
		require.NoError(t, err)
		for _, banned := range []string{"a point", "board games", "days_enabled", "days_writer"} {
			assert.NotContains(t, string(raw), banned)
		}
		decoded, err := BackupFormatFromJSON(raw)
		require.NoError(t, err)
		return decoded
	}
	all := AllExportableModules()

	t.Run("export and import of everything", func(t *testing.T) {
		src := newChat(t, true, true)
		seed(t, src)
		file := fileOf(t, src, all)
		dst := newChat(t, false, false)
		seed(t, dst)
		_, err := ImportChatDataReport(dst, file, all)
		require.NoError(t, err)
		kept(t, dst)
		got, err := presence.GetFresh(ctx, dst)
		require.NoError(t, err)
		assert.True(t, got.PlansEnabled)
		assert.True(t, got.RitualMemory)
		assert.Zero(t, plans(t, dst), "plans left from before the switch came back on are dropped")
	})

	t.Run("an import that keeps plans on keeps them", func(t *testing.T) {
		file := fileOf(t, newChat(t, true, false), []string{BackupModulePresence})
		dst := newChat(t, true, false)
		seed(t, dst)
		_, err := ImportChatDataReport(dst, file, []string{BackupModulePresence})
		require.NoError(t, err)
		kept(t, dst)
		assert.Equal(t, 1, plans(t, dst))
	})

	t.Run("an import that turns plans off deletes them", func(t *testing.T) {
		file := fileOf(t, newChat(t, false, false), []string{BackupModulePresence})
		dst := newChat(t, true, true)
		seed(t, dst)
		_, err := ImportChatDataReport(dst, file, []string{BackupModulePresence})
		require.NoError(t, err)
		kept(t, dst)
		assert.Zero(t, plans(t, dst))
	})

	t.Run("a reset of everything", func(t *testing.T) {
		c := newChat(t, true, true)
		seed(t, c)
		require.NoError(t, ClearChatData(c, all))
		kept(t, c)
		assert.Zero(t, plans(t, c))
		got, err := presence.GetFresh(ctx, c)
		require.NoError(t, err)
		assert.False(t, got.PlansEnabled)
		assert.False(t, got.RitualMemory)
	})
}
