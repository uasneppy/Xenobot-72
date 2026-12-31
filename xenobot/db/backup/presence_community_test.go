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
	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberactivity"
	"github.com/uasneppy/Xenobot-72/xenobot/db/milestones"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	utilscache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// communityKeys are the JSON keys of the Phase 47 settings in PresencePortableBackup.
var communityKeys = []string{"birthdays_enabled", "birthday_hour", "milestones_enabled", "welcome_back_enabled"}

// communityPresenceRow is a valid chat_presence row with the given Phase 47 settings.
func communityPresenceRow(chatID int64, birthdaysOn, milestonesOn, welcomeBackOn bool, hour int16) *models.ChatPresence {
	return &models.ChatPresence{
		ChatID: chatID, ConsensusThreshold: 3, AIReactMode: presence.AIReactModeOff, ArchiveThreshold: 5,
		ArchiveEmojiMode: presence.ArchiveEmojiModePositive, ArchiveDelivery: presence.ArchiveDeliveryCopy,
		RitualMorningHour: presence.DefaultRitualMorningHour, RitualNightHour: presence.DefaultRitualNightHour,
		DigestHour:       presence.DefaultDigestHour,
		BirthdaysEnabled: birthdaysOn, MilestonesEnabled: milestonesOn, WelcomeBackEnabled: welcomeBackOn,
		BirthdayHour: hour,
	}
}

// communitySeed stores one birthday, one high-water row and one activity row for a chat.
func communitySeed(t *testing.T, chatID int64) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, birthdays.Set(ctx, chatID, 7001, 3, 14))
	_, err := milestones.Observe(ctx, chatID, 100, time.Now())
	require.NoError(t, err)
	_, err = memberactivity.Observe(ctx, chatID, 7002, time.Now(), memberactivity.WelcomeRule{})
	require.NoError(t, err)
}

// communityCounts returns the number of birthday, milestone and activity rows of a chat.
func communityCounts(t *testing.T, chatID int64) (birthdayRows, milestoneRows, activityRows int64) {
	t.Helper()
	require.NoError(t, db.DB.Model(&models.ChatMemberBirthday{}).Where("chat_id = ?", chatID).Count(&birthdayRows).Error)
	require.NoError(t, db.DB.Model(&models.ChatMilestone{}).Where("chat_id = ?", chatID).Count(&milestoneRows).Error)
	require.NoError(t, db.DB.Model(&models.ChatMemberActivity{}).Where("chat_id = ?", chatID).Count(&activityRows).Error)
	return birthdayRows, milestoneRows, activityRows
}

// TestBackupPresenceCommunity: the three Phase 47 switches and a non-default birthday hour travel in the presence
// module (omitted at their defaults), an import normalises the hour, a reset deletes the rows of all three tables,
// and an import keeps each switch's rows in step with the switch it writes.
func TestBackupPresenceCommunity(t *testing.T) {
	skipIfNoDb(t)
	utilscache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()
	base := -(time.Now().UnixNano()%1_000_000_000 + 5_000_000_000_000)
	next := int64(0)
	newChat := func(t *testing.T, row func(chatID int64) *models.ChatPresence) int64 {
		t.Helper()
		next++
		c := base - next
		require.NoError(t, chats.EnsureChatInDb(c, fmt.Sprintf("presence_community_%d", -c)))
		t.Cleanup(func() {
			db.DB.Where("chat_id = ?", c).Delete(&models.ChatMemberBirthday{})
			db.DB.Where("chat_id = ?", c).Delete(&models.ChatMilestone{})
			db.DB.Where("chat_id = ?", c).Delete(&models.ChatMemberActivity{})
			cleanupBackupChat(t, c)
		})
		require.NoError(t, db.DB.Create(row(c)).Error)
		return c
	}
	export := func(t *testing.T, chatID int64) (*BackupFormat, string) {
		t.Helper()
		exported, err := ExportChatData(chatID, "src", 1, []string{BackupModulePresence})
		require.NoError(t, err)
		raw, err := exported.ToJSON()
		require.NoError(t, err)
		decoded, err := BackupFormatFromJSON(raw)
		require.NoError(t, err)
		return decoded, string(raw)
	}
	allOn := func(chatID int64) *models.ChatPresence { return communityPresenceRow(chatID, true, true, true, 11) }
	allOff := func(chatID int64) *models.ChatPresence { return communityPresenceRow(chatID, false, false, false, 9) }

	t.Run("an untouched group exports none of the four keys", func(t *testing.T) {
		c := newChat(t, allOff)
		_, raw := export(t, c)
		for _, key := range communityKeys {
			assert.NotContains(t, raw, key)
		}
	})

	t.Run("three switches on and hour 11 export and import", func(t *testing.T) {
		src := newChat(t, allOn)
		decoded, raw := export(t, src)
		for _, key := range communityKeys {
			assert.Contains(t, raw, key)
		}
		assert.Contains(t, raw, `"birthday_hour": 11`)
		dst := newChat(t, allOff)
		_, err := ImportChatDataReport(dst, decoded, []string{BackupModulePresence})
		require.NoError(t, err)
		got, err := presence.GetFresh(ctx, dst)
		require.NoError(t, err)
		assert.True(t, got.BirthdaysEnabled)
		assert.True(t, got.MilestonesEnabled)
		assert.True(t, got.WelcomeBackEnabled)
		assert.Equal(t, 11, got.BirthdayHour)
	})

	t.Run("hour 9 is omitted from the export", func(t *testing.T) {
		c := newChat(t, func(chatID int64) *models.ChatPresence { return communityPresenceRow(chatID, true, false, false, 9) })
		_, raw := export(t, c)
		assert.Contains(t, raw, "birthdays_enabled")
		assert.NotContains(t, raw, "birthday_hour")
	})

	t.Run("an export without the keys imports switches off and hour 9", func(t *testing.T) {
		src := newChat(t, allOff)
		decoded, _ := export(t, src)
		dst := newChat(t, func(chatID int64) *models.ChatPresence { return communityPresenceRow(chatID, true, true, true, 12) })
		_, err := ImportChatDataReport(dst, decoded, []string{BackupModulePresence})
		require.NoError(t, err)
		got, err := presence.GetFresh(ctx, dst)
		require.NoError(t, err)
		assert.False(t, got.BirthdaysEnabled)
		assert.False(t, got.MilestonesEnabled)
		assert.False(t, got.WelcomeBackEnabled)
		assert.Equal(t, presence.DefaultBirthdayHour, got.BirthdayHour)
	})

	t.Run("a hand-written hour of 13 or 0 imports as 9", func(t *testing.T) {
		src := newChat(t, allOn)
		for _, hour := range []int{13, 0} {
			decoded, _ := export(t, src)
			settings, ok := decoded.Data[BackupModulePresence].(map[string]interface{})["settings"].(map[string]interface{})
			require.True(t, ok)
			settings["birthday_hour"] = hour
			dst := newChat(t, allOff)
			_, err := ImportChatDataReport(dst, decoded, []string{BackupModulePresence})
			require.NoError(t, err)
			got, err := presence.GetFresh(ctx, dst)
			require.NoError(t, err)
			assert.Equal(t, presence.DefaultBirthdayHour, got.BirthdayHour, "hour %d", hour)
			assert.True(t, got.BirthdaysEnabled)
		}
	})

	t.Run("a reset deletes the rows of all three tables and keeps another group's", func(t *testing.T) {
		c := newChat(t, allOn)
		other := newChat(t, allOn)
		communitySeed(t, c)
		communitySeed(t, other)
		require.NoError(t, ClearChatData(c, []string{BackupModulePresence}))
		got, err := presence.GetFresh(ctx, c)
		require.NoError(t, err)
		assert.False(t, got.BirthdaysEnabled)
		assert.False(t, got.MilestonesEnabled)
		assert.False(t, got.WelcomeBackEnabled)
		b, m, a := communityCounts(t, c)
		assert.Zero(t, b, "birthdays survived the reset")
		assert.Zero(t, m, "the high-water row survived the reset")
		assert.Zero(t, a, "activity rows survived the reset")
		b, m, a = communityCounts(t, other)
		assert.Equal(t, [3]int64{1, 1, 1}, [3]int64{b, m, a}, "a reset touched another group")
	})

	// stepCases: an import of switches (b, m, w) into a group whose stored switches are (sb, sm, sw) with one row
	// of each table; the expected surviving rows are the ones whose switch stays on.
	cases := []struct {
		name         string
		src, stored  [3]bool
		wantSurvives [3]int64
	}{
		{"an import that writes everything off deletes every row", [3]bool{false, false, false}, [3]bool{true, true, true}, [3]int64{0, 0, 0}},
		{"an import that turns everything on from off deletes leftovers", [3]bool{true, true, true}, [3]bool{false, false, false}, [3]int64{0, 0, 0}},
		{"an import that keeps everything on keeps the rows", [3]bool{true, true, true}, [3]bool{true, true, true}, [3]int64{1, 1, 1}},
		{"each switch is judged on its own", [3]bool{true, false, true}, [3]bool{true, true, false}, [3]int64{1, 0, 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := newChat(t, func(chatID int64) *models.ChatPresence {
				return communityPresenceRow(chatID, tc.src[0], tc.src[1], tc.src[2], 9)
			})
			decoded, _ := export(t, src)
			dst := newChat(t, func(chatID int64) *models.ChatPresence {
				return communityPresenceRow(chatID, tc.stored[0], tc.stored[1], tc.stored[2], 9)
			})
			communitySeed(t, dst)
			_, err := ImportChatDataReport(dst, decoded, []string{BackupModulePresence})
			require.NoError(t, err)
			b, m, a := communityCounts(t, dst)
			assert.Equal(t, tc.wantSurvives, [3]int64{b, m, a})
		})
	}
}

// TestCommunityTablesStayOutOfBackup: no export of any module names a birthday, milestone or activity table or
// column, whatever the rows hold.
func TestCommunityTablesStayOutOfBackup(t *testing.T) {
	skipIfNoDb(t)
	utilscache.SetupTestMemoryMarshaler(t)
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 6_000_000_000_000)
	require.NoError(t, chats.EnsureChatInDb(chatID, "community_out_of_backup"))
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatMemberBirthday{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatMilestone{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatMemberActivity{})
		cleanupBackupChat(t, chatID)
	})
	require.NoError(t, db.DB.Create(communityPresenceRow(chatID, true, true, true, 11)).Error)
	communitySeed(t, chatID)
	exported, err := ExportChatData(chatID, "src", 1, AllExportableModules())
	require.NoError(t, err)
	raw, err := exported.ToJSON()
	require.NoError(t, err)
	text := string(raw)
	assert.Contains(t, text, "birthdays_enabled", "the settings must still travel")
	for _, leak := range []string{
		"chat_member_birthdays", "chat_milestones", "chat_member_activity", "birth_month", "birth_day",
		"last_greeted_year", "high_water", "active_days", "welcomed_back_unix", "last_active_day", "first_seen_unix",
	} {
		assert.False(t, strings.Contains(text, leak), "the export names %q", leak)
	}
}

// TestBackupPresenceHolidays: an untouched group exports no holiday key, and an import drops a country the
// holiday table does not know while keeping the switch.
func TestBackupPresenceHolidays(t *testing.T) {
	chatID := -time.Now().UnixNano()
	require.NoError(t, chats.EnsureChatInDb(chatID, "holidays"))
	require.NoError(t, db.DB.Create(communityPresenceRow(chatID, false, false, false, presence.DefaultBirthdayHour)).Error)
	data, err := exportPresenceData(chatID)
	require.NoError(t, err)
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "holiday")

	data.Settings.HolidaysEnabled = true
	data.Settings.HolidayCountry = "xx"
	raw, err = json.Marshal(data)
	require.NoError(t, err)
	var payload map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &payload))
	_, err = importPresence(db.DB, chatID, payload, &ImportReport{})
	require.NoError(t, err)
	got, err := presence.GetFresh(context.Background(), chatID)
	require.NoError(t, err)
	assert.True(t, got.HolidaysEnabled)
	assert.Empty(t, got.HolidayCountry)
}
