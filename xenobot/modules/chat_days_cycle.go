package modules

import (
	"context"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// Which day of a chat is written when. Days are written oldest first: the covered position is one number per
// chat, so writing a later day first would hide the last lines of an earlier one.

const (
	// chatDaysBack is how many past days are still written.
	chatDaysBack = 7
	// chatDaysRunLines and chatDaysRunRunes bound the lines one call reads, chatDaysMaxRuns the calls of
	// notes one job makes for a day.
	chatDaysRunLines = 300
	chatDaysRunRunes = 60000
	chatDaysMaxRuns  = 8
	// chatDaysQuiet is the fewest messages of a day that are worth a call (P61-03).
	chatDaysQuiet = 10
	// A close that reached the provider and brought nothing usable is tried again after chatDaysRetryWait,
	// chatDaysMaxTries times; a provider that keeps failing is then asked once an hour.
	chatDaysMaxTries  = 6
	chatDaysRetryWait = 10 * time.Minute
	chatDaysSlowWait  = time.Hour
	// chatDaysDoneTTL outlives the chatDaysBack days a closed date is asked about.
	chatDaysDoneTTL   = 8 * 24 * time.Hour
	chatDaysSkipEvery = time.Hour
	chatDaysPage      = 500
)

// chatDaysCursor is where the cycle goes on; showsUpRitualMu guards it, as for the other walks.
var chatDaysCursor int64 = presence.RitualCursorStart

// dayJob is one claimed run of a chat: its zone and the message log as it was when the job began.
type dayJob struct {
	ctx, root context.Context
	client    *redis.Client
	chatID    int64
	loc       *time.Location
	today     string
	ring      []chatLogEntry
}

func chatDaysProcessTask(task dayTask) {
	root := chatContext()
	ctx, cancel := context.WithTimeout(root, chatDaysJobTimeout)
	defer cancel()
	client := chatRedisClient()
	if client == nil {
		return
	}
	release, ok := chatDaysClaim(ctx, client, task.chatID)
	if !ok {
		return
	}
	defer release()
	if _, _, ok := chatDaysPermit(ctx, task.chatID); !ok {
		return
	}
	ring, err := chatLogSince(ctx, client, task.chatID, 0)
	if err != nil {
		showsUpCount(&chatDaysShedCount, "days", "shed")
		log.WithField("chat_id", task.chatID).Debugf("[Chat] the message log could not be read for a day: %s", chatRedisErrClass(err))
		return
	}
	loc := chatClock(ctx, task.chatID)
	j := &dayJob{
		ctx: ctx, root: root, client: client, chatID: task.chatID, loc: loc,
		today: dayDateOf(chatDaysNow(), loc), ring: ring,
	}
	switch task.kind {
	case chatDaysNotes:
		// Only the days that still have lines to read: the others wait for their hour after 04:00.
		if j.closeThrough(dayShift(j.today, -1), true) {
			j.notes(1)
		}
	case chatDaysClose:
		j.closeThrough(min(task.date, dayShift(j.today, -1)), false)
	case chatDaysCatchup:
		if j.closeThrough(dayShift(j.today, -1), false) {
			j.notes(chatDaysQuiet)
		}
	}
}

// closeThrough closes the open days up to last, oldest first. It reports false when one has to wait, so
// nothing later may be written yet. withLines leaves out the days with no line above the covered position.
func (j *dayJob) closeThrough(last string, withLines bool) bool {
	from := dayShift(j.today, -chatDaysBack)
	closed, err := daymem.Closed(j.ctx, j.chatID, from)
	if err != nil {
		showsUpCount(&chatDaysShedCount, "days", "shed")
		return false
	}
	for date := from; date <= last; date = dayShift(date, 1) {
		if closed[date] {
			j.markDone(date)
			continue
		}
		if !j.closeDate(date, withLines) {
			return false
		}
	}
	return true
}

// pending are the date's logged messages above the covered position.
func (j *dayJob) pending(date string, covered int64) []chatLogEntry {
	var out []chatLogEntry
	for _, e := range j.ring {
		if e.MessageID > covered && e.At > 0 && dayDateOf(time.Unix(e.At, 0), j.loc) == date {
			out = append(out, e)
		}
	}
	return out
}

// covers reports whether the log holds the whole of date: its oldest dated line is not later than the day's
// start.
func (j *dayJob) covers(date string) bool {
	i := slices.IndexFunc(j.ring, func(e chatLogEntry) bool { return e.At > 0 })
	return i >= 0 && j.ring[i].At <= dayStart(date, j.loc).Unix()
}

// dayChunk splits off the lines one call reads.
func dayChunk(lines []chatLogEntry) (chunk, rest []chatLogEntry) {
	runes := 0
	for i, e := range lines {
		runes += utf8.RuneCountInString(e.shownText())
		if i == chatDaysRunLines || (i > 0 && runes > chatDaysRunRunes) {
			return lines[:i], lines[i:]
		}
	}
	return lines, nil
}

// closeDate writes the memory of one past day. It reports whether the day is settled: written now or
// before, or missing for good. False means later days have to wait.
func (j *dayJob) closeDate(date string, withLines bool) bool {
	basis, err := daymem.BasisOf(j.ctx, j.chatID, date)
	if err != nil {
		return false
	}
	lines := j.pending(date, basis.Covered)
	if withLines && len(lines) == 0 {
		return true
	}
	if basis.NotesID == 0 && !j.covers(date) {
		j.markDone(date)
		return true
	}
	if j.waiting(date) {
		return false
	}
	notes, noted, err := j.notesOf(date)
	if err != nil {
		return false
	}
	quiet := noted+len(lines) < chatDaysQuiet && len(notes) == 0
	// Notes first, until one call can read the rest beside them.
	for runs := 0; ; runs++ {
		chunk, rest := dayChunk(lines)
		if len(rest) == 0 || quiet {
			break
		}
		if runs == chatDaysMaxRuns {
			return false
		}
		if out := j.write(dayInput{date: date, basis: basis, lines: chunk}); out != dayWritten {
			return j.closeFailed(date, out)
		}
		if basis, err = daymem.BasisOf(j.ctx, j.chatID, date); err != nil {
			return false
		}
		lines = j.pending(date, basis.Covered)
	}
	out := j.write(dayInput{date: date, basis: basis, lines: lines, last: true, closing: true, quiet: quiet})
	if out != dayWritten {
		return j.closeFailed(date, out)
	}
	j.markDone(date)
	showsUpCount(&chatDaysClosedCount, "days", "closed")
	return true
}

// notes writes what is new about today; it starts only with at least least lines to read.
func (j *dayJob) notes(least int) {
	closed, err := daymem.Closed(j.ctx, j.chatID, j.today)
	if err != nil || closed[j.today] {
		return
	}
	for runs := range chatDaysMaxRuns {
		basis, err := daymem.BasisOf(j.ctx, j.chatID, j.today)
		if err != nil {
			return
		}
		lines := j.pending(j.today, basis.Covered)
		if len(lines) == 0 || (runs == 0 && len(lines) < least) {
			return
		}
		chunk, rest := dayChunk(lines)
		if j.write(dayInput{date: j.today, basis: basis, lines: chunk, last: len(rest) == 0}) != dayWritten {
			return
		}
		showsUpCount(&chatDaysNotesCount, "days", "notes")
		if len(rest) == 0 {
			return
		}
	}
}

// notesOf reads the date's notes: their points and how many messages they were written from.
func (j *dayJob) notesOf(date string) ([]daymem.Point, int, error) {
	days, err := daymem.Recent(j.ctx, j.chatID, date)
	if err != nil {
		return nil, 0, err
	}
	for _, d := range days {
		if d.Date == date && d.Kind == "notes" {
			return d.Points, d.Messages, nil
		}
	}
	return nil, 0, nil
}

func (j *dayJob) markDone(date string) {
	j.set(chatDaysKey(j.chatID, "done:"+date), chatDaysDoneTTL)
}

func (j *dayJob) set(key string, ttl time.Duration) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(j.ctx), chatRedisTimeout)
	defer cancel()
	if err := j.client.Set(ctx, key, "1", ttl).Err(); err != nil {
		log.WithField("chat_id", j.chatID).Debugf("[Chat] a day key could not be written: %s", chatRedisErrClass(err))
	}
}

// waiting reports whether the date's close failed lately; an unreadable answer waits too.
func (j *dayJob) waiting(date string) bool {
	ctx, cancel := context.WithTimeout(j.ctx, chatRedisTimeout)
	defer cancel()
	n, err := j.client.Exists(ctx, chatDaysKey(j.chatID, "wait:"+date)).Result()
	return err != nil || n > 0
}

// closeFailed counts a try that reached the provider and settles the date after the last one: its notes
// become the day, or an unreadable answer leaves a day with no points. It reports whether it is settled.
func (j *dayJob) closeFailed(date string, out dayOutcome) bool {
	if out != dayFailed && out != dayUnreadable {
		return false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(j.ctx), chatDaysReadTimeout)
	defer cancel()
	key := chatDaysKey(j.chatID, "try:"+date)
	pipe := j.client.TxPipeline()
	tries := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, chatDaysDoneTTL)
	wait := chatDaysKey(j.chatID, "wait:"+date)
	if _, err := pipe.Exec(ctx); err != nil || tries.Val() < chatDaysMaxTries {
		j.set(wait, chatDaysRetryWait)
		return false
	}
	basis, err := daymem.BasisOf(ctx, j.chatID, date)
	if _, on := chatDaysStillOn(ctx, j.chatID); err != nil || !on {
		return false
	}
	lines := j.pending(date, basis.Covered)
	covered := basis.Covered
	if len(lines) > 0 {
		covered = lines[len(lines)-1].MessageID
	}
	settled := false
	switch {
	case basis.NotesID != 0:
		settled, err = daymem.KeepNotes(ctx, j.chatID, date, covered)
	case out == dayUnreadable:
		_, settled, err = daymem.Close(ctx, j.chatID, date, basis, covered, len(lines), "", nil)
	default:
		j.set(wait, chatDaysSlowWait)
		return false
	}
	if err != nil || !settled {
		log.WithFields(log.Fields{"chat_id": j.chatID, "tries": strconv.FormatInt(tries.Val(), 10)}).
			Warn("[Chat] a day that could not be written could not be settled either")
		j.set(wait, chatDaysRetryWait)
		return false
	}
	j.markDone(date)
	return true
}

// runDaysCycle is the timed half, one walk a tick over the chats with Daily memory on.
func runDaysCycle(ctx context.Context) {
	client := chatRedisClient()
	if ctx.Err() != nil || chatDraining.Load() || client == nil {
		return
	}
	for _, chatID := range showsUpNextPage(ctx, &chatDaysCursor, chatDaysPage, chatconv.ListDays,
		func(id int64) int64 { return id }, "[Chat] the chats with daily memory could not be listed") {
		if ctx.Err() != nil {
			return
		}
		chatDaysCycleChat(ctx, client, chatID)
	}
}

// chatDaysCycleChat offers the close of a chat's past days from 04:00 plus its offset, and marks the days of a
// chat whose messages self-destruct as never to be written. A chat with everything closed costs one read.
func chatDaysCycleChat(ctx context.Context, client *redis.Client, chatID int64) {
	ctx, cancel := context.WithTimeout(ctx, chatDaysReadTimeout)
	defer cancel()
	loc := chatClock(ctx, chatID)
	offset := time.Duration(showsUpRitualOffset(chatID)) * time.Minute
	// The day is over for the writer only once the offset has passed.
	today := dayDateOf(chatDaysNow().Add(-offset), loc)
	keys := make([]string, 0, chatDaysBack)
	for i := chatDaysBack; i > 0; i-- {
		keys = append(keys, chatDaysKey(chatID, "done:"+dayShift(today, -i)))
	}
	done, err := client.MGet(ctx, keys...).Result()
	if err != nil {
		return
	}
	open := slices.Index(done, nil)
	destructs, err := chatDaysSelfDestruct(ctx, chatID)
	if err != nil {
		return
	}
	if destructs {
		chatDaysSkip(ctx, client, chatID, dayDateOf(chatDaysNow(), loc))
		return
	}
	if open < 0 {
		return
	}
	if n, err := client.Exists(ctx, chatDaysKey(chatID, "wait:"+dayShift(today, open-chatDaysBack))).Result(); err != nil || n > 0 {
		return
	}
	if _, _, ok := chatDaysPermit(ctx, chatID); ok {
		chatDaysOffer(dayTask{chatID: chatID, date: dayShift(today, -1), kind: chatDaysClose})
	}
}

// chatDaysSkip gives up the running day and the days still to be written, at most once an hour.
func chatDaysSkip(ctx context.Context, client *redis.Client, chatID int64, today string) {
	if conv, err := chatDaysConvFresh(ctx, chatID); err != nil || !chatDaysSwitched(chatID, conv) {
		return
	}
	key := chatDaysKey(chatID, "skip")
	if first, err := client.SetNX(ctx, key, "1", chatDaysSkipEvery).Result(); err != nil || !first {
		return
	}
	dates := make([]string, 0, chatDaysBack+1)
	for i := chatDaysBack; i >= 0; i-- {
		dates = append(dates, dayShift(today, -i))
	}
	if err := daymem.Skip(ctx, chatID, dates); err != nil {
		log.WithField("chat_id", chatID).Warn("[Chat] the days of a self-destructing chat could not be skipped")
		if err := client.Del(ctx, key).Err(); err != nil {
			log.WithField("chat_id", chatID).Debugf("[Chat] a day key could not be deleted: %s", chatRedisErrClass(err))
		}
	}
}
