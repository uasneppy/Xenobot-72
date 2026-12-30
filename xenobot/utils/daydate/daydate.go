// Package daydate finds the past dates a chat message names, in the bot's 8 languages. It reads short messages
// with typos and lower case, and misses a date rather than invent one.
package daydate

import (
	"slices"
	"strings"
	"time"
	"unicode"
)

// Range is whole calendar days, both ends included, each at 00:00 UTC. Near is the day meant most ("two weeks
// ago", a weekday) and is zero when every day of the range counts the same.
type Range struct {
	From, To, Near time.Time
	// ComesSoon marks a day named with no year whose latest occurrence is more than comesSoonAfter days ago:
	// it comes round again within weeks, so it may well be the coming one that is meant.
	ComesSoon bool
}

const maxRanges = 3

// comesSoonAfter is the age past which a day named with no year is about to come round again.
const comesSoonAfter = 300 * 24 * time.Hour

// Find returns at most three past ranges named in text, in the order they are named. today is the caller's
// current date; a date without a year is its most recent past match, and nothing after today is returned.
// Such a date is no past day at all in a sentence about what is to come, or after a deadline word when the
// past match comes round again soon.
func Find(text string, today time.Time) []Range {
	text = strings.Map(normalize, text)
	y, m, d := today.Date()
	words := split(text)
	f := finder{text: text, words: words, used: make([]bool, len(words)), later: make([]uint8, len(words)), today: date(y, m, d)}
	// Each pass leaves alone the words an earlier one took, so the order matters.
	f.numeric()
	f.named()
	// Before ago: "a year ago in summer" is one season, not a month and a season.
	f.seasons()
	f.ago()
	f.weekdays()
	f.bareDays()
	f.periods()
	slices.SortStableFunc(f.found, func(a, b match) int { return a.first - b.first })
	var out []Range
	for _, found := range f.found {
		// "25 грудня в п'ятницю" names one day twice.
		same := func(r Range) bool { return r.From.Equal(found.r.From) && r.To.Equal(found.r.To) }
		if len(out) < maxRanges && !slices.ContainsFunc(out, same) {
			out = append(out, found.r)
		}
	}
	return out
}

type match struct {
	first, last int // word indexes
	r           Range
}

type finder struct {
	text  string
	words []word
	used  []bool
	// later caches, per word, whether its sentence is about what is to come: 0 not read yet, 1 no, 2 yes.
	later []uint8
	today time.Time
	found []match
}

// normalize lowers case, writes Devanagari digits as ASCII ones and every apostrophe the same way.
func normalize(r rune) rune {
	switch {
	case r >= '०' && r <= '९':
		return '0' + r - '०'
	case r == '’' || r == 'ʼ' || r == '‘' || r == '′':
		return '\''
	}
	return unicode.ToLower(r)
}

// word is a run of letters (with their marks), a run of digits, or one other sign.
type word struct {
	s        string
	at, end  int
	num, sig bool
}

func split(text string) []word {
	var out []word
	class := func(i int, r rune) int {
		switch {
		case unicode.IsSpace(r):
			return 0
		case unicode.IsDigit(r):
			return 1
		case unicode.IsLetter(r) || unicode.IsMark(r) || innerApostrophe(text, i, r):
			return 2
		}
		return 3
	}
	start, last := 0, 0
	flush := func(end int) {
		if last == 0 {
			return
		}
		s := text[start:end]
		if last == 2 {
			s = strings.TrimSuffix(apostrophes.Replace(s), "'s")
		}
		out = append(out, word{s: s, at: start, end: end, num: last == 1, sig: last == 3})
	}
	for i, r := range text {
		c := class(i, r)
		if c != last || c == 3 {
			flush(i)
			start, last = i, c
		}
	}
	flush(len(text))
	return out
}

var apostrophes = strings.NewReplacer("`", "'", "´", "'")

// innerApostrophe reports an apostrophe inside a word: "п'ятницю", "l'année", "jum'at".
func innerApostrophe(text string, i int, r rune) bool {
	if r != '\'' && r != '`' && r != '´' {
		return false
	}
	before, after := lastRune(text[:i]), firstRune(text[i+len(string(r)):])
	return unicode.IsLetter(before) && unicode.IsLetter(after)
}

// at returns the word at i, or an empty one outside the message.
func (f *finder) at(i int) word {
	if i < 0 || i >= len(f.words) {
		return word{}
	}
	return f.words[i]
}

// add records a range named by the words first to last; a day still to come is no match.
func (f *finder) add(first, last int, from, to, near time.Time) {
	f.take(first, last)
	if from.After(f.today) {
		return
	}
	if to.After(f.today) {
		to = f.today
	}
	f.found = append(f.found, match{first: first, last: last, r: Range{From: from, To: to, Near: near}})
}

// take keeps the later passes off words that are read already.
func (f *finder) take(first, last int) {
	for i := max(first, 0); i <= last && i < len(f.used); i++ {
		f.used[i] = true
	}
}

func (f *finder) takeAll(words []int) {
	for _, i := range words {
		f.take(i, i)
	}
}

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// monthRange is the first and the last day of a month; m may run outside 1 to 12.
func monthRange(y, m int) (time.Time, time.Time) {
	from := date(y, time.Month(m), 1)
	return from, from.AddDate(0, 1, -1)
}

// day adds one day. year 0 means the most recent past one with that day and month, and back is what a year
// word said about it.
func (f *finder) day(first, last, d, m, year, back int) {
	f.take(first, last)
	if m < 1 || m > 12 || d < 1 || d > 31 || back > 0 {
		return
	}
	// No year written or said: the sentence decides whether the past day is the one meant.
	yearless := year == 0 && back == 0
	if year == 0 && back < 0 {
		year = f.today.Year() + back
	}
	years := []int{year}
	if year == 0 {
		years = years[:0]
		// Eight years back reaches a 29 February even across 2100.
		for y := f.today.Year(); y >= f.today.Year()-8; y-- {
			years = append(years, y)
		}
	}
	for _, y := range years {
		got := date(y, time.Month(m), d)
		if got.Day() != d || got.After(f.today) {
			continue
		}
		soon := yearless && f.today.Sub(got) > comesSoonAfter
		// A number's dot ends a sentence, so both ends of the date are asked about.
		if yearless && (f.future(first) || f.future(last)) || soon && f.afterDeadline(first) {
			return
		}
		f.add(first, last, got, got, time.Time{})
		f.found[len(f.found)-1].r.ComesSoon = soon
		return
	}
}

// afterDeadline reports a deadline word before word i: "на 31 грудня", "by the 5th".
func (f *finder) afterDeadline(i int) bool {
	prev := f.at(i - 1).s
	if prev == "the" {
		prev = f.at(i - 2).s
	}
	return deadline[prev]
}
