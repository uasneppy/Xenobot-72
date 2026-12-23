//go:build testtools

package reportcards

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

var idSeq atomic.Int64

func newID() int64 { return time.Now().UnixNano()%1_000_000_000_000 + idSeq.Add(1) }

// newChat returns a fresh negative chat ID and removes its reports when the test ends.
func newChat(t *testing.T) int64 {
	t.Helper()
	id := -newID()
	t.Cleanup(func() {
		if err := DeleteChatTx(db.DB, id); err != nil {
			t.Errorf("remove rows: %v", err)
		}
	})
	return id
}

func openReport(t *testing.T, chat, message, target, reporter int64) (Report, int, bool, bool) {
	t.Helper()
	r, votes, created, voted, err := Open(context.Background(), chat, message, target, reporter)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return r, votes, created, voted
}

func byCard(t *testing.T, chat, card int64) *Report {
	t.Helper()
	r, err := GetByCard(context.Background(), chat, card)
	if err != nil {
		t.Fatalf("GetByCard: %v", err)
	}
	return r
}

func votesOf(t *testing.T, id int64) int64 {
	t.Helper()
	var n int64
	if err := db.DB.Model(&models.ChatReportVote{}).Where("report_id = ?", id).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// concurrently runs fn n times at once. Only PostgreSQL takes concurrent writers, so the caller
// registers these cases there alone.
func concurrently(n int, fn func(i int)) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn(i)
		}()
	}
	close(start)
	wg.Wait()
}

func TestReportOpen(t *testing.T) {
	ctx := context.Background()
	chat := newChat(t)

	first, votes, created, voted := openReport(t, chat, 5, 100, 1)
	if first.ID == 0 || votes != 1 || !created || !voted || first.State != StateOpen ||
		first.ChatID != chat || first.MessageID != 5 || first.TargetID != 100 || first.CreatedAt.IsZero() {
		t.Fatalf("first report = %+v votes=%d created=%v voted=%v", first, votes, created, voted)
	}
	again, votes, created, voted := openReport(t, chat, 5, 100, 1)
	if again.ID != first.ID || votes != 1 || created || voted {
		t.Errorf("same reporter = %d votes=%d created=%v voted=%v", again.ID, votes, created, voted)
	}
	second, votes, created, voted := openReport(t, chat, 5, 100, 2)
	if second.ID != first.ID || votes != 2 || created || !voted {
		t.Errorf("second reporter = %d votes=%d created=%v voted=%v", second.ID, votes, created, voted)
	}

	if closed, err := Close(ctx, first.ID); err != nil || !closed {
		t.Fatalf("Close = %v, %v", closed, err)
	}
	if closed, err := Close(ctx, first.ID); err != nil || closed {
		t.Errorf("second Close = %v, %v, want false", closed, err)
	}
	reopened, votes, created, _ := openReport(t, chat, 5, 100, 1)
	if reopened.ID == first.ID || votes != 1 || !created {
		t.Errorf("after closing = %d votes=%d created=%v", reopened.ID, votes, created)
	}

	for name, args := range map[string][4]int64{
		"no chat":     {0, 5, 100, 1},
		"no message":  {chat, 0, 100, 1},
		"no target":   {chat, 6, 0, 1},
		"no reporter": {chat, 6, 100, 0},
	} {
		if _, _, _, _, err := Open(ctx, args[0], args[1], args[2], args[3]); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err %v, want ErrInvalid", name, err)
		}
	}

	if db.DB.Name() == "postgres" {
		t.Run("one of many at once creates the report", func(t *testing.T) {
			chat := newChat(t)
			var created, voted atomic.Int64
			var mu sync.Mutex
			ids, counts := map[int64]bool{}, map[int]bool{}
			concurrently(8, func(i int) {
				r, votes, c, v, err := Open(ctx, chat, 9, 100, int64(i+1))
				if err != nil {
					t.Errorf("Open: %v", err)
					return
				}
				if c {
					created.Add(1)
				}
				if v {
					voted.Add(1)
				}
				mu.Lock()
				ids[r.ID], counts[votes] = true, true
				mu.Unlock()
			})
			if created.Load() != 1 || voted.Load() != 8 || len(ids) != 1 || len(counts) != 8 {
				t.Errorf("created=%d voted=%d reports=%d distinct counts=%d", created.Load(), voted.Load(), len(ids), len(counts))
			}
		})
	}
}

func TestReportCardPingActions(t *testing.T) {
	ctx := context.Background()
	chat, other := newChat(t), newChat(t)
	r, _, _, _ := openReport(t, chat, 5, 100, 1)
	if got := byCard(t, chat, 0); got != nil {
		t.Errorf("GetByCard(0) = %+v, want nil", got)
	}
	if err := SetCard(ctx, r.ID, 77); err != nil {
		t.Fatal(err)
	}
	if got := byCard(t, chat, 77); got == nil || got.ID != r.ID || got.CardMessageID != 77 || got.PingedAt != nil {
		t.Fatalf("GetByCard = %+v", got)
	}
	if got := byCard(t, other, 77); got != nil {
		t.Errorf("another chat's card = %+v, want nil", got)
	}

	for _, want := range []bool{true, false} {
		won, err := ClaimPing(ctx, r.ID)
		if err != nil || won != want {
			t.Fatalf("ClaimPing = %v, %v, want %v", won, err, want)
		}
	}
	if byCard(t, chat, 77).PingedAt == nil {
		t.Error("pinged_at was not stored")
	}

	claim := func(id int64, action, line string, closes bool) bool {
		t.Helper()
		won, err := Claim(ctx, id, action, line, closes)
		if err != nil {
			t.Fatalf("Claim %s: %v", action, err)
		}
		return won
	}
	if !claim(r.ID, "wa", "warned by A", false) || claim(r.ID, "wa", "warned by B", false) || !claim(r.ID, "de", "deleted by B", false) {
		t.Error("an action is taken once")
	}
	got, reporters, err := Read(ctx, r.ID)
	if err != nil || !slices.Equal(got.Lines(), []string{"warned by A", "deleted by B"}) || got.CardMessageID != 77 || len(reporters) == 0 {
		t.Errorf("Read = %+v, %v, %v", got, reporters, err)
	}
	if !got.Did("wa") || !got.Did("de") || got.Did("ba") || (Report{}).Did("wa") {
		t.Errorf("Did on %q, want the warning and the deletion only", got.Actions)
	}
	if err := Release(ctx, r.ID, "wa", false); err != nil {
		t.Fatal(err)
	}
	if !claim(r.ID, "ba", "banned by B", true) || claim(r.ID, "ki", "kicked by A", true) {
		t.Error("a closed report takes no action")
	}
	if err := Release(ctx, r.ID, "ba", true); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := Read(ctx, r.ID); got.State != StateOpen || got.ClosedAt != nil || !slices.Equal(got.Lines(), []string{"deleted by B"}) {
		t.Errorf("after Release = %+v", got)
	}
	// While a newer report of the message is open the old one stays closed, with no line of what did
	// not happen.
	old, _, _, _ := openReport(t, chat, 30, 100, 1)
	claim(old.ID, "ki", "kicked by A", true)
	newer, _, created, _ := openReport(t, chat, 30, 100, 2)
	if err := Release(ctx, old.ID, "ki", true); err != nil {
		t.Errorf("Release with a newer report: %v", err)
	}
	if got, _, _ := Read(ctx, old.ID); !created || newer.ID == old.ID || got.State != StateClosed || len(got.Lines()) != 0 {
		t.Errorf("old = %+v newer = %d, want the old one closed with no line", got, newer.ID)
	}

	if _, err := Claim(ctx, -1, "wa", "x", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("Claim of nothing = %v, want ErrNotFound", err)
	}
	if _, _, err := Read(ctx, -1); !errors.Is(err, ErrNotFound) {
		t.Errorf("Read of nothing = %v, want ErrNotFound", err)
	}

	if _, err := Close(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if got := byCard(t, chat, 77); got == nil || got.State != StateClosed || got.ClosedAt == nil {
		t.Errorf("closed card = %+v", got)
	}

	// A closed report is not pinged.
	late, _, _, _ := openReport(t, chat, 6, 100, 1)
	if _, err := Close(ctx, late.ID); err != nil {
		t.Fatal(err)
	}
	if won, err := ClaimPing(ctx, late.ID); err != nil || won {
		t.Errorf("ClaimPing of a closed report = %v, %v", won, err)
	}

	if db.DB.Name() == "postgres" {
		t.Run("one of many at once claims the ping and each action", func(t *testing.T) {
			r, _, _, _ := openReport(t, newChat(t), 5, 100, 1)
			var pinged, claimed atomic.Int64
			concurrently(8, func(int) {
				ok, err := ClaimPing(ctx, r.ID)
				if err != nil {
					t.Errorf("ClaimPing: %v", err)
				}
				if ok {
					pinged.Add(1)
				}
				ok, err = Claim(ctx, r.ID, "ba", "x", true)
				if err != nil {
					t.Errorf("Claim: %v", err)
				}
				if ok {
					claimed.Add(1)
				}
			})
			if pinged.Load() != 1 || claimed.Load() != 1 {
				t.Errorf("pinged=%d claimed=%d, want 1 and 1", pinged.Load(), claimed.Load())
			}
		})
	}
}

func TestReportDeleteOlderAndRekey(t *testing.T) {
	ctx := context.Background()
	chat, moved := newChat(t), newChat(t)
	ancient := time.Now().Add(-4000 * 24 * time.Hour).UTC() // nothing else in the table is this old
	var old []int64
	for i := range 3 {
		r, _, _, _ := openReport(t, chat, int64(10+i), 100, 1)
		old = append(old, r.ID)
		if _, err := Close(ctx, r.ID); err != nil {
			t.Fatal(err)
		}
		if err := db.DB.Model(&models.ChatReport{}).Where("id = ?", r.ID).Update("closed_at", ancient).Error; err != nil {
			t.Fatal(err)
		}
	}
	young, _, _, _ := openReport(t, chat, 20, 100, 1)
	if _, err := Close(ctx, young.ID); err != nil {
		t.Fatal(err)
	}
	stillOpen, _, _, _ := openReport(t, chat, 21, 100, 1)
	// A report never closed goes by the age of its creation; a closed one by the age of its closing.
	abandoned, _, _, _ := openReport(t, chat, 22, 100, 1)
	if _, err := Claim(ctx, abandoned.ID, "wa", "warned by A", false); err != nil {
		t.Fatal(err)
	}
	old = append(old, abandoned.ID)
	for _, id := range []int64{abandoned.ID, young.ID} {
		if err := db.DB.Model(&models.ChatReport{}).Where("id = ?", id).Update("created_at", ancient).Error; err != nil {
			t.Fatal(err)
		}
	}

	for _, want := range []int64{2, 2, 0} {
		n, err := DeleteOlderThan(ctx, ancient.Add(time.Hour), 2)
		if err != nil || n != want {
			t.Fatalf("DeleteOlderThan = %d, %v, want %d", n, err, want)
		}
	}
	for _, id := range old {
		if n := votesOf(t, id); n != 0 {
			t.Errorf("report %d left %d votes", id, n)
		}
	}
	if votesOf(t, young.ID) != 1 || votesOf(t, stillOpen.ID) != 1 {
		t.Error("the votes of the kept reports went")
	}

	// The new supergroup numbers its messages anew: the moved reports are closed and hold no card,
	// so they cannot swallow a report or a press there.
	if err := SetCard(ctx, stillOpen.ID, 500); err != nil {
		t.Fatal(err)
	}
	there, _, _, _ := openReport(t, moved, 21, 200, 2)
	if err := Rekey(ctx, chat, moved); err != nil {
		t.Fatal(err)
	}
	var rows []models.ChatReport
	if err := db.DB.Where("chat_id IN ?", []int64{chat, moved}).Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %+v, want three", rows)
	}
	for _, r := range rows {
		if r.ChatID != moved || r.CardMessageID != 0 {
			t.Errorf("row %d = chat %d card %d", r.ID, r.ChatID, r.CardMessageID)
		}
		if wantOpen := r.ID == there.ID; (r.State == StateOpen) != wantOpen || (r.ClosedAt == nil) != wantOpen {
			t.Errorf("row %d state %q closed %v", r.ID, r.State, r.ClosedAt)
		}
	}

	if err := DeleteChatTx(db.DB, moved); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{young.ID, stillOpen.ID, there.ID} {
		if n := votesOf(t, id); n != 0 {
			t.Errorf("DeleteChatTx left %d votes of %d", n, id)
		}
	}
}
