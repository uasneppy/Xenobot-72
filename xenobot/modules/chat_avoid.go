package modules

import (
	"strings"
	"unicode"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// Avoided phrases (Phase 48): a group's admins list phrases the bot must keep out of its replies, each with
// an action (cut, retry, silent). The list comes from the job's one presence read; nothing here reads a
// setting, calls a provider or sends.

func chatAvoidWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

func chatAvoidLower(s string) []rune {
	rs := []rune(s)
	for i, r := range rs {
		rs[i] = unicode.ToLower(r)
	}
	return rs
}

// chatAvoidFind returns the rune span [start, end) of the first whole-word, case-insensitive match of
// phrase in text at or after from, or ok false. A space of the phrase matches a run of white space.
func chatAvoidFind(text, phrase []rune, from int) (start, end int, ok bool) {
	if len(phrase) == 0 {
		return 0, 0, false
	}
	for i := from; i < len(text); i++ {
		// A word boundary is needed only on an edge where the phrase itself has a word character.
		if i > 0 && chatAvoidWordRune(text[i-1]) && chatAvoidWordRune(phrase[0]) {
			continue
		}
		j, matched := i, true
		for k := 0; k < len(phrase); k++ {
			if phrase[k] == ' ' {
				if j >= len(text) || !unicode.IsSpace(text[j]) {
					matched = false
					break
				}
				for j < len(text) && unicode.IsSpace(text[j]) {
					j++
				}
				continue
			}
			if j >= len(text) || text[j] != phrase[k] {
				matched = false
				break
			}
			j++
		}
		if matched && (j >= len(text) || !chatAvoidWordRune(text[j]) || !chatAvoidWordRune(phrase[len(phrase)-1])) {
			return i, j, true
		}
	}
	return 0, 0, false
}

// chatMatchAvoided returns the first listed phrase that text holds as a whole word, in any letter case.
func chatMatchAvoided(text string, list []presence.AvoidPhrase) (presence.AvoidPhrase, bool) {
	rs := chatAvoidLower(text)
	for _, p := range list {
		if _, _, ok := chatAvoidFind(rs, chatAvoidLower(strings.Join(strings.Fields(p.Phrase), " ")), 0); ok {
			return p, true
		}
	}
	return presence.AvoidPhrase{}, false
}

// chatAvoidJoin returns what replaces a removed span and the white space around it: the line break the
// space held (the larger run of them), nothing at either end of the text or before closing punctuation,
// one space between words, and nothing when no space touched the span.
func chatAvoidJoin(left, right []rune, hasPrev bool, next rune, hasNext bool) []rune {
	newlines := func(rs []rune) int {
		n := 0
		for _, r := range rs {
			if r == '\n' {
				n++
			}
		}
		return n
	}
	if n := max(newlines(left), newlines(right)); n > 0 {
		if !hasPrev || !hasNext {
			return nil
		}
		return []rune(strings.Repeat("\n", n))
	}
	if !hasPrev || !hasNext || (len(left) == 0 && len(right) == 0) || strings.ContainsRune(",.;:!?", next) {
		return nil
	}
	return []rune{' '}
}

// chatCutAvoided removes every match of every cut phrase. Only the white space touching a removed span
// is tidied: the rest of the reply (French spacing before "!", a leading ":)", a double space far from
// the cut) is left as it was.
func chatCutAvoided(text string, list []presence.AvoidPhrase) string {
	rs := []rune(text)
	for _, p := range list {
		if p.Action != presence.AvoidCut {
			continue
		}
		phrase := chatAvoidLower(strings.Join(strings.Fields(p.Phrase), " "))
		for from := 0; ; {
			s, e, ok := chatAvoidFind(chatAvoidLower(string(rs)), phrase, from)
			if !ok {
				break
			}
			ls, re := s, e
			for ls > 0 && unicode.IsSpace(rs[ls-1]) {
				ls--
			}
			for re < len(rs) && unicode.IsSpace(rs[re]) {
				re++
			}
			var next rune
			hasNext := re < len(rs)
			if hasNext {
				next = rs[re]
			}
			join := chatAvoidJoin(rs[ls:s], rs[e:re], ls > 0, next, hasNext)
			if ls == 0 {
				// The cut was at the start: drop the separator it exposed.
				for re < len(rs) && strings.ContainsRune(",;:", rs[re]) {
					re++
				}
				for re < len(rs) && unicode.IsSpace(rs[re]) {
					re++
				}
			}
			rest := append([]rune(nil), rs[re:]...)
			rs = append(append(rs[:ls], join...), rest...)
			from = ls
		}
	}
	return string(rs)
}

// chatAvoidOnly returns the entries of list with the given action.
func chatAvoidOnly(list []presence.AvoidPhrase, action string) []presence.AvoidPhrase {
	var out []presence.AvoidPhrase
	for _, p := range list {
		if p.Action == action {
			out = append(out, p)
		}
	}
	return out
}

// chatAvoidApply applies the list to a finished text. silent is true when a silent phrase matches. A retry
// phrase is cut, because this is the step after any retry was made or refused. The result may be empty.
func chatAvoidApply(text string, list []presence.AvoidPhrase) (out string, silent bool) {
	if len(list) == 0 {
		return text, false
	}
	if _, ok := chatMatchAvoided(text, chatAvoidOnly(list, presence.AvoidSilent)); ok {
		return "", true
	}
	cutList := make([]presence.AvoidPhrase, 0, len(list))
	for _, p := range list {
		if p.Action == presence.AvoidCut || p.Action == presence.AvoidRetry {
			cutList = append(cutList, presence.AvoidPhrase{Action: presence.AvoidCut, Phrase: p.Phrase})
		}
	}
	return chatCutAvoided(text, cutList), false
}

// chatJobAvoided returns the job's avoided phrases from its one presence read (none when it was not read or failed).
func chatJobAvoided(job chatJob) []presence.AvoidPhrase {
	if job.pres == nil || job.pres.err != nil {
		return nil
	}
	return job.pres.settings.AvoidPhraseList()
}

// chatChimeApplyAvoided applies the list to a chime-in line: silent, or empty after cutting, is silence.
func chatChimeApplyAvoided(out chatChimeOutput, list []presence.AvoidPhrase) (chatChimeOutput, bool) {
	text, silent := chatAvoidApply(out.Text, list)
	if silent || strings.TrimSpace(text) == "" {
		return chatChimeOutput{}, true
	}
	out.Text = text
	return out, false
}
