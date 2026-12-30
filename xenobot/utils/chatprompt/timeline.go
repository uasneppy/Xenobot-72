package chatprompt

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	// conversationHeader starts the conversation that stands before the message a reply or a chime-in is about.
	conversationHeader = "[Recent conversation in this topic, oldest first]\n"
	// unshownAnswers follows the heading when an old question to the bot stands without the bot's answer, so the
	// model does not answer it late.
	unshownAnswers = "Your own older replies are not shown here; earlier questions to you were already dealt with.\n"
	// repliedToMark stands before the line the message to answer replies to.
	repliedToMark = "[The message to answer replies to this line] "
	// gapAfter is the silence that gets a mark of its own. Chosen by the author, not measured.
	gapAfter = 15 * time.Minute
	// maxLabelRunes caps a label: a whole name, the member mark and a number.
	maxLabelRunes = MaxNameRunes + 16
)

// nameReplyMark finds the start of a reply mark inside a name, behind any bracket there is.
var nameReplyMark = regexp.MustCompile(`(?i)\p{Ps}\s*to\b`)

// withoutReplyMark takes every bracket out of a name that holds the form of a reply mark: one that stood in
// another pair ("((to Ann))") would make a mark of what is left.
func withoutReplyMark(name string) string {
	if !nameReplyMark.MatchString(name) {
		return name
	}
	return Clean(strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Ps, unicode.Pe) {
			return -1
		}
		return r
	}, name), maxLabelRunes)
}

// ConversationLines renders a conversation, oldest first, one line per message: "name: text", with whom the
// line replies to and a mark on the line the message to answer replies to. Lines of their own say where time
// passed (up to until, when the message that follows was written; zero says nothing) and where messages were
// left out. Every line starts with a name whose square brackets and reply marks are removed or with one of these
// marks, so no member can forge a mark.
func ConversationLines(turns []Turn, until time.Time) []string {
	lines := make([]string, 0, len(turns))
	var last time.Time
	passed := func(at time.Time) {
		if at.IsZero() {
			return
		}
		if gap := at.Sub(last); !last.IsZero() && gap > gapAfter {
			lines = append(lines, laterMark(gap))
		}
		if at.After(last) {
			last = at
		}
	}
	for _, t := range turns {
		if t.LeftOut > 0 {
			lines = append(lines, fmt.Sprintf("[%d messages were left out here]", t.LeftOut))
		}
		passed(t.At)
		shown := line(t, MaxQuotedRunes)
		if t.RepliedTo {
			shown = repliedToMark + shown
		}
		lines = append(lines, shown)
	}
	passed(until)
	return lines
}

// laterMark says how much time passed: in minutes, from two hours on in whole hours.
func laterMark(gap time.Duration) string {
	if gap < 2*time.Hour {
		return fmt.Sprintf("[%d minutes later]", int(gap.Minutes()))
	}
	return fmt.Sprintf("[%d hours later]", int(gap.Hours()))
}

// conversationSection is the conversation under its heading, "" for none.
func conversationSection(turns []Turn, until time.Time) string {
	if len(turns) == 0 {
		return ""
	}
	header := conversationHeader
	if answersUnshown(turns, until) {
		header += unshownAnswers
	}
	return header + strings.Join(ConversationLines(turns, until), "\n") + "\n\n"
}

// answersUnshown reports whether a question to the bot stands before the oldest line of the bot shown, or with
// none shown. The line the message to answer replies to and a question of the last gapAfter before it (until)
// are still open, so they do not count.
func answersUnshown(turns []Turn, until time.Time) bool {
	first := slices.IndexFunc(turns, func(t Turn) bool { return t.Bot })
	for i, t := range turns {
		open := t.RepliedTo || !until.IsZero() && until.Sub(t.At) <= gapAfter
		if !open && t.Asks && (first < 0 || i < first && !t.Answered) {
			return true
		}
	}
	return false
}

// speaker is what a turn's line starts with: the bot's name or the member's, and whom the line replies to.
func (t Turn) speaker() string {
	name := BotName
	if !t.Bot {
		name = Name(t.Name)
		if label := cleanLabel(t.Label); label != "" {
			name = label
		}
	}
	name = withoutReplyMark(name)
	if to := withoutReplyMark(cleanLabel(t.To)); to != "" {
		name += " (to " + to + ")"
	}
	return name
}

// cleanLabel is Name's cleaning for a label that is a finished name already: nothing is added to it.
func cleanLabel(label string) string {
	return Clean(stripSpoofBrackets(label), maxLabelRunes)
}
