//go:build testtools

package daymem

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

var nextChat atomic.Int64

// testChat returns a fresh group ID and removes its rows at the end.
func testChat(t *testing.T) int64 {
	t.Helper()
	chatID := -(time.Now().UnixNano()%1_000_000_000 + 4_000_000_000_000 + nextChat.Add(1)*1_000_000_000)
	t.Cleanup(func() {
		for _, m := range []any{&models.ChatDayLink{}, &models.ChatDayPoint{}, &models.ChatDay{}, &models.ChatMemoryOptOut{}} {
			db.DB.Where("chat_id = ?", chatID).Delete(m)
		}
	})
	return chatID
}

// closeDay writes one day with the given points, failing the test if it was not written.
func closeDay(t *testing.T, chatID int64, date string, covered int64, points ...Point) []int64 {
	t.Helper()
	ctx := context.Background()
	basis, err := BasisOf(ctx, chatID, date)
	require.NoError(t, err)
	ids, ok, err := Close(ctx, chatID, date, basis, covered, 20, "calm", points)
	require.NoError(t, err)
	require.True(t, ok, "close %s", date)
	return ids
}

func addNotes(t *testing.T, chatID int64, date string, covered int64, messages int, points ...Point) []int64 {
	t.Helper()
	ctx := context.Background()
	basis, err := BasisOf(ctx, chatID, date)
	require.NoError(t, err)
	ids, ok, err := AddNotes(ctx, chatID, date, basis, covered, messages, points)
	require.NoError(t, err)
	require.True(t, ok, "notes %s", date)
	return ids
}

func texts(days []Day) []string {
	var out []string
	for _, d := range days {
		for _, p := range d.Points {
			out = append(out, p.Text)
		}
	}
	return out
}

func rows(t *testing.T, chatID int64, kind string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.DB.Model(&models.ChatDay{}).Where("chat_id = ? AND kind = ?", chatID, kind).Count(&n).Error)
	return n
}

func links(t *testing.T, chatID int64) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.DB.Model(&models.ChatDayLink{}).Where("chat_id = ?", chatID).Count(&n).Error)
	return n
}

func TestDayWrites(t *testing.T) {
	ctx := context.Background()

	t.Run("notes, then close", func(t *testing.T) {
		c := testChat(t)
		addNotes(t, c, "2026-12-25", 50, 40, Point{Text: "Olena's cat had surgery", About: []int64{7, 7}, Sources: []int64{7}, Messages: []int64{11}, Own: true, Fit: true})
		basis, err := BasisOf(ctx, c, "2026-12-25")
		require.NoError(t, err)
		assert.Equal(t, int64(50), basis.Covered)
		assert.NotZero(t, basis.NotesID)

		ids, ok, err := Close(ctx, c, "2026-12-25", basis, 90, 30, "silly", []Point{
			{Text: "final", About: []int64{8}, Sources: []int64{9}, Messages: []int64{12, 13}},
		})
		require.NoError(t, err)
		require.True(t, ok)
		require.Len(t, ids, 1)
		assert.Equal(t, int64(1), rows(t, c, models.ChatDayDay))
		assert.Zero(t, rows(t, c, models.ChatDayNotes))
		assert.Equal(t, int64(4), links(t, c), "the notes' links went with the notes")

		days, err := Recent(ctx, c, "2026-12-25")
		require.NoError(t, err)
		require.Len(t, days, 1)
		day := days[0]
		assert.Equal(t, "silly", day.Mood)
		assert.Equal(t, 70, day.Messages)
		assert.Equal(t, int64(90), day.LastLogID)
		assert.Equal(t, []Point{{ID: ids[0], Text: "final", About: []int64{8}, Sources: []int64{9}, Messages: []int64{12, 13}}}, day.Points)
	})

	t.Run("a stale basis writes nothing", func(t *testing.T) {
		c := testChat(t)
		stale, err := BasisOf(ctx, c, "2026-12-25")
		require.NoError(t, err)
		addNotes(t, c, "2026-12-25", 10, 5, Point{Text: "first"})
		_, ok, err := AddNotes(ctx, c, "2026-12-25", stale, 20, 5, []Point{{Text: "second"}})
		require.NoError(t, err)
		assert.False(t, ok)
		_, ok, err = Close(ctx, c, "2026-12-25", stale, 20, 5, "", []Point{{Text: "second"}})
		require.NoError(t, err)
		assert.False(t, ok)
		days, err := Recent(ctx, c, "2026-12-25")
		require.NoError(t, err)
		assert.Equal(t, []string{"first"}, texts(days))
		assert.Equal(t, int64(10), days[0].LastLogID)
		assert.Zero(t, rows(t, c, models.ChatDayDay))
	})

	t.Run("a day that exists takes new points up to 12", func(t *testing.T) {
		c := testChat(t)
		var first []Point
		for i := range 11 {
			first = append(first, Point{Text: "p" + string(rune('a'+i))})
		}
		closeDay(t, c, "2026-12-25", 10, first...)
		ids := closeDay(t, c, "2026-12-25", 20, Point{Text: "twelfth"}, Point{Text: "thirteenth"})
		assert.Len(t, ids, 1)
		days, err := Recent(ctx, c, "2026-12-25")
		require.NoError(t, err)
		require.Len(t, days, 1)
		assert.Len(t, days[0].Points, 12)
		assert.Equal(t, "twelfth", days[0].Points[11].Text)
		assert.Equal(t, 40, days[0].Messages)
	})

	t.Run("keep notes makes them the day", func(t *testing.T) {
		c := testChat(t)
		kept, err := KeepNotes(ctx, c, "2026-12-25", 99)
		require.NoError(t, err)
		assert.False(t, kept, "there were no notes")
		addNotes(t, c, "2026-12-25", 40, 12, Point{Text: "note", About: []int64{3}})
		kept, err = KeepNotes(ctx, c, "2026-12-25", 60)
		require.NoError(t, err)
		require.True(t, kept)
		days, err := Recent(ctx, c, "2026-12-25")
		require.NoError(t, err)
		require.Len(t, days, 1)
		assert.Equal(t, models.ChatDayDay, days[0].Kind)
		assert.Equal(t, int64(60), days[0].LastLogID)
		assert.Empty(t, days[0].Mood)
		assert.Equal(t, []int64{3}, days[0].Points[0].About)

		// Notes beside an existing day join it.
		addNotes(t, c, "2026-12-25", 70, 3, Point{Text: "later"})
		kept, err = KeepNotes(ctx, c, "2026-12-25", 50)
		require.NoError(t, err)
		require.True(t, kept)
		days, err = Recent(ctx, c, "2026-12-25")
		require.NoError(t, err)
		require.Len(t, days, 1)
		assert.Equal(t, []string{"note", "later"}, texts(days))
		assert.Equal(t, int64(70), days[0].LastLogID)
		assert.Equal(t, 15, days[0].Messages)

	})

	t.Run("keep notes keeps 12 spread over the day", func(t *testing.T) {
		c := testChat(t)
		var notes []Point
		for i := range 20 {
			notes = append(notes, Point{Text: fmt.Sprintf("n%02d", i), About: []int64{int64(i + 1)}})
		}
		addNotes(t, c, "2026-12-25", 40, 200, notes...)
		kept, err := KeepNotes(ctx, c, "2026-12-25", 40)
		require.NoError(t, err)
		require.True(t, kept)
		days, err := Recent(ctx, c, "2026-12-25")
		require.NoError(t, err)
		require.Len(t, days, 1)
		got := texts(days)
		require.Len(t, got, 12)
		assert.Equal(t, "n00", got[0])
		assert.Equal(t, "n19", got[11])
		assert.True(t, slices.IsSorted(got), "order: %v", got)
		assert.Equal(t, int64(12), links(t, c), "the links of the others went too")
		var points int64
		require.NoError(t, db.DB.Model(&models.ChatDayPoint{}).Where("chat_id = ?", c).Count(&points).Error)
		assert.Equal(t, int64(12), points)

		// Beside a day with 10 points, the two places left go to the first and the last note.
		c = testChat(t)
		closeDay(t, c, "2026-12-25", 10, notes[:10]...)
		addNotes(t, c, "2026-12-25", 40, 200, notes[10:]...)
		kept, err = KeepNotes(ctx, c, "2026-12-25", 40)
		require.NoError(t, err)
		require.True(t, kept)
		days, err = Recent(ctx, c, "2026-12-25")
		require.NoError(t, err)
		require.Len(t, days, 1)
		got = texts(days)
		require.Len(t, got, 12)
		assert.Equal(t, []string{"n10", "n19"}, got[10:])
		assert.Equal(t, int64(12), links(t, c))
	})

	t.Run("an invalid entry is refused", func(t *testing.T) {
		c := testChat(t)
		for _, p := range []string{"", " \n\t ", strings.Repeat("x", 201)} {
			_, _, err := AddNotes(ctx, c, "2026-12-25", Basis{}, 1, 1, []Point{{Text: p}})
			assert.ErrorIs(t, err, ErrInvalidEntry)
		}
		_, _, err := Close(ctx, c, "25.12.2026", Basis{}, 1, 1, "", nil)
		assert.ErrorIs(t, err, ErrInvalidEntry)
		_, _, err = Close(ctx, c, "2026-12-25", Basis{}, 1, 1, strings.Repeat("m", 161), nil)
		assert.ErrorIs(t, err, ErrInvalidEntry)
		addNotes(t, c, "2026-12-25", 1, 1, Point{Text: strings.Repeat("є", 200)})
	})
}

func TestDayCloseOneWinner(t *testing.T) {
	ctx := context.Background()
	c := testChat(t)
	addNotes(t, c, "2026-12-25", 5, 5, Point{Text: "note"})
	basis, err := BasisOf(ctx, c, "2026-12-25")
	require.NoError(t, err)

	var won atomic.Int64
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, ok, err := Close(ctx, c, "2026-12-25", basis, 9, 4, "calm", []Point{{Text: "final"}})
			assert.NoError(t, err)
			if ok {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	assert.Equal(t, int64(1), won.Load())
	days, err := Recent(ctx, c, "2026-12-25")
	require.NoError(t, err)
	require.Len(t, days, 1)
	assert.Equal(t, []string{"final"}, texts(days))
	assert.Equal(t, 9, days[0].Messages)
}

func TestDayRemoval(t *testing.T) {
	ctx := context.Background()
	all := func(t *testing.T, c int64) []string {
		t.Helper()
		days, err := Recent(ctx, c, "2026-01-01")
		require.NoError(t, err)
		return texts(days)
	}
	seed := func(t *testing.T) (int64, int64) {
		t.Helper()
		c, other := testChat(t), testChat(t)
		closeDay(t, c, "2026-12-24", 10,
			Point{Text: "about", About: []int64{1}, Sources: []int64{2}, Messages: []int64{100}},
			Point{Text: "source", About: []int64{3}, Sources: []int64{1, 2}, Messages: []int64{101}},
			Point{Text: "other", About: []int64{2}, Sources: []int64{2}, Messages: []int64{102}},
		)
		addNotes(t, c, "2026-12-25", 20, 3, Point{Text: "note", About: []int64{1}, Messages: []int64{103}})
		closeDay(t, other, "2026-12-24", 10, Point{Text: "elsewhere", About: []int64{1}, Messages: []int64{100}})
		return c, other
	}

	t.Run("by member", func(t *testing.T) {
		c, other := seed(t)
		require.NoError(t, SetOptOut(ctx, c, 1, true))
		n, err := CountAbout(ctx, c, 1)
		require.NoError(t, err)
		assert.Equal(t, 2, n)
		chats, err := ChatsAbout(ctx, 1)
		require.NoError(t, err)
		assert.Subset(t, chats, []int64{c, other})
		removed, err := DeleteMember(ctx, c, 1)
		require.NoError(t, err)
		assert.Equal(t, int64(3), removed)
		assert.Equal(t, []string{"other"}, all(t, c))
		assert.Equal(t, []string{"elsewhere"}, all(t, other))
		assert.Equal(t, int64(3), links(t, c), "links went with their points")
		require.NoError(t, DeleteChat(ctx, c))
		assert.Empty(t, all(t, c))
		assert.Zero(t, links(t, c))
		out, err := OptedOut(ctx, c)
		require.NoError(t, err)
		assert.Equal(t, map[int64]bool{1: true}, out, "opt-outs survive")
		require.NoError(t, SetOptOut(ctx, c, 1, false))
		out, err = OptedOut(ctx, c)
		require.NoError(t, err)
		assert.Empty(t, out)
	})

	t.Run("by message", func(t *testing.T) {
		c, other := seed(t)
		removed, err := DeleteMessages(ctx, c, 100, 103, 999)
		require.NoError(t, err)
		assert.Equal(t, int64(2), removed)
		assert.Equal(t, []string{"source", "other"}, all(t, c))
		assert.Equal(t, []string{"elsewhere"}, all(t, other))
	})

	t.Run("one point and one day", func(t *testing.T) {
		c, other := seed(t)
		days, err := Recent(ctx, c, "2026-12-24")
		require.NoError(t, err)
		require.Len(t, days, 2)
		ok, err := DeletePoint(ctx, other, days[0].Points[0].ID)
		require.NoError(t, err)
		assert.False(t, ok, "another chat's point")
		ok, err = DeletePoint(ctx, c, days[0].Points[0].ID)
		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, []string{"source", "other", "note"}, all(t, c))

		ok, err = DeleteDay(ctx, other, days[0].ID)
		require.NoError(t, err)
		assert.False(t, ok, "another chat's day")
		ok, err = DeleteDay(ctx, c, days[0].ID)
		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, []string{"note"}, all(t, c))
		_, found, err := Get(ctx, c, days[0].ID)
		require.NoError(t, err)
		assert.False(t, found)
		var gone models.ChatDay
		require.NoError(t, db.DB.Where("chat_id = ? AND kind = ?", c, models.ChatDayGone).Take(&gone).Error)
		_, found, err = Get(ctx, c, gone.ID)
		require.NoError(t, err)
		assert.False(t, found, "a gone row is never returned")
		ok, err = DeleteDay(ctx, c, gone.ID)
		require.NoError(t, err)
		assert.False(t, ok)

		basis, err := BasisOf(ctx, c, "2026-12-24")
		require.NoError(t, err)
		assert.Equal(t, int64(20), basis.Covered)
		_, ok2, err := Close(ctx, c, "2026-12-24", basis, 30, 1, "", []Point{{Text: "again"}})
		require.NoError(t, err)
		assert.False(t, ok2, "a deleted day stays deleted")
		_, ok2, err = AddNotes(ctx, c, "2026-12-24", basis, 30, 1, []Point{{Text: "again"}})
		require.NoError(t, err)
		assert.False(t, ok2)
		assert.Equal(t, []string{"note"}, all(t, c))
		assert.Equal(t, []string{"elsewhere"}, all(t, other))

		// Deleting today's notes keeps the covered position.
		notes, err := Recent(ctx, c, "2026-12-25")
		require.NoError(t, err)
		ok, err = DeleteDay(ctx, c, notes[0].ID)
		require.NoError(t, err)
		require.True(t, ok)
		basis, err = BasisOf(ctx, c, "2026-12-25")
		require.NoError(t, err)
		assert.Equal(t, Basis{Covered: 20}, basis)
	})

	t.Run("wipe leaves gone rows", func(t *testing.T) {
		c, other := seed(t)
		require.NoError(t, Wipe(ctx, c, []string{"2026-12-23", "2026-12-24"}, 500))
		assert.Empty(t, all(t, c))
		n, first, err := Count(ctx, c)
		require.NoError(t, err)
		assert.Zero(t, n)
		assert.Empty(t, first)
		list, err := List(ctx, c, 0, 10)
		require.NoError(t, err)
		assert.Empty(t, list)
		older, err := Older(ctx, c, "2027-01-01", 100)
		require.NoError(t, err)
		assert.Empty(t, older)
		basis, err := BasisOf(ctx, c, "2026-12-24")
		require.NoError(t, err)
		assert.Equal(t, Basis{Covered: 500}, basis)
		_, ok, err := Close(ctx, c, "2026-12-23", basis, 600, 1, "", nil)
		require.NoError(t, err)
		assert.False(t, ok)
		assert.Equal(t, []string{"elsewhere"}, all(t, other))
	})
}

func TestDayReads(t *testing.T) {
	ctx := context.Background()
	c := testChat(t)
	require.NoError(t, db.DB.Create(&models.ChatDay{ChatID: c, Kind: models.ChatDayMonth, Day: "2026-08-01", Days: 31, CreatedAt: time.Now()}).Error)
	closeDay(t, c, "2026-12-23", 3, Point{Text: "d23a", About: []int64{7}, Sources: []int64{8}, Messages: []int64{9}}, Point{Text: "d23b"})
	closeDay(t, c, "2026-12-21", 1, Point{Text: "d21a"}, Point{Text: "d21b"})
	closeDay(t, c, "2026-12-22", 2)
	closeDay(t, c, "2026-12-25", 5, Point{Text: "d25"})
	addNotes(t, c, "2026-12-26", 6, 1, Point{Text: "today"})

	dates := func(days []Day) []string {
		var out []string
		for _, d := range days {
			out = append(out, d.Date)
		}
		return out
	}
	recent, err := Recent(ctx, c, "2026-12-22")
	require.NoError(t, err)
	assert.Equal(t, []string{"2026-12-22", "2026-12-23", "2026-12-25", "2026-12-26"}, dates(recent))
	assert.Equal(t, []string{"d23a", "d23b", "d25", "today"}, texts(recent))

	older, err := Older(ctx, c, "2026-12-25", 100)
	require.NoError(t, err)
	texted, err := OlderTexts(ctx, c, "2026-12-25", 100)
	require.NoError(t, err)
	assert.Equal(t, texts(older), texts(texted))
	for _, day := range texted {
		for _, p := range day.Points {
			assert.Empty(t, append(append(p.About, p.Sources...), p.Messages...), "older texts come without links")
		}
	}
	assert.Equal(t, []string{"2026-12-23", "2026-12-22", "2026-12-21", "2026-08-01"}, dates(older))
	older, err = Older(ctx, c, "2026-12-25", 3)
	require.NoError(t, err)
	assert.Equal(t, []string{"2026-12-23", "2026-12-22", "2026-12-21"}, dates(older))
	assert.Equal(t, []string{"d23a", "d23b", "d21a", "d21b"}, texts(older), "a day is never cut")

	list, err := List(ctx, c, 1, 2)
	require.NoError(t, err)
	assert.Equal(t, []string{"2026-12-23", "2026-12-22"}, dates(list))
	assert.Empty(t, list[0].Points)

	got, found, err := Get(ctx, c, list[0].ID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, []string{"d23a", "d23b"}, texts([]Day{got}))

	n, first, err := Count(ctx, c)
	require.NoError(t, err)
	assert.Equal(t, 35, n)
	assert.Equal(t, "2026-08-01", first)
}

func TestDayRekey(t *testing.T) {
	ctx := context.Background()
	old, next := testChat(t), testChat(t)
	closeDay(t, old, "2026-12-24", 10, Point{Text: "kept", About: []int64{1}, Sources: []int64{2}, Messages: []int64{100}})
	closeDay(t, old, "2026-12-23", 9, Point{Text: "removed"})
	days, err := Recent(ctx, old, "2026-12-23")
	require.NoError(t, err)
	_, err = DeleteDay(ctx, old, days[0].ID)
	require.NoError(t, err)
	addNotes(t, old, "2026-12-25", 20, 3, Point{Text: "note"})
	require.NoError(t, SetOptOut(ctx, old, 5, true))

	require.NoError(t, Rekey(ctx, old, next))
	moved, err := Recent(ctx, next, "2026-12-01")
	require.NoError(t, err)
	require.Equal(t, []string{"kept"}, texts(moved))
	assert.Equal(t, []int64{1}, moved[0].Points[0].About)
	assert.Equal(t, []int64{2}, moved[0].Points[0].Sources)
	assert.Empty(t, moved[0].Points[0].Messages)
	assert.Zero(t, moved[0].LastLogID)
	assert.Zero(t, rows(t, next, models.ChatDayNotes))
	assert.Equal(t, int64(1), rows(t, next, models.ChatDayGone), "a deleted day stays deleted after the move")
	basis, err := BasisOf(ctx, next, "2026-12-25")
	require.NoError(t, err)
	assert.Equal(t, Basis{}, basis)
	out, err := OptedOut(ctx, next)
	require.NoError(t, err)
	assert.Equal(t, map[int64]bool{5: true}, out)

	left, err := Recent(ctx, old, "2026-12-01")
	require.NoError(t, err)
	assert.Empty(t, left)
	assert.Zero(t, links(t, old))
	out, err = OptedOut(ctx, old)
	require.NoError(t, err)
	assert.Empty(t, out)
	require.NoError(t, Rekey(ctx, old, next), "a second delivery of the move")
	moved, err = Recent(ctx, next, "2026-12-01")
	require.NoError(t, err)
	assert.Equal(t, []string{"kept"}, texts(moved))
}

func TestDaySkip(t *testing.T) {
	ctx := context.Background()
	c, other := testChat(t), testChat(t)
	closeDay(t, c, "2026-12-23", 10, Point{Text: "closed"})
	addNotes(t, c, "2026-12-23", 30, 1, Point{Text: "late note", About: []int64{1}})
	addNotes(t, c, "2026-12-24", 40, 1, Point{Text: "note", About: []int64{1}})
	addNotes(t, c, "2026-12-20", 50, 1, Point{Text: "a date not named"})
	addNotes(t, other, "2026-12-24", 40, 1, Point{Text: "elsewhere"})

	dates := []string{"2026-12-23", "2026-12-24", "2026-12-25"}
	state := func() []models.ChatDay {
		t.Helper()
		var got []models.ChatDay
		require.NoError(t, db.DB.Where("chat_id = ?", c).Order("day, kind").Find(&got).Error)
		return got
	}
	require.NoError(t, Skip(ctx, c, dates))
	assert.Zero(t, rows(t, c, models.ChatDayNotes))
	assert.Zero(t, links(t, c))
	days, err := Recent(ctx, c, "2026-12-01")
	require.NoError(t, err)
	assert.Equal(t, []string{"closed"}, texts(days), "a day that exists stays")
	var got []string
	for _, r := range state() {
		got = append(got, fmt.Sprintf("%s %s %d", r.Day, r.Kind, r.LastLogID))
	}
	assert.Equal(t, []string{
		"2026-12-20 gone 50", "2026-12-23 day 30", "2026-12-24 gone 40", "2026-12-25 gone 0",
	}, got)
	before := state()
	require.NoError(t, Skip(ctx, c, dates))
	assert.Equal(t, before, state(), "a second call changes nothing")
	basis, err := BasisOf(ctx, c, "2026-12-24")
	require.NoError(t, err)
	assert.Equal(t, Basis{Covered: 50}, basis)
	days, err = Recent(ctx, other, "2026-12-01")
	require.NoError(t, err)
	assert.Equal(t, []string{"elsewhere"}, texts(days))
	assert.ErrorIs(t, Skip(ctx, c, []string{"yesterday"}), ErrInvalidEntry)
}

// TestDayRekeyOntoRows: the new chat already remembers or has deleted some of the old chat's dates.
func TestDayRekeyOntoRows(t *testing.T) {
	ctx := context.Background()
	old, next := testChat(t), testChat(t)
	closeDay(t, old, "2026-12-20", 1, Point{Text: "old twin"})
	closeDay(t, old, "2026-12-21", 2, Point{Text: "old but deleted there", About: []int64{1}})
	closeDay(t, old, "2026-12-22", 3, Point{Text: "old only"})
	closeDay(t, next, "2026-12-20", 4, Point{Text: "new twin"})
	closeDay(t, next, "2026-12-21", 5, Point{Text: "deleted"})
	days, err := Recent(ctx, next, "2026-12-21")
	require.NoError(t, err)
	_, err = DeleteDay(ctx, next, days[0].ID)
	require.NoError(t, err)

	require.NoError(t, Rekey(ctx, old, next))
	days, err = Recent(ctx, next, "2026-12-01")
	require.NoError(t, err)
	assert.Equal(t, []string{"new twin", "old only"}, texts(days))
	assert.Zero(t, links(t, next))
	assert.Zero(t, links(t, old))
	var left int64
	require.NoError(t, db.DB.Model(&models.ChatDayPoint{}).Where("chat_id = ?", old).Count(&left).Error)
	assert.Zero(t, left)
}

func TestOldNotes(t *testing.T) {
	ctx := context.Background()
	chatID := int64(-100777123401)
	t.Cleanup(func() { _ = DeleteChat(ctx, chatID) })
	for _, date := range []string{"2026-01-02", "2026-01-01", "2026-03-01"} {
		basis, err := BasisOf(ctx, chatID, date)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok, err := AddNotes(ctx, chatID, date, basis, 1, 1, nil); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	got, err := OldNotes(ctx, chatID, "2026-02-01")
	if err != nil || !slices.Equal(got, []string{"2026-01-01", "2026-01-02"}) {
		t.Fatalf("OldNotes = %v, %v", got, err)
	}
}

// TestStoreMonth: the days go only with their month, only while they are what was read, and once.
func TestStoreMonth(t *testing.T) {
	ctx, chatID := context.Background(), testChat(t)
	closeDay(t, chatID, "2026-09-03", 10, Point{Text: "first", About: []int64{7}, Messages: []int64{3}})
	closeDay(t, chatID, "2026-09-30", 30, Point{Text: "last"})
	closeDay(t, chatID, "2026-09-10", 40, Point{Text: "deleted"})
	closeDay(t, chatID, "2026-10-02", 50, Point{Text: "later"})
	gone, ok := findDay(t, chatID, "2026-09-10")
	if !ok {
		t.Fatal("no day to delete")
	}
	if _, err := DeleteDay(ctx, chatID, gone.ID); err != nil {
		t.Fatal(err)
	}

	if month, days, err := MonthDue(ctx, chatID, "", "2026-09-30"); err != nil || month != "" || days != nil {
		t.Fatalf("due before the month ended: %q %v %v", month, days, err)
	}
	// A lower bound passes a month over.
	if month, _, err := MonthDue(ctx, chatID, "2026-10-01", "2026-11-01"); err != nil || month != "2026-10" {
		t.Fatalf("MonthDue from October = %q %v", month, err)
	}
	read := func() (ids, points []int64) {
		month, days, err := MonthDue(ctx, chatID, "", "2026-10-01")
		if err != nil || month != "2026-09" || len(days) != 2 {
			t.Fatalf("MonthDue = %q %+v %v", month, days, err)
		}
		for _, d := range days {
			ids = append(ids, d.ID)
			for _, p := range d.Points {
				points = append(points, p.ID)
			}
		}
		return ids, points
	}

	// A point removed since the read, or a day deleted, leaves everything as it is.
	ids, points := read()
	closeExtra := []Point{{Text: "month", About: []int64{7}, Messages: []int64{3}, Fit: true}}
	if _, err := DeletePoint(ctx, chatID, points[1]); err != nil {
		t.Fatal(err)
	}
	for _, stale := range [][2][]int64{{ids, points}, {ids[:1], points[:1]}} {
		if ok, err := StoreMonth(ctx, chatID, "2026-09", stale[0], stale[1], closeExtra); ok || err != nil {
			t.Fatalf("a stale month was stored: %v %v", ok, err)
		}
	}
	if rows(t, chatID, "month") != 0 || rows(t, chatID, "day") != 3 {
		t.Fatalf("a stale write changed the rows")
	}

	ids, points = read()
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			ok, err := StoreMonth(ctx, chatID, "2026-09", ids, points, closeExtra)
			if err != nil {
				t.Error(err)
			}
			if ok {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 || rows(t, chatID, "month") != 1 || rows(t, chatID, "day") != 1 || rows(t, chatID, "gone") != 0 {
		t.Fatalf("winners %d, month %d, day %d, gone %d", won.Load(), rows(t, chatID, "month"),
			rows(t, chatID, "day"), rows(t, chatID, "gone"))
	}
	stored, err := Older(ctx, chatID, "2026-10-01", 100)
	if err != nil || len(stored) != 1 || stored[0].Date != "2026-09-01" || !slices.Equal(texts(stored), []string{"month"}) ||
		!slices.Equal(stored[0].Points[0].About, []int64{7}) {
		t.Fatalf("stored %+v %v", stored, err)
	}
	// The deleted day's row held the highest position of the month: it must not fall back.
	var month models.ChatDay
	if err := db.DB.Where("chat_id = ? AND kind = ?", chatID, models.ChatDayMonth).First(&month).Error; err != nil {
		t.Fatal(err)
	}
	if month.Days != 2 || month.LastLogID != 40 {
		t.Fatalf("month row: days %d, covered %d", month.Days, month.LastLogID)
	}
}

func findDay(t *testing.T, chatID int64, date string) (Day, bool) {
	t.Helper()
	days, err := Recent(context.Background(), chatID, date)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range days {
		if d.Date == date {
			return d, true
		}
	}
	return Day{}, false
}

// A reply reads only the texts of the days in view.
func TestRecentTextsHasNoLinks(t *testing.T) {
	chatID := testChat(t)
	addNotes(t, chatID, "2026-12-01", 5, 20, Point{Text: "a walk", About: []int64{7}, Sources: []int64{7}, Messages: []int64{3}})
	days, err := RecentTexts(context.Background(), chatID, "2026-12-01")
	if err != nil || len(days) != 1 || len(days[0].Points) != 1 {
		t.Fatalf("RecentTexts = %v, %v", days, err)
	}
	if p := days[0].Points[0]; p.Text != "a walk" || p.About != nil || p.Sources != nil || p.Messages != nil {
		t.Errorf("point = %+v", p)
	}
}

// A removal of a member or a message takes the day's mood with its point; an admin's delete of a point does not.
func TestRemovalClearsMood(t *testing.T) {
	chatID := testChat(t)
	ctx := context.Background()
	for i, date := range []string{"2026-01-01", "2026-01-02", "2026-01-03"} {
		basis, err := BasisOf(ctx, chatID, date)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok, err := Close(ctx, chatID, date, basis, 0, 20, "heavy", []Point{
			{Text: "a", About: []int64{int64(i + 1)}, Messages: []int64{int64(i + 100)}}, {Text: "b"},
		}); !ok || err != nil {
			t.Fatalf("Close: %v %v", ok, err)
		}
	}
	recent := func() []Day {
		days, err := Recent(ctx, chatID, "2026-01-01")
		if err != nil {
			t.Fatal(err)
		}
		return days
	}
	if _, err := DeleteMember(ctx, chatID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := DeleteMessages(ctx, chatID, 101); err != nil {
		t.Fatal(err)
	}
	if _, err := DeletePoint(ctx, chatID, recent()[2].Points[0].ID); err != nil {
		t.Fatal(err)
	}
	var moods []string
	for _, d := range recent() {
		moods = append(moods, d.Mood)
	}
	if !slices.Equal(moods, []string{"", "", "heavy"}) {
		t.Errorf("moods = %q", moods)
	}
}
