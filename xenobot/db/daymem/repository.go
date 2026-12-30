// Package daymem stores the daily memory of a group (phase 61): days, months and the notes of a running
// day, their points, each point's links to people and messages, and the members who asked not to be
// written about. Every write is one transaction under a per-chat lock. Nothing is cached, exported,
// imported or copied, and no error or log line built here carries a point, a mood or a name.
package daymem

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

const (
	// maxDayPoints is the most points one day keeps when more are added to a day that exists.
	maxDayPoints = 12
	// maxMonthPoints is the most points one folded month keeps.
	maxMonthPoints = 15
	// maxPointRunes and maxMoodRunes are the widths of a point and of a mood line.
	maxPointRunes = 200
	maxMoodRunes  = 160
	// batch bounds the values of one IN list or insert.
	batch       = 500
	dateLayout  = "2006-01-02"
	monthLayout = "2006-01"
)

var (
	// ErrInvalidEntry is returned, before any write, for a date that is not YYYY-MM-DD, a point that is
	// blank or over 200 characters, a mood over 160 or a negative count.
	ErrInvalidEntry = errors.New("daymem: invalid entry")

	errNoDatabase = errors.New("database not initialized")
)

// nonPostgresMu serializes writes on SQLite (unit tests), where pg_advisory_xact_lock is unavailable.
var nonPostgresMu sync.Mutex

// Point is one sentence of a memory with who it is about, who wrote its source messages and those messages.
type Point struct {
	ID       int64
	Text     string
	About    []int64
	Sources  []int64
	Messages []int64
	Own      bool
	Fit      bool
	Offered  bool
}

// Day is one stored memory: the notes of a running day, a day or a month (Date is its first day).
type Day struct {
	ID        int64
	Kind      string
	Date      string
	Mood      string
	Messages  int
	LastLogID int64
	Points    []Point
}

// Basis is what a writer read before it called its provider: the highest last_log_id of the chat (gone
// rows included), the date's notes row, 0 for none, and how many points it holds, so a point deleted while
// the writer works is not written back.
type Basis struct {
	Covered     int64
	NotesID     int64
	NotesPoints int64
}

// Closed returns the dates from on that the writer has nothing left to do for: a deleted date, and a stored
// day with no notes beside it.
func Closed(ctx context.Context, chatID int64, from string) (map[string]bool, error) {
	tx, err := reader(ctx)
	if err != nil {
		return nil, err
	}
	var rows []models.ChatDay
	err = tx.Select("day", "kind").Where("chat_id = ? AND kind <> ? AND day >= ?", chatID, models.ChatDayMonth, from).
		Find(&rows).Error
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the closed days of chat %d", chatID)
	}
	kinds := make(map[string][]string, len(rows))
	for _, row := range rows {
		kinds[row.Day] = append(kinds[row.Day], row.Kind)
	}
	closed := make(map[string]bool, len(kinds))
	for date, have := range kinds {
		if slices.Contains(have, models.ChatDayGone) || !slices.Contains(have, models.ChatDayNotes) {
			closed[date] = true
		}
	}
	return closed, nil
}

// OldNotes returns the dates before before that still hold notes, oldest first.
func OldNotes(ctx context.Context, chatID int64, before string) ([]string, error) {
	tx, err := reader(ctx)
	if err != nil {
		return nil, err
	}
	var dates []string
	err = tx.Model(&models.ChatDay{}).Where("chat_id = ? AND kind = ? AND day < ?", chatID, models.ChatDayNotes, before).
		Order("day").Pluck("day", &dates).Error
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "list the old notes of chat %d", chatID)
	}
	return dates, nil
}

// write runs fn in one transaction holding the locks of the given chats.
func write(ctx context.Context, what string, fn func(tx *gorm.DB) error, chatIDs ...int64) error {
	if db.DB == nil {
		return xenoerrors.Wrap(errNoDatabase, what)
	}
	if db.DB.Name() != "postgres" {
		nonPostgresMu.Lock()
		defer nonPostgresMu.Unlock()
	}
	// Two chats are always locked in the same order, so two moves can never wait on each other.
	slices.Sort(chatIDs)
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if tx.Name() == "postgres" {
			for _, chatID := range chatIDs {
				key := fmt.Sprintf("xenobot:chat_days:%d", chatID)
				if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", key).Error; err != nil {
					return err
				}
			}
		}
		return fn(tx)
	})
	if err != nil {
		return xenoerrors.Wrapf(err, "%s (chat %v)", what, chatIDs)
	}
	return nil
}

// reader returns a session for a read.
func reader(ctx context.Context) (*gorm.DB, error) {
	if db.DB == nil {
		return nil, xenoerrors.Wrap(errNoDatabase, "read daily memory")
	}
	return db.DB.WithContext(ctx), nil
}

func validDate(date string) bool {
	_, err := time.Parse(dateLayout, date)
	return err == nil
}

func validPoints(points []Point) bool {
	for _, p := range points {
		if strings.TrimSpace(p.Text) == "" || utf8.RuneCountInString(p.Text) > maxPointRunes {
			return false
		}
	}
	return true
}

// findRow returns the chat's row of one kind and date, or nil.
func findRow(tx *gorm.DB, chatID int64, kind, date string) (*models.ChatDay, error) {
	var rows []models.ChatDay
	if err := tx.Where("chat_id = ? AND kind = ? AND day = ?", chatID, kind, date).Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

func basisOf(tx *gorm.DB, chatID int64, date string) (Basis, error) {
	var basis Basis
	if err := tx.Model(&models.ChatDay{}).Where("chat_id = ?", chatID).
		Select("COALESCE(MAX(last_log_id), 0)").Scan(&basis.Covered).Error; err != nil {
		return Basis{}, err
	}
	notes, err := findRow(tx, chatID, models.ChatDayNotes, date)
	if err != nil {
		return Basis{}, err
	}
	if notes != nil {
		basis.NotesID = notes.ID
		if err := tx.Model(&models.ChatDayPoint{}).Where("chat_id = ? AND day_id = ?", chatID, notes.ID).
			Count(&basis.NotesPoints).Error; err != nil {
			return Basis{}, err
		}
	}
	return basis, nil
}

// BasisOf returns what a writer of date must still find unchanged when it writes.
func BasisOf(ctx context.Context, chatID int64, date string) (Basis, error) {
	tx, err := reader(ctx)
	if err != nil {
		return Basis{}, err
	}
	basis, err := basisOf(tx, chatID, date)
	if err != nil {
		return Basis{}, xenoerrors.Wrapf(err, "read the memory basis of chat %d", chatID)
	}
	return basis, nil
}

// writable reports whether want is still the stored basis and date was not deleted.
func writable(tx *gorm.DB, chatID int64, date string, want Basis) (bool, error) {
	now, err := basisOf(tx, chatID, date)
	if err != nil || now != want {
		return false, err
	}
	gone, err := findRow(tx, chatID, models.ChatDayGone, date)
	return gone == nil, err
}

func newRow(chatID int64, kind, date string) *models.ChatDay {
	return &models.ChatDay{ChatID: chatID, Kind: kind, Day: date, Days: 1, CreatedAt: time.Now().UTC().Truncate(time.Second)}
}

// insertPoints adds points after the row's last one and returns their IDs. A limit above 0 is the most
// points the row may hold; the points beyond it are left out.
func insertPoints(tx *gorm.DB, chatID, dayID int64, points []Point, limit int) ([]int64, error) {
	var have struct {
		N    int
		Last int
	}
	if err := tx.Model(&models.ChatDayPoint{}).Where("chat_id = ? AND day_id = ?", chatID, dayID).
		Select("COUNT(*) AS n, COALESCE(MAX(pos), 0) AS last").Scan(&have).Error; err != nil {
		return nil, err
	}
	if limit > 0 {
		points = points[:min(len(points), max(limit-have.N, 0))]
	}
	ids := make([]int64, 0, len(points))
	for i, p := range points {
		row := models.ChatDayPoint{
			ChatID: chatID, DayID: dayID, Pos: have.Last + i + 1,
			Text: p.Text, Own: p.Own, Fit: p.Fit, Offered: p.Offered,
		}
		if err := tx.Create(&row).Error; err != nil {
			return nil, err
		}
		links := linksOf(chatID, row.ID, p)
		if len(links) > 0 {
			if err := tx.CreateInBatches(links, batch/4).Error; err != nil {
				return nil, err
			}
		}
		ids = append(ids, row.ID)
	}
	return ids, nil
}

// linksOf builds a point's links, each once.
func linksOf(chatID, pointID int64, p Point) []models.ChatDayLink {
	var links []models.ChatDayLink
	add := func(kind string, refs []int64) {
		sorted := slices.Compact(slices.Sorted(slices.Values(refs)))
		for _, ref := range sorted {
			if ref != 0 {
				links = append(links, models.ChatDayLink{PointID: pointID, ChatID: chatID, Kind: kind, Ref: ref})
			}
		}
	}
	add(models.ChatDayLinkAbout, p.About)
	add(models.ChatDayLinkSource, p.Sources)
	add(models.ChatDayLinkMessage, p.Messages)
	return links
}

// AddNotes adds points to the running day's notes, creating the notes row, and moves its last_log_id up
// to covered. messages is how many messages this run read; the row keeps the sum. It writes nothing and
// returns ok false when want is no longer the stored basis or the date was deleted.
func AddNotes(ctx context.Context, chatID int64, date string, want Basis, covered int64, messages int, points []Point) (ids []int64, ok bool, err error) {
	if !validDate(date) || messages < 0 || !validPoints(points) {
		return nil, false, ErrInvalidEntry
	}
	err = write(ctx, "add day notes", func(tx *gorm.DB) error {
		held, err := writable(tx, chatID, date, want)
		if err != nil || !held {
			return err
		}
		row, err := findRow(tx, chatID, models.ChatDayNotes, date)
		if err != nil {
			return err
		}
		if row == nil {
			row = newRow(chatID, models.ChatDayNotes, date)
		}
		row.LastLogID = max(row.LastLogID, covered)
		row.Messages += messages
		if err := tx.Save(row).Error; err != nil {
			return err
		}
		ids, err = insertPoints(tx, chatID, row.ID, points, 0)
		ok = err == nil
		return err
	}, chatID)
	if err != nil {
		return nil, false, err
	}
	return ids, ok, nil
}

// Close stores the day of date and deletes its notes, points included: the caller passes the final
// points. messages is how many messages this last run read; the day keeps the notes' count plus that.
// When a day row for the date exists already (the group changed its zone), points are added to it up to
// 12. It writes nothing and returns ok false when want is no longer the stored basis or the date was
// deleted.
func Close(ctx context.Context, chatID int64, date string, want Basis, covered int64, messages int, mood string, points []Point) (ids []int64, ok bool, err error) {
	if !validDate(date) || messages < 0 || utf8.RuneCountInString(mood) > maxMoodRunes || !validPoints(points) {
		return nil, false, ErrInvalidEntry
	}
	err = write(ctx, "close a day", func(tx *gorm.DB) error {
		held, err := writable(tx, chatID, date, want)
		if err != nil || !held {
			return err
		}
		row, err := dayRow(tx, chatID, date)
		if err != nil {
			return err
		}
		notes, err := findRow(tx, chatID, models.ChatDayNotes, date)
		if err != nil {
			return err
		}
		if notes != nil {
			row.LastLogID = max(row.LastLogID, notes.LastLogID)
			row.Messages += notes.Messages
			if err := deleteRow(tx, chatID, notes.ID); err != nil {
				return err
			}
		}
		row.LastLogID = max(row.LastLogID, covered)
		row.Messages += messages
		if mood != "" {
			row.Mood = mood
		}
		if err := tx.Save(row).Error; err != nil {
			return err
		}
		ids, err = insertPoints(tx, chatID, row.ID, points, maxDayPoints)
		ok = err == nil
		return err
	}, chatID)
	if err != nil {
		return nil, false, err
	}
	return ids, ok, nil
}

// dayRow returns the date's day row, or a new unsaved one.
func dayRow(tx *gorm.DB, chatID int64, date string) (*models.ChatDay, error) {
	row, err := findRow(tx, chatID, models.ChatDayDay, date)
	if err != nil || row != nil {
		return row, err
	}
	return newRow(chatID, models.ChatDayDay, date), nil
}

// spread picks n of points, evenly over their order with the first and the last among them, so that the
// end of a day is not lost; when only one fits it is the last.
func spread(points []Point, n int) []Point {
	switch {
	case n <= 0:
		return nil
	case len(points) <= n:
		return points
	case n == 1:
		return points[len(points)-1:]
	}
	out := make([]Point, n)
	for i := range out {
		out[i] = points[i*(len(points)-1)/(n-1)]
	}
	return out
}

// KeepNotes makes the date's notes its day, without a mood, for a day the writer could not close. The day
// holds at most 12 points, the notes' ones spread over the day when there are more. Its last_log_id is the
// higher of the notes' and covered. It reports whether there were notes.
func KeepNotes(ctx context.Context, chatID int64, date string, covered int64) (bool, error) {
	if !validDate(date) {
		return false, ErrInvalidEntry
	}
	kept := false
	err := write(ctx, "keep day notes", func(tx *gorm.DB) error {
		notes, err := findRow(tx, chatID, models.ChatDayNotes, date)
		if err != nil || notes == nil {
			return err
		}
		day, err := findRow(tx, chatID, models.ChatDayDay, date)
		if err != nil {
			return err
		}
		points, err := pointsOf(tx, chatID, []int64{notes.ID}, true)
		if err != nil {
			return err
		}
		mine := points[notes.ID]
		kept = true
		if day == nil {
			notes.Kind = models.ChatDayDay
			notes.LastLogID = max(notes.LastLogID, covered)
			if err := tx.Save(notes).Error; err != nil {
				return err
			}
			return trimPoints(tx, chatID, mine, spread(mine, maxDayPoints))
		}
		day.LastLogID = max(day.LastLogID, notes.LastLogID, covered)
		day.Messages += notes.Messages
		if err := tx.Save(day).Error; err != nil {
			return err
		}
		var have int64
		if err := tx.Model(&models.ChatDayPoint{}).Where("chat_id = ? AND day_id = ?", chatID, day.ID).Count(&have).Error; err != nil {
			return err
		}
		if _, err := insertPoints(tx, chatID, day.ID, spread(mine, maxDayPoints-int(have)), maxDayPoints); err != nil {
			return err
		}
		return deleteRow(tx, chatID, notes.ID)
	}, chatID)
	if err != nil {
		return false, err
	}
	return kept, nil
}

// Skip gives up the chat's running notes and the given dates: it drops every notes row and leaves a gone
// row for each date, noted or given, that has no day row, so the writer never writes it. A dropped row's
// last_log_id stays on its date's row, so the covered position never falls back. Calling it again changes
// nothing.
func Skip(ctx context.Context, chatID int64, dates []string) error {
	for _, date := range dates {
		if !validDate(date) {
			return ErrInvalidEntry
		}
	}
	return write(ctx, "skip days", func(tx *gorm.DB) error {
		var notes []models.ChatDay
		if err := tx.Where("chat_id = ? AND kind = ?", chatID, models.ChatDayNotes).Find(&notes).Error; err != nil {
			return err
		}
		covered := make(map[string]int64, len(dates)+len(notes))
		for _, date := range dates {
			covered[date] = 0
		}
		for _, row := range notes {
			covered[row.Day] = row.LastLogID
		}
		if err := dropNotes(tx, chatID); err != nil {
			return err
		}
		for date, lastLogID := range covered {
			day, err := findRow(tx, chatID, models.ChatDayDay, date)
			if err != nil {
				return err
			}
			switch {
			case day == nil:
				err = markGone(tx, chatID, date, lastLogID)
			case lastLogID > day.LastLogID:
				err = tx.Model(day).Update("last_log_id", lastLogID).Error
			}
			if err != nil {
				return err
			}
		}
		return nil
	}, chatID)
}

func dropNotes(tx *gorm.DB, chatID int64) error {
	var ids []int64
	if err := tx.Model(&models.ChatDay{}).Where("chat_id = ? AND kind = ?", chatID, models.ChatDayNotes).Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		if err := deleteRow(tx, chatID, id); err != nil {
			return err
		}
	}
	return nil
}

// pointsOf reads the points of the given rows with their links, by row ID, in their order.
func pointsOf(tx *gorm.DB, chatID int64, dayIDs []int64, linked bool) (map[int64][]Point, error) {
	out := make(map[int64][]Point, len(dayIDs))
	for ids := range slices.Chunk(dayIDs, batch) {
		var rows []models.ChatDayPoint
		if err := tx.Where("chat_id = ? AND day_id IN ?", chatID, ids).Order("day_id, pos, id").Find(&rows).Error; err != nil {
			return nil, err
		}
		pointIDs := make([]int64, len(rows))
		for i, row := range rows {
			pointIDs[i] = row.ID
		}
		links := make(map[int64][]models.ChatDayLink, len(rows))
		if !linked {
			pointIDs = nil
		}
		for some := range slices.Chunk(pointIDs, batch) {
			var found []models.ChatDayLink
			if err := tx.Where("chat_id = ? AND point_id IN ?", chatID, some).Order("ref").Find(&found).Error; err != nil {
				return nil, err
			}
			for _, l := range found {
				links[l.PointID] = append(links[l.PointID], l)
			}
		}
		for _, row := range rows {
			p := Point{ID: row.ID, Text: row.Text, Own: row.Own, Fit: row.Fit, Offered: row.Offered}
			for _, l := range links[row.ID] {
				switch l.Kind {
				case models.ChatDayLinkAbout:
					p.About = append(p.About, l.Ref)
				case models.ChatDayLinkSource:
					p.Sources = append(p.Sources, l.Ref)
				case models.ChatDayLinkMessage:
					p.Messages = append(p.Messages, l.Ref)
				}
			}
			out[row.DayID] = append(out[row.DayID], p)
		}
	}
	return out, nil
}

func dayOf(row models.ChatDay) Day {
	return Day{ID: row.ID, Kind: row.Kind, Date: row.Day, Mood: row.Mood, Messages: row.Messages, LastLogID: row.LastLogID}
}

// withPoints turns rows into Days with their points.
func withPoints(tx *gorm.DB, chatID int64, rows []models.ChatDay) ([]Day, error) {
	return daysWith(tx, chatID, rows, true)
}

func daysWith(tx *gorm.DB, chatID int64, rows []models.ChatDay, linked bool) ([]Day, error) {
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	points, err := pointsOf(tx, chatID, ids, linked)
	if err != nil {
		return nil, err
	}
	days := make([]Day, len(rows))
	for i, row := range rows {
		days[i] = dayOf(row)
		days[i].Points = points[row.ID]
	}
	return days, nil
}

// Recent returns the notes and days dated from or later, oldest first, with their points.
func Recent(ctx context.Context, chatID int64, from string) ([]Day, error) {
	return recent(ctx, chatID, from, true)
}

// RecentTexts is Recent without the points' links, for a reply.
func RecentTexts(ctx context.Context, chatID int64, from string) ([]Day, error) {
	return recent(ctx, chatID, from, false)
}

func recent(ctx context.Context, chatID int64, from string, linked bool) ([]Day, error) {
	tx, err := reader(ctx)
	if err != nil {
		return nil, err
	}
	var rows []models.ChatDay
	err = tx.Where("chat_id = ? AND kind IN ? AND day >= ?", chatID, []string{models.ChatDayNotes, models.ChatDayDay}, from).
		Order("day, id").Find(&rows).Error
	var days []Day
	if err == nil {
		days, err = daysWith(tx, chatID, rows, linked)
	}
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the recent days of chat %d", chatID)
	}
	return days, nil
}

// past scopes a query to the chat's closed days and months, newest first.
func past(tx *gorm.DB, chatID int64) *gorm.DB {
	return tx.Where("chat_id = ? AND kind IN ?", chatID, []string{models.ChatDayDay, models.ChatDayMonth}).
		Order("day DESC, id DESC")
}

// Older returns the days and months dated before before, newest first, with their points, and stops once
// maxPoints points were read. A day is never returned with only some of its points.
func Older(ctx context.Context, chatID int64, before string, maxPoints int) ([]Day, error) {
	return older(ctx, chatID, before, maxPoints, true)
}

// OlderTexts is Older without the points' links: a reply reads only their text, and up to 2,000 of them.
func OlderTexts(ctx context.Context, chatID int64, before string, maxPoints int) ([]Day, error) {
	return older(ctx, chatID, before, maxPoints, false)
}

// NamedTexts is OlderTexts for the days and months that hold a date from from to to, however many newer
// points there are: a reply finds a day by the date a question names.
func NamedTexts(ctx context.Context, chatID int64, from, to, before string, maxPoints int) ([]Day, error) {
	if !validDate(from) || !validDate(to) {
		return nil, ErrInvalidEntry
	}
	// A month is stored under its first day.
	month := from[:len("2006-01-")] + "01"
	return older(ctx, chatID, before, maxPoints, false, func(tx *gorm.DB) *gorm.DB {
		return tx.Where("day <= ? AND (day >= ? OR (kind = ? AND day >= ?))", to, from, models.ChatDayMonth, month)
	})
}

func older(ctx context.Context, chatID int64, before string, maxPoints int, linked bool,
	scope ...func(*gorm.DB) *gorm.DB,
) ([]Day, error) {
	tx, err := reader(ctx)
	if err != nil {
		return nil, err
	}
	if maxPoints <= 0 {
		return nil, nil
	}
	var rows []models.ChatDay
	if err := past(tx, chatID).Where("day < ?", before).Scopes(scope...).Find(&rows).Error; err != nil {
		return nil, xenoerrors.Wrapf(err, "read the older days of chat %d", chatID)
	}
	var counted []struct {
		DayID int64
		N     int
	}
	if err := tx.Model(&models.ChatDayPoint{}).Where("chat_id = ?", chatID).
		Select("day_id, COUNT(*) AS n").Group("day_id").Scan(&counted).Error; err != nil {
		return nil, xenoerrors.Wrapf(err, "count the points of chat %d", chatID)
	}
	perDay := make(map[int64]int, len(counted))
	for _, c := range counted {
		perDay[c.DayID] = c.N
	}
	total := 0
	for i, row := range rows {
		total += perDay[row.ID]
		if total >= maxPoints {
			rows = rows[:i+1]
			break
		}
	}
	days, err := daysWith(tx, chatID, rows, linked)
	if err != nil {
		return nil, xenoerrors.Wrapf(err, "read the older days of chat %d", chatID)
	}
	return days, nil
}

// List returns a page of the chat's days and months, newest first, without points.
func List(ctx context.Context, chatID int64, offset, limit int) ([]Day, error) {
	tx, err := reader(ctx)
	if err != nil {
		return nil, err
	}
	if offset < 0 || limit <= 0 {
		return nil, ErrInvalidEntry
	}
	var rows []models.ChatDay
	if err := past(tx, chatID).Offset(offset).Limit(limit).Find(&rows).Error; err != nil {
		return nil, xenoerrors.Wrapf(err, "list the days of chat %d", chatID)
	}
	days := make([]Day, len(rows))
	for i, row := range rows {
		days[i] = dayOf(row)
	}
	return days, nil
}

// Get returns one row of the chat with its points; a deleted day is not found.
func Get(ctx context.Context, chatID, id int64) (Day, bool, error) {
	tx, err := reader(ctx)
	if err != nil {
		return Day{}, false, err
	}
	var rows []models.ChatDay
	err = tx.Where("chat_id = ? AND id = ? AND kind <> ?", chatID, id, models.ChatDayGone).Limit(1).Find(&rows).Error
	var days []Day
	if err == nil {
		days, err = withPoints(tx, chatID, rows)
	}
	if err != nil {
		return Day{}, false, xenoerrors.Wrapf(err, "read a day of chat %d", chatID)
	}
	if len(days) == 0 {
		return Day{}, false, nil
	}
	return days[0], true, nil
}

// Count returns how many days the chat's days and months stand for and the date of the oldest ("" for none).
func Count(ctx context.Context, chatID int64) (days int, first string, err error) {
	tx, err := reader(ctx)
	if err != nil {
		return 0, "", err
	}
	var sum struct {
		Total int
		First string
	}
	err = tx.Model(&models.ChatDay{}).
		Where("chat_id = ? AND kind IN ?", chatID, []string{models.ChatDayDay, models.ChatDayMonth}).
		Select("COALESCE(SUM(days), 0) AS total, COALESCE(MIN(day), '') AS first").Scan(&sum).Error
	if err != nil {
		return 0, "", xenoerrors.Wrapf(err, "count the days of chat %d", chatID)
	}
	return sum.Total, sum.First, nil
}

// monthRows reads what a fold of the month starting on first replaces: its days, and the month itself when
// one is stored already (days of it kept late, from old notes).
func monthRows(tx *gorm.DB, chatID int64, first time.Time) ([]models.ChatDay, error) {
	var rows []models.ChatDay
	err := tx.Where("chat_id = ? AND kind IN ? AND day BETWEEN ? AND ?", chatID,
		[]string{models.ChatDayDay, models.ChatDayMonth}, first.Format(dateLayout), first.AddDate(0, 1, -1).Format(dateLayout)).
		Order("day, id").Find(&rows).Error
	return rows, err
}

// MonthDue returns the oldest calendar month (YYYY-MM) that holds a stored day and ended before the date
// before, with what StoreMonth would replace, points included; "" when no month is due. Days before the date
// from are not looked at, "" for no such bound. Gone rows are not days.
func MonthDue(ctx context.Context, chatID int64, from, before string) (month string, days []Day, err error) {
	if !validDate(before) {
		return "", nil, ErrInvalidEntry
	}
	tx, err := reader(ctx)
	if err != nil {
		return "", nil, err
	}
	var oldest []string
	if err := tx.Model(&models.ChatDay{}).Where("chat_id = ? AND kind = ? AND day >= ? AND day < ?", chatID, models.ChatDayDay, from, before).
		Order("day").Limit(1).Pluck("day", &oldest).Error; err != nil {
		return "", nil, xenoerrors.Wrapf(err, "find the month due of chat %d", chatID)
	}
	if len(oldest) == 0 {
		return "", nil, nil
	}
	of, err := time.Parse(dateLayout, oldest[0])
	if err != nil {
		return "", nil, xenoerrors.Wrapf(err, "read a day of chat %d", chatID)
	}
	first := of.AddDate(0, 0, 1-of.Day())
	// A later month ends later still, so there is nothing else to look at.
	if first.AddDate(0, 1, -1).Format(dateLayout) >= before {
		return "", nil, nil
	}
	rows, err := monthRows(tx, chatID, first)
	if err == nil {
		days, err = withPoints(tx, chatID, rows)
	}
	if err != nil {
		return "", nil, xenoerrors.Wrapf(err, "read the month due of chat %d", chatID)
	}
	return first.Format(monthLayout), days, nil
}

// StoreMonth replaces the month's days with one row of the month, in one transaction: its points, the
// number of days it stands for and the highest last_log_id of what it replaces, the month's gone rows
// included, which go too. dayIDs and pointIDs are what the caller read through MonthDue. It writes nothing
// and returns false when the month no longer holds exactly those rows and points: something was removed or
// added since, or another writer was first.
func StoreMonth(ctx context.Context, chatID int64, month string, dayIDs, pointIDs []int64, points []Point) (bool, error) {
	first, err := time.Parse(monthLayout, month)
	if err != nil || len(points) > maxMonthPoints || !validPoints(points) {
		return false, ErrInvalidEntry
	}
	stored := false
	err = write(ctx, "fold a month", func(tx *gorm.DB) error {
		rows, err := monthRows(tx, chatID, first)
		if err != nil || len(rows) == 0 {
			return err
		}
		ids := make([]int64, len(rows))
		for i, row := range rows {
			ids[i] = row.ID
		}
		var have []int64
		for some := range slices.Chunk(ids, batch) {
			var found []int64
			if err := tx.Model(&models.ChatDayPoint{}).Where("chat_id = ? AND day_id IN ?", chatID, some).
				Pluck("id", &found).Error; err != nil {
				return err
			}
			have = append(have, found...)
		}
		if !sameIDs(ids, dayIDs) || !sameIDs(have, pointIDs) {
			return nil
		}
		folded := newRow(chatID, models.ChatDayMonth, first.Format(dateLayout))
		folded.Days = 0
		var gone []models.ChatDay
		if err := tx.Where("chat_id = ? AND kind = ? AND day BETWEEN ? AND ?", chatID, models.ChatDayGone,
			folded.Day, first.AddDate(0, 1, -1).Format(dateLayout)).Find(&gone).Error; err != nil {
			return err
		}
		for _, row := range append(rows, gone...) {
			folded.Days += row.Days
			folded.Messages += row.Messages
			folded.LastLogID = max(folded.LastLogID, row.LastLogID)
			if err := deleteRow(tx, chatID, row.ID); err != nil {
				return err
			}
		}
		if err := tx.Create(folded).Error; err != nil {
			return err
		}
		_, err = insertPoints(tx, chatID, folded.ID, points, maxMonthPoints)
		stored = err == nil
		return err
	}, chatID)
	if err != nil {
		return false, err
	}
	return stored, nil
}

// sameIDs reports whether a and b hold the same IDs in any order.
func sameIDs(a, b []int64) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// shown scopes a query to what the Days page lists: the closed days and months and the notes of a day that
// is still to be closed.
func shown(tx *gorm.DB, chatID int64) *gorm.DB {
	return tx.Model(&models.ChatDay{}).Where("chat_id = ? AND kind IN ?", chatID,
		[]string{models.ChatDayNotes, models.ChatDayDay, models.ChatDayMonth})
}

// Shown returns a page of the chat's notes, days and months, newest first, without points, and how many
// there are in all.
func Shown(ctx context.Context, chatID int64, offset, limit int) (page []Day, total int, err error) {
	tx, err := reader(ctx)
	if err != nil {
		return nil, 0, err
	}
	if offset < 0 || limit <= 0 {
		return nil, 0, ErrInvalidEntry
	}
	var n int64
	var rows []models.ChatDay
	err = shown(tx, chatID).Count(&n).Error
	if err == nil {
		err = shown(tx, chatID).Order("day DESC, id DESC").Offset(offset).Limit(limit).Find(&rows).Error
	}
	if err != nil {
		return nil, 0, xenoerrors.Wrapf(err, "list the daily memory of chat %d", chatID)
	}
	page = make([]Day, len(rows))
	for i, row := range rows {
		page[i] = dayOf(row)
	}
	return page, int(n), nil
}

// PointDay returns the row that holds one point of the chat.
func PointDay(ctx context.Context, chatID, id int64) (dayID int64, found bool, err error) {
	tx, err := reader(ctx)
	if err != nil {
		return 0, false, err
	}
	var rows []models.ChatDayPoint
	if err := tx.Select("day_id").Where("chat_id = ? AND id = ?", chatID, id).Limit(1).Find(&rows).Error; err != nil {
		return 0, false, xenoerrors.Wrapf(err, "find a point of chat %d", chatID)
	}
	if len(rows) == 0 {
		return 0, false, nil
	}
	return rows[0].DayID, true, nil
}
