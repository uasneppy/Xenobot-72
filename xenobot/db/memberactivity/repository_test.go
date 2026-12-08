//go:build testtools

package memberactivity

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

const day = 24 * time.Hour

// activityChat returns a fresh negative chat ID and removes its rows when the test ends.
func activityChat(t *testing.T) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 5_000_000_000_000 + chatSeq.Add(1)*1_000_000_000)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatMemberActivity{})
	})
	return chatID
}

// seedActivity stores a member who has been active on days distinct days, last seen lastSeen ago before now.
func seedActivity(t *testing.T, chatID, userID int64, now time.Time, days int, lastSeenAgo, welcomedAgo time.Duration) {
	t.Helper()
	row := models.ChatMemberActivity{
		ChatID:        chatID,
		UserID:        userID,
		FirstSeenUnix: now.Add(-lastSeenAgo - 100*day).Unix(),
		LastSeenUnix:  now.Add(-lastSeenAgo).Unix(),
		ActiveDays:    days,
		LastActiveDay: int(UTCDay(now.Add(-lastSeenAgo))),
	}
	if welcomedAgo > 0 {
		row.WelcomedBackUnix = now.Add(-welcomedAgo).Unix()
	}
	if err := db.DB.Create(&row).Error; err != nil {
		t.Fatalf("seed the activity row: %v", err)
	}
}

func TestMemberActivityObserve(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	rule := WelcomeRule{Allow: true, MinDays: 10, Gap: 21 * day, Cooldown: 60 * day}

	t.Run("UTCDay is the day number since the epoch", func(t *testing.T) {
		if got := UTCDay(time.Unix(86399, 0)); got != 0 {
			t.Errorf("UTCDay(86399) = %d, want 0", got)
		}
		if got := UTCDay(time.Unix(86400, 0)); got != 1 {
			t.Errorf("UTCDay(86400) = %d, want 1", got)
		}
		if got := UTCDay(time.Unix(1_800_000_000, 0)); got != 20833 {
			t.Errorf("UTCDay(1.8e9) = %d, want 20833", got)
		}
	})

	t.Run("a first observation inserts the row and welcomes nobody", func(t *testing.T) {
		chatID := activityChat(t)
		welcome, err := Observe(ctx, chatID, 10, now, rule)
		if err != nil || welcome {
			t.Fatalf("Observe = %v, %v, want false", welcome, err)
		}
		row, found, err := Get(ctx, chatID, 10)
		if err != nil || !found {
			t.Fatalf("Get = %+v, %v, %v", row, found, err)
		}
		if row.FirstSeenUnix != now.Unix() || row.LastSeenUnix != now.Unix() || row.ActiveDays != 1 ||
			int64(row.LastActiveDay) != UTCDay(now) || row.WelcomedBackUnix != 0 {
			t.Errorf("row = %+v", row)
		}
	})

	t.Run("distinct UTC days are counted once each", func(t *testing.T) {
		chatID := activityChat(t)
		start := time.Unix(day.Nanoseconds()/1e9*20000+3600, 0)
		for _, step := range []struct {
			at   time.Duration
			days int
		}{{0, 1}, {2 * time.Hour, 1}, {10 * time.Hour, 1}, {day, 2}, {day + time.Hour, 2}, {3 * day, 3}} {
			if _, err := Observe(ctx, chatID, 10, start.Add(step.at), WelcomeRule{}); err != nil {
				t.Fatal(err)
			}
			row, _, _ := Get(ctx, chatID, 10)
			if row.ActiveDays != step.days {
				t.Fatalf("at +%v active_days = %d, want %d", step.at, row.ActiveDays, step.days)
			}
		}
		// A late-delivered older observation neither counts a day nor moves the clock backwards.
		if _, err := Observe(ctx, chatID, 10, start, WelcomeRule{}); err != nil {
			t.Fatal(err)
		}
		row, _, _ := Get(ctx, chatID, 10)
		if row.ActiveDays != 3 || row.LastSeenUnix != start.Add(3*day).Unix() {
			t.Errorf("after an older observation row = %+v", row)
		}
	})

	t.Run("an eligible returning member is welcomed once", func(t *testing.T) {
		chatID := activityChat(t)
		seedActivity(t, chatID, 10, now, 12, 30*day, 0)
		welcome, err := Observe(ctx, chatID, 10, now, rule)
		if err != nil || !welcome {
			t.Fatalf("Observe = %v, %v, want true", welcome, err)
		}
		row, _, _ := Get(ctx, chatID, 10)
		if row.WelcomedBackUnix != now.Unix() || row.LastSeenUnix != now.Unix() || row.ActiveDays != 13 {
			t.Errorf("row after the welcome = %+v", row)
		}
		if again, _ := Observe(ctx, chatID, 10, now, rule); again {
			t.Error("a second Observe at once welcomed again")
		}
	})

	t.Run("each rule part must hold", func(t *testing.T) {
		cases := []struct {
			name                  string
			days                  int
			lastSeenAgo, welcomed time.Duration
			want                  bool
		}{
			{"not enough active days", 9, 30 * day, 0, false},
			{"exactly the minimum days", 10, 30 * day, 0, true},
			{"gap too short", 12, 5 * day, 0, false},
			{"exactly the gap", 12, 21 * day, 0, true},
			{"welcomed back recently", 12, 30 * day, 30 * day, false},
			{"welcomed back long ago", 12, 30 * day, 61 * day, true},
			{"welcomed back exactly the cooldown ago", 12, 30 * day, 60 * day, true},
		}
		for _, c := range cases {
			chatID := activityChat(t)
			seedActivity(t, chatID, 10, now, c.days, c.lastSeenAgo, c.welcomed)
			got, err := Observe(ctx, chatID, 10, now, rule)
			if err != nil || got != c.want {
				t.Errorf("%s: Observe = %v, %v, want %v", c.name, got, err, c.want)
			}
		}
	})

	t.Run("with Allow false the row is only touched", func(t *testing.T) {
		chatID := activityChat(t)
		seedActivity(t, chatID, 10, now, 12, 30*day, 0)
		off := rule
		off.Allow = false
		got, err := Observe(ctx, chatID, 10, now, off)
		if err != nil || got {
			t.Fatalf("Observe = %v, %v, want false", got, err)
		}
		row, _, _ := Get(ctx, chatID, 10)
		if row.LastSeenUnix != now.Unix() || row.ActiveDays != 13 || row.WelcomedBackUnix != 0 {
			t.Errorf("row after the touch = %+v", row)
		}
		// Now the gap is gone, so turning the rule on later does not welcome this return.
		if again, _ := Observe(ctx, chatID, 10, now.Add(time.Minute), rule); again {
			t.Error("a welcome was owed to a return that the touch already consumed")
		}
	})

	t.Run("invalid arguments are refused", func(t *testing.T) {
		if _, err := Observe(ctx, 5, 10, now, rule); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("positive chat = %v, want ErrInvalidValue", err)
		}
		if _, err := Observe(ctx, activityChat(t), 0, now, rule); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("user 0 = %v, want ErrInvalidValue", err)
		}
	})

	t.Run("deletes are scoped", func(t *testing.T) {
		chatID, other := activityChat(t), activityChat(t)
		for _, c := range []int64{chatID, other} {
			_, _ = Observe(ctx, c, 10, now, rule)
			_, _ = Observe(ctx, c, 11, now, rule)
		}
		if ok, err := DeleteMember(ctx, chatID, 10); err != nil || !ok {
			t.Fatalf("DeleteMember = %v, %v", ok, err)
		}
		if ok, _ := DeleteMember(ctx, chatID, 10); ok {
			t.Error("a second DeleteMember reported a row")
		}
		if _, found, _ := Get(ctx, chatID, 11); !found {
			t.Error("another member's row was deleted")
		}
		if _, found, _ := Get(ctx, other, 10); !found {
			t.Error("another chat's row was deleted")
		}
		if err := DeleteChat(ctx, chatID); err != nil {
			t.Fatal(err)
		}
		if _, found, _ := Get(ctx, chatID, 11); found {
			t.Error("DeleteChat left a row")
		}
		_, _ = Observe(ctx, chatID, 10, now, rule)
		if err := db.DB.Transaction(func(tx *gorm.DB) error { return DeleteChatTx(tx, chatID) }); err != nil {
			t.Fatal(err)
		}
		if _, found, _ := Get(ctx, chatID, 10); found {
			t.Error("DeleteChatTx left a row")
		}
		if _, found, _ := Get(ctx, other, 11); !found {
			t.Error("DeleteChatTx removed another chat's row")
		}
	})

	// SQLite answers "database is locked" to a concurrent writer where PostgreSQL waits, so the concurrent
	// case is registered on PostgreSQL only (make test-postgres-integrity).
	if db.DB.Name() == "postgres" {
		t.Run("eight concurrent observers welcome one return once", func(t *testing.T) {
			chatID := activityChat(t)
			seedActivity(t, chatID, 10, now, 12, 30*day, 0)
			var (
				wins    atomic.Int64
				failure atomic.Value
				wg      sync.WaitGroup
				start   = make(chan struct{})
			)
			for range 8 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					ok, err := Observe(ctx, chatID, 10, now, rule)
					if err != nil {
						failure.Store(err)
						return
					}
					if ok {
						wins.Add(1)
					}
				}()
			}
			close(start)
			wg.Wait()
			if err, _ := failure.Load().(error); err != nil {
				t.Fatalf("an observer failed: %v", err)
			}
			if wins.Load() != 1 {
				t.Errorf("%d observers welcomed, want exactly 1", wins.Load())
			}
		})
	}
}
