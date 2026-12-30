package modules

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// The conversation a request shows: one list in message order, made of the members' messages in
// the message log and the topic's transcript, which holds the bot's own lines. Replies and chime-ins render it
// alike: whom a line replies to, a number when two people share a name, marks for time that passed.

// What a reply shows at most when it may read the message log: so many lines and characters, none older than
// the start of the group's day or chatTimelineSpan ago, whichever is earlier. Chosen by the author, not measured.
const (
	chatTimelineLimit    = 150
	chatTimelineMaxRunes = 24000
	chatTimelineSpan     = 6 * time.Hour
	// Featherless serves models with little context and has no retry for a request that is too long.
	chatTimelineSmallLimit = 40
	chatTimelineSmallRunes = 8000
)

// chatLine is one line of a topic's conversation.
type chatLine struct {
	chatLogEntry
	bot bool
	// talk marks what was said to the bot and by it, as the transcript has it.
	talk bool
	// joined is the earlier messages of a line its author wrote in several.
	joined []int64
	// leftOut is how many messages between the shown line before and this one are not shown.
	leftOut int
}

// holds reports whether the message is this line, or one of the messages it was joined from.
func (l chatLine) holds(messageID int64) bool {
	return messageID > 0 && (l.MessageID == messageID || slices.Contains(l.joined, messageID))
}

// chatTimelineStart is how far back a reply's conversation reaches at now in the group's zone.
func chatTimelineStart(now time.Time, loc *time.Location) time.Time {
	start := dayStart(dayDateOf(now, loc), loc)
	if earlier := now.Add(-chatTimelineSpan); earlier.Before(start) {
		return earlier
	}
	return start
}

// chatStillRecent reports whether a line written at at (unix seconds, 0 for unknown) belongs to the present
// conversation.
func chatStillRecent(at int64) bool {
	return at <= 0 || at >= time.Now().Add(-chatLogRecentMaxAge).Unix()
}

// chatJoinLines makes one list, in message order, of a topic's logged messages and its transcript. A member's
// message that is in both is taken from the log, which knows edits and picture descriptions.
func chatJoinLines(entries []chatLogEntry, transcript []chatHistoryEntry) []chatLine {
	lines := make([]chatLine, 0, len(entries)+len(transcript))
	logged := make(map[int64]int, len(entries))
	for _, entry := range entries {
		if entry.shownText() != "" {
			logged[entry.MessageID] = len(lines)
			lines = append(lines, chatLine{chatLogEntry: entry})
		}
	}
	for _, said := range transcript {
		bot, known := said.Role == "b", false
		for _, id := range said.messageIDs() {
			if at, ok := logged[id]; ok && !bot {
				lines[at].talk, known = true, true
			}
		}
		if !known {
			lines = append(lines, chatLine{bot: bot, talk: true, joined: said.Joined, chatLogEntry: chatLogEntry{
				MessageID: said.MessageID, UserID: said.UserID, Name: said.Name, Text: said.Text, ReplyTo: said.ReplyTo, At: said.At,
			}})
		}
	}
	slices.SortStableFunc(lines, func(a, b chatLine) int { return cmp.Compare(a.MessageID, b.MessageID) })
	return lines
}

// chatAddOwnLines adds the bot's kept lines that no line holds yet, in message order. They are not talk.
func chatAddOwnLines(lines []chatLine, own []chatOwnWord) []chatLine {
	if len(own) == 0 {
		return lines
	}
	held := make(map[int64]bool, len(lines))
	for _, l := range lines {
		held[l.MessageID] = true
	}
	for _, w := range own {
		if held[w.MessageID] {
			continue
		}
		line := chatLine{bot: true, chatLogEntry: chatLogEntry{MessageID: w.MessageID, Text: w.Text, At: w.At}}
		if len(w.ReplyTo) > 0 {
			line.ReplyTo = slices.Max(w.ReplyTo)
		}
		lines = append(lines, line)
	}
	slices.SortStableFunc(lines, func(a, b chatLine) int { return cmp.Compare(a.MessageID, b.MessageID) })
	return lines
}

// chatKeepLines cuts the conversation to limit lines of maxRunes characters in all: the newest ones, and before
// them the newest lines of the talk with the bot (as many as a transcript holds), so a busy room never pushes
// out what the speaker and the bot said. The next line shown counts what is left out in between.
func chatKeepLines(lines []chatLine, limit, maxRunes int) []chatLine {
	keep := make([]bool, len(lines))
	take := func(most int, wanted func(chatLine) bool) {
		for i := len(lines) - 1; i >= 0 && most > 0 && limit > 0; i-- {
			if !keep[i] && wanted(lines[i]) {
				size := utf8.RuneCountInString(lines[i].Name) + utf8.RuneCountInString(lines[i].shownText())
				if size > maxRunes {
					return
				}
				keep[i] = true
				most--
				limit--
				maxRunes -= size
			}
		}
	}
	take(chatHistoryMax, func(l chatLine) bool { return l.talk })
	take(limit, func(chatLine) bool { return true })
	kept, leftOut := make([]chatLine, 0, len(lines)), 0
	for i, l := range lines {
		switch {
		case keep[i]:
			l.leftOut, leftOut = leftOut, 0
			kept = append(kept, l)
		case len(kept) > 0:
			leftOut++
		}
	}
	return kept
}

// chatLineTurns makes a prompt's turns of the lines, one each, and the names they use by user ID. known are the
// topic's logged messages, shown or not, which say whom a line replies to; others are people the request names
// outside the conversation. numbered gives the plain name behind every numbered one ("Bob #2" is "Bob").
func chatLineTurns(lines []chatLine, known []chatLogEntry, botUsername string, others ...chatLogEntry) (turns []chatprompt.Turn, names map[int64]string, numbered map[string]string) {
	byMessage := make(map[int64]chatLine, len(known)+len(lines))
	for _, entry := range known {
		byMessage[entry.MessageID] = chatLine{chatLogEntry: entry}
	}
	for _, l := range lines {
		byMessage[l.MessageID] = l
		for _, id := range l.joined {
			byMessage[id] = l
		}
	}
	names, numbered = chatLineNames(lines, byMessage, others)
	turns = make([]chatprompt.Turn, len(lines))
	for i, l := range lines {
		turns[i] = chatprompt.Turn{Name: l.Name, Label: names[l.UserID], Bot: l.bot, LeftOut: l.leftOut}
		if l.At > 0 {
			turns[i].At = time.Unix(l.At, 0)
		}
		var to []string
		if target, ok := byMessage[l.ReplyTo]; ok {
			switch {
			case l.bot && (target.bot || i > 0 && lines[i-1].holds(l.ReplyTo)):
				// An answer right under its question needs no mark.
			case target.bot:
				to = append(to, chatprompt.BotName)
			case l.bot || target.UserID != l.UserID:
				to = append(to, cmp.Or(names[target.UserID], chatprompt.Name(target.Name)))
			}
		}
		if !l.bot {
			// The bot's handle in a message says who is meant, like a reply to the bot.
			if words := chatprompt.StripMention(l.Text, botUsername); words != l.Text {
				l.Text = words
				if !slices.Contains(to, chatprompt.BotName) {
					to = append(to, chatprompt.BotName)
				}
			}
		}
		turns[i].To, turns[i].Text = strings.Join(to, " and "), l.shownText()
	}
	return turns, names, numbered
}

// chatLineNames is the name of everybody the conversation shows, by user ID, numbered as in a brief when two
// people share one: the authors of the lines first, then the others, then those a line replies to. numbered is the
// plain name behind each numbered one.
func chatLineNames(lines []chatLine, byMessage map[int64]chatLine, others []chatLogEntry) (names map[int64]string, numbered map[string]string) {
	people := make([]chatLogEntry, 0, len(lines)+len(others))
	seen := map[int64]bool{0: true}
	for _, l := range lines {
		if !l.bot && l.UserID != 0 {
			people = append(people, l.chatLogEntry)
			seen[l.UserID] = true
		}
	}
	for _, l := range lines {
		if target, ok := byMessage[l.ReplyTo]; ok && !target.bot {
			others = append(others, target.chatLogEntry)
		}
	}
	for _, person := range others {
		if !seen[person.UserID] {
			people = append(people, person)
			seen[person.UserID] = true
		}
	}
	names, numbered = chatBriefLabels(people), map[string]string{}
	plain := make(map[int64]string, len(people))
	for _, person := range people {
		plain[person.UserID] = chatBriefLabelBase(person.Name)
	}
	for id, name := range names {
		if name != plain[id] {
			numbered[name] = plain[id]
		}
	}
	return names, numbered
}

// chatPlainNames writes the plain name for every numbered one a model took over from its request. The numbers tell
// two people of one name apart there and mean nothing to the members. Only a whole numbered name of this request is
// changed, so "room #2" stays, and so does a name that really ends in a number.
func chatPlainNames(text string, numbered map[string]string) string {
	if len(numbered) == 0 || !strings.Contains(text, "#") {
		return text
	}
	// A name may begin another one: the longest goes first.
	longest := slices.SortedFunc(maps.Keys(numbered), func(a, b string) int { return len(b) - len(a) })
	var out strings.Builder
	for before := ' '; text != ""; {
		at := -1
		if !chatAvoidWordRune(before) {
			at = slices.IndexFunc(longest, func(name string) bool {
				rest, found := strings.CutPrefix(text, name)
				after, _ := utf8.DecodeRuneInString(rest)
				return found && !chatAvoidWordRune(after)
			})
		}
		size := 0
		if at >= 0 {
			out.WriteString(numbered[longest[at]])
			before, size = '0', len(longest[at])
		} else {
			before, size = utf8.DecodeRuneInString(text)
			out.WriteString(text[:size])
		}
		text = text[size:]
	}
	return out.String()
}

// chatRoomEntries reads the topic's logged messages before the one to answer, oldest first and of any age: the
// lines to show, those to count as left out, and older ones only to say whom a line replies to.
// It is not ok unless the owner's Conversations and Message log and the admins' Room context are on, the group is
// no Staff Group and all of it can be read; the request then shows the transcript alone.
func chatRoomEntries(ctx context.Context, client *redis.Client, job *chatJob) ([]chatLogEntry, bool) {
	if client == nil || chatJobIsStaffGroup(job) {
		return nil, false
	}
	conv, err := chatSettingsLookup(ctx, job.chatID)
	if err != nil || !conv.Enabled || !conv.LogEnabled {
		return nil, false
	}
	pres, err := chatJobPresence(ctx, job)
	if err != nil || !pres.AmbientContext {
		return nil, false
	}
	entries, err := chatLogRecentThreadWithin(ctx, client, job.chatID, job.threadID, job.messageID, chatLogMax, 0)
	if err != nil {
		log.WithField("chat_id", job.chatID).Debugf("[Chat] the message log could not be read for a reply: %s", chatRedisErrClass(err))
		return nil, false
	}
	return entries, true
}

// chatJobTimeline builds the conversation a reply's request shows and the IDs of the messages in it. The speaker
// and the author of the quoted message get the names that conversation uses. When the quoted message is one of
// its lines, that line is marked and the quote keeps only the part the speaker points at: what they selected, or
// the one message they mean of a line written in several.
func chatJobTimeline(ctx context.Context, client *redis.Client, job *chatJob, transcript []chatHistoryEntry, languageCode string) ([]chatprompt.Turn, map[int64]bool) {
	known, room := chatRoomEntries(ctx, client, job)
	var entries []chatLogEntry
	var since int64
	if room {
		since = chatTimelineStart(time.Now(), chatClock(ctx, job.chatID)).Unix()
		// An undated line, as older replicas wrote them, is kept.
		before := func(at int64) bool { return at > 0 && at < since }
		current := job.messageIDs()
		for _, entry := range known {
			if !before(entry.At) && !slices.Contains(current, entry.MessageID) {
				entries = append(entries, entry)
			}
		}
		transcript = slices.DeleteFunc(slices.Clone(transcript), func(said chatHistoryEntry) bool { return before(said.At) })
	}
	lines := chatJoinLines(entries, transcript)
	if room {
		lines = chatAddOwnLines(lines, chatTopicOwnWords(ctx, client, job.chatID, job.threadID, since))
		limit, maxRunes := chatTimelineLimit, chatTimelineMaxRunes
		if job.provider == chatconv.ProviderFeatherless {
			limit, maxRunes = chatTimelineSmallLimit, chatTimelineSmallRunes
		}
		lines = chatKeepLines(lines, limit, maxRunes)
	}
	shown := make(map[int64]bool, len(lines))
	for i, l := range lines {
		shown[l.MessageID] = true
		if job.quoted != nil && l.Text != "" && l.holds(job.quotedMessageID) {
			// The log keeps less of a long message than the quote brings.
			if whole := chatprompt.Clean(job.quoted.Text, chatprompt.MaxQuotedRunes); strings.HasPrefix(whole, l.Text) {
				lines[i].Text = whole
			}
		}
	}
	people := []chatLogEntry{{UserID: job.userID, Name: job.turn.Name}}
	if job.quoted != nil {
		people = append(people, chatLogEntry{UserID: job.quotedUserID, Name: job.quoted.Name})
	}
	turns, names, numbered := chatLineTurns(lines, known, job.bot.Username, people...)
	job.numberedNames = numbered
	if room {
		chatMarkAsks(turns, lines)
	}
	oneOfSeveral := false
	for i, l := range lines {
		if l.holds(job.quotedMessageID) {
			turns[i].RepliedTo, oneOfSeveral = true, len(l.joined) > 0
		}
	}
	turns = chatDropForeignBotTurns(turns, languageCode)
	job.turn.Label = names[job.userID]
	if job.sentAt > 0 {
		job.turn.At = time.Unix(job.sentAt, 0)
	}
	if job.quoted != nil {
		job.quoted = chatTimelineQuote(job, names[job.quotedUserID], turns, oneOfSeveral)
	}
	return turns, shown
}

// chatMarkAsks marks the members' lines said to the bot that no shown line of it replies to. With Room context
// the log keeps questions far longer than the transcript keeps their answers.
func chatMarkAsks(turns []chatprompt.Turn, lines []chatLine) {
	for i, l := range lines {
		if l.bot || !slices.Contains(strings.Split(turns[i].To, " and "), chatprompt.BotName) {
			continue
		}
		replied := slices.ContainsFunc(lines, func(b chatLine) bool { return b.bot && l.holds(b.ReplyTo) })
		turns[i].Asks, turns[i].Answered = !replied, l.talk
	}
}

// chatTimelineQuote is what the request shows of the quote beside the conversation, nil for nothing: all of it when
// it is no line there, marked when its author forwarded it, else the part the speaker points at.
func chatTimelineQuote(job *chatJob, label string, turns []chatprompt.Turn, oneOfSeveral bool) *chatprompt.Turn {
	quoted := *job.quoted
	quoted.Label = label
	if !slices.ContainsFunc(turns, func(t chatprompt.Turn) bool { return t.RepliedTo }) {
		if job.quotedForwarded && quoted.Text != "" {
			quoted.Text = chatForwardedMark + " " + quoted.Text
		}
		return &quoted
	}
	if oneOfSeveral {
		quoted.Part = cmp.Or(quoted.Part, quoted.Text)
	}
	quoted.Text = ""
	if quoted.Part == "" {
		return nil
	}
	return &quoted
}
