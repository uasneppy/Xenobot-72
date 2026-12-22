package chatreply

import (
	"strings"
	"unicode"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

const (
	repeatMinWords  = 6
	repeatOpenWords = 4
	repeatOpenRunes = 60
	repeatGramShare = 0.4
	recentBotTurns  = 5
)

// repeatWords lower-cases text and returns its words with the punctuation stripped.
func repeatWords(text string) []string {
	var words []string
	for _, field := range strings.Fields(strings.ToLower(text)) {
		word := strings.TrimFunc(field, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if word != "" {
			words = append(words, word)
		}
	}
	return words
}

func repeatGrams(words []string) map[string]bool {
	grams := map[string]bool{}
	for i := 0; i+repeatOpenWords <= len(words); i++ {
		grams[strings.Join(words[i:i+repeatOpenWords], " ")] = true
	}
	return grams
}

// RepeatsItself reports whether reply opens with the same four words as one of the recent bot turns,
// or shares at least 40 % of its word 4-grams with one of them. A reply of under six words never repeats.
// opening is the reply's first four words, cut to 60 runes.
func RepeatsItself(reply string, recent []string) (opening string, repeated bool) {
	words := repeatWords(reply)
	if len(words) < repeatMinWords {
		return "", false
	}
	opening = strings.Join(words[:repeatOpenWords], " ")
	if r := []rune(opening); len(r) > repeatOpenRunes {
		opening = string(r[:repeatOpenRunes])
	}
	grams := repeatGrams(words)
	for _, prior := range recent {
		other := repeatWords(prior)
		if len(other) < repeatOpenWords {
			continue
		}
		if strings.Join(other[:repeatOpenWords], " ") == strings.Join(words[:repeatOpenWords], " ") {
			return opening, true
		}
		shared := 0
		otherGrams := repeatGrams(other)
		for gram := range grams {
			if otherGrams[gram] {
				shared++
			}
		}
		if float64(shared) >= repeatGramShare*float64(len(grams)) {
			return opening, true
		}
	}
	return opening, false
}

// RecentBotTexts returns the bot's own newest turns of a transcript, newest first: what a new reply is
// compared with.
func RecentBotTexts(history []chatprompt.Turn) []string {
	var recent []string
	for i := len(history) - 1; i >= 0 && len(recent) < recentBotTurns; i-- {
		if history[i].Bot {
			recent = append(recent, history[i].Text)
		}
	}
	return recent
}
