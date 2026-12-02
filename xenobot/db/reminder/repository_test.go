//go:build testtools

package reminder

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

var chatSeq atomic.Int64

// reminderChat returns a fresh negative chat ID and removes its rows when the test ends.
func reminderChat(t *testing.T) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 1_000_000_000_000 + chatSeq.Add(1)*1_000_000_000)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatReminder{})
	})
	return chatID
}

func entryFor(chatID, userID, messageID int64, due time.Time) Entry {
	return Entry{ChatID: chatID, UserID: userID, MessageID: messageID, ThreadID: 0, DueAt: due}
}

func storedRows(t *testing.T, chatID int64) []models.ChatReminder {
	t.Helper()
	var rows []models.ChatReminder
	if err := db.DB.Where("chat_id = ?", chatID).Order("due_at, id").Find(&rows).Error; err != nil {
		t.Fatalf("read the rows: %v", err)
	}
	return rows
}

func mustAdd(t *testing.T, ctx context.Context, e Entry, want AddResult) {
	t.Helper()
	got, err := Add(ctx, e)
	if err != nil {
		t.Fatalf("Add(%+v): %v", e, err)
	}
	if got != want {
		t.Fatalf("Add(%+v) = %v, want %v", e, got, want)
	}
}

func rowByID(t *testing.T, id int64) (models.ChatReminder, bool) {
	t.Helper()
	var rows []models.ChatReminder
	if err := db.DB.Where("id = ?", id).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		return models.ChatReminder{}, false
	}
	return rows[0], true
}

// claimOne adds one due reminder of a member and claims it, returning the row and the token.
func claimOne(t *testing.T, ctx context.Context, chatID, userID int64, now time.Time) (models.ChatReminder, string) {
	t.Helper()
	mustAdd(t, ctx, entryFor(chatID, userID, 11, now.Add(-time.Hour)), Added)
	token := NewClaimToken()
	rows, err := ClaimDue(ctx, now, 100, token)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ChatID == chatID && row.UserID == userID {
			return row, token
		}
	}
	t.Fatalf("the row of user %d was not claimed", userID)
	return models.ChatReminder{}, ""
}

// seedReminders inserts count pending rows of a chat directly, one member each, due one second apart from due.
func seedReminders(t *testing.T, chatID int64, count int, due time.Time) {
	t.Helper()
	due = due.UTC().Truncate(time.Second)
	for i := range count {
		row := models.ChatReminder{
			ChatID: chatID, UserID: int64(i + 1), MessageID: 1,
			DueAt: due.Add(time.Duration(i) * time.Second), State: models.ChatReminderPending, CreatedAt: due,
		}
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatalf("seed row %d: %v", i, err)
		}
	}
}

func TestReminderAdd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	due := time.Date(2026, 12, 3, 10, 0, 15, 123456789, time.FixedZone("x", 2*3600))

	t.Run("refusals write nothing", func(t *testing.T) {
		chatID := reminderChat(t)
		good := entryFor(chatID, 5, 11, due)
		cases := map[string]func(e *Entry){
			"zero chat":        func(e *Entry) { e.ChatID = 0 },
			"positive chat":    func(e *Entry) { e.ChatID = 7 },
			"zero user":        func(e *Entry) { e.UserID = 0 },
			"negative user":    func(e *Entry) { e.UserID = -3 },
			"zero message":     func(e *Entry) { e.MessageID = 0 },
			"negative message": func(e *Entry) { e.MessageID = -1 },
			"negative topic":   func(e *Entry) { e.ThreadID = -1 },
			"zero due":         func(e *Entry) { e.DueAt = time.Time{} },
		}
		for name, mutate := range cases {
			e := good
			mutate(&e)
			got, err := Add(ctx, e)
			if !errors.Is(err, ErrInvalidEntry) {
				t.Fatalf("%s: Add = %v, %v, want ErrInvalidEntry", name, got, err)
			}
		}
		if rows := storedRows(t, chatID); len(rows) != 0 {
			t.Fatalf("rows = %d, want none", len(rows))
		}
	})

	t.Run("stores one pending row in UTC seconds", func(t *testing.T) {
		chatID := reminderChat(t)
		e := entryFor(chatID, 5, 11, due)
		e.ThreadID = 4
		mustAdd(t, ctx, e, Added)
		rows := storedRows(t, chatID)
		if len(rows) != 1 {
			t.Fatalf("rows = %d, want 1", len(rows))
		}
		row := rows[0]
		want := due.UTC().Truncate(time.Second)
		if !row.DueAt.Equal(want) || row.DueAt.Nanosecond() != 0 {
			t.Fatalf("due_at = %v, want %v", row.DueAt, want)
		}
		if row.State != models.ChatReminderPending || row.ClaimToken != "" || row.ClaimedAt != nil || row.Attempts != 0 {
			t.Fatalf("row = %+v, want a fresh pending row", row)
		}
		if row.UserID != 5 || row.MessageID != 11 || row.ThreadID != 4 || row.CreatedAt.IsZero() {
			t.Fatalf("row = %+v", row)
		}
	})

	t.Run("one row per member and message", func(t *testing.T) {
		chatID := reminderChat(t)
		mustAdd(t, ctx, entryFor(chatID, 5, 11, due), Added)
		mustAdd(t, ctx, entryFor(chatID, 5, 11, due.Add(time.Hour)), Duplicate)
		mustAdd(t, ctx, entryFor(chatID, 6, 11, due), Added)
		mustAdd(t, ctx, entryFor(chatID, 5, 12, due), Added)
		if rows := storedRows(t, chatID); len(rows) != 3 {
			t.Fatalf("rows = %d, want 3", len(rows))
		}
	})

	t.Run("member cap", func(t *testing.T) {
		chatID := reminderChat(t)
		for msg := int64(1); msg <= MaxOpenPerMember; msg++ {
			mustAdd(t, ctx, entryFor(chatID, 5, msg, due), Added)
		}
		mustAdd(t, ctx, entryFor(chatID, 5, MaxOpenPerMember, due), Duplicate)
		mustAdd(t, ctx, entryFor(chatID, 5, 99, due), MemberCapped)
		mustAdd(t, ctx, entryFor(chatID, 6, 99, due), Added)
		if rows := storedRows(t, chatID); len(rows) != MaxOpenPerMember+1 {
			t.Fatalf("rows = %d, want %d", len(rows), MaxOpenPerMember+1)
		}
	})

	t.Run("chat cap", func(t *testing.T) {
		chatID := reminderChat(t)
		for user := int64(1); user <= MaxOpenPerChat; user++ {
			mustAdd(t, ctx, entryFor(chatID, user, 11, due), Added)
		}
		mustAdd(t, ctx, entryFor(chatID, 1000, 11, due), ChatCapped)
		if rows := storedRows(t, chatID); len(rows) != MaxOpenPerChat {
			t.Fatalf("rows = %d, want %d", len(rows), MaxOpenPerChat)
		}
	})
}

func TestReminderClaimOneWinner(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("claims only due rows oldest first", func(t *testing.T) {
		chatID := reminderChat(t)
		seedReminders(t, chatID, 3, now.Add(-time.Hour))
		future := models.ChatReminder{
			ChatID: chatID, UserID: 99, MessageID: 1,
			DueAt: now.Add(time.Hour), State: models.ChatReminderPending, CreatedAt: now,
		}
		if err := db.DB.Create(&future).Error; err != nil {
			t.Fatal(err)
		}
		first := NewClaimToken()
		if len(first) != 32 {
			t.Fatalf("token = %q, want 32 hex characters", first)
		}
		rows, err := ClaimDue(ctx, now, 2, first)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[0].UserID != 1 || rows[1].UserID != 2 {
			t.Fatalf("claimed = %+v, want users 1 and 2", rows)
		}
		for _, row := range rows {
			if row.State != models.ChatReminderActing || row.ClaimToken != first || row.ClaimedAt == nil {
				t.Fatalf("row = %+v, want acting with the token and a claim time", row)
			}
		}
		second := NewClaimToken()
		rest, err := ClaimDue(ctx, now, 10, second)
		if err != nil {
			t.Fatal(err)
		}
		if len(rest) != 1 || rest[0].UserID != 3 || rest[0].ClaimToken != second {
			t.Fatalf("second claim = %+v, want user 3 only", rest)
		}
		none, err := ClaimDue(ctx, now, 10, NewClaimToken())
		if err != nil || len(none) != 0 {
			t.Fatalf("third claim = %+v, %v, want nothing", none, err)
		}
	})

	t.Run("refuses an empty or long token and a bad limit", func(t *testing.T) {
		if _, err := ClaimDue(ctx, now, 1, ""); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("empty token err = %v, want ErrInvalidToken", err)
		}
		if _, err := ClaimDue(ctx, now, 1, NewClaimToken()+"x"); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("33-character token err = %v, want ErrInvalidToken", err)
		}
		if _, err := ClaimDue(ctx, now, 0, NewClaimToken()); !errors.Is(err, ErrInvalidEntry) {
			t.Fatalf("limit 0 err = %v, want ErrInvalidEntry", err)
		}
	})

	// SQLite answers "database is locked" to a concurrent writer where PostgreSQL waits, so the concurrent case
	// is registered on PostgreSQL only (make test-postgres-integrity).
	if db.DB.Name() == "postgres" {
		t.Run("eight claimers claim each row once", func(t *testing.T) {
			chatID := reminderChat(t)
			const rowCount, workers = 5, 8
			seedReminders(t, chatID, rowCount, now.Add(-time.Hour))
			var (
				mu      sync.Mutex
				claimed = map[int64]int{}
				failure error
				wg      sync.WaitGroup
				start   = make(chan struct{})
			)
			for range workers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					rows, err := ClaimDue(ctx, now, rowCount, NewClaimToken())
					mu.Lock()
					defer mu.Unlock()
					if err != nil && failure == nil {
						failure = err
					}
					for _, row := range rows {
						if row.ChatID == chatID {
							claimed[row.ID]++
						}
					}
				}()
			}
			close(start)
			wg.Wait()
			if failure != nil {
				t.Fatal(failure)
			}
			if len(claimed) != rowCount {
				t.Fatalf("claimed %d distinct rows, want %d", len(claimed), rowCount)
			}
			for id, n := range claimed {
				if n != 1 {
					t.Fatalf("row %d was claimed %d times", id, n)
				}
			}
		})
	}
}

// TestReminderTakeRestore: Take deletes a claimed row only for its holder and reports whether it did; Restore
// puts a taken row back as pending with its ID, created_at and attempts, and writes nothing when the row, or a
// row of the same member and message, exists.
func TestReminderTakeRestore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("Take deletes only for the holder", func(t *testing.T) {
		chatID := reminderChat(t)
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

	t.Run("Take finds nothing after a cancel", func(t *testing.T) {
		chatID := reminderChat(t)
		row, token := claimOne(t, ctx, chatID, 5, now)
		if gone, err := DeleteOne(ctx, chatID, 5, row.MessageID); err != nil || !gone {
			t.Fatalf("DeleteOne = %v, %v, want true", gone, err)
		}
		if taken, err := Take(ctx, row.ID, token); err != nil || taken {
			t.Fatalf("Take after DeleteOne = %v, %v, want false", taken, err)
		}
	})

	t.Run("Restore puts a taken row back as it was, pending", func(t *testing.T) {
		chatID := reminderChat(t)
		row, token := claimOne(t, ctx, chatID, 5, now)
		if err := db.DB.Model(&models.ChatReminder{}).Where("id = ?", row.ID).Update("attempts", 2).Error; err != nil {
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
		if back.State != models.ChatReminderPending || back.ClaimToken != "" || back.ClaimedAt != nil || back.Attempts != 2 ||
			!back.DueAt.Equal(due) || !back.CreatedAt.Equal(row.CreatedAt) ||
			back.MessageID != row.MessageID || back.UserID != row.UserID || back.ThreadID != row.ThreadID {
			t.Errorf("restored row = %+v, want the taken row pending, due %v", back, due)
		}
		if restored, err := Restore(ctx, row, due); err != nil || restored {
			t.Fatalf("a second Restore = %v, %v, want false", restored, err)
		}
	})

	t.Run("Restore yields to a new reminder of the same member and message", func(t *testing.T) {
		chatID := reminderChat(t)
		row, token := claimOne(t, ctx, chatID, 5, now)
		if taken, err := Take(ctx, row.ID, token); err != nil || !taken {
			t.Fatalf("Take = %v, %v", taken, err)
		}
		mustAdd(t, ctx, entryFor(chatID, 5, row.MessageID, now.Add(time.Hour)), Added)
		if restored, err := Restore(ctx, row, now.Add(10*time.Minute)); err != nil || restored {
			t.Fatalf("Restore over a new row of the same message = %v, %v, want false", restored, err)
		}
		if rows := storedRows(t, chatID); len(rows) != 1 || rows[0].ID == row.ID {
			t.Errorf("rows = %+v, want only the new reminder", rows)
		}
	})

	t.Run("Restore refuses a zero due time and a missing ID", func(t *testing.T) {
		if _, err := Restore(ctx, models.ChatReminder{ID: 1}, time.Time{}); !errors.Is(err, ErrInvalidEntry) {
			t.Fatalf("Restore(zero due) err = %v, want ErrInvalidEntry", err)
		}
		if _, err := Restore(ctx, models.ChatReminder{}, now); !errors.Is(err, ErrInvalidEntry) {
			t.Fatalf("Restore(no ID) err = %v, want ErrInvalidEntry", err)
		}
	})
}

func TestReminderReleaseAndStale(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	now := time.Now().UTC().Truncate(time.Second)
	retry := now.Add(10 * time.Minute)

	t.Run("Release moves due_at and counts only when asked", func(t *testing.T) {
		chatID := reminderChat(t)
		row, token := claimOne(t, ctx, chatID, 5, now)
		if err := Release(ctx, row.ID, NewClaimToken(), true, 3, retry); err != nil {
			t.Fatal(err)
		}
		if got, _ := rowByID(t, row.ID); got.State != models.ChatReminderActing || got.Attempts != 0 {
			t.Fatalf("a wrong token changed the row: %+v", got)
		}
		if err := Release(ctx, row.ID, "", false, 3, retry); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("Release(empty) err = %v, want ErrInvalidToken", err)
		}
		if err := Release(ctx, row.ID, token, false, 3, time.Time{}); !errors.Is(err, ErrInvalidEntry) {
			t.Fatalf("Release(zero due) err = %v, want ErrInvalidEntry", err)
		}
		if err := Release(ctx, row.ID, token, false, 3, retry); err != nil {
			t.Fatal(err)
		}
		got, ok := rowByID(t, row.ID)
		if !ok || got.State != models.ChatReminderPending || got.ClaimToken != "" || got.ClaimedAt != nil ||
			got.Attempts != 0 || !got.DueAt.Equal(retry) {
			t.Fatalf("after an uncounted release: %+v, want pending, due %v, attempts 0", got, retry)
		}

		// Two counted releases keep the row; the third deletes it.
		for i := 1; i <= 3; i++ {
			token = NewClaimToken()
			rows, err := ClaimDue(ctx, retry.Add(24*time.Hour), 100, token)
			if err != nil {
				t.Fatal(err)
			}
			var mine *models.ChatReminder
			for k := range rows {
				if rows[k].ID == row.ID {
					mine = &rows[k]
				}
			}
			if mine == nil {
				t.Fatalf("round %d: the row was not claimable", i)
			}
			next := retry.Add(time.Duration(i) * time.Hour)
			if err := Release(ctx, row.ID, token, true, 3, next); err != nil {
				t.Fatal(err)
			}
			got, ok := rowByID(t, row.ID)
			if i < 3 {
				if !ok || got.Attempts != int16(i) || got.State != models.ChatReminderPending || !got.DueAt.Equal(next) {
					t.Fatalf("round %d: %+v, ok=%v, want pending with %d attempts due %v", i, got, ok, i, next)
				}
			} else if ok {
				t.Fatalf("round 3: the row survived its third counted release: %+v", got)
			}
		}
	})

	t.Run("ReleaseStale returns old claims without an attempt", func(t *testing.T) {
		chatID := reminderChat(t)
		oldRow, _ := claimOne(t, ctx, chatID, 5, now.Add(-time.Hour))
		freshRow, freshToken := claimOne(t, ctx, chatID, 6, now)
		n, err := ReleaseStale(ctx, now.Add(-time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if n < 1 {
			t.Fatalf("ReleaseStale = %d, want at least 1", n)
		}
		got, _ := rowByID(t, oldRow.ID)
		if got.State != models.ChatReminderPending || got.ClaimToken != "" || got.ClaimedAt != nil || got.Attempts != 0 {
			t.Fatalf("stale row = %+v, want pending with no token and no attempt", got)
		}
		fresh, _ := rowByID(t, freshRow.ID)
		if fresh.State != models.ChatReminderActing || fresh.ClaimToken != freshToken {
			t.Fatalf("a fresh claim was released: %+v", fresh)
		}
	})
}

func TestReminderDeletes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now := time.Now().UTC().Truncate(time.Second)

	seed := func(t *testing.T, chatID, userID, messageID int64, state string) {
		t.Helper()
		row := models.ChatReminder{
			ChatID: chatID, UserID: userID, MessageID: messageID,
			DueAt: now.Add(time.Hour), State: state, CreatedAt: now,
		}
		if state == models.ChatReminderActing {
			row.ClaimToken = NewClaimToken()
			row.ClaimedAt = &now
		}
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	count := func(t *testing.T, chatID int64) int64 {
		t.Helper()
		n, err := CountChat(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	// fixture: in chat A member 5 has a pending reminder of message 1 and an acting one of message 2, member 6
	// a pending one of message 1; in chat B member 5 has a pending one of message 1.
	fixture := func(t *testing.T) (int64, int64) {
		t.Helper()
		chatA, chatB := reminderChat(t), reminderChat(t)
		seed(t, chatA, 5, 1, models.ChatReminderPending)
		seed(t, chatA, 5, 2, models.ChatReminderActing)
		seed(t, chatA, 6, 1, models.ChatReminderPending)
		seed(t, chatB, 5, 1, models.ChatReminderPending)
		return chatA, chatB
	}

	t.Run("CountChat counts both states", func(t *testing.T) {
		chatA, chatB := fixture(t)
		if got := count(t, chatA); got != 3 {
			t.Fatalf("CountChat(A) = %d, want 3", got)
		}
		if got := count(t, chatB); got != 1 {
			t.Fatalf("CountChat(B) = %d, want 1", got)
		}
	})

	t.Run("DeleteOne removes one member's reminder of one message, acting included", func(t *testing.T) {
		chatA, chatB := fixture(t)
		if gone, err := DeleteOne(ctx, chatA, 5, 2); err != nil || !gone {
			t.Fatalf("DeleteOne(acting) = %v, %v, want true", gone, err)
		}
		if gone, err := DeleteOne(ctx, chatA, 5, 2); err != nil || gone {
			t.Fatalf("a second DeleteOne = %v, %v, want false", gone, err)
		}
		if got := count(t, chatA); got != 2 {
			t.Fatalf("CountChat(A) = %d, want 2 (member 5's message 1 and member 6 stay)", got)
		}
		if got := count(t, chatB); got != 1 {
			t.Fatalf("CountChat(B) = %d, want 1 (another chat is untouched)", got)
		}
	})

	t.Run("DeleteMember removes every state of one member in one chat", func(t *testing.T) {
		chatA, chatB := fixture(t)
		n, err := DeleteMember(ctx, chatA, 5)
		if err != nil || n != 2 {
			t.Fatalf("DeleteMember = %d, %v, want 2", n, err)
		}
		if got := count(t, chatA); got != 1 {
			t.Fatalf("CountChat(A) = %d, want 1 (member 6)", got)
		}
		if got := count(t, chatB); got != 1 {
			t.Fatalf("CountChat(B) = %d, want 1 (another chat is untouched)", got)
		}
		if n, err := DeleteMember(ctx, chatA, 5); err != nil || n != 0 {
			t.Fatalf("second DeleteMember = %d, %v, want 0", n, err)
		}
	})

	t.Run("DeleteChat and DeleteChatTx remove that chat only", func(t *testing.T) {
		chatA, chatB := fixture(t)
		if err := DeleteChat(ctx, chatA); err != nil {
			t.Fatal(err)
		}
		if got := count(t, chatA); got != 0 {
			t.Fatalf("CountChat(A) = %d, want 0", got)
		}
		if got := count(t, chatB); got != 1 {
			t.Fatalf("CountChat(B) = %d, want 1", got)
		}
		if err := DeleteChatTx(db.DB.WithContext(ctx), chatB); err != nil {
			t.Fatal(err)
		}
		if got := count(t, chatB); got != 0 {
			t.Fatalf("CountChat(B) after DeleteChatTx = %d, want 0", got)
		}
		if err := DeleteChatTx(nil, chatB); err == nil {
			t.Fatal("DeleteChatTx(nil) returned no error")
		}
	})
}
