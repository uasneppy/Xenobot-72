package chatreply

import (
	"regexp"
	"strings"
)

// Reasoning leak guard. A provider sometimes writes its planning into the visible answer instead of
// the thinking channel ("Ukrainian reply, short, in character. ... Something like: ... Final: ...").
// The first defence is the reply channel (chatprompt.ReplyNote, applied by the caller): the model is
// told to put its final message between <reply> tags and everything outside them is discarded. This file
// is the second, for a model that ignored the tags. A conversation reply passes Filter, which
// calls StripReasoning first: the text after the last "Final:" style marker is the answer; with no
// marker, the paragraphs after the last planning paragraph are the answer (answerAfterDraft); a draft
// with nothing after its planning is dropped (blank, never sent).

var (
	// finalMarker matches a line that starts the final answer of a leaked draft, with optional
	// markdown emphasis, bullets and a label such as "Final:", "Final answer:" or "Фінал:".
	finalMarker = regexp.MustCompile(`(?im)^[\s>*_#\-]*(?:final(?:\s+(?:answer|reply|response|output|version|text))?|output|answer|reply|response|фінал(?:ьна\s+відповідь)?|финал(?:ьный\s+ответ)?)[\s*_]*:[\s*_]*`)
	// draftCue matches planning phrases that never belong in an in-character reply. The second half
	// restates the dynamic block the model was given (the language line, the tone and a group's style line:
	// "Reply in Ukrainian, short, playful, deadpan. Keep to about 20 characters, sentence case, no full stop.").
	draftCue = regexp.MustCompile(`(?i)(?:\bsomething like\s*:|\bmaybe add\b|\bkeep it (?:brief|short)\b|\bavoid gendered forms\b|\b(?:ukrainian|english|russian|polish|german|french|spanish|italian|turkish) (?:reply|response|answer)\b[^.\n]{0,40}\bin character\b|\bthe user (?:is asking|wants|said|asked)\b|\bi (?:should|need to|must) (?:reply|respond|answer|keep|avoid|use)\b` +
		`|\breply in (?:ukrainian|english|russian|polish|german|french|spanish|italian|turkish|portuguese|indonesian|hindi)\b` +
		`|\bkeep (?:it )?(?:to|under|within) (?:about |around |at most )?\d+ (?:characters|chars|words|sentences?)\b` +
		`|\b(?:sentence|lower) case\b[^.\n]{0,25}\bno (?:full stop|period|punctuation)\b` +
		`|\bno need to (?:verify|check|explain)\b` +
		`|\b(?:short|brief|terse)(?:,| and) (?:playful|deadpan|warm|formal|dry)\b` +
		`|\b(?:sticker|photo|picture|image|gif|video) (?:shows|depicts)\b` +
		`|\bthe message is [\p{L}][\p{L}\p{N}_-]*(?: [\p{L}][\p{L}\p{N}_-]*){0,2} (?:sending|reacting|saying|asking|posting|replying)\b)`)
	// answerLabel matches the label a model writes in front of its answer after a plan ("Ukrainian reply:",
	// "Reply:", "Final answer:").
	answerLabel = regexp.MustCompile(`(?i)^\s*(?:(?:[a-z]+) )?(?:final )?(?:reply|response|answer|output)\s*:\s*`)
	// paragraphBreak splits a draft into paragraphs, lineBreak into lines.
	paragraphBreak = regexp.MustCompile(`\n[ \t]*\n`)
	lineBreak      = regexp.MustCompile(`\n`)
)

// draftCueWindow is how far into the text the first planning cue may start. A leak opens with
// its planning, so a phrase like "maybe add" deep inside a long, ordinary answer is not one.
const draftCueWindow = 240

// StripReasoning returns the answer inside a leaked planning draft, "" for a draft with no
// marked answer, and text unchanged when it shows no sign of a leak. A leak needs at least two
// distinct planning cues, the first near the start of the text: one ordinary phrase such as
// "maybe add some salt" is a normal reply. It is applied to conversation replies only; a brief, a
// verdict or a poll quotes members and is never run through it.
func StripReasoning(text string) string {
	locs := finalMarker.FindAllStringIndex(text, -1)
	draftEnd := len(text)
	if len(locs) > 0 {
		draftEnd = locs[len(locs)-1][0]
	}
	if !DraftShown(text[:draftEnd]) {
		return text
	}
	if len(locs) == 0 {
		return answerAfterDraft(text)
	}
	answer := strings.TrimSpace(text[locs[len(locs)-1][1]:])
	return strings.TrimSpace(strings.Trim(answer, "\"“”"))
}

// DraftShown reports whether a text opens like a leaked planning draft: at least two distinct planning
// cues, the first within draftCueWindow of the start.
func DraftShown(text string) bool {
	locs := draftCue.FindAllStringIndex(text, -1)
	if len(locs) < 2 || locs[0][0] > draftCueWindow {
		return false
	}
	// The same phrase twice ("the photo shows ... the photo shows ...") is one cue.
	cues := map[string]bool{}
	for _, loc := range locs {
		cues[strings.ToLower(strings.Join(strings.Fields(text[loc[0]:loc[1]]), " "))] = true
	}
	return len(cues) >= 2
}

// answerAfterDraft recovers the answer of a leaked draft that has no "Final:" marker: the paragraphs
// after the last paragraph that shows a planning cue, or, when the draft and the answer are split by one
// line break only, the lines after the last such line. A label the model put in front of its answer ("Ukrainian
// reply:") is dropped. A draft with nothing after its last planning paragraph has no answer and gives "",
// which is never sent.
func answerAfterDraft(text string) string {
	for _, split := range []struct {
		pattern *regexp.Regexp
		joiner  string
	}{{paragraphBreak, "\n\n"}, {lineBreak, "\n"}} {
		parts := split.pattern.Split(text, -1)
		last := -1
		for i, p := range parts {
			if draftCue.MatchString(p) {
				last = i
			}
		}
		if last < 0 || last == len(parts)-1 {
			continue
		}
		answer := strings.TrimSpace(strings.Join(parts[last+1:], split.joiner))
		answer = strings.TrimSpace(answerLabel.ReplaceAllString(answer, ""))
		if answer = strings.TrimSpace(strings.Trim(answer, "\"“”")); answer != "" {
			return answer
		}
	}
	return ""
}
