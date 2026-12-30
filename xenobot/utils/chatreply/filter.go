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

// hostPattern is a name with dots and an ending of letters.
const hostPattern = `[\p{L}\p{M}\p{N}_-]+(?:\.[\p{L}\p{M}\p{N}_-]+)*\.(?:xn--[a-z0-9-]+|\p{L}{2,})`

// codeEndings are file and library endings no site has, so Node.js/React is no link.
var codeEndings = map[string]bool{
	"js": true, "jsx": true, "ts": true, "tsx": true, "go": true, "json": true, "txt": true, "html": true, "css": true,
	"cpp": true, "java": true, "yml": true, "yaml": true,
}

var (
	// linkPattern matches the tokens Telegram would turn into a link in plain text: an address with a scheme,
	// www. or a Telegram host, or a site's name with something behind it (evil.com/free).
	linkPattern = regexp.MustCompile(`(?i)(?:(?:https?|ftp|tg|ton|tonsite)://|www\.|t\.me/|telegram\.(?:me|dog)/)\S*|` +
		hostPattern + `(?::\d+)?[/?#][\p{L}\p{N}@+%_~-]\S*`)
	// barePattern matches a site's name alone, which Telegram makes a link too when its ending is a real one.
	barePattern = regexp.MustCompile(`(?i)` + hostPattern)
	// handlePattern matches an @ that starts a username-shaped token.
	handlePattern = regexp.MustCompile(`@([A-Za-z0-9_])`)
)

// Rules is the ordered table of rewrites every provider text passes before it is posted. The order
// matters: leaked reasoning goes first so links and handles are judged on the answer alone. No rule strips reply
// tags: the caller extracts the tagged block before any text reaches this table, and a stray tag is removed there.
var Rules = []Rule{
	{Name: "reasoning", Lanes: LaneReply | LaneChime, Apply: StripReasoning},
	{Name: "links", Lanes: LaneReply | LaneChime | LaneBrief, Apply: func(s string) string {
		return linkPattern.ReplaceAllStringFunc(s, func(token string) string {
			if codeName(token) {
				return token
			}
			return LinkRemoved
		})
	}},
	// A site's name alone may be a file or a missing space (main.py, "yes.So"), so it is kept and only made
	// unclickable, as a handle is.
	{Name: "bare domains", Lanes: LaneReply | LaneChime | LaneBrief, Apply: func(s string) string {
		return barePattern.ReplaceAllStringFunc(s, func(host string) string {
			return strings.ReplaceAll(host, ".", ".\u200b")
		})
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

// codeName reports a token of linkPattern that is a code name with a slash behind it.
func codeName(token string) bool {
	host := barePattern.FindString(token)
	return host != "" && strings.HasPrefix(token, host) && !strings.HasPrefix(strings.ToLower(token), "www.") &&
		codeEndings[strings.ToLower(host[strings.LastIndexByte(host, '.')+1:])]
}

// HasLink reports whether a text holds a link-like token or an @ that starts a username. A site's name alone
// does not count: Rewrite only makes it unclickable.
func HasLink(text string) bool {
	for _, token := range linkPattern.FindAllString(text, -1) {
		if !codeName(token) {
			return true
		}
	}
	return handlePattern.MatchString(text)
}

// Sanitize makes a provider's text safe to post: link-like tokens are replaced, a site's name alone is made
// unclickable and every @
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
	return capReply(strings.TrimSpace(Rewrite(LaneReply, text)), maxRunes)
}

// FilterTagged is Filter for an answer the model put between the reply tags: everything outside them is
// already gone, so no planning words are looked for and none of the answer is deleted for them.
func FilterTagged(text string) string {
	return capReply(Sanitize(text), MaxRunes)
}

func capReply(text string, maxRunes int) string {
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
