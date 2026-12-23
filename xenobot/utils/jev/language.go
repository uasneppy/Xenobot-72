package jev

import (
	"regexp"
	"strings"
	"unicode"
)

const (
	// The letters only one of the two languages has.
	ukrainianLetters = "іїєґ"
	russianLetters   = "ыэъё"
)

// noWords is what of a kept text says nothing about its language: links, @names and what the bot puts in
// place of a number it removed.
var noWords = regexp.MustCompile(URLPattern.String() + `|tg://\S*|@\S+|\[number\]`)

// TextLanguage is the language code of a text, decided from its letters: text in Cyrillic with letters only
// Ukrainian or only Russian has is that; text in Latin letters is English when english says so. Anything else
// is in the group's language if that uses the text's alphabet, and "other" if not or if the group has none.
func TextLanguage(text string, english bool, group string) string {
	var cyrillic, latin, uk, ru int
	for _, r := range strings.ToLower(noWords.ReplaceAllString(text, " ")) {
		switch {
		case unicode.Is(unicode.Cyrillic, r):
			cyrillic++
			if strings.ContainsRune(ukrainianLetters, r) {
				uk++
			} else if strings.ContainsRune(russianLetters, r) {
				ru++
			}
		case unicode.Is(unicode.Latin, r):
			latin++
		}
	}
	groupCyrillic := group == "uk" || group == "ru"
	switch {
	case cyrillic > latin && uk > ru:
		return "uk"
	case cyrillic > latin && ru > uk:
		return "ru"
	case latin > cyrillic && english:
		return "en"
	case group == "", cyrillic > latin && !groupCyrillic, latin > cyrillic && (groupCyrillic || group == "hi"):
		return "other"
	}
	return group
}
