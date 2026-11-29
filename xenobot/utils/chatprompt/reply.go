package chatprompt

import (
	"regexp"
	"strings"
)

// The reply channel. A model with little or no hidden thinking sometimes writes its plan into the
// visible answer ("Reply in Ukrainian, short, playful. Keep to about 20 characters. ..."), and no list of
// planning phrases can catch every plan. So every plain-text request tells the model where its final
// message goes, between ReplyOpen and ReplyClose, and the runtime keeps only that (ExtractReply):
// whatever the model writes outside the tags is discarded, a plan included.

const (
	// ReplyOpen starts the final message of a plain-text answer.
	ReplyOpen = "<reply>"
	// ReplyClose ends it.
	ReplyClose = "</reply>"
	// ReplyNote is the code-owned sentence that ends the user text of every plain-text request: a
	// conversation reply, a brief, a verdict and a tie-breaker ruling. It is the same bytes for every chat
	// and names no one.
	ReplyNote = "Put only your final message between " + ReplyOpen + " and " + ReplyClose +
		". Write no plan, notes or draft, inside or outside the tags; anything outside the tags is discarded."
)

var (
	replyOpenPattern  = regexp.MustCompile(`(?i)` + regexp.QuoteMeta(ReplyOpen))
	replyClosePattern = regexp.MustCompile(`(?i)` + regexp.QuoteMeta(ReplyClose))
)

// ExtractReply returns the final message of an answer that uses the reply tags and whether it did. The
// last opening tag starts the message, so an earlier block (a draft) and any text before it (a plan) are
// dropped; it ends at the next closing tag, or at the end of the text when the model never closed it
// (an answer cut by the output cap). The result is trimmed and may be empty. An answer with no opening tag
// comes back unchanged with false, so a lane whose answer is JSON, or a model that ignored the tags,
// is untouched.
func ExtractReply(text string) (string, bool) {
	opens := replyOpenPattern.FindAllStringIndex(text, -1)
	if len(opens) == 0 {
		return text, false
	}
	rest := text[opens[len(opens)-1][1]:]
	if loc := replyClosePattern.FindStringIndex(rest); loc != nil {
		rest = rest[:loc[0]]
	}
	return strings.TrimSpace(rest), true
}
