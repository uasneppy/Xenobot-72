//go:build testtools

package adminguard

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	log "github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

var chatSeq atomic.Int64

// guardChat returns a fresh chat ID whose rows are removed after the test.
func guardChat(t *testing.T) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano() + chatSeq.Add(1))
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatAdminGuard{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatAdminGuardPause{})
	})
	return chatID
}

func switchRows(t *testing.T, chatID int64) (n int64) {
	t.Helper()
	if err := db.DB.Model(&models.ChatAdminGuard{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// wantState checks Get and GetFresh. A write that did not drop the key leaves Get stale.
func wantState(t *testing.T, step string, chatID int64, enabled bool, paused ...int64) {
	t.Helper()
	for name, read := range map[string]func(context.Context, int64) (State, error){"Get": Get, "GetFresh": GetFresh} {
		got, err := read(context.Background(), chatID)
		if err != nil || got.Enabled != enabled {
			t.Fatalf("%s: %s = %+v, %v, want enabled %v", step, name, got, err, enabled)
		}
	}
	pauses, err := ListPauses(context.Background(), chatID)
	got := make([]int64, 0, len(pauses))
	for _, p := range pauses {
		got = append(got, p.UserID)
	}
	slices.Sort(got)
	if err != nil || !slices.Equal(got, paused) {
		t.Fatalf("%s: paused = %v, %v, want %v", step, got, err, paused)
	}
}

// TestAdminGuardPauseReadFresh: a pause written or ended by another writer counts at once, though
// the switch is cached.
func TestAdminGuardPauseReadFresh(t *testing.T) {
	cache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()
	chatID := guardChat(t)
	if err := SetEnabled(ctx, chatID, true, 1); err != nil {
		t.Fatal(err)
	}
	if IsPaused(ctx, chatID, 100) {
		t.Fatal("IsPaused before any pause")
	}
	// Written past the repository, so no cache key is dropped.
	row := models.ChatAdminGuardPause{ChatID: chatID, UserID: 100, Removed: 10, CreatedAt: time.Now().UTC()}
	if err := db.DB.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if !IsPaused(ctx, chatID, 100) {
		t.Fatal("IsPaused after another writer's pause = false")
	}
	if err := db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatAdminGuardPause{}).Error; err != nil {
		t.Fatal(err)
	}
	if IsPaused(ctx, chatID, 100) {
		t.Fatal("IsPaused after another writer ended the pause = true")
	}
}

func TestAdminGuardRepository(t *testing.T) {
	cache.SetupTestMemoryMarshaler(t)
	ctx := context.Background()
	chatID, other := guardChat(t), guardChat(t)
	const by, first, second = int64(7), int64(100), int64(50)

	wantState(t, "a chat with no row", chatID, false)
	if switchRows(t, chatID) != 0 {
		t.Fatal("a read created a row")
	}
	if added, err := AddPause(ctx, Pause{ChatID: chatID, UserID: first, Removed: 10}); err != nil || added {
		t.Fatalf("AddPause with no row = %v, %v, want false", added, err)
	}
	if switchRows(t, chatID) != 0 {
		t.Fatal("AddPause created a switch row")
	}

	for _, c := range []int64{chatID, other} {
		if err := SetEnabled(ctx, c, true, by); err != nil {
			t.Fatalf("set on: %v", err)
		}
	}
	wantState(t, "after on", chatID, true)
	if IsPaused(ctx, chatID, first) {
		t.Fatal("IsPaused before any pause")
	}

	older := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if added, err := AddPause(ctx, Pause{ChatID: chatID, UserID: first, Removed: 10, CreatedAt: older}); err != nil || !added {
		t.Fatalf("AddPause = %v, %v, want true", added, err)
	}
	wantState(t, "after the first pause", chatID, true, first)
	if !IsPaused(ctx, chatID, first) || IsPaused(ctx, chatID, second) || IsPaused(ctx, other, first) {
		t.Fatal("IsPaused after the first pause: want only that user in that chat")
	}
	if added, err := AddPause(ctx, Pause{ChatID: chatID, UserID: first, Removed: 99}); err != nil || added {
		t.Fatalf("second AddPause = %v, %v, want false", added, err)
	}
	for _, p := range []Pause{{ChatID: chatID, UserID: second, Removed: 12}, {ChatID: other, UserID: first, Removed: 11}} {
		if added, err := AddPause(ctx, p); err != nil || !added {
			t.Fatalf("AddPause(%+v) = %v, %v, want true", p, added, err)
		}
	}

	pauses, err := ListPauses(ctx, chatID)
	if err != nil || len(pauses) != 2 {
		t.Fatalf("ListPauses = %+v, %v, want two", pauses, err)
	}
	got := []Pause{pauses[0], pauses[1]}
	if !got[0].CreatedAt.Equal(older) || got[1].CreatedAt.IsZero() {
		t.Fatalf("times = %v, %v, want the given one and now", got[0].CreatedAt, got[1].CreatedAt)
	}
	got[0].CreatedAt, got[1].CreatedAt = time.Time{}, time.Time{}
	want := []Pause{{ChatID: chatID, UserID: first, Removed: 10}, {ChatID: chatID, UserID: second, Removed: 12}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListPauses = %+v, want oldest first %+v", got, want)
	}

	if ended, err := EndPause(ctx, chatID, first); err != nil || !ended {
		t.Fatalf("EndPause = %v, %v, want true", ended, err)
	}
	wantState(t, "after the end of one pause", chatID, true, second)
	if IsPaused(ctx, chatID, first) || !IsPaused(ctx, chatID, second) {
		t.Fatal("IsPaused does not follow EndPause")
	}
	if ended, err := EndPause(ctx, chatID, first); err != nil || ended {
		t.Fatalf("second EndPause = %v, %v, want false", ended, err)
	}

	if err := SetEnabled(ctx, chatID, true, by); err != nil {
		t.Fatalf("set on again: %v", err)
	}
	wantState(t, "on again keeps the pauses", chatID, true, second)

	if err := SetEnabled(ctx, chatID, false, 8); err != nil {
		t.Fatalf("set off: %v", err)
	}
	wantState(t, "after off", chatID, false)
	if IsPaused(ctx, chatID, second) {
		t.Fatal("IsPaused after off")
	}
	if pauses, err := ListPauses(ctx, chatID); err != nil || len(pauses) != 0 {
		t.Fatalf("ListPauses after off = %+v, %v, want none", pauses, err)
	}
	if added, err := AddPause(ctx, Pause{ChatID: chatID, UserID: first, Removed: 10}); err != nil || added {
		t.Fatalf("AddPause while off = %v, %v, want false", added, err)
	}
	var row models.ChatAdminGuard
	if err := db.DB.Where("chat_id = ?", chatID).Take(&row).Error; err != nil || row.Enabled || row.UpdatedBy != 8 || switchRows(t, chatID) != 1 {
		t.Fatalf("stored row = %+v, %v, want one row off by 8", row, err)
	}
	wantState(t, "the other chat keeps its pause", other, true, first)
}

func TestAdminGuardIsPausedWithoutDatabase(t *testing.T) {
	hook := logtest.NewGlobal()
	defer log.StandardLogger().ReplaceHooks(make(log.LevelHooks))
	ctx := context.Background()
	chatID := guardChat(t)
	lastWarn.Store(0)

	saved := db.DB
	db.DB = nil
	defer func() { db.DB = saved }()

	for range 3 {
		if IsPaused(ctx, chatID, 100) {
			t.Fatal("IsPaused with no database = true, want false")
		}
	}
	warns := 0
	for _, entry := range hook.AllEntries() {
		if entry.Level == log.WarnLevel {
			warns++
		}
	}
	if warns != 1 {
		t.Fatalf("warnings = %d, want one a minute", warns)
	}
	if _, err := Get(ctx, chatID); err == nil {
		t.Error("Get with no database returned no error")
	}
	if _, err := ListPauses(ctx, chatID); err == nil {
		t.Error("ListPauses with no database returned no error")
	}
	if err := SetEnabled(ctx, chatID, true, 1); err == nil {
		t.Error("SetEnabled with no database returned no error")
	}
	if added, err := AddPause(ctx, Pause{ChatID: chatID, UserID: 100}); err == nil || added {
		t.Errorf("AddPause with no database = %v, %v, want an error", added, err)
	}
	if ended, err := EndPause(ctx, chatID, 100); err == nil || ended {
		t.Errorf("EndPause with no database = %v, %v, want an error", ended, err)
	}
}

// TestAdminGuardPauseOneWinner: of several AddPause calls for one admin exactly one reports
// added, and a switch turned off while pauses are added leaves none behind.
func TestAdminGuardPauseOneWinner(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	const workers = 8
	// race runs add in all workers at once and returns how many reported added.
	race := func(t *testing.T, during func() error, add func(worker int) (bool, error)) int {
		t.Helper()
		var (
			wins  atomic.Int64
			wg    sync.WaitGroup
			start = make(chan struct{})
			errs  = make(chan error, workers+1)
		)
		for i := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				added, err := add(i)
				if added {
					wins.Add(1)
				}
				errs <- err
			}()
		}
		if during != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs <- during()
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		return int(wins.Load())
	}

	cases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"one after another", func(t *testing.T) {
			chatID := guardChat(t)
			if err := SetEnabled(ctx, chatID, true, 1); err != nil {
				t.Fatal(err)
			}
			wins := 0
			for range workers {
				added, err := AddPause(ctx, Pause{ChatID: chatID, UserID: 100, Removed: 10})
				if err != nil {
					t.Fatal(err)
				}
				if added {
					wins++
				}
			}
			if wins != 1 {
				t.Fatalf("winners = %d, want 1", wins)
			}
		}},
	}
	// SQLite answers "database is locked" to concurrent writers, so the concurrent cases run on
	// PostgreSQL only (make test-postgres-integrity).
	if db.DB.Name() == "postgres" {
		cases = append(cases, []struct {
			name string
			run  func(t *testing.T)
		}{
			{"at once", func(t *testing.T) {
				chatID := guardChat(t)
				if err := SetEnabled(ctx, chatID, true, 1); err != nil {
					t.Fatal(err)
				}
				wins := race(t, nil, func(int) (bool, error) {
					return AddPause(ctx, Pause{ChatID: chatID, UserID: 100, Removed: 10})
				})
				if wins != 1 {
					t.Fatalf("winners = %d, want 1", wins)
				}
			}},
			{"against off", func(t *testing.T) {
				for range 30 {
					chatID := guardChat(t)
					if err := SetEnabled(ctx, chatID, true, 1); err != nil {
						t.Fatal(err)
					}
					race(t, func() error { return SetEnabled(ctx, chatID, false, 1) }, func(i int) (bool, error) {
						return AddPause(ctx, Pause{ChatID: chatID, UserID: int64(100 + i), Removed: 10})
					})
					if pauses, err := ListPauses(ctx, chatID); err != nil || len(pauses) != 0 {
						t.Fatalf("pauses left after off = %+v, %v", pauses, err)
					}
				}
			}},
		}...)
	}
	for _, c := range cases {
		t.Run(c.name, c.run)
	}
}
