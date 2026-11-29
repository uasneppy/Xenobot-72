//go:build testtools

package memberreq

import (
	"context"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// orphanIDsIn returns the IDs of the listed holds that belong to chatID, so rows other tests
// left in a shared database never decide the outcome.
func orphanIDsIn(rows []models.ChatRequirementHold, chatID int64) map[int64]bool {
	ids := map[int64]bool{}
	for _, row := range rows {
		if row.ChatID == chatID {
			ids[row.ID] = true
		}
	}
	return ids
}

func TestOrphanMuteHolds(t *testing.T) {
	ctx := context.Background()
	chatID := requirementsChat(t)
	now := time.Now()
	at := func(d time.Duration) *time.Time { ts := now.Add(-d); return &ts }
	before := now.Add(-5 * time.Minute)

	orphan := seedHold(t, chatID, 1, models.RequirementActionMute, now.Add(-time.Hour), at(10*time.Minute))
	withNotice := seedHold(t, chatID, 2, models.RequirementActionMute, now.Add(-time.Hour), at(10*time.Minute))
	if err := db.DB.Model(&models.ChatRequirementHold{}).Where("id = ?", withNotice.ID).Update("notice_msg_id", 55).Error; err != nil {
		t.Fatalf("store notice: %v", err)
	}
	pending := seedHold(t, chatID, 3, models.RequirementActionMute, now.Add(-time.Hour), nil)
	young := seedHold(t, chatID, 4, models.RequirementActionMute, now.Add(-time.Hour), at(10*time.Second))
	warn := seedHold(t, chatID, 5, models.RequirementActionWarn, now.Add(-time.Hour), at(10*time.Minute))

	rows, err := ListOrphanMuteHolds(ctx, before, 1000)
	if err != nil {
		t.Fatalf("ListOrphanMuteHolds: %v", err)
	}
	ids := orphanIDsIn(rows, chatID)
	if len(ids) != 1 || !ids[orphan.ID] {
		t.Fatalf("listed %v, want only the punished mute with no notice (%d)", ids, orphan.ID)
	}

	for _, other := range []models.ChatRequirementHold{withNotice, pending, young, warn} {
		if won, err := ClaimOrphanMuteHold(ctx, other.ID, before); err != nil || won {
			t.Errorf("claim of hold %d (user %d) = (%v, %v), want (false, nil)", other.ID, other.UserID, won, err)
		}
	}

	won, err := ClaimOrphanMuteHold(ctx, orphan.ID, before)
	if err != nil || !won {
		t.Fatalf("claim of the orphan = (%v, %v), want (true, nil)", won, err)
	}
	if again, err := ClaimOrphanMuteHold(ctx, orphan.ID, before); err != nil || again {
		t.Errorf("second claim = (%v, %v), want (false, nil)", again, err)
	}
	stored := storedHold(t, chatID, 1)
	if stored.PunishedAt == nil || time.Since(*stored.PunishedAt) > 5*time.Second {
		t.Errorf("punished_at after the claim = %v, want stamped now", stored.PunishedAt)
	}
	rows, err = ListOrphanMuteHolds(ctx, before, 1000)
	if err != nil {
		t.Fatalf("ListOrphanMuteHolds: %v", err)
	}
	if ids := orphanIDsIn(rows, chatID); len(ids) != 0 {
		t.Errorf("listed after the claim %v, want none", ids)
	}

	t.Run("the limit bounds the batch", func(t *testing.T) {
		limitChat := requirementsChat(t)
		for user := int64(1); user <= 3; user++ {
			seedHold(t, limitChat, user, models.RequirementActionMute, now.Add(-time.Hour), at(time.Hour+time.Duration(user)*time.Second))
		}
		got, err := ListOrphanMuteHolds(ctx, before, 2)
		if err != nil {
			t.Fatalf("ListOrphanMuteHolds: %v", err)
		}
		if len(got) > 2 {
			t.Errorf("listed %d rows, want at most the limit 2", len(got))
		}
	})
}

func TestOrphanMuteHoldClaimConcurrent(t *testing.T) {
	ctx := context.Background()
	chatID := requirementsChat(t)
	punished := time.Now().Add(-10 * time.Minute)
	hold := seedHold(t, chatID, 7, models.RequirementActionMute, time.Now().Add(-time.Hour), &punished)
	before := time.Now().Add(-5 * time.Minute)

	won, lost, failed := raceClaims(16, func() (bool, error) { return ClaimOrphanMuteHold(ctx, hold.ID, before) })
	if won != 1 || failed != 0 || lost != 15 {
		t.Errorf("claims won %d, lost %d, failed %d; want exactly one winner and no error", won, lost, failed)
	}
}
