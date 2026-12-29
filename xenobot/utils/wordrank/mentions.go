package wordrank

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Whether a sentence names somebody, by their display name. A name's words count when they hold a letter,
// are at least 3 letters long and are no common word; each is matched in the case and possessive forms its
// ending allows (Ukrainian and Russian; a Latin name takes only s and es). A display name with no such word
// counts only whole, as written. A word of the text counts when it is capitalised (one that starts a
// sentence only when it is no common word), or when the display name writes that word in lower case too and
// it is no common word. A script without capitals counts as capitalised. Forms the rules do not know, such as
// diminutives and nicknames, are not matched.

// mentionWord is one word of a name or a text: raw in lower case, text with ё written as е besides.
type mentionWord struct {
	raw, text      string
	capital, start bool
}

func (w mentionWord) common() bool {
	_, raw := common[w.raw]
	_, folded := common[w.text]
	return raw || folded
}

// Mentions reports whether text names name.
func Mentions(text, name string) bool { return len(Mentioned(text, name)) > 0 }

// Mentioned returns which words of text name name, as positions among the text's words, so a caller can tell
// whether two names answer to the same word.
func Mentioned(text, name string) []int {
	words, parts := mentionWords(text), mentionWords(name)
	if len(words) == 0 || len(parts) == 0 {
		return nil
	}
	var found []int
	own := false
	for _, part := range parts {
		if utf8.RuneCountInString(part.text) < minRunes || !strings.ContainsFunc(part.text, unicode.IsLetter) || part.common() {
			continue
		}
		own = true
		forms := formsOf(part.text)
		for i, w := range words {
			counts := w.capital && (!w.start || !w.common()) || !w.capital && !part.capital && !w.common()
			if counts && forms[w.text] {
				found = append(found, i)
			}
		}
	}
	if own {
		return found
	}
	return wholeName(words, parts)
}

// wholeName finds the name's words in a row, as they are.
func wholeName(words, parts []mentionWord) []int {
	var found []int
	for at := 0; at+len(parts) <= len(words); at++ {
		match := true
		for i, part := range parts {
			w := words[at+i]
			match = match && w.text == part.text && (w.capital || !part.capital)
		}
		// One common word at the start of a sentence is capitalised whoever is meant.
		if !match || (len(parts) == 1 && words[at].start && words[at].common()) {
			continue
		}
		for i := range parts {
			found = append(found, at+i)
		}
	}
	return found
}

// formsOf is every form of one name word, itself included.
func formsOf(name string) map[string]bool {
	forms := map[string]bool{name: true}
	add := func(stem []rune, endings string) {
		for _, end := range strings.Fields(endings) {
			forms[string(stem)+end] = true
		}
	}
	runes := []rune(name)
	if !slices.ContainsFunc(runes, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }) {
		add(runes, "s es")
		return forms
	}
	n := len(runes)
	last, prev, stem := runes[n-1], runes[n-2], runes[:n-1]
	switch {
	case last == 'я':
		add(stem, "я і ї ю єю ею ей є е и ь ьо")
		if prev == 'і' {
			// The Russian spelling of the same name: Марія, Марии.
			add(append(slices.Clip(runes[:n-2]), 'и'), "я и ю ей е")
		}
	case last == 'а':
		add(stem, "а и і ы у ою ой о е ею ей ин ина ине ину ины иным иной иною иного иному ін іна іне іну іни іної іним іного іному")
		if soft, ok := beforeI[prev]; ok {
			forms[string(runes[:n-2])+soft+"і"] = true
		}
		if prev == 'к' && n > 3 && (runes[n-3] == 'ь') {
			add(stem, "ої ій ую ой")
		}
	case last == 'о':
		add(stem, "о а у ові ом ем и е")
	case last == 'й':
		add(stem, "й я ю єві ю єм ем ї є е и")
		if prev == 'и' || prev == 'і' || prev == 'ы' {
			add(runes[:n-2], "ий ій ый ого ому им ім ым ом ої ей")
		}
	case last == 'ь':
		add(stem, "ь я ю ем єм ом еві єві і и е ью ей")
	case strings.ContainsRune("еєиіїуюыэ", last):
		// No form of its own is known.
	default:
		consonantForms(runes, forms, add)
	}
	return forms
}

// consonantForms adds the forms of a Cyrillic name that ends in a consonant.
func consonantForms(runes []rune, forms map[string]bool, add func([]rune, string)) {
	n := len(runes)
	last, prev := runes[n-1], runes[n-2]
	add(runes, "а у ові еві єві ом ем є е і и ю я ою ів їв ов ова ове ову овим ової овой ин")
	if soft, ok := beforeI[last]; ok {
		forms[string(runes[:n-1])+soft+"і"] = true
	}
	// The vowel before the last consonant drops or changes: Павел/Павла, Федір/Федора, Лев/Льва.
	const oblique = "а у ові еві ом ем ю я і"
	head := slices.Clip(runes[:n-2])
	switch prev {
	case 'о', 'є':
		add(append(head, last), oblique)
	case 'е':
		add(append(head, last), oblique)
		add(append(head, 'ь', last), oblique)
	case 'і':
		add(append(head, 'о', last), oblique)
	}
}

// beforeI is the consonant change before і: Ольга/Ользі, Наталка/Наталці.
var beforeI = map[rune]string{'г': "з", 'к': "ц", 'х': "с"}

// mentionWords splits s into words of letters and digits, dropping apostrophes between letters and the
// English "'s", as Tokens does, but keeping short words and whole endings, with each word's capital and
// whether it starts a sentence.
func mentionWords(s string) []mentionWord {
	var out []mentionWord
	var word []rune
	capital, start := false, true
	flush := func() {
		if len(word) == 0 {
			return
		}
		raw := string(word)
		out = append(out, mentionWord{raw: raw, text: strings.ReplaceAll(raw, "ё", "е"), capital: capital, start: start})
		word, start = word[:0], false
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
			start = start || strings.ContainsRune(".!?…\n।", r)
			continue
		}
		if len(word) == 0 {
			capital = !unicode.IsLower(r)
		}
		word = append(word, lower)
	}
	flush()
	return out
}
