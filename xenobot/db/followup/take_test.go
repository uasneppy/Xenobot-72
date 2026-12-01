//go:build testtools

package followup

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestFollowupTakeAndRestore: Take deletes a claimed row only for its holder and reports whether it did;
// Restore puts a taken row back as pending with its ID, created_at and attempts, and writes nothing when the
// row, or a row of the same member and day, exists (review WR-02).
func TestFollowupTakeAndRestore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("Take deletes only for the holder", func(t *testing.T) {
		chatID := followupChat(t)
		row, token := claimOne(t, ctx, chatID, 5, now)
		if taken, err := Take(ctx, row.ID, NewClaimToken()); err != nil || taken {
			t.Fatalf("Take(other token) = %v, %v, want false", taken, err)
		}
		if _, err := Take(ctx, row.ID, ""); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("Take(empty) err = %v, want ErrInvalidToken", err)
		}
		if taken, err := Take(ctx, row.ID, token); err != nil || !taken {
			t.Fatalf("Take(holder) = %v, %v, want true", taken, err)
		}
		if _, ok := rowByID(t, row.ID); ok {
			t.Fatal("the holder's Take left the row")
		}
		if taken, err := Take(ctx, row.ID, token); err != nil || taken {
			t.Fatalf("a second Take = %v, %v, want false", taken, err)
		}
	})

	t.Run("Restore puts a taken row back as it was, pending", func(t *testing.T) {
		chatID := followupChat(t)
		row, token := claimOne(t, ctx, chatID, 5, now)
		if err := db.DB.Model(&models.ChatFollowup{}).Where("id = ?", row.ID).Update("attempts", 2).Error; err != nil {
			t.Fatal(err)
		}
		row.Attempts = 2
		if taken, err := Take(ctx, row.ID, token); err != nil || !taken {
			t.Fatalf("Take = %v, %v", taken, err)
		}
		due := now.Add(10 * time.Minute)
		if restored, err := Restore(ctx, row, due); err != nil || !restored {
			t.Fatalf("Restore = %v, %v, want true", restored, err)
		}
		back, ok := rowByID(t, row.ID)
		if !ok {
			t.Fatal("Restore wrote no row")
		}
		if back.State != models.ChatFollowupPending || back.ClaimToken != "" || back.ClaimedAt != nil || back.Attempts != 2 ||
			!back.DueAt.Equal(due) || !back.CreatedAt.Equal(row.CreatedAt) ||
			back.MessageID != row.MessageID || back.What != row.What || back.EventOn != row.EventOn {
			t.Errorf("restored row = %+v, want the taken row pending, due %v", back, due)
		}
		if restored, err := Restore(ctx, row, due); err != nil || restored {
			t.Fatalf("a second Restore = %v, %v, want false", restored, err)
		}
	})

	t.Run("Restore yields to a new plan of the same member and day", func(t *testing.T) {
		chatID := followupChat(t)
		row, token := claimOne(t, ctx, chatID, 5, now)
		if taken, err := Take(ctx, row.ID, token); err != nil || !taken {
			t.Fatalf("Take = %v, %v", taken, err)
		}
		mustAdd(t, ctx, entryFor(chatID, 5, row.EventOn, now.Add(time.Hour)), Added)
		if restored, err := Restore(ctx, row, now.Add(10*time.Minute)); err != nil || restored {
			t.Fatalf("Restore over a new row of the same day = %v, %v, want false", restored, err)
		}
		if rows := storedRows(t, chatID); len(rows) != 1 || rows[0].ID == row.ID {
			t.Errorf("rows = %+v, want only the new plan", rows)
		}
	})

	t.Run("Restore refuses a zero due time and a missing ID", func(t *testing.T) {
		if _, err := Restore(ctx, models.ChatFollowup{ID: 1}, time.Time{}); !errors.Is(err, ErrInvalidEntry) {
			t.Fatalf("Restore(zero due) err = %v, want ErrInvalidEntry", err)
		}
		if _, err := Restore(ctx, models.ChatFollowup{}, now); !errors.Is(err, ErrInvalidEntry) {
			t.Fatalf("Restore(no ID) err = %v, want ErrInvalidEntry", err)
		}
	})
}
