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

func TestModRecordUncorrect(t *testing.T) {
	ctx := context.Background()
	id := add(t, record(newChat(t), newUser(), ActionDelete, time.Time{}))
	at := time.Now().UTC().Truncate(time.Microsecond)
	if won, _, err := Correct(ctx, id, 11, at); err != nil || !won {
		t.Fatalf("Correct = %v, %v", won, err)
	}
	// Another admin's ID or another time undoes nothing.
	for _, other := range []struct {
		admin int64
		at    time.Time
	}{{22, at}, {11, at.Add(time.Second)}} {
		if err := Uncorrect(ctx, id, other.admin, other.at); err != nil {
			t.Fatalf("Uncorrect: %v", err)
		}
		if rec, err := Get(ctx, id); err != nil || rec.CorrectedBy != 11 {
			t.Fatalf("after Uncorrect(%d, %v): %+v, %v", other.admin, other.at, rec, err)
		}
	}
	if err := Uncorrect(ctx, id, 11, at); err != nil {
		t.Fatalf("Uncorrect: %v", err)
	}
	if rec, err := Get(ctx, id); err != nil || rec.CorrectedAt != nil || rec.CorrectedBy != 0 {
		t.Fatalf("after Uncorrect: %+v, %v", rec, err)
	}
	if won, _, err := Correct(ctx, id, 22, at); err != nil || !won {
		t.Errorf("Correct after Uncorrect = %v, %v", won, err)
	}
}
