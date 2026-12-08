package modules

import (
	"strconv"
	"strings"

	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
)

// birthdayDate is a month (1 to 12) and a day. The year of a typed date is never kept.
type birthdayDate struct {
	month, day int
}

// birthdayParseOutcome says how a typed date was read.
type birthdayParseOutcome int

const (
	// birthdayInvalid is the zero value: the text is no date, or names a date that exists in no year.
	birthdayInvalid birthdayParseOutcome = iota
	// birthdayParsed is an unambiguous date.
	birthdayParsed
	// birthdayAmbiguous is a numeric date that reads as day then month and as month then day alike (03/04).
	birthdayAmbiguous
)

// birthdayEnglishMonths maps each English month name and abbreviation to its month. The group's own language
// is looked up after it, so a local spelling never overrides an English one.
var birthdayEnglishMonths = map[string]int{
	"january": 1, "jan": 1,
	"february": 2, "feb": 2,
	"march": 3, "mar": 3,
	"april": 4, "apr": 4,
	"may":  5,
	"june": 6, "jun": 6,
	"july": 7, "jul": 7,
	"august": 8, "aug": 8,
	"september": 9, "sep": 9, "sept": 9,
	"october": 10, "oct": 10,
	"november": 11, "nov": 11,
	"december": 12, "dec": 12,
}

// birthdayYearDigits is the length of a year token.
const birthdayYearDigits = 4

// birthdayParse reads a member's typed date. local holds the group's month names, index 0 for January, each
// lower-cased. Only an unambiguous date is accepted: a numeric date whose two parts are both at most 12 and
// differ (03/04) is birthdayAmbiguous, and anything that is not a date, or exists in no year, is
// birthdayInvalid. A year, when present, is read and discarded. Every parsed result passes birthdays.ValidDate.
func birthdayParse(raw string, local [12][]string) (birthdayDate, birthdayParseOutcome) {
	text := strings.Join(strings.Fields(strings.ToLower(raw)), " ")
	text = strings.TrimRight(text, ".,")
	if text == "" {
		return birthdayDate{}, birthdayInvalid
	}
	var (
		date    birthdayDate
		outcome birthdayParseOutcome
	)
	if strings.Contains(text, " ") || strings.Contains(text, ",") || !birthdayNumericShape(text) {
		date, outcome = birthdayParseNamed(text, local)
	} else {
		date, outcome = birthdayParseNumeric(text)
	}
	if outcome == birthdayParsed && !birthdays.ValidDate(date.month, date.day) {
		return birthdayDate{}, birthdayInvalid
	}
	return date, outcome
}

// birthdayNumericShape reports whether text is only digits and the separators - . /, with at least one separator.
func birthdayNumericShape(text string) bool {
	sep := false
	for _, r := range text {
		switch {
		case r >= '0' && r <= '9':
		case r == '-' || r == '.' || r == '/':
			sep = true
		default:
			return false
		}
	}
	return sep
}

// birthdayDigits reads s as 1 to maxLen ASCII digits.
func birthdayDigits(s string, maxLen int) (int, bool) {
	if s == "" || len(s) > maxLen {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// birthdaySplitNumeric splits a numeric token on its one separator character.
func birthdaySplitNumeric(text string) []string {
	var sep rune
	for _, r := range text {
		if r == '-' || r == '.' || r == '/' {
			if sep != 0 && sep != r {
				return nil
			}
			sep = r
		}
	}
	return strings.Split(text, string(sep))
}

// birthdayParseNumeric reads YYYY-MM-DD, D.M, M/D and the same with a trailing year of two or four digits.
func birthdayParseNumeric(text string) (birthdayDate, birthdayParseOutcome) {
	parts := birthdaySplitNumeric(text)
	switch {
	case len(parts) == 3 && len(parts[0]) == birthdayYearDigits:
		if _, ok := birthdayDigits(parts[0], birthdayYearDigits); !ok {
			return birthdayDate{}, birthdayInvalid
		}
		month, okMonth := birthdayDigits(parts[1], 2)
		day, okDay := birthdayDigits(parts[2], 2)
		if !okMonth || !okDay || month < 1 || month > 12 {
			return birthdayDate{}, birthdayInvalid
		}
		return birthdayDate{month: month, day: day}, birthdayParsed
	case len(parts) == 2 || len(parts) == 3:
		if len(parts) == 3 && len(parts[2]) != 2 && len(parts[2]) != birthdayYearDigits {
			return birthdayDate{}, birthdayInvalid
		}
		if len(parts) == 3 {
			if _, ok := birthdayDigits(parts[2], birthdayYearDigits); !ok {
				return birthdayDate{}, birthdayInvalid
			}
		}
		first, okFirst := birthdayDigits(parts[0], 2)
		second, okSecond := birthdayDigits(parts[1], 2)
		if !okFirst || !okSecond {
			return birthdayDate{}, birthdayInvalid
		}
		return birthdayOrder(first, second)
	}
	return birthdayDate{}, birthdayInvalid
}

// birthdayOrder decides day then month or month then day for two numeric parts: the part above 12 is the day,
// two equal parts at most 12 are both, and two different parts both at most 12 are ambiguous.
func birthdayOrder(first, second int) (birthdayDate, birthdayParseOutcome) {
	switch {
	case first < 1 || second < 1:
		return birthdayDate{}, birthdayInvalid
	case first > 12 && second <= 12:
		return birthdayDate{month: second, day: first}, birthdayParsed
	case second > 12 && first <= 12:
		return birthdayDate{month: first, day: second}, birthdayParsed
	case first <= 12 && second <= 12 && first == second:
		return birthdayDate{month: first, day: second}, birthdayParsed
	case first <= 12 && second <= 12:
		return birthdayDate{}, birthdayAmbiguous
	}
	return birthdayDate{}, birthdayInvalid
}

// birthdayParseNamed reads dates with a month name. It is filled in by the next change; until then a text with a
// month name is read as no date.
func birthdayParseNamed(text string, local [12][]string) (birthdayDate, birthdayParseOutcome) {
	_, _ = text, local
	return birthdayDate{}, birthdayInvalid
}
