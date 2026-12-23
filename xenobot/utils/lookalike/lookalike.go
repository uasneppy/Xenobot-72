// Package lookalike folds text that was written to get past a word filter: look-alike letters of
// another alphabet, invisible characters inside a word and compatibility letters (full-width,
// mathematical, circled). It imports the standard library and golang.org/x/text only.
//
// The same input always gives the same text, so Fold can be the base of a message fingerprint. It is
// not promised that folding a folded text changes nothing: some sequences of symbols and marks can
// change again. A change to the table or to the rules changes what such a fingerprint means.
package lookalike

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// lookalikes lists the letters that look the same in ordinary fonts in two of the three alphabets,
// in the lower-case or the upper-case form, written lower-case. Each from is folded to its to:
// Cyrillic and Greek to the Latin letter, and Greek to the Cyrillic letter where no Latin one looks
// like it. Greek mu is not here: only the capital Μ looks like a Latin M, so foldSegment maps it
// before lower-casing and "10µg" never reads as "10mg".
var lookalikes = []struct{ from, to string }{
	// Cyrillic, Ukrainian included, to Latin.
	{"а", "a"}, {"в", "b"}, {"е", "e"}, {"ё", "ë"}, {"ѐ", "è"}, {"к", "k"}, {"м", "m"}, {"н", "h"},
	{"о", "o"}, {"р", "p"}, {"с", "c"}, {"т", "t"}, {"у", "y"}, {"х", "x"}, {"і", "i"}, {"ї", "ï"},
	{"ј", "j"}, {"ѕ", "s"}, {"ԁ", "d"}, {"ԛ", "q"}, {"ԝ", "w"}, {"һ", "h"}, {"ӏ", "l"},
	// Greek to Latin.
	{"α", "a"}, {"β", "b"}, {"ε", "e"}, {"ζ", "z"}, {"η", "h"}, {"ι", "i"}, {"κ", "k"},
	{"ν", "v"}, {"ο", "o"}, {"ρ", "p"}, {"τ", "t"}, {"υ", "y"}, {"χ", "x"},
	// Greek to Cyrillic.
	{"γ", "г"}, {"λ", "л"}, {"π", "п"}, {"φ", "ф"},
}

var lookalikeRunes = func() map[rune]rune {
	table := make(map[rune]rune, len(lookalikes))
	for _, pair := range lookalikes {
		from, _ := utf8.DecodeRuneInString(pair.from)
		to, _ := utf8.DecodeRuneInString(pair.to)
		table[from] = to
	}
	return table
}()

// Folded is a text as Fold reads it, with the words that were written disguised.
type Folded struct {
	text string
	// disguised are the byte ranges [start, end) of the disguised words in text, in order.
	disguised [][2]int
}

// Text is the folded text: NFKC, lower case, no invisible characters, look-alike letters as one.
func (f Folded) Text() string { return f.text }

// HasDisguise reports whether any word of the text was written disguised.
func (f Folded) HasDisguise() bool { return len(f.disguised) > 0 }

// Contains reports whether pattern, already folded, occurs in the text over at least one disguised
// word. An occurrence among plainly written words does not count, and an empty pattern never does.
func (f Folded) Contains(pattern string) bool {
	return f.ContainsWhere(pattern, func(string, int, int) bool { return true })
}

// ContainsWhere is Contains for an occurrence that fits accepts too, asked with the folded text and the
// byte range of the occurrence in it.
func (f Folded) ContainsWhere(pattern string, fits func(text string, start, end int) bool) bool {
	if pattern == "" {
		return false
	}
	word := 0
	for from := 0; word < len(f.disguised); {
		i := strings.Index(f.text[from:], pattern)
		if i < 0 {
			return false
		}
		start := from + i
		for word < len(f.disguised) && f.disguised[word][1] <= start {
			word++
		}
		if end := start + len(pattern); word < len(f.disguised) && f.disguised[word][0] < end && fits(f.text, start, end) {
			return true
		}
		from = start + 1
	}
	return false
}

// Fold reads s for matching. A word is a run of letters, marks, digits and invisible characters.
// It is disguised when its letters come from two of the Latin, Cyrillic and Greek alphabets, when
// an invisible character stands between two of its letters, or when NFKC turns one of its letters
// into another letter. Accents are not a disguise.
func Fold(s string) Folded {
	if isASCII(s) {
		return Folded{text: strings.ToLower(s)}
	}
	var (
		out       strings.Builder
		disguised [][2]int
		start     int
		inWord    bool
	)
	out.Grow(len(s))
	flush := func(end int) {
		if start == end {
			return
		}
		from := out.Len()
		segment := s[start:end]
		out.WriteString(foldSegment(segment))
		if inWord && disguisedWord(segment) {
			disguised = append(disguised, [2]int{from, out.Len()})
		}
		start = end
	}
	for i, r := range s {
		if part := wordRune(r); part != inWord {
			flush(i)
			inWord = part
		}
	}
	flush(len(s))
	return Folded{text: out.String(), disguised: disguised}
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// Invisible reports whether r shows nothing: format and default-ignorable characters (the soft
// hyphen, zero-width characters, variation selectors, fillers) and the blank Braille pattern.
func Invisible(r rune) bool {
	return r == '\u2800' || unicode.Is(unicode.Cf, r) ||
		unicode.Is(unicode.Variation_Selector, r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r)
}

// asLetter returns the letter r reads as: r itself, or the single letter NFKC turns a symbol into
// (a circled letter). Signs that expand to several letters (™, №) are not letters.
func asLetter(r rune) (rune, bool) {
	if unicode.IsLetter(r) {
		return r, true
	}
	if r < utf8.RuneSelf || !unicode.IsSymbol(r) {
		return 0, false
	}
	n := norm.NFKC.String(string(r))
	letter, size := utf8.DecodeRuneInString(n)
	return letter, size == len(n) && unicode.IsLetter(letter)
}

// wordRune reports whether r can be part of a word. U+02BC, the Ukrainian apostrophe, is a letter
// to Unicode and ends a word here like the other apostrophes ("Telegramʼу" is two words).
func wordRune(r rune) bool {
	if r == '\u02bc' {
		return false
	}
	if unicode.IsMark(r) || unicode.IsNumber(r) || Invisible(r) {
		return true
	}
	_, letter := asLetter(r)
	return letter
}

func foldSegment(segment string) string {
	visible := strings.Map(func(r rune) rune {
		if Invisible(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(segment, string(utf8.RuneError)))
	mapped := strings.Map(func(r rune) rune {
		if to, ok := lookalikeRunes[r]; ok {
			return to
		}
		return r
	}, strings.ToLower(strings.ReplaceAll(norm.NFKC.String(visible), "\u039c", "m")))
	// A mark after a mapped letter can now compose with it.
	return norm.NFKC.String(mapped)
}

// alphabetOf is one bit for each of the three alphabets, 0 for any other letter.
func alphabetOf(r rune) int {
	switch {
	case unicode.Is(unicode.Latin, r):
		return 1
	case unicode.Is(unicode.Cyrillic, r):
		return 2
	case unicode.Is(unicode.Greek, r):
		return 4
	}
	return 0
}

func disguisedWord(word string) bool {
	alphabets, letterSeen, gap := 0, false, false
	for _, r := range word {
		switch {
		case Invisible(r):
			gap = letterSeen
			continue
		case unicode.IsMark(r):
			continue
		case r >= 0x0400 && r <= 0x045f:
			// The basic Cyrillic letters: nothing to normalise.
			if gap {
				return true
			}
			letterSeen = true
			alphabets |= alphabetOf(r)
			continue
		}
		letter, ok := asLetter(r)
		if !ok {
			letterSeen, gap = false, false
			continue
		}
		if gap || (r >= utf8.RuneSelf && norm.NFKD.String(string(r)) != norm.NFD.String(string(r))) {
			return true
		}
		letterSeen = true
		for _, base := range norm.NFKC.String(string(letter)) {
			alphabets |= alphabetOf(base)
		}
	}
	// More than one bit set: letters of two alphabets.
	return alphabets&(alphabets-1) != 0
}
