package wordrank

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Endings a name may trade for one another: case and possessive endings in Ukrainian and Russian, and the
// English plural or possessive. The list errs toward matching, but "івка" is none, so Оленівка is not Olena.
var mentionEndings = func() map[string]bool {
	set := map[string]bool{}
	for _, e := range strings.Fields(`s es
		а у и і ї ю я е є о ь й ы ё
		ой ою ей ею єю ёй ём єм ем ом ам ям ым им ий ій ый ія ію ії ия ию ии
		ах ях ами ями ов ев ів їв ові еві єві єм ого ому
		ин ина ине ину ины ини іна іну іни ін иною иной
		ова ове ову овим ової иним`) {
		set[e] = true
	}
	set[""] = true
	return set
}()

const (
	// mentionStem is the fewest runes two forms of one name must start with alike.
	mentionStem = 2
	// mentionNameEnding is the longest ending of the name itself that another form may replace.
	mentionNameEnding = 2
)

// Mentions reports whether text names name: any of the name's words of 3 letters or more in any of its case
// forms, a shorter word only as it stands. It decides whose memory a sentence is, so it prefers a false
// match to a missed one.
func Mentions(text, name string) bool {
	words := mentionWords(text)
	if len(words) == 0 {
		return false
	}
	for _, part := range mentionWords(name) {
		n := []rune(part)
		if slices.ContainsFunc(words, func(word string) bool {
			return word == part || len(n) >= minRunes && sameName(n, []rune(word))
		}) {
			return true
		}
	}
	return false
}

// sameName reports whether word is another form of name: they start alike and part only in endings.
func sameName(name, word []rune) bool {
	p := 0
	for p < len(name) && p < len(word) && name[p] == word[p] {
		p++
	}
	// A shorter common start is tried too: "марія" and "марією" share "марі", "андрій" and "андрію" "андрі".
	for ; p >= mentionStem && len(name)-p <= mentionNameEnding; p-- {
		if len(word) >= minRunes && mentionEndings[string(name[p:])] && mentionEndings[string(word[p:])] {
			return true
		}
	}
	return false
}

// mentionWords splits s into lower-case words of letters and digits, dropping apostrophes between letters
// and the English "'s", as Tokens does, but keeping short words and whole endings.
func mentionWords(s string) []string {
	var out []string
	var word []rune
	flush := func() {
		if len(word) > 0 {
			out = append(out, string(word))
			word = word[:0]
		}
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if apostrophe(r) {
			next, _ := utf8.DecodeRuneInString(s[i:])
			switch {
			case len(word) == 0 || !unicode.IsLetter(next) || apostrophe(next):
				flush()
			case possessive(word[len(word)-1], s[i:]):
				flush()
				i++
			}
			continue
		}
		lower, part, _ := class(r)
		if !part {
			flush()
			continue
		}
		word = append(word, lower)
	}
	flush()
	return out
}
