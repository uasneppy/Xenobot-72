package chatprompt

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	// conversationHeader starts the conversation that stands before the message a reply or a chime-in is about.
	conversationHeader = "[Recent conversation in this topic, oldest first]\n"
	// repliedToMark stands before the line the message to answer replies to.
	repliedToMark = "[The message to answer replies to this line] "
	// gapAfter is the silence that gets a mark of its own. Chosen by the author, not measured.
	gapAfter = 15 * time.Minute
	// maxLabelRunes caps a label: a whole name, the member mark and a number.
	maxLabelRunes = MaxNameRunes + 16
)

// nameReplyMark finds the form of a reply mark inside a name.
var nameReplyMark = regexp.MustCompile(`(?i)[(（]\s*(to\b[^)）]*)[)）]?`)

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
	return conversationHeader + strings.Join(ConversationLines(turns, until), "\n") + "\n\n"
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
	name = nameReplyMark.ReplaceAllString(name, "$1")
	if to := nameReplyMark.ReplaceAllString(cleanLabel(t.To), "$1"); to != "" {
		name += " (to " + to + ")"
	}
	return name
}

// cleanLabel is Name's cleaning for a label that is a finished name already: nothing is added to it.
func cleanLabel(label string) string {
	return Clean(stripSpoofBrackets(label), maxLabelRunes)
}
