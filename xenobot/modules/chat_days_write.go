package modules

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatreply"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/featherless"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/gemini"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/wordrank"
)

// One call of the writer: what it is shown, what of its answer is kept and what is stored. Everything that
// came from members goes into the user text only, and no log line holds a name, a text or a point.

// dayInput is what one call reads: the date, what must still be stored when it writes, the lines, whether
// they are the date's last ones, whether the call closes the day and whether the day was quiet.
type dayInput struct {
	date          string
	basis         daymem.Basis
	lines         []chatLogEntry
	last, closing bool
	quiet         bool
}

// dayOutcome is what became of a call: written; held back by a switch or a pause; stopped by a budget, a read
// or write that failed, a stale basis or a shutdown; or one that reached the provider and failed or brought
// nothing readable.
type dayOutcome int

const (
	dayWritten dayOutcome = iota
	dayHeld
	dayStopped
	dayFailed
	dayUnreadable
)

// dayLine is one numbered line of a request with what a point made from it carries.
type dayLine struct {
	item chatprompt.DayItem
	// about is whom an earlier note's point is about, kept even when the writer cannot be shown them.
	about, sources, messages []int64
	// at is when the line was written, 0 for a note.
	at             int64
	note, own, fit bool
}

type dayPerson struct {
	ID   int64
	Name string
}

// dayPeopleInText returns the people whose name appears in text, so a point can be found by person even
// when the answer did not number them.
func dayPeopleInText(text string, people []dayPerson) []int64 {
	return dayPeopleNamed(text, people, nil)
}

// dayNamed reports whether text names name by a mention not in taken: a word that fits somebody the answer
// numbered for the point, by the same word of their name, is theirs, not a namesake's.
func dayNamed(text, name string, taken map[wordrank.Mention]bool) bool {
	return slices.ContainsFunc(wordrank.Mentioned(text, name), func(m wordrank.Mention) bool { return !taken[m] })
}

func dayPeopleNamed(text string, people []dayPerson, taken map[wordrank.Mention]bool) []int64 {
	var ids []int64
	for _, p := range people {
		if dayNamed(text, p.Name, taken) && !slices.Contains(ids, p.ID) {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

// dayAcceptPoint reports whether a point (or the mood line) may be stored: plain text with no link, handle,
// markup or bracketed label, no ID or phone, nothing that reads as an order to the bot and no blocked word.
func dayAcceptPoint(text string) bool {
	if text == "" || membermem.Clean(text) != text || utf8.RuneCountInString(text) > chatprompt.DayPointMaxRunes {
		return false
	}
	if chatreply.HasLink(text) || chatMemoryHasLink(text) || strings.ContainsAny(text, "@<>[]【】［］") {
		return false
	}
	return !chatSummaryHasIDShape(text) && !chatOrderPattern.MatchString(text) && !lexguard.Check(text).Blocked
}

// dayKeptOut are the members the memory must not name: opted out, or forgotten lately (with when).
type dayKeptOut struct {
	optedOut  map[int64]bool
	forgotten map[int64]int64
	names     map[int64][]string
	// users is what the users table calls them, so that a second read asks only about the new ones.
	users map[int64]string
	// named finds the few of them a text may name.
	named wordrank.NameIndex
}

// chatDaysUsersChunk bounds the IDs of one users query: a database refuses more than 65,535 values.
const chatDaysUsersChunk = 5000

// chatDaysUsers adds to read what the users table calls those of ids that it lacks, "" for an unknown one.
func chatDaysUsers(ids []int64, read map[int64]string) (map[int64]string, error) {
	out := maps.Clone(read)
	if out == nil {
		out = make(map[int64]string, len(ids))
	}
	missing := slices.DeleteFunc(slices.Clone(ids), func(id int64) bool { _, have := out[id]; return have })
	for some := range slices.Chunk(missing, chatDaysUsersChunk) {
		rows, err := user.FindUsersByIDs(some)
		if err != nil {
			return out, err
		}
		for _, id := range some {
			out[id] = rows[id].Name
		}
	}
	return out, nil
}

// index builds named from names.
func (k *dayKeptOut) index() {
	k.named = wordrank.NameIndex{}
	for id, names := range k.names {
		for _, name := range names {
			k.named.Add(id, name)
		}
	}
}

// forgottenSince reads who was forgotten in the chat at since or later.
func (j *dayJob) forgottenSince(ctx context.Context, since int64) (map[int64]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	rows, err := j.client.ZRangeByScoreWithScores(ctx, chatForgotSetKey(j.chatID), &redis.ZRangeBy{Min: strconv.FormatInt(since, 10), Max: "+inf"}).Result()
	if err != nil {
		return nil, err
	}
	out := make(map[int64]int64, len(rows))
	for _, row := range rows {
		member, _ := row.Member.(string)
		if id, err := strconv.ParseInt(member, 10, 64); err == nil {
			out[id] = int64(row.Score)
		}
	}
	return out, nil
}

// keptOut reads who must not be named. Their names come from the users table and the log; none is stored for
// this. read is what an earlier read of the users table found.
func (j *dayJob) keptOut(ctx context.Context, read ...map[int64]string) (dayKeptOut, error) {
	k := dayKeptOut{names: map[int64][]string{}}
	var err error
	if k.optedOut, err = daymem.OptedOut(ctx, j.chatID); err != nil {
		return k, err
	}
	if k.forgotten, err = j.forgottenSince(ctx, time.Now().Add(-chatForgotSetTTL).Unix()); err != nil {
		return k, err
	}
	var ids []int64
	for id := range k.optedOut {
		ids = append(ids, id)
	}
	for id := range k.forgotten {
		ids = append(ids, id)
	}
	var known map[int64]string
	if len(read) > 0 {
		known = read[0]
	}
	if k.users, err = chatDaysUsers(ids, known); err != nil {
		return k, err
	}
	for _, id := range ids {
		k.names[id] = []string{k.users[id]}
	}
	for _, e := range j.ring {
		if _, out := k.names[e.UserID]; out && !slices.Contains(k.names[e.UserID], e.Name) {
			k.names[e.UserID] = append(k.names[e.UserID], e.Name)
		}
	}
	k.index()
	return k, nil
}

// refuses reports whether the point names somebody kept out, in its links or by a word that is not in taken. A
// forgotten member may be named again once they wrote since and every line the point comes from is later than
// the forget.
func (k dayKeptOut) refuses(j *dayJob, p daymem.Point, times []int64, taken map[wordrank.Mention]bool) bool {
	maybe := k.named.Candidates(p.Text)
	linked := map[int64]bool{}
	for _, id := range slices.Concat(p.About, p.Sources) {
		linked[id] = true
	}
	for id, names := range k.names {
		named := linked[id] ||
			maybe[id] && slices.ContainsFunc(names, func(name string) bool { return dayNamed(p.Text, name, taken) })
		if !named {
			continue
		}
		at := k.forgotten[id]
		if k.optedOut[id] ||
			!slices.ContainsFunc(j.ring, func(e chatLogEntry) bool { return e.UserID == id && e.At > at }) ||
			slices.ContainsFunc(times, func(t int64) bool { return t <= at }) {
			return true
		}
	}
	return false
}

// ringPeople is everybody who wrote within reach of the log, by their newest name.
func (j *dayJob) ringPeople() []dayPerson {
	names := map[int64]string{}
	var ids []int64
	for _, e := range j.ring {
		if _, seen := names[e.UserID]; !seen {
			ids = append(ids, e.UserID)
		}
		names[e.UserID] = e.Name
	}
	people := make([]dayPerson, len(ids))
	for i, id := range ids {
		people[i] = dayPerson{ID: id, Name: names[id]}
	}
	return people
}

// ownLines reads the bot's own lines. shown are the ones this call shows: the date's, above the covered
// position, up to the last line read or, with the date's last lines, all of them. known are the IDs of every
// line that may be shown at all, so a reply to one of an earlier run is still a reply to the bot. A line that
// answered somebody opted out or forgotten, or a message taken back, is neither. top is the highest ID read,
// left out or not.
func (j *dayJob) ownLines(ctx context.Context, in dayInput, opted map[int64]bool) (shown []chatOwnWord, known []int64, top int64, ok bool) {
	words, err := chatOwnWords(ctx, j.client, j.chatID, 0)
	if err != nil {
		return nil, nil, 0, false
	}
	stands, readable := chatOwnStanding(ctx, j.client, j.chatID, words)
	if !readable {
		return nil, nil, 0, false
	}
	for _, w := range words {
		keep := !chatOwnOptedOut(w, opted) && !lexguard.Check(w.Text).Blocked && stands(w)
		if keep {
			known = append(known, w.MessageID)
		}
		if w.MessageID <= in.basis.Covered || dayDateOf(time.Unix(w.At, 0), j.loc) != in.date ||
			(!in.last && (len(in.lines) == 0 || w.MessageID > in.lines[len(in.lines)-1].MessageID)) {
			continue
		}
		top = max(top, w.MessageID)
		if keep {
			shown = append(shown, w)
		}
	}
	return shown, known, top, true
}

// memberLines are the lines of the input that may be shown.
func (j *dayJob) memberLines(ctx context.Context, lines []chatLogEntry, opted map[int64]bool) ([]chatLogEntry, bool) {
	kept, ok := chatSummaryCheckInputMarkers(ctx, j.client, j.chatID, lines, true)
	if !ok {
		return nil, false
	}
	return slices.DeleteFunc(kept, func(e chatLogEntry) bool {
		return opted[e.UserID] || e.shownText() == "" || lexguard.Check(e.shownText()).Blocked
	}), true
}

// dayRequest is a built request: its lines and people in the order the model numbers them, and the plain
// name behind every numbered one.
type dayRequest struct {
	lines    []dayLine
	people   []int64
	numbered map[string]string
	writer   chatprompt.DayWriter
	// plans is nil while Group plans are off: then nothing about them is asked or changed.
	plans *dayPlans
}

// request numbers the people and lines: earlier notes first, then the messages and the bot's lines in the
// order they were sent. People are the authors of the lines and whom the notes are about.
func (j *dayJob) request(ctx context.Context, date string, notes []daymem.Point, members []chatLogEntry,
	own []chatOwnWord, botIDs []int64,
) dayRequest {
	var r dayRequest
	byID := make(map[int64]chatLogEntry, len(j.ring))
	newest := map[int64]chatLogEntry{}
	for _, e := range j.ring {
		byID[e.MessageID], newest[e.UserID] = e, e
	}
	var people []chatLogEntry
	number := map[int64]int{}
	add := func(id int64) int {
		if e, known := newest[id]; known && number[id] == 0 {
			people = append(people, e)
			number[id] = len(people)
		}
		return number[id]
	}
	for _, e := range members {
		add(e.UserID)
	}
	for _, p := range notes {
		line := dayLine{
			item: chatprompt.DayItem{Note: true, Text: p.Text}, about: p.About, sources: p.Sources, messages: p.Messages,
			note: true, own: p.Own, fit: p.Fit,
		}
		for _, id := range p.About {
			if n := add(id); n != 0 {
				line.item.About = append(line.item.About, n)
			}
		}
		r.lines = append(r.lines, line)
	}
	said := make([]dayLine, 0, len(members)+len(own))
	order := make([]int64, 0, cap(said))
	for _, e := range members {
		item := chatprompt.DayItem{Who: number[e.UserID], At: time.Unix(e.At, 0).In(j.loc), Topic: e.Thread, Text: e.shownText()}
		if target, ok := byID[e.ReplyTo]; ok {
			item.To = number[target.UserID]
		} else if slices.Contains(botIDs, e.ReplyTo) {
			item.To = chatprompt.DayToBot
		}
		said = append(said, dayLine{item: item, sources: []int64{e.UserID}, messages: []int64{e.MessageID}, at: e.At, fit: true})
		order = append(order, e.MessageID)
	}
	for _, w := range own {
		item := chatprompt.DayItem{At: time.Unix(w.At, 0).In(j.loc), Topic: w.Thread, Text: w.Text, To: number[w.AnsweredID]}
		said = append(said, dayLine{
			item: item, sources: append([]int64{w.AnsweredID}, w.About...),
			messages: slices.Concat([]int64{w.MessageID}, w.ReplyTo, w.From),
			at:       w.At, own: true, fit: true,
		})
		order = append(order, w.MessageID)
	}
	index := make([]int, len(said))
	for i := range index {
		index[i] = i
	}
	slices.SortStableFunc(index, func(a, b int) int { return cmp.Compare(order[a], order[b]) })
	for _, i := range index {
		r.lines = append(r.lines, said[i])
	}

	for _, l := range r.lines {
		r.writer.Items = append(r.writer.Items, l.item)
	}
	j.frame(ctx, &r, people)
	r.writer.Date = dayStart(date, j.loc).Format(dayShownShape)
	return r
}

// dayShownShape is a date as the writer is shown it.
const dayShownShape = "Monday, 2 January 2006"

// frame adds what every request holds beside its lines: the people in the order the lines number them, the
// group, its language and today's date.
func (j *dayJob) frame(ctx context.Context, r *dayRequest, people []chatLogEntry) {
	labels := chatBriefLabels(people)
	r.numbered = map[string]string{}
	for _, e := range people {
		r.people = append(r.people, e.UserID)
		r.writer.People = append(r.writer.People, labels[e.UserID])
		if plain := chatBriefLabelBase(e.Name); plain != labels[e.UserID] {
			r.numbered[labels[e.UserID]] = plain
		}
	}
	if chat := chats.GetChatSettings(j.chatID); chat != nil {
		r.writer.Title = chat.ChatName
	}
	_, r.writer.Language = chatLanguageName(ctx, j.chatID)
	r.writer.Today = chatDaysNow().In(j.loc).Format(dayShownShape)
}

// prepare reads the notes a close shows beside its lines and reserves the budget of the call. Only
// dayWritten goes on.
func (j *dayJob) prepare(in dayInput) ([]daymem.Point, dayOutcome) {
	var notes []daymem.Point
	var err error
	if in.closing && !in.quiet {
		if notes, _, err = j.notesOf(in.date); err != nil {
			return nil, dayStopped
		}
	}
	// The budget comes before the marker reads, so a used-up one costs nothing more.
	if !in.quiet && (len(in.lines) > 0 || len(notes) > 0) {
		switch chatReserveChat(j.client, j.chatID, chatDaysBudgetFamily, chatDaysChatHourlyBudget, chatDaysGlobalHourlyBudget) {
		case chatBudgetCapped:
			showsUpCount(&chatDaysCappedCount, "days", "capped")
			return nil, dayStopped
		case chatBudgetFault:
			return nil, dayStopped
		}
	}
	return notes, dayWritten
}

// write makes one call over the input and stores what of the answer may be kept. With nothing to show the
// writer, or on a quiet day, it stores the covered position without a call.
func (j *dayJob) write(in dayInput) dayOutcome {
	start := time.Now().Unix()
	if j.root.Err() != nil {
		return dayStopped
	}
	provider, model, ok, err := chatDaysPermit(j.ctx, j.chatID)
	switch {
	case err != nil:
		return dayStopped
	case !ok:
		return dayHeld
	}
	notes, out := j.prepare(in)
	if out != dayWritten {
		return out
	}
	opted, err := daymem.OptedOut(j.ctx, j.chatID)
	if err != nil {
		return dayStopped
	}
	own, botIDs, top, ok := j.ownLines(j.ctx, in, opted)
	if !ok {
		return dayStopped
	}
	members, ok := j.memberLines(j.ctx, in.lines, opted)
	if !ok {
		return dayStopped
	}
	covered := max(in.basis.Covered, top)
	if len(in.lines) > 0 {
		covered = max(covered, in.lines[len(in.lines)-1].MessageID)
	}
	// A note about somebody who has since opted out is not shown again.
	notes = slices.DeleteFunc(notes, func(p daymem.Point) bool {
		return slices.ContainsFunc(slices.Concat(p.About, p.Sources), func(id int64) bool { return opted[id] })
	})
	if in.quiet || (len(members) == 0 && len(notes) == 0) {
		return j.store(in, covered, "", nil, start)
	}

	// The names of those kept out are read before the call is paid for.
	before, err := j.keptOut(j.ctx)
	if err != nil {
		return dayStopped
	}
	r := j.request(j.ctx, in.date, notes, members, own, botIDs)
	j.addPlans(&r)
	static, most := chatprompt.DayNotesStatic(r.plans != nil), chatprompt.DayNotesMaxPoints
	if in.closing {
		static, most = chatprompt.DayCloseStatic(r.plans != nil), chatprompt.DayMaxPoints
	}
	answer, out := j.ask(provider, model, static, most, r)
	if out != dayWritten {
		return out
	}
	if in.closing {
		citeMerged(&answer, r.lines)
	}
	// Read after the call, so a forget that landed during it is honoured.
	kept, err := j.keptOut(j.ctx, before.users)
	if err != nil {
		return dayStopped
	}
	points, mood := j.accept(r, answer, kept, j.ringPeople())
	if !in.closing {
		mood = ""
	}
	out = j.store(in, covered, mood, points, start)
	if out == dayWritten {
		j.syncPlans(r, answer, kept, start)
	}
	return out
}

// ask sends the request. Only an answer that can be read is dayWritten. It notes in j.sent whether the
// request went out, in j.unusable whether the provider answered with nothing that can be used or refused the
// request for good (a provider that is down is not that), and in j.class what to log of a failure.
func (j *dayJob) ask(provider, model, static string, most int, r dayRequest) (chatprompt.DayAnswer, dayOutcome) {
	ctx, cancel := context.WithTimeout(j.ctx, chatDaysCallTimeout)
	defer cancel()
	j.sent, j.unusable, j.class = ctx.Err() == nil, false, ""
	answer, err := chatConverse(ctx, j.root, chatCall{Lane: aiusage.LaneDays, ChatID: j.chatID}, provider, chatRequest{
		Static: static, Dynamic: chatprompt.DayDynamic(r.writer), User: chatprompt.DayWriterUser(r.writer),
		MaxTokens: chatprompt.DayMaxTokens, Model: model, Timeout: chatDaysCallTimeout,
	})
	fields := log.Fields{"chat_id": j.chatID}
	j.sent = j.sent && (err == nil || !aiNeverSent(err))
	if err != nil {
		outcome := aiOutcomeOf(err, false)
		j.unusable = outcome == aiRefused || outcome == aiEmpty || chatDaysRefusedForGood(err)
		j.class = chatErrorClass(err)
	}
	switch {
	case j.root.Err() != nil || j.ctx.Err() != nil || (err != nil && aiNeverSent(err)):
		return chatprompt.DayAnswer{}, dayStopped
	case err != nil:
		showsUpCount(&chatDaysFailedCount, "days", "failed")
		log.WithFields(fields).Debugf("[Chat] a day could not be written: %s", chatErrorClass(err))
		return chatprompt.DayAnswer{}, dayFailed
	}
	parsed, ok := chatprompt.ParseDayJSON(answer.Text, len(r.writer.Items), len(r.writer.People), most, r.openPlanNumbers()...)
	if answer.Outcome == chatRefused || !ok {
		j.unusable, j.class = true, "unreadable answer"
		showsUpCount(&chatDaysFailedCount, "days", "failed")
		log.WithFields(fields).Debug("[Chat] a day's answer was refused or could not be read")
		return chatprompt.DayAnswer{}, dayUnreadable
	}
	return parsed, dayWritten
}

// chatDaysRefusedForGood reports a 4xx that the same request will always get. A rejected key or account
// (401, 402, 403), a model that is gone (404), a timeout and a rate limit are outages: they end on their own
// or by the operator's hand.
func chatDaysRefusedForGood(err error) bool {
	var (
		claudeErr      *claude.HTTPError
		geminiErr      *gemini.HTTPError
		featherlessErr *featherless.HTTPError
		status         int
		keyRejected    bool
	)
	switch {
	case errors.As(err, &claudeErr):
		status, keyRejected = claudeErr.Status, claudeErr.KeyRejected()
	case errors.As(err, &geminiErr):
		status, keyRejected = geminiErr.Status, geminiErr.KeyRejected()
	case errors.As(err, &featherlessErr):
		status, keyRejected = featherlessErr.Status, featherlessErr.KeyRejected()
	}
	switch status {
	case http.StatusNotFound, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	}
	return status >= 400 && status < 500 && !keyRejected
}

// accept turns the answer into points: the checked text with who it is about and where it came from. people
// are those a name in the text can stand for. The mood names nobody.
func (j *dayJob) accept(r dayRequest, answer chatprompt.DayAnswer, kept dayKeptOut, people []dayPerson) ([]daymem.Point, string) {
	byID := make(map[int64]int64, len(j.ring))
	for _, e := range j.ring {
		byID[e.MessageID] = e.At
	}
	var points []daymem.Point
	refused := false
	for _, a := range answer.Points {
		p := daymem.Point{Text: chatPlainNames(a.Text, r.numbered), Fit: a.Fit}
		if !dayAcceptPoint(p.Text) {
			continue
		}
		for _, n := range a.People {
			p.About = append(p.About, r.people[n-1])
		}
		// The words that fit somebody the answer numbered are theirs.
		taken := map[wordrank.Mention]bool{}
		for _, person := range people {
			if slices.Contains(p.About, person.ID) {
				for _, m := range wordrank.Mentioned(p.Text, person.Name) {
					taken[m] = true
				}
			}
		}
		p.About = append(p.About, dayPeopleNamed(p.Text, people, taken)...)
		var times []int64
		ownLine := false
		for _, n := range a.Lines {
			line := r.lines[n-1]
			p.About = append(p.About, line.about...)
			p.Sources = append(p.Sources, line.sources...)
			p.Messages = append(p.Messages, line.messages...)
			p.Fit = p.Fit && line.fit
			ownLine = ownLine || line.own
			if !line.note {
				times = append(times, line.at)
				continue
			}
			for _, id := range line.messages {
				times = append(times, byID[id])
			}
			if len(line.messages) == 0 {
				times = append(times, 0)
			}
		}
		p.Own = a.Own && ownLine
		if kept.refuses(j, p, times, taken) {
			refused = true
			continue
		}
		points = append(points, p)
	}

	mood := chatPlainNames(answer.Mood, r.numbered)
	// A mood may tell what a refused point told.
	if refused || !kept.moodStands(mood, people) {
		mood = ""
	}
	return points, mood
}

// moodStands reports whether the mood may be stored: it names nobody, of the people or of those kept out.
func (k dayKeptOut) moodStands(mood string, people []dayPerson) bool {
	named := len(dayPeopleInText(mood, people)) > 0
	for id := range k.named.Candidates(mood) {
		named = named || slices.ContainsFunc(k.names[id], func(name string) bool { return wordrank.Mentions(mood, name) })
	}
	return !named && dayAcceptPoint(mood)
}

// store writes the notes or the day while the switches still hold, then removes what was taken back while
// it was written. A pause does not stop it: the answer is paid for.
func (j *dayJob) store(in dayInput, covered int64, mood string, points []daymem.Point, start int64) dayOutcome {
	if j.root.Err() != nil {
		return dayStopped
	}
	_, _, ok, err := chatDaysAllowed(j.ctx, j.chatID)
	switch {
	case err != nil:
		return dayStopped
	case !ok:
		return dayHeld
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(j.root), chatDaysWriteTimeout)
	defer cancel()
	var ids []int64
	if in.closing {
		ids, ok, err = daymem.Close(ctx, j.chatID, in.date, in.basis, covered, len(in.lines), mood, points)
	} else {
		ids, ok, err = daymem.AddNotes(ctx, j.chatID, in.date, in.basis, covered, len(in.lines), points)
	}
	if err != nil {
		log.WithField("chat_id", j.chatID).Warn("[Chat] a daily memory could not be written")
		return dayStopped
	}
	if !ok {
		return dayStopped
	}
	if j.takeBack(ctx, in.date, points[:len(ids)], ids, start) {
		return dayHeld
	}
	return dayWritten
}

// takeBack deletes what was written across a change since start and reports whether a whole day or more went:
// everything after a switch-off, the day once messages self-destruct, else the points of a forget, an opt-out
// or a removed message. A check that cannot be read is tried again; if it never can, the points just written go.
func (j *dayJob) takeBack(ctx context.Context, date string, points []daymem.Point, ids []int64, start int64) bool {
	for try := 0; ; try++ {
		conv, convErr := chatDaysConvFresh(ctx, j.chatID)
		if convErr == nil && !chatDaysOwnerOn(conv) {
			j.wipe(ctx)
			return true
		}
		destructs, rulesErr := chatDaysSelfDestruct(ctx, j.chatID)
		if rulesErr == nil && destructs {
			j.dropDay(ctx, date)
			return true
		}
		if errors.Join(convErr, rulesErr) == nil && j.dropTakenBack(ctx, points, ids, start) == nil {
			return false
		}
		if try >= len(chatDaysCheckWaits) || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(chatDaysCheckWaits[try]):
		}
	}
	log.WithField("chat_id", j.chatID).Warn("[Chat] a written daily memory could not be checked; its new points are deleted")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), chatDaysWriteTimeout)
	defer cancel()
	for _, id := range ids {
		if _, err := daymem.DeletePoint(ctx, j.chatID, id); err != nil {
			log.WithField("chat_id", j.chatID).Warn("[Chat] an unchecked point could not be deleted")
		}
	}
	return false
}

// wipe removes the chat's whole memory, as switching it off does.
func (j *dayJob) wipe(ctx context.Context) {
	j.delete(ctx, "[Chat] a daily memory written across a switch-off could not be deleted", func(ctx context.Context) error {
		return chatDaysDeleteEverything(ctx, j.chatID, false)
	})
}

// dropDay removes one date and leaves it gone.
func (j *dayJob) dropDay(ctx context.Context, date string) {
	j.delete(ctx, "[Chat] a day of self-destructing messages could not be deleted", func(ctx context.Context) error {
		days, err := daymem.Recent(ctx, j.chatID, date)
		if err != nil {
			return err
		}
		for _, d := range days {
			if d.Date == date {
				if _, err := chatDaysDeleteDay(ctx, j.chatID, d.ID); err != nil {
					return err // A later row that goes through must not stop the retry.
				}
			}
		}
		return nil
	})
}

// delete runs a deletion that must not be lost: with time of its own, not what the check left, and the check's
// waits between tries.
func (j *dayJob) delete(ctx context.Context, failed string, del func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), chatDaysWriteTimeout)
	defer cancel()
	for try := 0; del(ctx) != nil; try++ {
		if try >= len(chatDaysCheckWaits) || ctx.Err() != nil {
			log.WithField("chat_id", j.chatID).Warn(failed)
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(chatDaysCheckWaits[try]):
		}
	}
}

// takenBack reads which of the points are of anybody forgotten or opted out since start, or of a message
// removed.
func (j *dayJob) takenBack(ctx context.Context, points []daymem.Point, start int64) (func(daymem.Point) bool, error) {
	var messages []chatLogEntry
	for _, p := range points {
		for _, id := range p.Messages {
			messages = append(messages, chatLogEntry{MessageID: id})
		}
	}
	forgotten, forgotErr := j.forgottenSince(ctx, start)
	opted, optedErr := daymem.OptedOut(ctx, j.chatID)
	removed, removedErr := chatSummaryAIForgottenSet(ctx, j.client, j.chatID, messages)
	if err := errors.Join(forgotErr, optedErr, removedErr); err != nil {
		return nil, err
	}
	return func(p daymem.Point) bool {
		return slices.ContainsFunc(slices.Concat(p.About, p.Sources), func(id int64) bool {
			_, left := forgotten[id]
			return left || opted[id]
		}) || slices.ContainsFunc(p.Messages, func(id int64) bool { return removed[id] })
	}, nil
}

// dropTakenBack deletes the points takenBack names.
func (j *dayJob) dropTakenBack(ctx context.Context, points []daymem.Point, ids []int64, start int64) error {
	gone, err := j.takenBack(ctx, points, start)
	if err != nil {
		return err
	}
	var errs []error
	for i, p := range points {
		if gone(p) {
			_, err := daymem.Remove(ctx, j.chatID, ids[i:i+1], nil)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
