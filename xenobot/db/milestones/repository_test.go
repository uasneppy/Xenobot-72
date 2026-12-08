//go:build testtools

package milestones

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

var chatSeq atomic.Int64

// milestoneChat returns a fresh negative chat ID and removes its row when the test ends.
func milestoneChat(t *testing.T) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 4_000_000_000_000 + chatSeq.Add(1)*1_000_000_000)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatMilestone{})
	})
	return chatID
}

func TestMilestoneFor(t *testing.T) {
	cases := []struct{ count, want int64 }{
		{-5, 0}, {0, 0}, {1, 0}, {49, 0}, {50, 50}, {99, 50}, {100, 100}, {249, 100}, {250, 250}, {499, 250}, {500, 500},
		{999, 500}, {1000, 1000}, {2499, 1000}, {2500, 2500}, {4999, 2500}, {5000, 5000}, {9999, 5000}, {10000, 10000},
		{24999, 10000}, {25000, 25000}, {50000, 50000}, {99999, 50000}, {1234567, 1000000},
	}
	for _, c := range cases {
		if got := For(c.count); got != c.want {
			t.Errorf("For(%d) = %d, want %d", c.count, got, c.want)
		}
	}
}

func TestMilestoneObserve(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)

	t.Run("the first observation is a silent baseline", func(t *testing.T) {
		chatID := milestoneChat(t)
		res, err := Observe(ctx, chatID, 100, now)
		if err != nil || res.Outcome != Baseline {
			t.Fatalf("first Observe = %+v, %v, want Baseline", res, err)
		}
		hw, found, err := Get(ctx, chatID)
		if err != nil || !found || hw != 100 {
			t.Errorf("Get = %d, %v, %v, want 100", hw, found, err)
		}
	})

	t.Run("a higher milestone crosses once, a lower or equal one changes nothing", func(t *testing.T) {
		chatID := milestoneChat(t)
		_, _ = Observe(ctx, chatID, 100, now)
		res, err := Observe(ctx, chatID, 250, now.Add(time.Hour))
		if err != nil || res.Outcome != Crossed || res.Previous != 100 {
			t.Fatalf("Observe(250) = %+v, %v, want Crossed from 100", res, err)
		}
		for _, m := range []int64{250, 100, 50, 0} {
			res, err := Observe(ctx, chatID, m, now)
			if err != nil || res.Outcome != Unchanged {
				t.Errorf("Observe(%d) = %+v, %v, want Unchanged", m, res, err)
			}
		}
		hw, _, _ := Get(ctx, chatID)
		if hw != 250 {
			t.Errorf("high water = %d, want 250", hw)
		}
	})

	t.Run("Release restores the previous mark only while it is still the milestone", func(t *testing.T) {
		chatID := milestoneChat(t)
		_, _ = Observe(ctx, chatID, 100, now)
		_, _ = Observe(ctx, chatID, 250, now)
		if ok, err := Release(ctx, chatID, 250, 100); err != nil || !ok {
			t.Fatalf("Release = %v, %v", ok, err)
		}
		if hw, _, _ := Get(ctx, chatID); hw != 100 {
			t.Errorf("after Release high water = %d, want 100", hw)
		}
		_, _ = Observe(ctx, chatID, 500, now)
		if ok, _ := Release(ctx, chatID, 250, 100); ok {
			t.Error("a release of a milestone already passed changed the mark")
		}
		if hw, _, _ := Get(ctx, chatID); hw != 500 {
			t.Errorf("high water = %d, want 500", hw)
		}
	})

	t.Run("invalid arguments are refused", func(t *testing.T) {
		if _, err := Observe(ctx, 5, 100, now); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("positive chat = %v, want ErrInvalidValue", err)
		}
		if _, err := Observe(ctx, milestoneChat(t), -1, now); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("negative milestone = %v, want ErrInvalidValue", err)
		}
	})

	t.Run("DeleteChat and DeleteChatTx remove the mark and re-enabling baselines again", func(t *testing.T) {
		chatID, other := milestoneChat(t), milestoneChat(t)
		_, _ = Observe(ctx, chatID, 100, now)
		_, _ = Observe(ctx, other, 100, now)
		if err := DeleteChat(ctx, chatID); err != nil {
			t.Fatal(err)
		}
		if _, found, _ := Get(ctx, chatID); found {
			t.Error("DeleteChat left the row")
		}
		if _, found, _ := Get(ctx, other); !found {
			t.Error("DeleteChat removed another chat's row")
		}
		if res, _ := Observe(ctx, chatID, 250, now); res.Outcome != Baseline {
			t.Errorf("after a delete the next Observe = %+v, want a silent Baseline", res)
		}
		if err := db.DB.Transaction(func(tx *gorm.DB) error { return DeleteChatTx(tx, chatID) }); err != nil {
			t.Fatal(err)
		}
		if _, found, _ := Get(ctx, chatID); found {
			t.Error("DeleteChatTx left the row")
		}
	})

	// SQLite answers "database is locked" to a concurrent writer where PostgreSQL waits, so the concurrent
	// case is registered on PostgreSQL only (make test-postgres-integrity).
	if db.DB.Name() == "postgres" {
		t.Run("eight concurrent observers cross a milestone once", func(t *testing.T) {
			chatID := milestoneChat(t)
			_, _ = Observe(ctx, chatID, 100, now)
			var (
				crossed atomic.Int64
				failure atomic.Value
				wg      sync.WaitGroup
				start   = make(chan struct{})
			)
			for range 8 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					res, err := Observe(ctx, chatID, 250, now)
					if err != nil {
						failure.Store(err)
						return
					}
					if res.Outcome == Crossed {
						crossed.Add(1)
					}
				}()
			}
			close(start)
			wg.Wait()
			if err, _ := failure.Load().(error); err != nil {
				t.Fatalf("an observer failed: %v", err)
			}
			if crossed.Load() != 1 {
				t.Errorf("%d observers crossed, want exactly 1", crossed.Load())
			}
		})
	}
}
