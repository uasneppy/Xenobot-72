package modules

import (
	"context"
	"html"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

// The log post of a settings change: a page's audit function answers the state it shows as lines,
// taken before and after the press, and the post is their difference.

const (
	settingsAuditMaxLines = 12
	settingsAuditRunes    = 60
	settingsAuditTimeout  = 5 * time.Second
)

type settingsAuditLine struct {
	Key   string // stable identity, never shown
	Name  string // plain text in the group's language
	Value string // plain text; "" for a list entry
	Mark  string // hash of hidden content: only Mark differs => "changed"
	Entry bool   // a list row: added / removed instead of old -> new
}

type settingsAuditFunc func(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error)

// settingsAudits holds each settings page's audit function by page key, filled by init().
var settingsAudits = map[string]settingsAuditFunc{}

type settingsAuditKind int

const (
	settingsAuditChanged settingsAuditKind = iota
	settingsAuditAdded
	settingsAuditRemoved
)

// settingsAuditChange is one difference. Added and Removed are list entries; Now is their value.
type settingsAuditChange struct {
	Kind           settingsAuditKind
	Name, Was, Now string
}

// settingsAuditDiff matches lines by Key: the changes in the order of after, then what is gone.
func settingsAuditDiff(before, after []settingsAuditLine) (changed []settingsAuditChange) {
	old := make(map[string]settingsAuditLine, len(before))
	for _, line := range before {
		old[line.Key] = line
	}
	for _, line := range after {
		was, ok := old[line.Key]
		delete(old, line.Key)
		switch {
		case !ok && line.Entry:
			changed = append(changed, settingsAuditChange{Kind: settingsAuditAdded, Name: line.Name, Now: line.Value})
		case !ok:
			changed = append(changed, settingsAuditChange{Name: line.Name, Now: line.Value})
		case was.Name != line.Name || was.Value != line.Value || was.Mark != line.Mark:
			changed = append(changed, settingsAuditChange{Name: line.Name, Was: was.Value, Now: line.Value})
		}
	}
	for _, line := range before {
		if _, gone := old[line.Key]; !gone {
			continue
		}
		if line.Entry {
			changed = append(changed, settingsAuditChange{Kind: settingsAuditRemoved, Name: line.Name, Now: line.Value})
		} else {
			changed = append(changed, settingsAuditChange{Name: line.Name, Was: line.Value})
		}
	}
	return changed
}

// settingsAuditLabel is a plain name as a line's label: one starting "log_" (an admin can name a
// filter that) must not be read as a locale key.
func settingsAuditLabel(name string) string {
	name = logClean(name, settingsAuditRunes)
	if strings.HasPrefix(name, "log_") {
		return "\u2060" + name
	}
	return name
}

func settingsAuditChangeLine(v logView, c settingsAuditChange) logLine {
	label := settingsAuditLabel(c.Name)
	if c.Was == c.Now {
		return logLine{label, html.EscapeString(logWord(v.Tr, "log_w_changed", nil))}
	}
	shown := func(value string) string {
		if value == "" {
			return html.EscapeString(logWord(v.Tr, "log_w_none", nil))
		}
		return logText(value, settingsAuditRunes)
	}
	return logLine{label, shown(c.Was) + " → " + shown(c.Now)}
}

// settingsAuditLines writes the changes: one line each, the added entries on one line and the removed
// on another, at most settingsAuditMaxLines of them and then how many changes are left out.
func settingsAuditLines(v logView, changes []settingsAuditChange) []logLine {
	var changed []settingsAuditChange
	var added, removed []string
	hidden := 0
	for _, c := range changes {
		entry := logText(c.Name, settingsAuditRunes)
		if c.Now != "" {
			entry += " (" + logText(c.Now, settingsAuditRunes) + ")"
		}
		switch c.Kind {
		case settingsAuditAdded:
			added = append(added, entry)
		case settingsAuditRemoved:
			removed = append(removed, entry)
		default:
			changed = append(changed, c)
		}
	}
	var joined []logLine
	for _, list := range []struct {
		key     string
		entries []string
	}{{"log_l_added", added}, {"log_l_removed", removed}} {
		if len(list.entries) == 0 {
			continue
		}
		n := min(len(list.entries), settingsAuditMaxLines)
		hidden += len(list.entries) - n
		joined = append(joined, logLine{list.key, strings.Join(list.entries[:n], ", ")})
	}
	n := min(len(changed), settingsAuditMaxLines-len(joined))
	hidden += len(changed) - n
	lines := make([]logLine, 0, n+len(joined)+1)
	for _, c := range changed[:n] {
		lines = append(lines, settingsAuditChangeLine(v, c))
	}
	lines = append(lines, joined...)
	if hidden > 0 {
		// The words that end a list of names stand on a line of their own here.
		more := logWord(v.Tr, "log_w_and_more", map[string]any{"n": hidden})
		first, size := utf8.DecodeRuneInString(more)
		lines = append(lines, logLine{"", html.EscapeString(string(unicode.ToUpper(first)) + more[size:])})
	}
	return lines
}

// settingsLogPost is the frame of every settings post: who changed it, then lines.
func settingsLogPost(v logView, by logActor, lines ...logLine) logPost {
	by = v.checked(by)
	return logPost{
		Icon: "⚙️", Tag: "log_t_settings",
		Lines: append([]logLine{{"log_l_who", by.html(v)}}, lines...),
		IDs:   []int64{by.id()},
	}
}

// settingsAudit is one press being audited.
type settingsAudit struct {
	b             *gotgbot.Bot
	to            logTarget
	by            logActor
	page          string
	read          settingsAuditFunc
	view          logView
	before, later []settingsAuditLine
	taken         bool
}

func (a *settingsAudit) snapshot() ([]settingsAuditLine, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsAuditTimeout)
	defer cancel()
	lines, err := a.read(ctx, a.view, &a.to.chat)
	if err != nil {
		log.Warnf("[LogChannel] the settings of chat %d could not be read: %s", a.to.chat.Id, escalationErrClass(err))
		return nil, false
	}
	return lines, true
}

// settingsAuditBegin takes the first snapshot of pageKey. It is nil, and every method on it does
// nothing, when the page has no audit function, the group posts no settings or the read failed.
func settingsAuditBegin(b *gotgbot.Bot, chat *gotgbot.Chat, by logActor, pageKey string) *settingsAudit {
	read := settingsAudits[pageKey]
	if read == nil || b == nil {
		return nil
	}
	to, ok := logTargetOf(chat, logchannels.CategorySettings)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsAuditTimeout)
	defer cancel()
	// One language for both snapshots, so a change of the group's language changes one line only.
	a := &settingsAudit{b: b, to: to, by: by, page: pageKey, read: read, view: logViewOf(ctx, chat.Id)}
	if a.before, ok = a.snapshot(); !ok {
		return nil
	}
	return a
}

// after takes the second snapshot.
func (a *settingsAudit) after() {
	if a == nil {
		return
	}
	a.later, a.taken = a.snapshot()
}

// post posts the difference of the snapshots; nothing when there is none.
func (a *settingsAudit) post() {
	if a == nil || !a.taken {
		return
	}
	changes := settingsAuditDiff(a.before, a.later)
	if len(changes) == 0 {
		return
	}
	by, page := a.by, a.page
	logActionTo(a.b, a.to, func(v logView) logPost {
		return settingsLogPost(v, by, append([]logLine{settingsAuditSection(v, page)}, settingsAuditLines(v, changes)...)...)
	})
}

func (a *settingsAudit) done() {
	a.after()
	a.post()
}

// logSetting is one explicit entry for a setting without a page. name, was and now give plain text;
// an empty or nil was shows only now.
func logSetting(b *gotgbot.Bot, chat *gotgbot.Chat, by logActor, name func(logView) string, was, now func(logView) string) {
	logAction(b, chat, logchannels.CategorySettings, func(v logView) logPost {
		value := logText(now(v), settingsAuditRunes)
		if was != nil {
			if old := logText(was(v), settingsAuditRunes); old != "" {
				value = old + " → " + value
			}
		}
		return settingsLogPost(v, by, logLine{settingsAuditLabel(name(v)), value})
	})
}
