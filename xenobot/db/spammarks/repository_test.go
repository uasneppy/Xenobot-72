//go:build testtools

package spammarks

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

var idSeq atomic.Int64

func newChat(t *testing.T) int64 {
	t.Helper()
	id := -(time.Now().UnixNano()%1_000_000_000_000 + idSeq.Add(1))
	t.Cleanup(func() {
		if err := db.DB.Where("chat_id = ?", id).Delete(&models.ChatSpamMark{}).Error; err != nil {
			t.Errorf("remove rows: %v", err)
		}
	})
	return id
}

func print32(i int) string { return fmt.Sprintf("%032x", i) }

func set(t *testing.T, chat int64, fingerprint, verdict string) {
	t.Helper()
	if err := Set(context.Background(), chat, fingerprint, verdict, 7); err != nil {
		t.Fatalf("Set: %v", err)
	}
}

func wantVerdict(t *testing.T, chat int64, fingerprint, want string) {
	t.Helper()
	got, err := Get(context.Background(), chat, fingerprint)
	if err != nil || got != want {
		t.Errorf("Get(%d, %s) = %q, %v, want %q", chat, fingerprint, got, err, want)
	}
}

func count(t *testing.T, chat int64) int64 {
	t.Helper()
	var n int64
	if err := db.DB.Model(&models.ChatSpamMark{}).Where("chat_id = ?", chat).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// seed stores a mark made age ago.
func seed(t *testing.T, chat int64, fingerprint, verdict string, age time.Duration) {
	t.Helper()
	row := models.ChatSpamMark{
		ChatID: chat, Fingerprint: fingerprint, Verdict: verdict, MarkedBy: 1, CreatedAt: time.Now().Add(-age).UTC(),
	}
	if err := db.DB.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
}

func TestSpamMarkSetGet(t *testing.T) {
	ctx := context.Background()
	chat, other := newChat(t), newChat(t)
	fp := print32(1)
	wantVerdict(t, chat, fp, "")
	set(t, chat, fp, VerdictGood)
	wantVerdict(t, chat, fp, VerdictGood)
	wantVerdict(t, other, fp, "")
	set(t, chat, fp, VerdictBad)
	wantVerdict(t, chat, fp, VerdictBad)
	if n := count(t, chat); n != 1 {
		t.Errorf("rows = %d, want the newest verdict to replace", n)
	}

	stale := print32(2)
	seed(t, chat, stale, VerdictBad, Lifetime+time.Hour)
	wantVerdict(t, chat, stale, "")
	// Marking it again gives it a new life.
	set(t, chat, stale, VerdictGood)
	wantVerdict(t, chat, stale, VerdictGood)

	for name, err := range map[string]error{
		"no chat":     Set(ctx, 0, fp, VerdictGood, 1),
		"short print": Set(ctx, chat, "abc", VerdictGood, 1),
		"bad verdict": Set(ctx, chat, fp, "maybe", 1),
	} {
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err %v, want ErrInvalid", name, err)
		}
	}
}

func TestSpamMarkCapDropsTheOldest(t *testing.T) {
	chat, other := newChat(t), newChat(t)
	seed(t, other, print32(0), VerdictBad, 80*24*time.Hour)
	rows := make([]models.ChatSpamMark, 0, MaxPerChat)
	for i := range MaxPerChat {
		rows = append(rows, models.ChatSpamMark{
			ChatID: chat, Fingerprint: print32(i), Verdict: VerdictBad,
			CreatedAt: time.Now().Add(-time.Duration(MaxPerChat-i) * time.Minute).UTC(),
		})
	}
	if err := db.DB.CreateInBatches(rows, 100).Error; err != nil {
		t.Fatal(err)
	}
	set(t, chat, print32(MaxPerChat), VerdictGood)
	if n := count(t, chat); n != 500 {
		t.Fatalf("rows = %d, want 500", n)
	}
	wantVerdict(t, chat, print32(0), "")
	wantVerdict(t, chat, print32(1), VerdictBad)
	wantVerdict(t, chat, print32(MaxPerChat), VerdictGood)
	wantVerdict(t, other, print32(0), VerdictBad)
}

func TestSpamMarkDeleteOlderThanAndRekey(t *testing.T) {
	ctx := context.Background()
	chat, moved := newChat(t), newChat(t)
	ancient := 4000 * 24 * time.Hour // nothing else in the table is this old
	for i := range 3 {
		seed(t, chat, print32(i), VerdictBad, ancient)
	}
	set(t, chat, print32(10), VerdictGood)
	for _, want := range []int64{2, 1, 0} {
		n, err := DeleteOlderThan(ctx, time.Now().Add(-ancient+time.Hour), 2)
		if err != nil || n != want {
			t.Fatalf("DeleteOlderThan = %d, %v, want %d", n, err, want)
		}
	}
	if n := count(t, chat); n != 1 {
		t.Fatalf("rows = %d, want the young one", n)
	}

	// The new chat already marked one of the texts: its own mark stays.
	set(t, chat, print32(11), VerdictGood)
	set(t, moved, print32(11), VerdictBad)
	if err := Rekey(ctx, chat, moved); err != nil {
		t.Fatal(err)
	}
	if n := count(t, chat); n != 0 {
		t.Errorf("%d rows left in the old chat", n)
	}
	wantVerdict(t, moved, print32(10), VerdictGood)
	wantVerdict(t, moved, print32(11), VerdictBad)
}

// TestSpamMarkTrimKeepsAReMarkedText: a mark made again while another write is trimming the list is
// not the oldest any more and stays. Only PostgreSQL makes the trim wait for the other writer and
// look at the row again, so the case is registered there alone.
func TestSpamMarkTrimKeepsAReMarkedText(t *testing.T) {
	if db.DB.Name() != "postgres" {
		return
	}
	chat := newChat(t)
	rows := make([]models.ChatSpamMark, 0, MaxPerChat)
	for i := range MaxPerChat {
		rows = append(rows, models.ChatSpamMark{
			ChatID: chat, Fingerprint: print32(i), Verdict: VerdictBad,
			CreatedAt: time.Now().Add(-time.Duration(MaxPerChat-i) * time.Minute).UTC(),
		})
	}
	if err := db.DB.CreateInBatches(rows, 100).Error; err != nil {
		t.Fatal(err)
	}

	// The oldest mark is made again, and not yet committed.
	remark := db.DB.Begin()
	t.Cleanup(func() { remark.Rollback() })
	err := remark.Model(&models.ChatSpamMark{}).Where("chat_id = ? AND fingerprint = ?", chat, print32(0)).
		Updates(map[string]any{"verdict": VerdictGood, "created_at": time.Now().UTC()}).Error
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- Set(context.Background(), chat, print32(MaxPerChat), VerdictBad, 7) }()
	// Commit only once the trim waits for the row lock.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int64
		err := db.DB.Raw(`SELECT COUNT(*) FROM pg_stat_activity
			WHERE wait_event_type = 'Lock' AND query LIKE 'DELETE FROM "chat_spam_marks"%'`).Scan(&waiting).Error
		if err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the trim never waited for the row")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := remark.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	wantVerdict(t, chat, print32(0), VerdictGood)
	wantVerdict(t, chat, print32(MaxPerChat), VerdictBad)
}
