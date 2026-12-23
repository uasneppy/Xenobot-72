//go:build testtools

package followup

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

var chatSeq atomic.Int64

// followupChat returns a fresh negative chat ID and removes its rows when the test ends.
func followupChat(t *testing.T) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 1_000_000_000_000 + chatSeq.Add(1)*1_000_000_000)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatFollowup{})
	})
	return chatID
}

func entryFor(chatID, userID int64, eventOn string, due time.Time) Entry {
	return Entry{ChatID: chatID, UserID: userID, MessageID: 11, ThreadID: 0, What: "the exam", EventOn: eventOn, DueAt: due}
}

func storedRows(t *testing.T, chatID int64) []models.ChatFollowup {
	t.Helper()
	var rows []models.ChatFollowup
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

func TestFollowupAdd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	due := time.Date(2026, 12, 2, 9, 30, 15, 123456789, time.FixedZone("x", 2*3600))

	t.Run("refusals write nothing", func(t *testing.T) {
		chatID := followupChat(t)
		good := entryFor(chatID, 5, "2026-12-03", due)
		cases := map[string]func(e *Entry){
			"non-negative chat": func(e *Entry) { e.ChatID = 0 },
			"positive chat":     func(e *Entry) { e.ChatID = 7 },
			"zero user":         func(e *Entry) { e.UserID = 0 },
			"negative user":     func(e *Entry) { e.UserID = -3 },
			"zero message":      func(e *Entry) { e.MessageID = 0 },
			"negative message":  func(e *Entry) { e.MessageID = -1 },
			"blank what":        func(e *Entry) { e.What = " \t " },
			"empty what":        func(e *Entry) { e.What = "" },
			"long what":         func(e *Entry) { e.What = strings.Repeat("я", MaxWhatRunes+1) },
			"bad date shape":    func(e *Entry) { e.EventOn = "03.12.2026" },
			"bad date value":    func(e *Entry) { e.EventOn = "2026-13-40" },
			"empty date":        func(e *Entry) { e.EventOn = "" },
			"zero due":          func(e *Entry) { e.DueAt = time.Time{} },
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
		chatID := followupChat(t)
		mustAdd(t, ctx, entryFor(chatID, 5, "2026-12-03", due), Added)
		rows := storedRows(t, chatID)
		if len(rows) != 1 {
			t.Fatalf("rows = %d, want 1", len(rows))
		}
		row := rows[0]
		want := due.UTC().Truncate(time.Second)
		if !row.DueAt.Equal(want) || row.DueAt.Nanosecond() != 0 {
			t.Fatalf("due_at = %v, want %v", row.DueAt, want)
		}
		if row.State != models.ChatFollowupPending || row.ClaimToken != "" || row.ClaimedAt != nil || row.Attempts != 0 {
			t.Fatalf("row = %+v, want a fresh pending row", row)
		}
		if row.What != "the exam" || row.EventOn != "2026-12-03" || row.UserID != 5 || row.MessageID != 11 {
			t.Fatalf("row = %+v", row)
		}
	})

	t.Run("one row per member and day", func(t *testing.T) {
		chatID := followupChat(t)
		mustAdd(t, ctx, entryFor(chatID, 5, "2026-12-03", due), Added)
		mustAdd(t, ctx, entryFor(chatID, 5, "2026-12-03", due), Duplicate)
		mustAdd(t, ctx, entryFor(chatID, 6, "2026-12-03", due), Added)
		if rows := storedRows(t, chatID); len(rows) != 2 {
			t.Fatalf("rows = %d, want 2", len(rows))
		}
	})

	t.Run("member cap", func(t *testing.T) {
		chatID := followupChat(t)
		for _, day := range []string{"2026-12-03", "2026-12-04", "2026-12-05"} {
			mustAdd(t, ctx, entryFor(chatID, 5, day, due), Added)
		}
		mustAdd(t, ctx, entryFor(chatID, 5, "2026-12-05", due), Duplicate)
		mustAdd(t, ctx, entryFor(chatID, 5, "2026-12-06", due), MemberCapped)
		mustAdd(t, ctx, entryFor(chatID, 6, "2026-12-06", due), Added)
		if rows := storedRows(t, chatID); len(rows) != 4 {
			t.Fatalf("rows = %d, want 4", len(rows))
		}
	})

	t.Run("chat cap", func(t *testing.T) {
		chatID := followupChat(t)
		for user := int64(1); user <= MaxOpenPerChat; user++ {
			mustAdd(t, ctx, entryFor(chatID, user, "2026-12-03", due), Added)
		}
		mustAdd(t, ctx, entryFor(chatID, 100, "2026-12-03", due), ChatCapped)
		if rows := storedRows(t, chatID); len(rows) != MaxOpenPerChat {
			t.Fatalf("rows = %d, want %d", len(rows), MaxOpenPerChat)
		}
	})
}

// seedFollowups inserts count pending rows of a chat directly, one member each, all due at due.
func seedFollowups(t *testing.T, chatID int64, count int, due time.Time) {
	t.Helper()
	due = due.UTC().Truncate(time.Second)
	for i := range count {
		row := models.ChatFollowup{
			ChatID: chatID, UserID: int64(i + 1), MessageID: 1, What: "x", EventOn: "2026-12-03",
			DueAt: due.Add(time.Duration(i) * time.Second), State: models.ChatFollowupPending, CreatedAt: due,
		}
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatalf("seed row %d: %v", i, err)
		}
	}
}

func TestFollowupClaimOneWinner(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("claims only due rows oldest first", func(t *testing.T) {
		chatID := followupChat(t)
		seedFollowups(t, chatID, 3, now.Add(-time.Hour))
		future := models.ChatFollowup{
			ChatID: chatID, UserID: 99, MessageID: 1, What: "x", EventOn: "2026-12-04",
			DueAt: now.Add(time.Hour), State: models.ChatFollowupPending, CreatedAt: now,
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
			if row.State != models.ChatFollowupActing || row.ClaimToken != first || row.ClaimedAt == nil {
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

	t.Run("refuses an empty token and a bad limit", func(t *testing.T) {
		if _, err := ClaimDue(ctx, now, 1, ""); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("empty token err = %v, want ErrInvalidToken", err)
		}
		if _, err := ClaimDue(ctx, now, 0, NewClaimToken()); err == nil {
			t.Fatal("limit 0 was accepted")
		}
	})

	// SQLite answers "database is locked" to a concurrent writer where PostgreSQL waits, so the
	// concurrent case is registered on PostgreSQL only (make test-postgres-integrity).
	if db.DB.Name() == "postgres" {
		t.Run("eight claimers claim each row once", func(t *testing.T) {
			chatID := followupChat(t)
			const rowCount, workers = 5, 8
			seedFollowups(t, chatID, rowCount, now.Add(-time.Hour))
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
						claimed[row.ID]++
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

// claimOne seeds one due row for a member and claims it, returning the row and the token.
func claimOne(t *testing.T, ctx context.Context, chatID, userID int64, now time.Time) (models.ChatFollowup, string) {
	t.Helper()
	mustAdd(t, ctx, entryFor(chatID, userID, "2026-12-03", now.Add(-time.Hour)), Added)
	token := NewClaimToken()
	rows, err := ClaimDue(ctx, now, 50, token)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ChatID == chatID && row.UserID == userID {
			return row, token
		}
	}
	t.Fatalf("the row of user %d was not claimed", userID)
	return models.ChatFollowup{}, ""
}

func rowByID(t *testing.T, id int64) (models.ChatFollowup, bool) {
	t.Helper()
	var rows []models.ChatFollowup
	if err := db.DB.Where("id = ?", id).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		return models.ChatFollowup{}, false
	}
	return rows[0], true
}

func TestFollowupReleaseAndStale(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	now := time.Now().UTC().Truncate(time.Second)
	retry := now.Add(10 * time.Minute)

	t.Run("StillHeld follows the token and the row", func(t *testing.T) {
		chatID := followupChat(t)
		row, token := claimOne(t, ctx, chatID, 5, now)
		held, err := StillHeld(ctx, row.ID, token)
		if err != nil || !held {
			t.Fatalf("StillHeld = %v, %v, want true", held, err)
		}
		if held, err = StillHeld(ctx, row.ID, NewClaimToken()); err != nil || held {
			t.Fatalf("StillHeld(other token) = %v, %v, want false", held, err)
		}
		if _, err = StillHeld(ctx, row.ID, ""); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("StillHeld(empty) err = %v, want ErrInvalidToken", err)
		}
		if _, err := DeleteMember(ctx, chatID, 5); err != nil {
			t.Fatal(err)
		}
		if held, err = StillHeld(ctx, row.ID, token); err != nil || held {
			t.Fatalf("StillHeld after DeleteMember = %v, %v, want false", held, err)
		}
	})

	t.Run("Complete deletes only for the holder", func(t *testing.T) {
		chatID := followupChat(t)
		row, token := claimOne(t, ctx, chatID, 5, now)
		if err := Complete(ctx, row.ID, NewClaimToken()); err != nil {
			t.Fatal(err)
		}
		if _, ok := rowByID(t, row.ID); !ok {
			t.Fatal("a wrong token completed the row")
		}
		if err := Complete(ctx, row.ID, ""); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("Complete(empty) err = %v, want ErrInvalidToken", err)
		}
		if err := Complete(ctx, row.ID, token); err != nil {
			t.Fatal(err)
		}
		if _, ok := rowByID(t, row.ID); ok {
			t.Fatal("the holder's Complete left the row")
		}
	})

	t.Run("Release moves due_at and counts only when asked", func(t *testing.T) {
		chatID := followupChat(t)
		row, token := claimOne(t, ctx, chatID, 5, now)
		if err := Release(ctx, row.ID, NewClaimToken(), true, 3, retry); err != nil {
			t.Fatal(err)
		}
		if got, _ := rowByID(t, row.ID); got.State != models.ChatFollowupActing || got.Attempts != 0 {
			t.Fatalf("a wrong token changed the row: %+v", got)
		}
		if err := Release(ctx, row.ID, "", false, 3, retry); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("Release(empty) err = %v, want ErrInvalidToken", err)
		}
		if err := Release(ctx, row.ID, token, false, 3, retry); err != nil {
			t.Fatal(err)
		}
		got, ok := rowByID(t, row.ID)
		if !ok || got.State != models.ChatFollowupPending || got.ClaimToken != "" || got.ClaimedAt != nil ||
			got.Attempts != 0 || !got.DueAt.Equal(retry) {
			t.Fatalf("after an uncounted release: %+v, want pending, due %v, attempts 0", got, retry)
		}

		// Two counted releases keep the row; the third deletes it.
		for i := 1; i <= 3; i++ {
			token = NewClaimToken()
			rows, err := ClaimDue(ctx, retry.Add(24*time.Hour), 50, token)
			if err != nil {
				t.Fatal(err)
			}
			var mine *models.ChatFollowup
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
				if !ok || got.Attempts != int16(i) || got.State != models.ChatFollowupPending || !got.DueAt.Equal(next) {
					t.Fatalf("round %d: %+v, ok=%v, want pending with %d attempts due %v", i, got, ok, i, next)
				}
			} else if ok {
				t.Fatalf("round 3: the row survived its third counted release: %+v", got)
			}
		}
	})

	t.Run("ReleaseStale returns old claims without an attempt", func(t *testing.T) {
		chatID := followupChat(t)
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
		if got.State != models.ChatFollowupPending || got.ClaimToken != "" || got.ClaimedAt != nil || got.Attempts != 0 {
			t.Fatalf("stale row = %+v, want pending with no token and no attempt", got)
		}
		if held, err := StillHeld(ctx, freshRow.ID, freshToken); err != nil || !held {
			t.Fatalf("a fresh claim was released: %v, %v", held, err)
		}
	})
}

func TestFollowupDeletes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now := time.Now().UTC().Truncate(time.Second)

	seed := func(t *testing.T, chatID, userID int64, day, state string) {
		t.Helper()
		row := models.ChatFollowup{
			ChatID: chatID, UserID: userID, MessageID: 1, What: "x", EventOn: day,
			DueAt: now.Add(time.Hour), State: state, CreatedAt: now,
		}
		if state == models.ChatFollowupActing {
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
	fixture := func(t *testing.T) (int64, int64) {
		t.Helper()
		chatA, chatB := followupChat(t), followupChat(t)
		seed(t, chatA, 5, "2026-12-03", models.ChatFollowupPending)
		seed(t, chatA, 5, "2026-12-04", models.ChatFollowupActing)
		seed(t, chatA, 6, "2026-12-03", models.ChatFollowupPending)
		seed(t, chatB, 5, "2026-12-03", models.ChatFollowupPending)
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

	t.Run("DeleteMessage removes every state of one message in one chat", func(t *testing.T) {
		chatA, chatB := fixture(t)
		if err := db.DB.Model(&models.ChatFollowup{}).Where("chat_id = ? AND user_id = 6", chatA).Update("message_id", 2).Error; err != nil {
			t.Fatal(err)
		}
		if n, err := DeleteMessage(ctx, chatA, 1); err != nil || n != 2 {
			t.Fatalf("DeleteMessage = %d, %v, want 2", n, err)
		}
		if a, b := count(t, chatA), count(t, chatB); a != 1 || b != 1 {
			t.Fatalf("left = %d and %d, want 1 (another message) and 1 (another chat)", a, b)
		}
	})

	t.Run("DeleteChat removes that chat only", func(t *testing.T) {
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
	})
}
