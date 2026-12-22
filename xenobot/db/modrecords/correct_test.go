//go:build testtools

package modrecords

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
)

func TestModRecordCorrect(t *testing.T) {
	ctx := context.Background()
	chat := newChat(t)
	id := add(t, record(chat, newUser(), ActionDelete, time.Time{}))
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

	won, rec, err := Correct(ctx, id, 11, now)
	if err != nil || !won || rec == nil || rec.CorrectedBy != 11 || rec.CorrectedAt == nil || !rec.CorrectedAt.Equal(now) {
		t.Fatalf("first Correct = %v, %+v, %v", won, rec, err)
	}
	won, rec, err = Correct(ctx, id, 22, now.Add(time.Minute))
	if err != nil || won || rec == nil || rec.CorrectedBy != 11 || !rec.CorrectedAt.Equal(now) {
		t.Errorf("second Correct = %v, %+v, %v, want the first admin", won, rec, err)
	}
	if won, rec, err = Correct(ctx, -1, 11, now); err != nil || won || rec != nil {
		t.Errorf("Correct of nothing = %v, %+v, %v", won, rec, err)
	}

	// Only PostgreSQL takes concurrent writers, so the case is registered there alone.
	if db.DB.Name() == "postgres" {
		t.Run("one of many at once wins", func(t *testing.T) {
			id := add(t, record(newChat(t), newUser(), ActionDelete, time.Time{}))
			var wins atomic.Int64
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range 8 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					won, rec, err := Correct(ctx, id, int64(i+1), time.Now())
					if err != nil || rec == nil || rec.CorrectedBy == 0 {
						t.Errorf("Correct = %+v, %v", rec, err)
					}
					if won {
						wins.Add(1)
					}
				}()
			}
			close(start)
			wg.Wait()
			if wins.Load() != 1 {
				t.Errorf("winners = %d, want 1", wins.Load())
			}
		})
	}
}
