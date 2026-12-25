//go:build testtools

package modules

import (
	"context"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/devs"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
)

// TestUpkeepBlanksNamesNotSeenForAYear: the hourly upkeep empties the names of accounts not seen for a
// year, in batches, and keeps the row and its language. Recent accounts, the team and the owner keep
// theirs.
func TestUpkeepBlanksNamesNotSeenForAYear(t *testing.T) {
	old := time.Now().Add(-userNameRetention - 24*time.Hour)
	recent := time.Now().Add(-userNameRetention + 24*time.Hour)
	seed := func(seen, written time.Time) int64 {
		t.Helper()
		id := uniqueLinkOwnerID()
		row := models.User{UserId: id, UserName: "someone", Name: "Some One", Language: "en", LastActivity: seen}
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.DB.Model(&models.User{}).Where("user_id = ?", id).
			UpdateColumn("updated_at", written).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Where("user_id = ?", id).Delete(&models.User{}) })
		return id
	}
	gone := []int64{seed(old, old), seed(old, old), seed(time.Time{}, old)}
	owner, dev := seed(old, old), seed(old, old)
	kept := []int64{seed(recent, old), seed(old, recent), seed(time.Time{}, recent), owner, dev}
	if err := devs.AddDev(dev); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = devs.RemDev(dev) })
	mreqSwap(t, &config.AppConfig.OwnerId, owner)
	mreqSwap(t, &modRecordSweepBatch, 2)
	// Read once, so a cached copy of the old names exists.
	if _, name, _ := user.GetUserInfoById(gone[0]); name != "Some One" {
		t.Fatalf("name before = %q", name)
	}

	client := newModuleBotClient()
	sweepModRecords(context.Background(), newModuleTestBot(client))

	for _, id := range gone {
		row, err := user.GetUserBasicInfoCached(id)
		if err != nil || row.UserName != "" || row.Name != "" || row.Language != "en" {
			t.Errorf("stale account = %+v, %v, want the row without its names", row, err)
		}
	}
	for i, id := range kept {
		if username, name, _ := user.GetUserInfoById(id); username == "" || name == "" {
			t.Errorf("kept account %d lost its names", i)
		}
	}
}
