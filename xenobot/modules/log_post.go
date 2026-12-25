package modules

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The one layout of a log channel post:
//
//	<icon> #<TAG>[ <mark>]
//	[<body>]
//	<b>• <label>:</b> <value>        one per line, in the order given
//	<b>• Group:</b> <title> [<code>id</code>]
//	<b>• Date:</b> 24.12.26, 19:34
//	[<b>• </b><a href="...">View message</a>]
//	[<code>evidence</code>]
//	#id123 [#id987] [#TAG2 ...]

const logDateLayout = "02.01.06, 15:04"

// logLine is one "• Label: value" line. Key is the label's locale key (log_l_*); Value is HTML, already
// escaped. A line with an empty Value is left out. A Key that does not start with "log_" is the label
// itself, as plain text, and an empty Key makes the line its Value alone.
type logLine struct{ Key, Value string }

type logPost struct {
	Icon     string
	Tag      string // Latin ("BAN"), or a log_t_* locale key
	Mark     string // after the tag, e.g. "🟢"
	Body     string // HTML under the head line
	Lines    []logLine
	Link     string // URL of "View message"; empty for none
	Evidence string // raw text; escaped, cut and shown as code
	IDs      []int64
	Tags     []string // Latin or log_t_* keys
}

// logView is what a post is written with: the group's language and zone.
type logView struct {
	Tr  *i18n.Translator
	Loc *time.Location
	// shown is set where a post is built, and answers for an unchecked actor.
	shown func(logActor) logActor
}

func (v logView) checked(a logActor) logActor {
	if a.ask != nil {
		return a.ask()
	}
	if a.Unchecked && v.shown != nil {
		return v.shown(a)
	}
	return a
}

// logWord is the text of key; empty when the language has none.
func logWord(tr *i18n.Translator, key string, params i18n.TranslationParams) string {
	var text string
	if params == nil {
		text, _ = tr.GetString(key)
	} else {
		text, _ = tr.GetString(key, params)
	}
	return text
}

// word translates a log_ key and leaves anything else as it is.
func (v logView) word(key string) string {
	if strings.HasPrefix(key, "log_") {
		return logWord(v.Tr, key, nil)
	}
	return key
}

func (v logView) time(at time.Time) string {
	loc := v.Loc
	if loc == nil {
		loc = defaultChatLocation()
	}
	return at.In(loc).Format(logDateLayout)
}

func (v logView) span(seconds int64) string { return punishDurationLabel(v.Tr, int(seconds)) }

func (v logView) onOff(on bool) string {
	if on {
		return logWord(v.Tr, "common_status_on", nil)
	}
	return logWord(v.Tr, "common_status_off", nil)
}

func (v logView) line(key, value string) string {
	if key == "" {
		return value
	}
	return "<b>• " + html.EscapeString(v.word(key)) + ":</b> " + value
}

// html writes the post. One whose visible text would pass Telegram's limit loses Lines from the end,
// with a line "…" in their place; everything else stays.
func (p logPost) html(v logView, chat *gotgbot.Chat, at time.Time) string {
	kept := make([]logLine, 0, len(p.Lines))
	for _, l := range p.Lines {
		if l.Value != "" {
			kept = append(kept, l)
		}
	}
	tail := p.tail(v)
	post := p.upToTail(v, chat, at, kept)
	for n := len(kept) - 1; n >= 0 && p.visibleUnits(post+tail) > modLogMaxUnits; n-- {
		post = p.upToTail(v, chat, at, append(kept[:n:n], logLine{Value: "…"}))
	}
	if p.Evidence != "" {
		return logWithEvidence(post, p.Evidence, tail)
	}
	return post + tail
}

var logHTMLTag = regexp.MustCompile(`<[^>]*>`)

// visibleUnits is what Telegram counts of text, tags left out, plus the least the evidence adds.
func (p logPost) visibleUnits(text string) int {
	n := utf16Units(html.UnescapeString(logHTMLTag.ReplaceAllString(text, "")))
	if p.Evidence != "" {
		n += utf16Units("\n…")
	}
	return n
}

// upToTail is the post with lines, without the evidence and the last line.
func (p logPost) upToTail(v logView, chat *gotgbot.Chat, at time.Time, kept []logLine) string {
	head := p.Icon + " #" + v.word(p.Tag)
	if p.Mark != "" {
		head += " " + p.Mark
	}
	lines := []string{head}
	if p.Body != "" {
		lines = append(lines, p.Body)
	}
	for _, l := range kept {
		lines = append(lines, v.line(l.Key, l.Value))
	}
	lines = append(lines,
		v.line("log_l_group", logChatName(chat.Id, chat.Title, chat.Username)),
		v.line("log_l_date", v.time(at)))
	if p.Link != "" {
		lines = append(lines, `<b>• </b><a href="`+html.EscapeString(p.Link)+`">`+
			html.EscapeString(v.word("log_l_link_view"))+"</a>")
	}
	return strings.Join(lines, "\n")
}

// tail is the last line, with its line break: the #id tags, without a chat's minus sign and each
// once, then the other tags.
func (p logPost) tail(v logView) string {
	var tags []string
	seen := map[int64]bool{}
	for _, id := range p.IDs {
		if id < 0 {
			id = -id
		}
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		tags = append(tags, "#id"+strconv.FormatInt(id, 10))
	}
	for _, tag := range p.Tags {
		tags = append(tags, "#"+v.word(tag))
	}
	if len(tags) == 0 {
		return ""
	}
	return "\n" + strings.Join(tags, " ")
}
