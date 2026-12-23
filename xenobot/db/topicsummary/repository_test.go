//go:build testtools

package topicsummary

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func summaryChat(t *testing.T) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 2_000_000_000_000)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatTopicSummary{})
	})
	return chatID
}

func summaryRows(t *testing.T, chatID int64) int64 {
	t.Helper()
	var n int64
	if err := db.DB.Model(&models.ChatTopicSummary{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

func TestTopicSummaryReplaceIf(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	chatID := summaryChat(t)

	got, err := Get(ctx, chatID, 3)
	if err != nil || got.Text != "" || got.LastLogID != 0 {
		t.Fatalf("missing row read %+v, %v", got, err)
	}
	if n := summaryRows(t, chatID); n != 0 {
		t.Fatalf("Get created %d rows", n)
	}

	applied, err := ReplaceIf(ctx, chatID, 3, Summary{}, "Saturday meet at six.", 50)
	if err != nil || !applied {
		t.Fatalf("initial ReplaceIf = %v, %v", applied, err)
	}
	got, err = Get(ctx, chatID, 3)
	if err != nil || got.Text != "Saturday meet at six." || got.LastLogID != 50 {
		t.Fatalf("Get = %+v, %v", got, err)
	}

	// Topics stay apart.
	if got0, err := Get(ctx, chatID, 0); err != nil || got0.Text != "" || got0.LastLogID != 0 {
		t.Fatalf("topic 0 = %+v, %v", got0, err)
	}
	applied, err = ReplaceIf(ctx, chatID, 0, Summary{}, "General topic summary.", 12)
	if err != nil || !applied {
		t.Fatalf("topic 0 ReplaceIf = %v, %v", applied, err)
	}

	// Stale expected text or last_log_id writes nothing.
	for _, stale := range []Summary{
		{Text: "Saturday meet at six.", LastLogID: 40},
		{Text: "different", LastLogID: 50},
		{},
	} {
		ok, err := ReplaceIf(ctx, chatID, 3, stale, "overwrite", 80)
		if err != nil || ok {
			t.Fatalf("stale ReplaceIf(%+v) = %v, %v, want false, nil", stale, ok, err)
		}
	}
	got, _ = Get(ctx, chatID, 3)
	if got.Text != "Saturday meet at six." || got.LastLogID != 50 {
		t.Fatalf("stale write changed row: %+v", got)
	}

	// DeleteThread removes only that topic; DeleteChat removes all topics of that chat.
	if err := DeleteThread(ctx, chatID, 3); err != nil {
		t.Fatalf("DeleteThread: %v", err)
	}
	if got, err := Get(ctx, chatID, 3); err != nil || got.Text != "" || got.LastLogID != 0 {
		t.Fatalf("after DeleteThread topic 3 = %+v, %v", got, err)
	}
	if got0, err := Get(ctx, chatID, 0); err != nil || got0.Text != "General topic summary." {
		t.Fatalf("DeleteThread touched topic 0: %+v, %v", got0, err)
	}
	// A stale expected on a deleted row writes nothing.
	if ok, err := ReplaceIf(ctx, chatID, 3, Summary{Text: "Saturday meet at six.", LastLogID: 50}, "revived", 90); err != nil || ok {
		t.Fatalf("revive deleted row = %v, %v", ok, err)
	}

	other := summaryChat(t)
	if ok, err := ReplaceIf(ctx, other, 1, Summary{}, "other chat", 5); err != nil || !ok {
		t.Fatalf("other chat insert: %v, %v", ok, err)
	}
	if err := DeleteChat(ctx, chatID); err != nil {
		t.Fatalf("DeleteChat: %v", err)
	}
	if summaryRows(t, chatID) != 0 || summaryRows(t, other) != 1 {
		t.Fatalf("DeleteChat counts: chat=%d other=%d", summaryRows(t, chatID), summaryRows(t, other))
	}

	if db.DB.Name() != "postgres" {
		return
	}
	t.Run("eight concurrent writers leave one winner", func(t *testing.T) {
		c := summaryChat(t)
		ok, err := ReplaceIf(ctx, c, 9, Summary{}, "seed", 10)
		if err != nil || !ok {
			t.Fatalf("seed: %v, %v", ok, err)
		}
		expected := Summary{Text: "seed", LastLogID: 10}
		const workers = 8
		var wg sync.WaitGroup
		gate := make(chan struct{})
		results := make([]bool, workers)
		errs := make([]error, workers)
		for i := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				results[i], errs[i] = ReplaceIf(ctx, c, 9, expected, fmt.Sprintf("summary %d", i), int64(100+i))
			}()
		}
		close(gate)
		wg.Wait()
		applied := 0
		for i := range workers {
			if errs[i] != nil {
				t.Fatalf("worker %d: %v", i, errs[i])
			}
			if results[i] {
				applied++
			}
		}
		if applied != 1 {
			t.Fatalf("%d replaces applied, want exactly 1", applied)
		}
	})
}

func TestDeleteReached(t *testing.T) {
	ctx := context.Background()
	chatID := summaryChat(t)
	store := func(thread, last int64) {
		if _, err := ReplaceIf(ctx, chatID, thread, Summary{}, "what was said", last); err != nil {
			t.Fatalf("ReplaceIf: %v", err)
		}
	}
	store(0, 100)
	store(5, 100)
	store(6, 49)
	kept := func(thread int64) bool {
		got, err := Get(ctx, chatID, thread)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		return got.Text != ""
	}
	if err := DeleteReached(ctx, chatID, 50, 0, 6); err != nil {
		t.Fatalf("DeleteReached: %v", err)
	}
	if kept(0) || !kept(5) || !kept(6) {
		t.Errorf("kept 0=%v 5=%v 6=%v, want only the named topic that had read it gone", kept(0), kept(5), kept(6))
	}
	if err := DeleteReached(ctx, chatID-1, 0); err != nil || !kept(5) {
		t.Errorf("another chat: %v", err)
	}
	if err := DeleteReached(ctx, chatID, 50); err != nil {
		t.Fatalf("DeleteReached: %v", err)
	}
	if kept(5) || !kept(6) {
		t.Error("with no topic named, want every summary that had read it gone")
	}
}
