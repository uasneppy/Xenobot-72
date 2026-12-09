package modules

import (
	"regexp"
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
		if i > 0 && chatAvoidWordRune(text[i-1]) {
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
		if matched && (j >= len(text) || !chatAvoidWordRune(text[j])) {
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

var (
	chatAvoidSpaceRun  = regexp.MustCompile(`[ \t]{2,}`)
	chatAvoidLineSpace = regexp.MustCompile(` ?\n ?`)
	chatAvoidPunct     = regexp.MustCompile(` +([,.;:!?])`)
)

// chatCutAvoided removes every match of every cut phrase and collapses the white space left behind.
func chatCutAvoided(text string, list []presence.AvoidPhrase) string {
	rs := []rune(text)
	cut := false
	for _, p := range list {
		if p.Action != presence.AvoidCut {
			continue
		}
		phrase := chatAvoidLower(strings.Join(strings.Fields(p.Phrase), " "))
		for from := 0; ; {
			lower := chatAvoidLower(string(rs))
			s, e, ok := chatAvoidFind(lower, phrase, from)
			if !ok {
				break
			}
			rs = append(rs[:s], rs[e:]...)
			from = s
			cut = true
		}
	}
	if !cut {
		return text
	}
	out := chatAvoidSpaceRun.ReplaceAllString(string(rs), " ")
	out = chatAvoidLineSpace.ReplaceAllString(out, "\n")
	out = chatAvoidPunct.ReplaceAllString(out, "$1")
	return strings.Trim(strings.TrimLeft(strings.TrimSpace(out), ",;: "), " \n")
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
