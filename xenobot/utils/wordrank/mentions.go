package wordrank

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Whether a sentence names somebody, by their display name. A name's words count when they hold a letter and
// are at least 3 letters long; each is matched in the case and possessive forms its ending allows (Ukrainian
// and Russian; a Latin name takes only s and es). A name with no such word, or of common words only, is also
// matched whole, as written. A capitalised word of the text counts inside a sentence; at the start of one,
// where any word is capitalised, only when it is no common word or is the whole display name as written. A
// common word that is also a usual given name (givenNames) is no common word when capitalised. A
// lower-case word counts only when the display name writes it in lower case too and it is no common word. A
// script without capitals counts as capitalised. Forms the rules do not know, such as diminutives and
// nicknames, are not matched. Two names that share a true case form, as Валентин and Валентина share
// "Валентина", are both matched by it.

// mentionWord is one word of a name or a text: raw in lower case, text with ё written as е besides.
type mentionWord struct {
	raw, text      string
	capital, start bool
}

// givenNames are the common words that are also usual given names.
var givenNames = map[string]bool{
	"ada": true, "ali": true, "dan": true, "ella": true, "elle": true, "guy": true, "hope": true, "may": true,
	"said": true, "una": true, "will": true,
}

func (w mentionWord) common() bool {
	if w.capital && givenNames[w.raw] {
		return false
	}
	_, raw := common[w.raw]
	_, folded := common[w.text]
	return raw || folded
}

// Mention is one word of a text that names somebody: its position among the text's words, and the word of
// their name it answered to, in lower case with ё written as е.
type Mention struct {
	At   int
	Word string
}

// Mentions reports whether text names name.
func Mentions(text, name string) bool { return len(Mentioned(text, name)) > 0 }

// Mentioned returns which words of text name name, so a caller can tell whether two names answer to the same
// word by the same word of their own.
func Mentioned(text, name string) []Mention {
	words, parts := mentionWords(text), mentionWords(name)
	if len(words) == 0 || len(parts) == 0 {
		return nil
	}
	var found []Mention
	distinct := false
	for _, part := range parts {
		if utf8.RuneCountInString(part.text) < minRunes || !strings.ContainsFunc(part.text, unicode.IsLetter) {
			continue
		}
		distinct = distinct || !part.common()
		forms := formsOf(part.text)
		for i, w := range words {
			if forms[w.text] && w.names(part, len(parts) == 1) {
				found = append(found, Mention{At: i, Word: part.text})
			}
		}
	}
	if !distinct {
		found = append(found, wholeName(words, parts)...)
	}
	return found
}

// names reports whether w, a form of part, is written as a name; alone is that part is the whole display name.
func (w mentionWord) names(part mentionWord, alone bool) bool {
	if !w.capital {
		return !part.capital && !w.common()
	}
	return !w.start || !w.common() || alone && w.text == part.text
}

// wholeName finds the name's words in a row, as they are.
func wholeName(words, parts []mentionWord) []Mention {
	var found []Mention
	for at := 0; at+len(parts) <= len(words); at++ {
		match := true
		for i, part := range parts {
			w := words[at+i]
			match = match && w.text == part.text && (w.capital || !part.capital)
		}
		// One common word or letter at the start of a sentence is capitalised whoever is meant.
		if !match || (len(parts) == 1 && words[at].start && (words[at].common() || utf8.RuneCountInString(words[at].text) == 1)) {
			continue
		}
		for i := range parts {
			found = append(found, Mention{At: at + i, Word: parts[i].text})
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
	case last == 'я', last == 'а':
		vowelForms(runes, forms, add)
	case last == 'о':
		add(stem, "о а у ові ом ем и е")
	case last == 'й':
		add(stem, "й я ю єві ю єм ем ї є е и")
		if prev == 'и' || prev == 'і' || prev == 'ы' {
			add(runes[:n-2], "ий ій ый ого ому им ім ым ом ої")
			// Андріїв, Андрієва.
			add(stem, "їв єва єву єве")
			// Not after і, where it would make the Russian name Сергей of Сергій.
			if prev != 'і' {
				add(runes[:n-2], "ей")
			}
		}
	case last == 'ь':
		add(stem, "ь я ю ем єм ом еві єві і и е ью ей")
		// Кравець, Кравця.
		if n > 4 && prev == 'ц' && runes[n-3] == 'е' {
			add(append(slices.Clip(runes[:n-3]), 'ц'), "я ю ем еві ів")
		}
	case strings.ContainsRune("еєиіїуюыэ", last):
		// No form of its own is known.
	default:
		consonantForms(runes, forms, add)
	}
	return forms
}

// vowelForms adds the forms of a Cyrillic name that ends in я or а.
func vowelForms(runes []rune, forms map[string]bool, add func([]rune, string)) {
	n := len(runes)
	last, prev, stem := runes[n-1], runes[n-2], runes[:n-1]
	if last == 'я' {
		add(stem, "я і ї ю єю ею ей є е и ь ьо ін іна іне іну іни іні іної іною іним іного іному")
		if prev == 'і' {
			// Маріїн, Маріїна.
			add(stem, "їн їна їне їну їни їні їної їною їним їного їному")
			// The Russian spelling of the same name: Марія, Марии.
			add(append(slices.Clip(runes[:n-2]), 'и'), "я и ю ей е")
		}
		return
	}
	add(stem, "а и і ы у ою ой о е ею ей ин ина ине ину ины иным иной иною иного иному")
	if soft, ok := beforeI[prev]; ok {
		forms[string(runes[:n-2])+soft+"і"] = true
	}
	if prev == 'к' && n > 3 && (runes[n-3] == 'ь') {
		add(stem, "ої ій ую ой")
	}
}

// consonantForms adds the forms of a Cyrillic name that ends in a consonant.
func consonantForms(runes []rune, forms map[string]bool, add func([]rune, string)) {
	n := len(runes)
	last, prev := runes[n-1], runes[n-2]
	add(runes, "а у ові еві єві ом ем є е і ю я ів їв ов ова ове ову овим ової овой")
	if soft, ok := beforeI[last]; ok {
		forms[string(runes[:n-1])+soft+"і"] = true
	}
	// The vowel before the last consonant drops or changes: Павел/Павла, Федір/Федора, Лев/Льва.
	const oblique = "а у ові еві ом ем ю я і"
	head := slices.Clip(runes[:n-2])
	// Before a final к the vowel drops: Сашок/Сашка, and ек may leave a soft sign: Марек/Марка, Санёк/Санька.
	if last == 'к' && n > 3 && (prev == 'о' || prev == 'е') {
		if prev == 'е' && !strings.ContainsRune("ьйаеиіоуюя", runes[n-3]) {
			add(append(slices.Clip(head), 'ь', last), oblique)
		}
		add(append(head, last), oblique)
		return
	}
	switch prev {
	case 'е':
		add(append(head, last), oblique)
		// Лев alone takes a soft sign: Льва. Elsewhere it makes another name, as Ольга of Олег.
		if string(runes) == "лев" {
			add(append(head, 'ь', last), oblique)
		}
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
