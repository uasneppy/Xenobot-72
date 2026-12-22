// Package wordrank ranks short texts against a query by shared words (BM25), with a crude stem so
// that other word endings, Ukrainian case endings included, still match. It imports the standard
// library only and knows nothing of who calls it.
package wordrank

import (
	"math"
	"slices"
	"unicode"
	"unicode/utf8"
)

const (
	minRunes  = 3
	stemRunes = 5
	// Two long words whose stems differ only by up to stemSlack trailing runes are one word.
	stemSlack = 2
	k1        = 1.2
	lengthW   = 0.75
	// A query word is rare when at most max(rareDocs, rarePercent of the documents) hold it.
	rareDocs    = 2
	rarePercent = 2
)

// Tokens splits s into words of letters and digits: lower case, at least 3 runes, and a word of
// more than 5 runes cut to its first max(5, length-3). A token with a digit (a number, a code) is
// never cut.
func Tokens(s string) []string {
	var out []string
	eachToken(s, make([]byte, 0, 64), func(tok []byte) { out = append(out, string(tok)) })
	return out
}

// eachToken calls fn with every token of s. The token lives in buf and is only valid during the
// call, so a caller that only looks it up allocates nothing.
func eachToken(s string, buf []byte, fn func(tok []byte)) {
	buf = buf[:0]
	runes, digit := 0, false
	// ends and five remember byte lengths of the token, to stem it without a second pass.
	var ends [3]int
	var five int
	flush := func() {
		if runes >= minRunes {
			tok := buf
			if runes > stemRunes && !digit {
				if runes-3 > stemRunes {
					tok = buf[:ends[runes%3]]
				} else {
					tok = buf[:five]
				}
			}
			fn(tok)
		}
		buf, runes, digit = buf[:0], 0, false
	}
	for _, r := range s {
		r, part, isDigit := class(r)
		if !part {
			flush()
			continue
		}
		digit = digit || isDigit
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
}

type docStat struct {
	index  int
	length int
	counts []int
}

// termSet holds the query's stems, numbered in full, and their shortened forms in short.
type termSet struct{ full, short map[string]int }

func queryTerms(query string) termSet {
	set := termSet{full: map[string]int{}, short: map[string]int{}}
	for _, tok := range Tokens(query) {
		if _, skip := common[tok]; skip {
			continue
		}
		if _, ok := set.full[tok]; ok {
			continue
		}
		term := len(set.full)
		set.full[tok] = term
		for cut, i := []byte(tok), 0; i < stemSlack; i++ {
			if cut = shorten(cut); cut == nil {
				break
			}
			set.short[string(cut)] = term
		}
	}
	return set
}

// shorten drops the last rune of a stem, or returns nil when fewer than stemRunes would be left.
func shorten(tok []byte) []byte {
	_, size := utf8.DecodeLastRune(tok)
	if tok = tok[:len(tok)-size]; utf8.RuneCount(tok) < stemRunes {
		return nil
	}
	return tok
}

// find returns the query term a document's token stands for.
func (set termSet) find(tok []byte) (int, bool) {
	if term, ok := set.full[string(tok)]; ok {
		return term, true
	}
	if term, ok := set.short[string(tok)]; ok {
		return term, true
	}
	for i := 0; i < stemSlack; i++ {
		if tok = shorten(tok); tok == nil {
			break
		}
		if term, ok := set.full[string(tok)]; ok {
			return term, true
		}
	}
	return 0, false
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
		eachToken(doc, buf, func(tok []byte) {
			length++
			term, ok := terms.find(tok)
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
