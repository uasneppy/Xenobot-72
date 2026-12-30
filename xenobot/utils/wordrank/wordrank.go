// Package wordrank ranks short texts against a query by shared words (BM25), with a crude stem so
// that other word endings, Ukrainian case endings included, still match. It imports the standard
// library only and knows nothing of who calls it.
package wordrank

import (
	"bytes"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	minRunes  = 3
	stemRunes = 5
	// Two Cyrillic words are also one when a stem of at least slackRunes runes starts the other,
	// at most stemSlack runes shorter, and the whole words part only in their last stemSlack runes.
	stemSlack  = 2
	slackRunes = 6
	k1         = 1.2
	lengthW    = 0.75
	// A query word is rare when at most max(rareDocs, rarePercent of the documents) hold it.
	rareDocs    = 2
	rarePercent = 2
	// It is recurring when at most max(recurringDocs, recurringPercent of the documents) hold it: a topic
	// that comes back, still telling its documents apart.
	recurringDocs    = 3
	recurringPercent = 5
)

// Tokens splits s into words of letters and digits: lower case, at least 3 runes, apostrophes
// between letters dropped, and a word of more than 5 runes cut to its first max(5, length-3). A stem
// of at most 5 runes then loses a trailing Cyrillic vowel, й or ь while 3 runes remain, and a word
// of at most 5 runes a two-letter ending such as ою or ей, so that short names match across cases. A
// token with a digit (a number, a code) is never cut.
func Tokens(s string) []string {
	var out []string
	eachToken(s, make([]byte, 0, 64), func(_, stem []byte) { out = append(out, string(stem)) })
	return out
}

// eachToken calls fn with every token of s: the whole word and its stem. Both live in buf and are
// only valid during the call, so a caller that only looks them up allocates nothing.
func eachToken(s string, buf []byte, fn func(word, stem []byte)) {
	buf = buf[:0]
	runes, digit := 0, false
	var last rune
	// ends and five remember byte lengths of the token, to stem it without a second pass.
	var ends [3]int
	var five int
	flush := func() {
		if runes >= minRunes {
			stem := buf
			if !digit {
				stem = stemOf(buf, runes, ends[runes%3], five)
			}
			fn(buf, stem)
		}
		buf, runes, digit = buf[:0], 0, false
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if apostrophe(r) {
			next, _ := utf8.DecodeRuneInString(s[i:])
			switch {
			case runes == 0 || !unicode.IsLetter(last) || !unicode.IsLetter(next) || apostrophe(next):
				flush()
			case possessive(last, s[i:]):
				flush()
				i++
			}
			continue
		}
		r, part, isDigit := class(r)
		if !part {
			flush()
			continue
		}
		digit, last = digit || isDigit, r
		// ends[i%3] holds the length before rune i, so at the end ends[runes%3] is the length
		// without the last 3 runes.
		ends[runes%3] = len(buf)
		buf = utf8.AppendRune(buf, r)
		runes++
		if runes == stemRunes {
			five = len(buf)
		}
	}
	flush()
}

// stemOf cuts a word of the given number of runes: less3 and five are its byte lengths without its
// last 3 runes and at its fifth rune.
func stemOf(word []byte, runes, less3, five int) []byte {
	stem, n := word, runes
	if n > stemRunes {
		if n-3 > stemRunes {
			stem, n = word[:less3], n-3
		} else {
			stem, n = word[:five], stemRunes
		}
	}
	if n > stemRunes || n <= minRunes {
		return stem
	}
	end, size := utf8.DecodeLastRune(stem)
	switch {
	case runes <= stemRunes && runes-2 >= minRunes && endingPair(stem):
		_, before := utf8.DecodeLastRune(stem[:len(stem)-size])
		return stem[:len(stem)-size-before]
	case softEnding(end):
		return stem[:len(stem)-size]
	}
	return stem
}

// apostrophe reports whether r is one of the ways an apostrophe is typed (U+02BC is a letter to
// Unicode, so it is named here before the letters are).
func apostrophe(r rune) bool { return r == '\'' || r == '’' || r == 'ʼ' }

// possessive reports whether rest, which follows an apostrophe after last, is the English "'s" that
// ends a word: it is dropped whole, so that "John's" still reads "john".
func possessive(last rune, rest string) bool {
	if last >= 0x250 || (rest[0] != 's' && rest[0] != 'S') {
		return false
	}
	after, _ := utf8.DecodeRuneInString(rest[1:])
	return !unicode.IsLetter(after) && !unicode.IsNumber(after)
}

// softEnding reports a letter that Ukrainian and Russian case endings change: a vowel, й or ь.
func softEnding(r rune) bool { return strings.ContainsRune("аеєиіїоуюяыэёйь", r) }

// endingPair reports a word that ends in a two-letter instrumental or genitive ending: ою, ею, єю,
// ой, ей, єм, ём, and ем after и (Юрием).
func endingPair(word []byte) bool {
	last, size := utf8.DecodeLastRune(word)
	prev, before := utf8.DecodeLastRune(word[:len(word)-size])
	switch last {
	case 'ю':
		return prev == 'о' || prev == 'е' || prev == 'є'
	case 'й':
		return prev == 'о' || prev == 'е'
	case 'м':
		if prev == 'е' {
			third, _ := utf8.DecodeLastRune(word[:len(word)-size-before])
			return third == 'и'
		}
		return prev == 'є' || prev == 'ё'
	}
	return false
}

// class lower-cases r and says whether it belongs to a word and whether it is a digit. ASCII and
// the basic Cyrillic letters are read without the Unicode tables: they are most of every text.
func class(r rune) (lower rune, part, digit bool) {
	switch {
	case r < utf8.RuneSelf:
		switch {
		case r >= 'a' && r <= 'z':
			return r, true, false
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A', true, false
		case r >= '0' && r <= '9':
			return r, true, true
		}
		return r, false, false
	case r >= 0x430 && r <= 0x45f:
		return r, true, false
	case r >= 0x410 && r <= 0x42f:
		return r + 0x20, true, false
	case unicode.IsLetter(r) || unicode.IsMark(r):
		return unicode.ToLower(r), true, false
	case unicode.IsNumber(r):
		return r, true, true
	}
	return r, false, false
}

// Hit is one document that shares a word with the query.
type Hit struct {
	// Index is the document's position in the slice given to Rank.
	Index int
	Score float64
	// Rare reports that a shared word is found in at most max(2, 2%) of the documents.
	Rare bool
	// Recurring is Rare with room for a topic that comes back: at most max(3, 5%) of the documents.
	Recurring bool
}

type docStat struct {
	index  int
	length int
	counts []int
}

// termSet holds the query's stems, numbered, and the long Cyrillic ones with their words, grouped
// by their first slackRunes runes.
type termSet struct {
	full map[string]int
	long map[string][]longTerm
}

type longTerm struct {
	term       int
	word, stem []byte
}

func queryTerms(query string) termSet {
	set := termSet{full: map[string]int{}, long: map[string][]longTerm{}}
	eachToken(query, make([]byte, 0, 64), func(word, stem []byte) {
		if _, skip := common[string(word)]; skip {
			return
		}
		if _, ok := set.full[string(stem)]; ok {
			return
		}
		term := len(set.full)
		set.full[string(stem)] = term
		if longCyrillic(stem) {
			key := string(firstRunes(stem, slackRunes))
			set.long[key] = append(set.long[key], longTerm{term: term, word: slices.Clone(word), stem: slices.Clone(stem)})
		}
	})
	return set
}

func longCyrillic(stem []byte) bool {
	first, _ := utf8.DecodeRune(stem)
	return unicode.Is(unicode.Cyrillic, first) && utf8.RuneCount(stem) >= slackRunes
}

// firstRunes is the first n runes of b.
func firstRunes(b []byte, n int) []byte {
	end := 0
	for ; n > 0 && end < len(b); n-- {
		_, size := utf8.DecodeRune(b[end:])
		end += size
	}
	return b[:end]
}

// candidates are the long query terms a long stem can be a form of: one starts the other, so both
// start with the same slackRunes runes. In ordinary text that is a term or two, however long the query.
func (set termSet) candidates(stem []byte) []longTerm {
	return set.long[string(firstRunes(stem, slackRunes))]
}

// find returns the query term a document's word stands for.
func (set termSet) find(word, stem []byte) (int, bool) {
	if term, ok := set.full[string(stem)]; ok {
		return term, true
	}
	if len(set.long) == 0 || len(stem) < 2*slackRunes || !longCyrillic(stem) {
		return 0, false
	}
	for _, t := range set.candidates(stem) {
		short, long := t.stem, stem
		if len(short) > len(long) {
			short, long = long, short
		}
		if bytes.HasPrefix(long, short) && utf8.RuneCount(long)-utf8.RuneCount(short) <= stemSlack &&
			commonRunes(t.word, word) >= min(utf8.RuneCount(t.word), utf8.RuneCount(word))-stemSlack {
			return t.term, true
		}
	}
	return 0, false
}

// commonRunes counts the runes a and b start with alike.
func commonRunes(a, b []byte) int {
	n := 0
	for len(a) > 0 && len(b) > 0 {
		r, size := utf8.DecodeRune(a)
		other, _ := utf8.DecodeRune(b)
		if r != other {
			break
		}
		a, b = a[size:], b[size:]
		n++
	}
	return n
}

// Rank scores docs against query by BM25 over Tokens, best first (ties in document order).
// Very common words of the bot's languages (greetings, thanks, pronouns and the like) are left out
// of the query: in a small group they would pass for rare words. Documents sharing none of the
// remaining words are not returned.
func Rank(query string, docs []string) []Hit {
	terms := queryTerms(query)
	if len(terms.full) == 0 || len(docs) == 0 {
		return nil
	}

	df := make([]int, len(terms.full))
	var found []docStat
	total := 0
	buf := make([]byte, 0, 64)
	for i, doc := range docs {
		length := 0
		var counts []int
		eachToken(doc, buf, func(word, stem []byte) {
			length++
			term, ok := terms.find(word, stem)
			if !ok {
				return
			}
			if counts == nil {
				counts = make([]int, len(terms.full))
			}
			if counts[term] == 0 {
				df[term]++
			}
			counts[term]++
		})
		total += length
		if counts != nil {
			found = append(found, docStat{index: i, length: length, counts: counts})
		}
	}
	if len(found) == 0 {
		return nil
	}

	n := len(docs)
	avg := float64(total) / float64(n)
	rareLimit := max(rareDocs, n*rarePercent/100)
	recurringLimit := max(recurringDocs, n*recurringPercent/100)
	idf := make([]float64, len(terms.full))
	for term, count := range df {
		idf[term] = math.Log(1 + (float64(n-count)+0.5)/(float64(count)+0.5))
	}
	hits := make([]Hit, 0, len(found))
	for _, d := range found {
		hit := Hit{Index: d.index}
		norm := k1 * (1 - lengthW + lengthW*float64(d.length)/avg)
		for term, tf := range d.counts {
			if tf == 0 {
				continue
			}
			hit.Score += idf[term] * float64(tf) * (k1 + 1) / (float64(tf) + norm)
			hit.Rare = hit.Rare || df[term] <= rareLimit
			hit.Recurring = hit.Recurring || df[term] <= recurringLimit
		}
		hits = append(hits, hit)
	}
	slices.SortStableFunc(hits, func(a, b Hit) int {
		switch {
		case a.Score > b.Score:
			return -1
		case a.Score < b.Score:
			return 1
		}
		return 0
	})
	return hits
}
