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
		"; the tags are removed before anyone sees it, so write the message itself as plain text with no other markup. " +
		"Write no plan, notes or draft, inside or outside the tags; anything outside the tags is discarded."
)

var (
	// replyOpenPattern matches an opening tag as a model may write it: any letter case, spaces inside the
	// brackets and attributes (a self-closing "<reply/>" is no opening tag). replyClosePattern is the
	// closing tag, replyAnyPattern every form of either, a self-closing one included.
	replyOpenPattern  = regexp.MustCompile(`(?i)<\s*reply(?:\s[^<>/]*)?>`)
	replyClosePattern = regexp.MustCompile(`(?i)<\s*/\s*reply\s*>`)
	replyAnyPattern   = regexp.MustCompile(`(?i)<\s*/?\s*reply(?:[\s/][^<>]*)?>`)
	// replyTagStartPattern matches a text that is the start of a reply tag and nothing more: a "<" that
	// replyAnyPattern could still accept once more text follows it ("<", "</", "<rep", "<reply x").
	// replyTagHeadPattern is the start of such a text when more follows the word: "<reply " or "</reply/".
	replyTagStartPattern = regexp.MustCompile(`(?i)\A<\s*/?\s*(?:r(?:e(?:p(?:l(?:y(?:[\s/][^<>]*)?)?)?)?)?)?\z`)
	replyTagHeadPattern  = regexp.MustCompile(`(?i)\A<\s*/?\s*reply[\s/]`)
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

// StripReplyTags removes every reply tag left in a text and trims it. The model is told to write the tags,
// so a stray one (a closing tag it never opened, a spaced or self-closing form) would otherwise reach a
// member as visible text. Text with no tag comes back trimmed and otherwise unchanged.
func StripReplyTags(text string) string {
	return strings.TrimSpace(replyAnyPattern.ReplaceAllString(text, ""))
}

// NeutralizeReplyTags defangs every reply tag in member-written text before it is placed in a
// prompt, by swapping the tag's angle brackets for the single guillemets ‹ and ›. The runtime keeps
// only the text after the last opening tag in the model's answer (ExtractReply), so a member who
// writes "<reply>" into a message the model may quote could otherwise replace a brief or a verdict
// with text of their own (CHT-04). The start of a tag left open at the end of the text is defanged
// too (defangReplyTagStart), so no two defanged texts form a tag when they are joined. Text with
// neither comes back unchanged.
func NeutralizeReplyTags(text string) string {
	if !strings.Contains(text, "<") {
		return text
	}
	return defangReplyTagStart(replyAnyPattern.ReplaceAllStringFunc(text, func(tag string) string {
		return strings.NewReplacer("<", "‹", ">", "›").Replace(tag)
	}))
}

// defangReplyTagStart swaps a "<" for ‹ when everything from it to the end of the text could still
// become a reply tag once more text follows ("<reply x", "</", a lone "<"). Member-written parts are
// defanged one by one and then joined, with code-owned text or with each other: a first name of
// "<reply x" and a message starting "y>" would otherwise meet in a "name: text" line as a tag
// neither part held alone. Swapping one start can uncover another to its left ("<reply <"), so the
// text is walked from its end until a "<" that starts no tag, or a ">", is met. A cut can leave a
// start behind, so a text that is cut after it was defanged goes through this again. The swap keeps
// the length in runes.
func defangReplyTagStart(text string) string {
	last := strings.LastIndexAny(text, "<>")
	if last < 0 || text[last] == '>' || !replyTagStartPattern.MatchString(text[last:]) {
		return text
	}
	starts := []int{last}
	for {
		// What follows text[:last] now begins with ‹ and holds no angle bracket, so an earlier "<"
		// starts a tag only when the whole word and one more character of the tag sit before it.
		i := strings.LastIndexAny(text[:last], "<>")
		if i < 0 || text[i] == '>' || !replyTagHeadPattern.MatchString(text[i:last]) {
			break
		}
		starts = append(starts, i)
		last = i
	}
	var b strings.Builder
	b.Grow(len(text) + 2*len(starts))
	from := 0
	for k := len(starts) - 1; k >= 0; k-- {
		b.WriteString(text[from:starts[k]])
		b.WriteString("‹")
		from = starts[k] + 1
	}
	b.WriteString(text[from:])
	return b.String()
}

// ContinueMaxPartialRunes is how much of a cut-off answer ContinueNote quotes back.
const ContinueMaxPartialRunes = 600

// ContinueNote is the code-owned text appended to the user text of a request that repeats a cut-off
// answer: it carries the last ContinueMaxPartialRunes of the partial answer and asks for the rest, from
// exactly where it stops, inside the reply tags. The partial is the model's own earlier output, cleaned
// and with reply tags defanged.
func ContinueNote(partial string) string {
	runes := []rune(defangPartialTags(Clean(partial, 1<<20)))
	if len(runes) > ContinueMaxPartialRunes {
		runes = runes[len(runes)-ContinueMaxPartialRunes:]
	}
	return "Your previous answer was cut off by the length limit. Its last part is quoted between <partial> and </partial>.\n" +
		"<partial>" + string(runes) + "</partial>\n" +
		"Continue from exactly where it stops, without repeating what is quoted, and finish the answer. " +
		"Put only the continuation between " + ReplyOpen + " and " + ReplyClose + "; write no plan or notes."
}

// defangPartialTags swaps the angle brackets of every partial tag (any letter case, spaces allowed) for the
// guillemets ‹ and ›, so text the model quotes from a member cannot close the quoted block and put
// instructions after it.
func defangPartialTags(text string) string {
	if !strings.Contains(text, "<") {
		return text
	}
	return partialTagPattern.ReplaceAllStringFunc(text, func(tag string) string {
		return strings.NewReplacer("<", "‹", ">", "›").Replace(tag)
	})
}

var partialTagPattern = regexp.MustCompile(`(?i)<\s*/?\s*partial\s*>`)

// RepetitionNote is the code-owned text appended to the user text of the one style retry: it quotes the
// opening the reply shares with the bot's earlier turns (cleaned, reply tags defanged) and asks for a
// reply that opens differently.
func RepetitionNote(opening string) string {
	return "Your draft opens the way one of your recent replies already did: \"" + Clean(opening, 80) + "\"\n" +
		"Write the reply again so that it opens differently, in new words, and keeps the same meaning. " +
		"Put only the reply between " + ReplyOpen + " and " + ReplyClose + "; write no plan or notes."
}

// AvoidNote is the code-owned text appended to the user text of the one style retry when the draft holds a
// phrase the group's admins asked the bot to avoid: it quotes the phrase (cleaned, reply tags defanged) and
// asks for the reply again without it.
func AvoidNote(phrase string) string {
	return "Your draft uses a phrase this group asked you not to use: \"" + Clean(phrase, 80) + "\"\n" +
		"Write the reply again without that phrase, in other words, and keep the same meaning. " +
		"Put only the reply between " + ReplyOpen + " and " + ReplyClose + "; write no plan or notes."
}
