// Package wordmatch reads the entries an admin types for the list of blocked words, shows them and
// finds them in a text. An entry is one word or a phrase in quotes. It matches whole words; a star at
// an edge opens that edge. It has no access to the database or to Telegram.
package wordmatch

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/lookalike"
)

// The match modes of an entry, as the blacklists.match_mode column stores them.
const (
	// Anywhere is a word stored before whole words existed: it matches inside other words too.
	Anywhere = 0
	// LeftClosed and RightClosed say that no word may go on past that edge of the entry.
	LeftClosed  = 1
	RightClosed = 2
	// Listed is set on every entry stored since.
	Listed = 4
	// Whole is an entry typed without a star.
	Whole = Listed | LeftClosed | RightClosed
)

// ValidMode reports whether mode is one an entry can be stored with.
func ValidMode(mode int) bool {
	return mode == Anywhere || (mode >= Listed && mode <= Whole)
}

// Entry is one blocked word or phrase: the text without its stars and quotes, lower-cased, and how its
// edges match.
type Entry struct {
	Word string
	Mode int
}

// quotePairs lists what may open a phrase and what closes it. Shown uses the first pair it can.
var quotePairs = []struct {
	open    rune
	closers string
}{
	{'"', `"`},
	{'«', "»"},
	{'\u201c', "\u201d"},       // “ ”
	{'\u201e', "\u201c\u201d"}, // „ “ and „ ”
}

// closersOf returns the characters that close the quote text starts with, "" when it starts with none.
func closersOf(text string) (closers string, size int) {
	first, size := utf8.DecodeRuneInString(text)
	for _, pair := range quotePairs {
		if pair.open == first {
			return pair.closers, size
		}
	}
	return "", 0
}

// Split cuts a typed text into entries, each as typed: words between white space, and phrases in quotes,
// with the stars that stand right before or after the quotes. A phrase may go over several lines. A quote
// that is never closed holds the rest of its line, so a forgotten quote never blocks the phrase's single
// words.
func Split(text string) []string {
	var tokens []string
	for {
		text = strings.TrimLeftFunc(text, unicode.IsSpace)
		if text == "" {
			return tokens
		}
		end := tokenEnd(text)
		tokens = append(tokens, text[:end])
		text = text[end:]
	}
}

func tokenEnd(text string) int {
	body := len(text) - len(strings.TrimLeft(text, "*"))
	closers, size := closersOf(text[body:])
	if closers == "" {
		if space := strings.IndexFunc(text, unicode.IsSpace); space >= 0 {
			return space
		}
		return len(text)
	}
	opener := text[body : body+size]
	body += size
	line, _, _ := strings.Cut(text[body:], "\n")
	closing := strings.IndexAny(line, closers)
	if closing < 0 {
		closing = laterClosing(text[body:], opener, closers)
	}
	if closing < 0 {
		return body + len(strings.TrimRightFunc(line, unicode.IsSpace))
	}
	_, size = utf8.DecodeRuneInString(text[body+closing:])
	end := body + closing + size
	return len(text) - len(strings.TrimLeft(text[end:], "*"))
}

// laterClosing is where a phrase that is not closed on its first line is closed on a later one, -1 for
// nowhere: the next quote of its pair must close and not open, and a quote after white space opens.
func laterClosing(text, opener, closers string) int {
	next := strings.IndexAny(text, opener+closers)
	if next < 0 {
		return -1
	}
	quote, _ := utf8.DecodeRuneInString(text[next:])
	before, _ := utf8.DecodeLastRuneInString(text[:next])
	if !strings.ContainsRune(closers, quote) || unicode.IsSpace(before) {
		return -1
	}
	return next
}

// Parse reads one typed entry. Word is empty when nothing but stars and quotes was typed.
func Parse(token string) Entry {
	e := Entry{Word: strings.ToLower(Collapse(token)), Mode: Whole}
	for {
		word := strings.TrimSpace(e.Word)
		if strings.HasPrefix(word, "*") {
			e.Mode &^= LeftClosed
		}
		if strings.HasSuffix(word, "*") {
			e.Mode &^= RightClosed
		}
		word = strings.TrimSpace(strings.Trim(word, "*"))
		if closers, size := closersOf(word); closers != "" {
			word = word[size:]
			if last, size := utf8.DecodeLastRuneInString(word); strings.ContainsRune(closers, last) {
				word = word[:len(word)-size]
			}
		}
		if word == e.Word {
			return e
		}
		e.Word = word
	}
}

// Shown is the entry as a list shows it and as it can be typed again: a star at each open edge, quotes
// around a phrase.
func (e Entry) Shown() string {
	shown := e.Word
	if e.Mode&LeftClosed == 0 {
		shown = "*" + shown
	}
	if e.Mode&RightClosed == 0 {
		shown += "*"
	}
	if !strings.Contains(e.Word, " ") {
		return shown
	}
	for _, pair := range quotePairs {
		if !strings.ContainsAny(e.Word, pair.closers) {
			closer, _ := utf8.DecodeRuneInString(pair.closers)
			return string(pair.open) + shown + string(closer)
		}
	}
	return shown
}

// blanks look like a space without being white space: the blank Braille pattern and the Hangul fillers.
const blanks = "\u2800\u115f\u1160\u3164\uffa0"

// Views returns text as an entry is looked for in it: collapsed, and once more with blanks as spaces when
// it holds any, so they neither join a word to its neighbours nor break a phrase.
func Views(text string) []string {
	views := []string{Collapse(text)}
	if strings.ContainsAny(text, blanks) {
		views = append(views, strings.Join(strings.FieldsFunc(text, func(r rune) bool {
			return unicode.IsSpace(r) || strings.ContainsRune(blanks, r)
		}), " "))
	}
	return views
}

// Collapse turns every run of white space of any kind into one space and drops it at the ends. In and
// Fits expect a text it went through, so a phrase matches over a line break.
func Collapse(text string) string {
	if strings.IndexFunc(text, unicode.IsSpace) < 0 {
		return text
	}
	return strings.Join(strings.Fields(text), " ")
}

// In reports whether the entry stands somewhere in text, a collapsed and lower-cased text: at every place
// the word occurs its closed edges are asked.
func (e Entry) In(text string) bool {
	if e.Word == "" {
		return false
	}
	for from := 0; ; {
		i := strings.Index(text[from:], e.Word)
		if i < 0 {
			return false
		}
		start := from + i
		if e.Fits(text, start, start+len(e.Word)) {
			return true
		}
		from = start + 1
	}
}

// Fits reports whether the entry's closed edges hold for the occurrence text[start:end]. An edge that is
// an invisible character itself, such as a blocked blank character, needs no boundary.
func (e Entry) Fits(text string, start, end int) bool {
	first, _ := utf8.DecodeRuneInString(text[start:end])
	last, _ := utf8.DecodeLastRuneInString(text[start:end])
	if e.Mode&LeftClosed != 0 && !lookalike.Invisible(first) && joined(text[:start], text[start:]) {
		return false
	}
	return e.Mode&RightClosed == 0 || lookalike.Invisible(last) || !joined(text[:end], text[end:])
}

// joined reports whether a word goes on from left into right, two parts of one text that touch. Letters,
// digits and _ make a word, a mark belongs to the letter before it, and an apostrophe is part of a word
// between two letters.
func joined(left, right string) bool {
	last, before := lastRune(left)
	next, after := firstRune(right)
	switch {
	case apostrophe(last):
		last, _ = lastRune(before)
		return letter(last) && letter(next)
	case apostrophe(next):
		next, _ = firstRune(after)
		return letter(last) && letter(next)
	}
	return wordRune(last) && (wordRune(next) || unicode.In(next, unicode.Mn, unicode.Mc))
}

// lastRune is the last visible character of s without its marks, and what stands before it.
func lastRune(s string) (last rune, before string) {
	for s != "" {
		r, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
		if !lookalike.Invisible(r) && !unicode.In(r, unicode.Mn, unicode.Mc) {
			return r, s
		}
	}
	return 0, ""
}

// firstRune is the first visible character of s and what follows it.
func firstRune(s string) (first rune, after string) {
	for s != "" {
		r, size := utf8.DecodeRuneInString(s)
		s = s[size:]
		if !lookalike.Invisible(r) {
			return r, s
		}
	}
	return 0, ""
}

func apostrophe(r rune) bool {
	return r == '\'' || r == '\u2019' || r == '\u02bc'
}

func wordRune(r rune) bool {
	return r == '_' || unicode.IsDigit(r) || letter(r)
}

// letter reports whether r is a letter of a script that puts spaces between words. The others have no
// visible word edges, so their words match anywhere.
func letter(r rune) bool {
	return unicode.IsLetter(r) && !apostrophe(r) && !unicode.In(r, unicode.Han, unicode.Hiragana,
		unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar)
}
