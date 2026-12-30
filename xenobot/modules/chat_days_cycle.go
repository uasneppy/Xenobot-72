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
	// chatDaysSmallRunes is the bound for Featherless, whose models have a 32K context.
	chatDaysSmallRunes = 24000
	chatDaysMaxRuns    = 8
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
	// runes is the most text of lines one call of the writer may hold.
	runes int
	// What became of the last call, as ask notes it.
	sent, unusable bool
	// class is the error class of the last failed call, for the log.
	class string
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
	chatDaysRetryLeft(ctx, client, task.chatID)
	provider, _, ok, _ := chatDaysPermit(ctx, task.chatID)
	if !ok {
		return
	}
	ring, err := chatLogSince(ctx, client, task.chatID, 0)
	if err != nil {
		showsUpCount(&chatDaysShedCount, "days", "shed")
		log.WithField("chat_id", task.chatID).Debugf("[Chat] the message log could not be read for a day: %s", chatRedisErrClass(err))
		return
	}
	loc, err := chatDaysClock(ctx, task.chatID)
	if err != nil {
		showsUpCount(&chatDaysShedCount, "days", "shed")
		return
	}
	j := &dayJob{
		ctx: ctx, root: root, client: client, chatID: task.chatID, loc: loc,
		today: dayDateOf(chatDaysNow(), loc), ring: ring, runes: chatDaysRunRunes,
	}
	if provider == chatconv.ProviderFeatherless {
		j.runes = chatDaysSmallRunes
	}
	switch task.kind {
	case chatDaysNotes:
		// Only the days that still have lines to read: the others wait for their hour after 04:00.
		if j.closeThrough(dayShift(j.today, -1), true) {
			j.notes()
		}
	case chatDaysClose:
		j.closeThrough(min(task.date, dayShift(j.today, -1)), false)
	case chatDaysCatchup:
		if j.closeThrough(dayShift(j.today, -1), false) {
			j.notes()
		}
	case chatDaysMonth:
		j.month(task.date)
	}
}

// closeThrough closes the open days up to last, oldest first. It reports false when one has to wait, so
// nothing later may be written yet. withLines leaves out the days with neither notes nor a line above the
// covered position.
func (j *dayJob) closeThrough(last string, withLines bool) bool {
	from := dayShift(j.today, -chatDaysBack)
	j.keepOldNotes(from)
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

// keepOldNotes makes the notes dated before from their days: those dates are never closed.
func (j *dayJob) keepOldNotes(from string) {
	dates, err := daymem.OldNotes(j.ctx, j.chatID, from)
	for _, date := range dates {
		if err == nil {
			_, err = daymem.KeepNotes(j.ctx, j.chatID, date, 0)
		}
	}
	if err != nil {
		log.WithField("chat_id", j.chatID).Warn("[Chat] old notes could not be kept as their days")
	}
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

// dayChunk splits off the lines one call reads, maxRunes of their text at most.
func dayChunk(lines []chatLogEntry, maxRunes int) (chunk, rest []chatLogEntry) {
	runes := 0
	for i, e := range lines {
		runes += utf8.RuneCountInString(e.shownText())
		if i == chatDaysRunLines || (i > 0 && runes > maxRunes) {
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
		return j.closeFailed(date, dayStopped)
	}
	lines := j.pending(date, basis.Covered)
	if withLines && len(lines) == 0 && basis.NotesID == 0 {
		return true
	}
	// A log that was never trimmed started this day late, when it was switched on: what it holds is true, only
	// not the whole day. A trimmed one has lost the start.
	if basis.NotesID == 0 && !j.covers(date) && (len(j.ring) >= chatLogMax || len(lines) < chatDaysQuiet) {
		j.markDone(date)
		return true
	}
	if j.waiting(date) {
		return false
	}
	_, noted, err := j.notesOf(date)
	if err != nil {
		return j.closeFailed(date, dayStopped)
	}
	quiet := noted+len(lines) < chatDaysQuiet
	// Notes first, until one call can read the rest beside them.
	for runs := 0; ; runs++ {
		chunk, rest := dayChunk(lines, j.runes)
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
			return j.closeFailed(date, dayStopped)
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

// notes writes what is new about today. A day's first notes start only with enough lines to be worth a call.
func (j *dayJob) notes() {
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
		if len(lines) == 0 || (runs == 0 && basis.NotesID == 0 && len(lines) < chatDaysQuiet) {
			return
		}
		chunk, rest := dayChunk(lines, j.runes)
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

// closeFailed follows a close that wrote nothing. A stop waits ten minutes and counts nothing; a try that
// reached the provider is counted and, after the last one, settles the date: its notes become the day, or an
// answer that can never work (unreadable, empty, refused, a definite 4xx) leaves a day with no points once
// that many tries were such answers, so that outages before one of them count for nothing. The
// operator is told at that try. It reports whether the date is settled.
func (j *dayJob) closeFailed(date string, out dayOutcome) bool {
	// Nothing waits after a shutdown, or after a switch or a pause held the write.
	if out == dayStopped && j.root.Err() == nil {
		j.set(chatDaysKey(j.chatID, "wait:"+date), chatDaysRetryWait)
	}
	if out != dayFailed && out != dayUnreadable {
		return false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(j.ctx), chatDaysReadTimeout)
	defer cancel()
	key := chatDaysKey(j.chatID, "try:"+date)
	pipe := j.client.TxPipeline()
	tries := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, chatDaysDoneTTL)
	unusable := out == dayUnreadable || j.unusable
	var bad *redis.IntCmd
	if unusable {
		badKey := chatDaysKey(j.chatID, "bad:"+date)
		bad = pipe.Incr(ctx, badKey)
		pipe.Expire(ctx, badKey, chatDaysDoneTTL)
	}
	wait := chatDaysKey(j.chatID, "wait:"+date)
	if _, err := pipe.Exec(ctx); err != nil || tries.Val() < chatDaysMaxTries {
		j.set(wait, chatDaysRetryWait)
		return false
	}
	if tries.Val() == chatDaysMaxTries {
		log.WithFields(log.Fields{"chat_id": j.chatID, "error": j.class}).
			Warn("[Chat] writing a day of this chat keeps failing")
	}
	basis, err := daymem.BasisOf(ctx, j.chatID, date)
	if _, _, ok, _ := chatDaysAllowed(ctx, j.chatID); err != nil || !ok {
		j.set(wait, chatDaysRetryWait)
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
	case unusable && bad.Val() >= chatDaysMaxTries:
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

// chatDaysCycleChat offers the close of a chat's past days from 04:00 plus its offset, then once a day the
// fold of an old month, and marks the days of a chat whose messages self-destruct as never to be written. A
// chat with everything done costs one MGET beside the cached zone and deletion rules.
func chatDaysCycleChat(ctx context.Context, client *redis.Client, chatID int64) {
	ctx, cancel := context.WithTimeout(ctx, chatDaysReadTimeout)
	defer cancel()
	loc, err := chatDaysClock(ctx, chatID)
	if err != nil {
		return
	}
	offset := time.Duration(showsUpRitualOffset(chatID)) * time.Minute
	// The day is over for the writer only once the offset has passed.
	today := dayDateOf(chatDaysNow().Add(-offset), loc)
	keys := make([]string, 0, chatDaysBack+1)
	for i := chatDaysBack; i > 0; i-- {
		keys = append(keys, chatDaysKey(chatID, "done:"+dayShift(today, -i)))
	}
	keys = append(keys, chatDaysKey(chatID, "month:"+today))
	done, err := client.MGet(ctx, keys...).Result()
	if err != nil {
		return
	}
	open := slices.Index(done[:chatDaysBack], nil)
	destructs, err := chatDaysSelfDestruct(ctx, chatID)
	if err != nil {
		return
	}
	if destructs {
		chatDaysSkip(ctx, client, chatID, dayDateOf(chatDaysNow(), loc))
		return
	}
	if open < 0 {
		// The month's key first: the permit reads the database.
		if done[chatDaysBack] != nil {
			return
		}
		if _, _, ok, _ := chatDaysPermit(ctx, chatID); ok {
			chatDaysOffer(dayTask{chatID: chatID, date: today, kind: chatDaysMonth})
		}
		return
	}
	if n, err := client.Exists(ctx, chatDaysKey(chatID, "wait:"+dayShift(today, open-chatDaysBack))).Result(); err != nil || n > 0 {
		return
	}
	if _, _, ok, _ := chatDaysPermit(ctx, chatID); ok {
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
