//go:build testtools

package newcomers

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

var idSeq atomic.Int64

// newChat returns a fresh negative chat ID and removes its rows when the test ends.
func newChat(t *testing.T) int64 {
	t.Helper()
	id := -(time.Now().UnixNano()%1_000_000_000_000 + idSeq.Add(1))
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", id).Delete(&models.ChatNewcomer{})
		db.DB.Where("chat_id = ?", id).Delete(&models.ChatNewcomerSettings{})
	})
	return id
}

func newUser() int64 { return time.Now().UnixNano()%1_000_000_000_000 + idSeq.Add(1) }

var ctx = context.Background()

func rule(t *testing.T, chat int64, change func(*Settings)) Settings {
	t.Helper()
	s, err := Set(ctx, chat, 7, change)
	if err != nil {
		t.Fatalf("Set: %v", err)
	}
	return s
}

func links(on bool) func(*Settings) { return func(s *Settings) { s.NoLinks = on } }

func join(t *testing.T, chat, user int64, at time.Time) {
	t.Helper()
	if err := Joined(ctx, chat, user, at); err != nil {
		t.Fatalf("Joined: %v", err)
	}
}

func row(t *testing.T, chat, user int64) *models.ChatNewcomer {
	t.Helper()
	var rows []models.ChatNewcomer
	if err := db.DB.Where("chat_id = ? AND user_id = ?", chat, user).Find(&rows).Error; err != nil {
		t.Fatalf("read the row: %v", err)
	}
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

func state(t *testing.T, chat, user int64) (bool, bool) {
	t.Helper()
	isNew, wrote, err := State(ctx, chat, user)
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	return isNew, wrote
}

func count(t *testing.T, chat, user, msg int64, now time.Time) {
	t.Helper()
	if err := CountClean(ctx, chat, user, msg, now); err != nil {
		t.Fatalf("CountClean: %v", err)
	}
}

func TestNewcomerSettings(t *testing.T) {
	chat := newChat(t)
	if s, err := Get(ctx, chat); err != nil || s != (Settings{}) || s.NeedsRows() {
		t.Fatalf("Get of an unset chat = %+v, %v", s, err)
	}
	var n int64
	db.DB.Model(&models.ChatNewcomerSettings{}).Where("chat_id = ?", chat).Count(&n)
	if n != 0 {
		t.Fatalf("a read created %d settings rows", n)
	}
	for name, change := range map[string]func(*Settings){
		"links":    links(true),
		"forwards": func(s *Settings) { s.NoForwards = true },
		"media":    func(s *Settings) { s.NoMedia = true },
		"mentions": func(s *Settings) { s.NoMentions = true },
		"ai":       func(s *Settings) { s.AIOnlyRisky = true },
		"reaction": func(s *Settings) { s.ReactionGuard = true },
		"mute":     func(s *Settings) { s.RepeatAction = 2 },
	} {
		var s Settings
		change(&s)
		if !s.NeedsRows() {
			t.Errorf("%s asks who is new, NeedsRows is false", name)
		}
	}
	if (Settings{RepeatAction: 1}).NeedsRows() {
		t.Error("Delete only asks nobody's age, NeedsRows is true")
	}

	rule(t, chat, links(true))
	got := rule(t, chat, func(s *Settings) { s.RepeatAction = 1; s.ReactionGuard = true })
	if want := (Settings{NoLinks: true, ReactionGuard: true, RepeatAction: 1}); got != want {
		t.Fatalf("Set = %+v, want %+v (a change keeps the rest)", got, want)
	}
	if cached, err := Get(ctx, chat); err != nil || cached != got {
		t.Fatalf("Get after Set = %+v, %v", cached, err)
	}
	for _, bad := range []int{-1, 3} {
		if _, err := Set(ctx, chat, 7, func(s *Settings) { s.RepeatAction = bad }); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("RepeatAction %d: err = %v, want ErrInvalidValue", bad, err)
		}
	}
	// A false is written, not swallowed by a column default.
	if s := rule(t, chat, links(false)); s.NoLinks {
		t.Fatalf("links still on: %+v", s)
	}
	if fresh, err := GetFresh(ctx, chat); err != nil || fresh.NoLinks || !fresh.ReactionGuard {
		t.Fatalf("GetFresh = %+v, %v", fresh, err)
	}
}

func TestNewcomerRowsFollowTheRules(t *testing.T) {
	chat, early, user := newChat(t), newUser(), newUser()
	join(t, chat, early, time.Now())
	if row(t, chat, early) != nil {
		t.Fatal("a join with every rule off made a row")
	}
	rule(t, chat, links(true))
	join(t, chat, user, time.Now())
	rule(t, chat, func(s *Settings) { s.NoMedia = true })
	rule(t, chat, links(false))
	if row(t, chat, user) == nil {
		t.Fatal("rows went while a rule was still on")
	}
	rule(t, chat, func(s *Settings) { s.NoMedia = false; s.RepeatAction = 1 })
	if row(t, chat, user) != nil {
		t.Fatal("turning the last rule off kept the row")
	}
	// A row left behind while every rule was off is gone when the first one comes back.
	if err := db.DB.Create(&models.ChatNewcomer{ChatID: chat, UserID: user, JoinedAt: time.Now().UTC()}).Error; err != nil {
		t.Fatal(err)
	}
	rule(t, chat, links(true))
	if row(t, chat, user) != nil {
		t.Fatal("turning the first rule on kept an old row")
	}
}

func TestNewcomerState(t *testing.T) {
	chat := newChat(t)
	rule(t, chat, links(true))
	now := time.Now()
	stranger, fresh, old, silent := newUser(), newUser(), newUser(), newUser()
	join(t, chat, fresh, now)
	join(t, chat, old, now.Add(-25*time.Hour))
	join(t, chat, silent, now.Add(-31*24*time.Hour))
	for user, want := range map[int64]bool{stranger: false, fresh: true, old: true, silent: false} {
		if isNew, wrote := state(t, chat, user); isNew != want || wrote {
			t.Errorf("user %d: isNew=%v wrote=%v, want isNew=%v wrote=false", user, isNew, wrote, want)
		}
	}

	// Five clean messages before 24 hours do not make a member trusted; the age does the rest.
	for msg := int64(1); msg <= 6; msg++ {
		count(t, chat, fresh, msg, now)
	}
	if isNew, wrote := state(t, chat, fresh); !isNew || !wrote {
		t.Fatalf("young member with 6 messages: isNew=%v wrote=%v", isNew, wrote)
	}
	if r := row(t, chat, fresh); r.TrustedAt != nil || r.CleanMessages != 6 {
		t.Fatalf("young row = %+v", r)
	}
	if isNew, _, err := State(ctx, chat, fresh); err != nil || !isNew {
		t.Fatalf("State = %v, %v", isNew, err)
	}
	// Once 24 hours have passed the same five count, with no further message.
	db.DB.Model(&models.ChatNewcomer{}).Where("chat_id = ? AND user_id = ?", chat, fresh).Update("joined_at", now.Add(-25*time.Hour).UTC())
	if isNew, _ := state(t, chat, fresh); isNew {
		t.Fatal("5 messages and 25 hours: still new")
	}

	// Past 24 hours, the fifth message sets trusted_at; later ones write nothing.
	for msg := int64(10); msg < 14; msg++ {
		count(t, chat, old, msg, now)
	}
	if isNew, _ := state(t, chat, old); !isNew {
		t.Fatal("4 messages: trusted")
	}
	count(t, chat, old, 14, now)
	if r := row(t, chat, old); r.TrustedAt == nil {
		t.Fatalf("5th message after 24 h: %+v", r)
	}
	count(t, chat, old, 15, now)
	if r := row(t, chat, old); r.CleanMessages != 5 {
		t.Fatalf("a trusted member's message was counted: %+v", r)
	}

	// A rejoin starts over.
	join(t, chat, old, now)
	if r := row(t, chat, old); r.CleanMessages != 0 || r.TrustedAt != nil || r.LastMessageID != 0 || r.Wrote {
		t.Fatalf("after a rejoin: %+v", r)
	}

	if err := Trust(ctx, chat, old, now); err != nil {
		t.Fatal(err)
	}
	if isNew, _ := state(t, chat, old); isNew {
		t.Fatal("trusted by an admin but still new")
	}
	if err := Trust(ctx, chat, stranger, now); err != nil || row(t, chat, stranger) != nil {
		t.Fatalf("Trust of a member with no row: %v", err)
	}
	if err := Delete(ctx, chat, old, now.Add(time.Second)); err != nil || row(t, chat, old) != nil {
		t.Fatalf("Delete: %v", err)
	}
}

func TestNewcomerCountOnce(t *testing.T) {
	chat, user := newChat(t), newUser()
	rule(t, chat, links(true))
	join(t, chat, user, time.Now())
	count(t, chat, user, 100, time.Now())
	count(t, chat, user, 100, time.Now()) // a redelivery
	count(t, chat, user, 99, time.Now())  // an older one
	if r := row(t, chat, user); r.CleanMessages != 1 || r.LastMessageID != 100 {
		t.Fatalf("row = %+v, want one message", r)
	}
	if db.DB.Name() != "postgres" {
		return // SQLite answers "database is locked" to concurrent writers
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if err := CountClean(ctx, chat, user, 101, time.Now()); err != nil {
				t.Errorf("CountClean: %v", err)
			}
		})
	}
	wg.Wait()
	if r := row(t, chat, user); r.CleanMessages != 2 {
		t.Fatalf("16 replicas counted %d, want 2", r.CleanMessages)
	}
}

func TestNewcomerUnclean(t *testing.T) {
	chat := newChat(t)
	rule(t, chat, links(true))
	now := time.Now()
	user, approved := newUser(), newUser()
	join(t, chat, user, now.Add(-25*time.Hour))
	for msg := int64(1); msg <= 5; msg++ {
		count(t, chat, user, msg, now)
	}
	// A removed message newer than anything counted changes nothing.
	if err := Unclean(ctx, chat, user, 6); err != nil {
		t.Fatal(err)
	}
	if r := row(t, chat, user); r.TrustedAt == nil || r.CleanMessages != 5 {
		t.Fatalf("row = %+v", r)
	}
	// A counted one judged spam later takes the trust its count earned.
	if err := Unclean(ctx, chat, user, 3); err != nil {
		t.Fatal(err)
	}
	// Nothing of theirs is counted any more: the member counts as never having written.
	if isNew, wrote := state(t, chat, user); !isNew || wrote {
		t.Fatalf("after Unclean: isNew=%v wrote=%v", isNew, wrote)
	}
	if r := row(t, chat, user); r.TrustedAt != nil || r.CleanMessages != 0 {
		t.Fatalf("row = %+v", r)
	}
	// An admin's approval is not earned by messages and stays, however many had counted, and
	// also over trust the messages had already earned.
	early, earned := newUser(), newUser()
	join(t, chat, approved, now)
	join(t, chat, early, now)
	join(t, chat, earned, now.Add(-25*time.Hour))
	for member, messages := range map[int64]int64{approved: 1, early: 6, earned: 6} {
		for msg := int64(1); msg <= messages; msg++ {
			count(t, chat, member, msg, now)
		}
		if err := Trust(ctx, chat, member, now); err != nil {
			t.Fatal(err)
		}
		if err := Unclean(ctx, chat, member, 1); err != nil {
			t.Fatal(err)
		}
		if r := row(t, chat, member); r.TrustedAt == nil {
			t.Fatalf("Unclean took an admin's approval after %d messages: %+v", messages, r)
		}
		if isNew, wrote := state(t, chat, member); isNew || !wrote {
			t.Fatalf("approved after %d messages: isNew=%v wrote=%v", messages, isNew, wrote)
		}
	}
}

// TestNewcomerRedeliveredJoin: only a later join rewrites a member's row. A late or repeated copy
// of the one already recorded keeps the count, the trust and the approval, and joined_at only moves up.
func TestNewcomerRedeliveredJoin(t *testing.T) {
	chat := newChat(t)
	rule(t, chat, links(true))
	now := time.Now().Truncate(time.Second)
	joined := now.Add(-25 * time.Hour)
	counted, trusted, approved := newUser(), newUser(), newUser()
	for member, messages := range map[int64]int64{counted: 2, trusted: 5, approved: 0} {
		join(t, chat, member, joined)
		for msg := int64(1); msg <= messages; msg++ {
			count(t, chat, member, msg, now)
		}
	}
	if err := Trust(ctx, chat, approved, now); err != nil {
		t.Fatal(err)
	}
	for _, member := range []int64{counted, trusted, approved} {
		before := *row(t, chat, member)
		// The same join again, the other update's date of it, and an older one.
		latest := joined
		for _, at := range []time.Time{joined, joined.Add(time.Second), joined.Add(-time.Hour)} {
			join(t, chat, member, at)
			if at.After(latest) {
				latest = at
			}
			after := *row(t, chat, member)
			if after.CleanMessages != before.CleanMessages || after.LastMessageID != before.LastMessageID ||
				after.Wrote != before.Wrote || (after.TrustedAt == nil) != (before.TrustedAt == nil) ||
				!after.JoinedAt.Equal(latest) {
				t.Fatalf("join at %v rewrote the row:\nbefore %+v\nafter  %+v", at.Sub(joined), before, after)
			}
		}
		// A real rejoin whose leave was never seen starts over.
		join(t, chat, member, joined.Add(time.Minute))
		if r := row(t, chat, member); r.CleanMessages != 0 || r.LastMessageID != 0 || r.Wrote || r.TrustedAt != nil {
			t.Fatalf("after a later join: %+v", r)
		}
	}
}

// TestNewcomerLateLeave: the leave of an earlier membership, handled after the rejoin, keeps the row, so
// a join, leave and join in a few seconds never makes a trusted member.
func TestNewcomerLateLeave(t *testing.T) {
	chat := newChat(t)
	rule(t, chat, links(true))
	first := time.Now().Truncate(time.Second).Add(-time.Minute)
	for _, tc := range []struct {
		name         string
		rejoin, left time.Duration
		wantRow      bool
	}{
		{"rejoin a second later", 2 * time.Second, time.Second, true},
		{"rejoin in the same second", time.Second, time.Second, true},
		{"rejoin much later", 20 * time.Second, 10 * time.Second, true},
		{"a real leave", 2 * time.Second, 3 * time.Second, false},
	} {
		user := newUser()
		join(t, chat, user, first)
		join(t, chat, user, first.Add(tc.rejoin))
		if err := Delete(ctx, chat, user, first.Add(tc.left)); err != nil {
			t.Fatal(err)
		}
		if got := row(t, chat, user) != nil; got != tc.wantRow {
			t.Errorf("%s: row kept = %v, want %v", tc.name, got, tc.wantRow)
		}
	}
}

func TestNewcomerUpkeepAndDrop(t *testing.T) {
	chat, other := newChat(t), newChat(t)
	rule(t, chat, links(true))
	rule(t, other, links(true))
	now := time.Now()
	silent, trustedLong, trustedNow, young, elsewhere := newUser(), newUser(), newUser(), newUser(), newUser()
	join(t, chat, silent, now.Add(-31*24*time.Hour))
	join(t, chat, trustedLong, now.Add(-60*24*time.Hour))
	join(t, chat, trustedNow, now.Add(-40*24*time.Hour))
	join(t, chat, young, now.Add(-29*24*time.Hour))
	join(t, other, elsewhere, now)
	if err := Trust(ctx, chat, trustedLong, now.Add(-31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := Trust(ctx, chat, trustedNow, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	for {
		n, err := DeleteOlderThan(ctx, now.Add(-Retention), 1)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	for user, gone := range map[int64]bool{silent: true, trustedLong: true, trustedNow: false, young: false} {
		if (row(t, chat, user) == nil) != gone {
			t.Errorf("user %d: gone=%v, want %v", user, row(t, chat, user) == nil, gone)
		}
	}
	if err := DeleteChat(ctx, chat); err != nil {
		t.Fatal(err)
	}
	if s, err := Get(ctx, chat); err != nil || s != (Settings{}) || row(t, chat, young) != nil {
		t.Fatalf("after DeleteChat: %+v, %v", s, err)
	}
	if row(t, other, elsewhere) == nil {
		t.Fatal("DeleteChat removed another chat's row")
	}
}
