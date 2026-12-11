package modules

import (
	"strings"
	"unicode"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

const (
	chatRepeatMinWords   = 6
	chatRepeatOpenWords  = 4
	chatRepeatOpenRunes  = 60
	chatRepeatGramShare  = 0.4
	chatRepeatRecentTurn = 5
)

// chatRepeatWords lower-cases text and returns its words with the punctuation stripped.
func chatRepeatWords(text string) []string {
	var words []string
	for _, field := range strings.Fields(strings.ToLower(text)) {
		word := strings.TrimFunc(field, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if word != "" {
			words = append(words, word)
		}
	}
	return words
}

func chatRepeatGrams(words []string) map[string]bool {
	grams := map[string]bool{}
	for i := 0; i+chatRepeatOpenWords <= len(words); i++ {
		grams[strings.Join(words[i:i+chatRepeatOpenWords], " ")] = true
	}
	return grams
}

// chatRepeatsItself reports whether reply opens with the same four words as one of the recent bot turns,
// or shares at least 40 % of its word 4-grams with one of them. A reply of under six words never repeats.
// opening is the reply's first four words, cut to 60 runes.
func chatRepeatsItself(reply string, recent []string) (opening string, repeated bool) {
	words := chatRepeatWords(reply)
	if len(words) < chatRepeatMinWords {
		return "", false
	}
	opening = strings.Join(words[:chatRepeatOpenWords], " ")
	if r := []rune(opening); len(r) > chatRepeatOpenRunes {
		opening = string(r[:chatRepeatOpenRunes])
	}
	grams := chatRepeatGrams(words)
	for _, prior := range recent {
		other := chatRepeatWords(prior)
		if len(other) < chatRepeatOpenWords {
			continue
		}
		if strings.Join(other[:chatRepeatOpenWords], " ") == strings.Join(words[:chatRepeatOpenWords], " ") {
			return opening, true
		}
		shared := 0
		otherGrams := chatRepeatGrams(other)
		for gram := range grams {
			if otherGrams[gram] {
				shared++
			}
		}
		if float64(shared) >= chatRepeatGramShare*float64(len(grams)) {
			return opening, true
		}
	}
	return opening, false
}

// chatStyleRetry is the one extra instruction the reply's style retry appends to the request.
type chatStyleRetry struct {
	Note string
	// Reason is a fixed class for the log ("repetition" or "avoided"), never the phrase.
	Reason string
}

// chatStyleRetryOf is the one place that decides the style retry: the repetition note when text repeats
// one of the recent bot turns, else the avoid note when a retry phrase of the group's list matches, else nothing.
func chatStyleRetryOf(text string, recent []string, avoided []presence.AvoidPhrase) (chatStyleRetry, bool) {
	if opening, repeated := chatRepeatsItself(text, recent); repeated {
		return chatStyleRetry{Note: chatprompt.RepetitionNote(opening), Reason: "repetition"}, true
	}
	if p, ok := chatMatchAvoided(text, chatAvoidOnly(avoided, presence.AvoidRetry)); ok {
		return chatStyleRetry{Note: chatprompt.AvoidNote(p.Phrase), Reason: "avoided"}, true
	}
	return chatStyleRetry{}, false
}
