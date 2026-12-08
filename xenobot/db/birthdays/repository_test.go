//go:build testtools

package birthdays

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

// birthdayChat returns a fresh negative chat ID and removes its rows when the test ends.
func birthdayChat(t *testing.T) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 3_000_000_000_000 + chatSeq.Add(1)*1_000_000_000)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatMemberBirthday{})
	})
	return chatID
}

func storedRows(t *testing.T, chatID int64) []models.ChatMemberBirthday {
	t.Helper()
	var rows []models.ChatMemberBirthday
	if err := db.DB.Where("chat_id = ?", chatID).Order("user_id").Find(&rows).Error; err != nil {
		t.Fatalf("read the rows: %v", err)
	}
	return rows
}

func TestBirthdayRepository(t *testing.T) {
	ctx := context.Background()

	t.Run("ValidDate", func(t *testing.T) {
		cases := []struct {
			month, day int
			want       bool
		}{{2, 29, true}, {2, 30, false}, {4, 31, false}, {12, 31, true}, {1, 31, true}, {6, 30, true}, {6, 31, false}, {0, 10, false}, {13, 1, false}, {5, 0, false}, {-1, 5, false}}
		for _, c := range cases {
			if got := ValidDate(c.month, c.day); got != c.want {
				t.Errorf("ValidDate(%d, %d) = %v, want %v", c.month, c.day, got, c.want)
			}
		}
	})

	t.Run("Set and Get store a month, a day and the moment of saving only", func(t *testing.T) {
		chatID := birthdayChat(t)
		before := time.Now().Unix()
		if err := Set(ctx, chatID, 10, 3, 14); err != nil {
			t.Fatal(err)
		}
		got, found, err := Get(ctx, chatID, 10)
		if err != nil || !found {
			t.Fatalf("Get = %+v, %v, %v", got, found, err)
		}
		if got.SetUnix < before || got.SetUnix > time.Now().Unix() {
			t.Errorf("SetUnix = %d, want the moment of saving (since %d)", got.SetUnix, before)
		}
		got.SetUnix = 0
		want := Birthday{ChatID: chatID, UserID: 10, Month: 3, Day: 14}
		if got != want {
			t.Errorf("Get = %+v, want %+v", got, want)
		}
		if _, found, _ := Get(ctx, chatID, 11); found {
			t.Error("another member read as found")
		}
	})

	t.Run("an update keeps the last greeted year", func(t *testing.T) {
		chatID := birthdayChat(t)
		if err := Set(ctx, chatID, 10, 3, 14); err != nil {
			t.Fatal(err)
		}
		if ok, err := ClaimYear(ctx, chatID, 10, 2026); err != nil || !ok {
			t.Fatalf("ClaimYear = %v, %v", ok, err)
		}
		if err := Set(ctx, chatID, 10, 3, 15); err != nil {
			t.Fatal(err)
		}
		got, _, _ := Get(ctx, chatID, 10)
		if got.Day != 15 || got.LastGreetedYear != 2026 {
			t.Errorf("after the update = %+v, want day 15 and year 2026 kept", got)
		}
	})

	t.Run("a save again moves the saved time and an older row reads 0", func(t *testing.T) {
		chatID := birthdayChat(t)
		if err := Set(ctx, chatID, 10, 3, 14); err != nil {
			t.Fatal(err)
		}
		if err := db.DB.Model(&models.ChatMemberBirthday{}).Where("chat_id = ? AND user_id = ?", chatID, 10).Update("set_unix", 1000).Error; err != nil {
			t.Fatal(err)
		}
		if err := Set(ctx, chatID, 10, 3, 15); err != nil {
			t.Fatal(err)
		}
		got, _, _ := Get(ctx, chatID, 10)
		if got.SetUnix <= 1000 || got.Day != 15 {
			t.Errorf("after a save again = %+v, want the saved time moved forward and day 15", got)
		}
		if err := db.DB.Model(&models.ChatMemberBirthday{}).Where("chat_id = ? AND user_id = ?", chatID, 10).Update("set_unix", 0).Error; err != nil {
			t.Fatal(err)
		}
		due, err := ListDue(ctx, chatID, 3, 15, false, 2026, 5)
		if err != nil || len(due) != 1 || due[0].SetUnix != 0 {
			t.Errorf("ListDue = %+v, %v, want the row with a saved time of 0", due, err)
		}
	})

	t.Run("an impossible date is refused and writes nothing", func(t *testing.T) {
		chatID := birthdayChat(t)
		for _, d := range [][2]int{{2, 30}, {4, 31}, {13, 1}, {0, 5}} {
			if err := Set(ctx, chatID, 10, d[0], d[1]); !errors.Is(err, ErrInvalidDate) {
				t.Errorf("Set(%d-%d) = %v, want ErrInvalidDate", d[0], d[1], err)
			}
		}
		if err := Set(ctx, 5, 10, 3, 3); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("Set with a positive chat = %v, want ErrInvalidValue", err)
		}
		if err := Set(ctx, chatID, 0, 3, 3); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("Set with user 0 = %v, want ErrInvalidValue", err)
		}
		if len(storedRows(t, chatID)) != 0 {
			t.Error("a refused Set wrote a row")
		}
	})

	t.Run("Delete reports whether a row went and spares other chats", func(t *testing.T) {
		chatID, other := birthdayChat(t), birthdayChat(t)
		_ = Set(ctx, chatID, 10, 3, 14)
		_ = Set(ctx, other, 10, 3, 14)
		if ok, err := Delete(ctx, chatID, 10); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		if ok, err := Delete(ctx, chatID, 10); err != nil || ok {
			t.Fatalf("second Delete = %v, %v, want false", ok, err)
		}
		if _, found, _ := Get(ctx, other, 10); !found {
			t.Error("another chat's row was deleted")
		}
	})

	t.Run("ListDue", func(t *testing.T) {
		chatID := birthdayChat(t)
		_ = Set(ctx, chatID, 30, 2, 28)
		_ = Set(ctx, chatID, 10, 2, 29)
		_ = Set(ctx, chatID, 20, 2, 28)
		_ = Set(ctx, chatID, 40, 3, 1)
		ids := func(rows []Birthday) []int64 {
			out := make([]int64, 0, len(rows))
			for _, r := range rows {
				out = append(out, r.UserID)
			}
			return out
		}
		same := func(got, want []int64) bool {
			if len(got) != len(want) {
				return false
			}
			for i := range got {
				if got[i] != want[i] {
					return false
				}
			}
			return true
		}
		rows, err := ListDue(ctx, chatID, 2, 28, true, 2027, 10)
		if err != nil || !same(ids(rows), []int64{10, 20, 30}) {
			t.Errorf("ListDue with 29 February = %v, %v, want [10 20 30]", ids(rows), err)
		}
		rows, err = ListDue(ctx, chatID, 2, 28, false, 2027, 10)
		if err != nil || !same(ids(rows), []int64{20, 30}) {
			t.Errorf("ListDue without 29 February = %v, %v, want [20 30]", ids(rows), err)
		}
		rows, _ = ListDue(ctx, chatID, 2, 28, true, 2027, 2)
		if len(rows) != 2 {
			t.Errorf("limit not honoured: %v", ids(rows))
		}
		if ok, _ := ClaimYear(ctx, chatID, 20, 2027); !ok {
			t.Fatal("claim failed")
		}
		rows, _ = ListDue(ctx, chatID, 2, 28, true, 2027, 10)
		if !same(ids(rows), []int64{10, 30}) {
			t.Errorf("a member greeted this year must be left out: %v", ids(rows))
		}
		rows, _ = ListDue(ctx, chatID, 2, 28, true, 2028, 10)
		if !same(ids(rows), []int64{10, 20, 30}) {
			t.Errorf("a new year greets again: %v", ids(rows))
		}
		for _, bad := range []struct {
			chat        int64
			month, day  int
			year, limit int
		}{{chatID, 2, 28, 2027, 0}, {7, 2, 28, 2027, 5}, {chatID, 13, 1, 2027, 5}, {chatID, 2, 31, 2027, 5}} {
			if _, err := ListDue(ctx, bad.chat, bad.month, bad.day, true, bad.year, bad.limit); !errors.Is(err, ErrInvalidValue) {
				t.Errorf("ListDue(%+v) = %v, want ErrInvalidValue", bad, err)
			}
		}
	})

	t.Run("DeleteChat removes only that chat", func(t *testing.T) {
		chatID, other := birthdayChat(t), birthdayChat(t)
		_ = Set(ctx, chatID, 10, 3, 14)
		_ = Set(ctx, chatID, 11, 4, 14)
		_ = Set(ctx, other, 10, 3, 14)
		if err := DeleteChat(ctx, chatID); err != nil {
			t.Fatal(err)
		}
		if len(storedRows(t, chatID)) != 0 || len(storedRows(t, other)) != 1 {
			t.Errorf("DeleteChat left %d rows and touched %d of the other chat", len(storedRows(t, chatID)), len(storedRows(t, other)))
		}
		_ = Set(ctx, chatID, 10, 3, 14)
		if err := db.DB.Transaction(func(tx *gorm.DB) error { return DeleteChatTx(tx, chatID) }); err != nil {
			t.Fatal(err)
		}
		if len(storedRows(t, chatID)) != 0 {
			t.Error("DeleteChatTx left rows")
		}
	})
}

func TestBirthdayYearClaim(t *testing.T) {
	ctx := context.Background()

	t.Run("claim once, release, claim again", func(t *testing.T) {
		chatID := birthdayChat(t)
		_ = Set(ctx, chatID, 10, 5, 5)
		if ok, err := ClaimYear(ctx, chatID, 10, 2026); err != nil || !ok {
			t.Fatalf("first claim = %v, %v", ok, err)
		}
		if ok, _ := ClaimYear(ctx, chatID, 10, 2026); ok {
			t.Error("a second claim of the same year won")
		}
		if ok, _ := ClaimYear(ctx, chatID, 10, 2025); ok {
			t.Error("an older year won")
		}
		if ok, err := ReleaseYear(ctx, chatID, 10, 2026, 0); err != nil || !ok {
			t.Fatalf("release = %v, %v", ok, err)
		}
		if ok, _ := ReleaseYear(ctx, chatID, 10, 2026, 0); ok {
			t.Error("a release of a year no longer stored changed a row")
		}
		if ok, _ := ClaimYear(ctx, chatID, 10, 2026); !ok {
			t.Error("a released year could not be claimed again")
		}
		if ok, _ := ClaimYear(ctx, chatID, 99, 2026); ok {
			t.Error("a member with no row was claimed")
		}
		if ok, _ := ReleaseYear(ctx, chatID, 10, 2026, 2024); !ok {
			t.Fatal("release to a previous year failed")
		}
		got, _, _ := Get(ctx, chatID, 10)
		if got.LastGreetedYear != 2024 {
			t.Errorf("LastGreetedYear = %d, want the previous 2024", got.LastGreetedYear)
		}
	})

	// SQLite answers "database is locked" to a concurrent writer where PostgreSQL waits, so the concurrent
	// case is registered on PostgreSQL only (make test-postgres-integrity).
	if db.DB.Name() == "postgres" {
		t.Run("eight goroutines claim one member's year once", func(t *testing.T) {
			chatID := birthdayChat(t)
			_ = Set(ctx, chatID, 10, 5, 5)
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
					ok, err := ClaimYear(ctx, chatID, 10, 2026)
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
				t.Fatalf("a claim failed: %v", err)
			}
			if wins.Load() != 1 {
				t.Errorf("%d claims won, want exactly 1", wins.Load())
			}
		})
	}
}
