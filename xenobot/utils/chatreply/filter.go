// Package chatreply holds what the bot does to a conversation turn once its inputs are known and once the
// model has answered: the assembly of the request (Assemble), the output filters, the reply-language
// script check and the repetition test. It is a leaf (the standard library and chatprompt only), so
// scripts/aieval measures exactly what ships.
package chatreply

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Lane names a kind of provider text, as a bit flag, so a rule can say which kinds it applies to.
type Lane uint8

const (
	// LaneReply is a conversation reply, a tie-breaker, a translation or a ritual line: member-facing speech
	// that may carry a leaked planning draft.
	LaneReply Lane = 1 << iota
	// LaneChime is a chime-in line, filtered like a reply and cut shorter by its caller.
	LaneChime
	// LaneBrief is text that summarises member conversation (a brief, a verdict, a poll, a note): it is never
	// run through the reasoning strip.
	LaneBrief
)

// Rule is one code-owned rewrite of provider text. Apply is pure and idempotent.
type Rule struct {
	Name  string
	Lanes Lane
	Apply func(string) string
}

// MaxRunes is the hard cap of a conversation reply; the persona asks for far less.
const MaxRunes = 1200

// LinkRemoved replaces every link-like token of a reply.
const LinkRemoved = "[link removed]"

var (
	// linkPattern matches the tokens Telegram would turn into a link in plain text.
	linkPattern = regexp.MustCompile(`(?i)(?:https?://|tg://|www\.|t\.me/|telegram\.me/)\S*`)
	// handlePattern matches an @ that starts a username-shaped token.
	handlePattern = regexp.MustCompile(`@([A-Za-z0-9_])`)
)

// Rules is the ordered table of rewrites every provider text passes before it is posted. The order
// matters: leaked reasoning goes first so links and handles are judged on the answer alone. No rule strips reply
// tags: the caller extracts the tagged block before any text reaches this table, and a stray tag is removed there.
var Rules = []Rule{
	{Name: "reasoning", Lanes: LaneReply | LaneChime, Apply: StripReasoning},
	{Name: "links", Lanes: LaneReply | LaneChime | LaneBrief, Apply: func(s string) string {
		return linkPattern.ReplaceAllString(s, LinkRemoved)
	}},
	{Name: "handles", Lanes: LaneReply | LaneChime | LaneBrief, Apply: func(s string) string {
		return handlePattern.ReplaceAllString(s, "@\u200b$1")
	}},
}

// Rewrite applies, in table order, the rules that include lane. It does not trim or cap: the callers do.
func Rewrite(lane Lane, text string) string {
	for _, rule := range Rules {
		if rule.Lanes&lane != 0 {
			text = rule.Apply(text)
		}
	}
	return text
}

// HasLink reports whether a text holds a link-like token or an @ that starts a username.
func HasLink(text string) bool {
	return linkPattern.MatchString(text) || handlePattern.MatchString(text)
}

// Sanitize makes a provider's text safe to post: link-like tokens are replaced and every @
// that starts a username is followed by a zero-width space so nobody is pinged. The result is
// trimmed and is "" for a text that is blank. It does not look for leaked reasoning (see
// Filter): a brief, a verdict or a poll text is member conversation the model summarises.
func Sanitize(text string) string {
	return strings.TrimSpace(Rewrite(LaneBrief, text))
}

// Filter makes a conversation reply safe to post: leaked reasoning is removed, the text is
// sanitized and cut to MaxRunes at the last sentence end before the cap. It returns "" for a
// text that is blank after filtering, which is never sent.
func Filter(text string) string {
	return FilterMax(text, MaxRunes)
}

// FilterMax is Filter with the cap as a parameter: a chime-in line is cut at 280 runes.
func FilterMax(text string, maxRunes int) string {
	text = strings.TrimSpace(Rewrite(LaneReply, text))
	if utf8.RuneCountInString(text) <= maxRunes {
		return text
	}
	runes := []rune(text)[:maxRunes]
	cut := -1
	for i := len(runes) - 1; i > 0; i-- {
		if strings.ContainsRune(".!?…", runes[i]) {
			cut = i + 1
			break
		}
	}
	if cut <= 0 {
		return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
	}
	return strings.TrimSpace(string(runes[:cut]))
}
