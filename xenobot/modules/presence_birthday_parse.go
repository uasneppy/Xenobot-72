package modules

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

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

// birthdayConnectors are the words that join the parts of a written date and carry no part of it: "14 de marzo de 1990"
// (es, pt), "14 del" and "14th of March". They are dropped before the tokens are counted, so the form the bot itself
// writes back ("{day} de {month}") is accepted as typed.
var birthdayConnectors = map[string]bool{"de": true, "del": true, "of": true}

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
		return birthdayParseISO(parts)
	case len(parts) == 2 || len(parts) == 3:
		return birthdayParseOrdered(parts)
	}
	return birthdayDate{}, birthdayInvalid
}

// birthdayParseISO reads the parts of YYYY-MM-DD: the year is checked for shape only and discarded.
func birthdayParseISO(parts []string) (birthdayDate, birthdayParseOutcome) {
	if _, ok := birthdayDigits(parts[0], birthdayYearDigits); !ok {
		return birthdayDate{}, birthdayInvalid
	}
	month, okMonth := birthdayDigits(parts[1], 2)
	day, okDay := birthdayDigits(parts[2], 2)
	if !okMonth || !okDay || month < 1 || month > 12 {
		return birthdayDate{}, birthdayInvalid
	}
	return birthdayDate{month: month, day: day}, birthdayParsed
}

// birthdayParseOrdered reads two parts, or three with a year of two or four digits last, whose order (day then
// month, or month then day) is decided by birthdayOrder.
func birthdayParseOrdered(parts []string) (birthdayDate, birthdayParseOutcome) {
	if len(parts) == 3 {
		if year := parts[2]; len(year) != 2 && len(year) != birthdayYearDigits {
			return birthdayDate{}, birthdayInvalid
		}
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

// birthdayDayToken reads a day of one or two digits with an optional st, nd, rd, th or . suffix.
func birthdayDayToken(token string) (int, bool) {
	token = strings.TrimSuffix(token, ".")
	for _, suffix := range []string{"st", "nd", "rd", "th"} {
		if strings.HasSuffix(token, suffix) {
			token = strings.TrimSuffix(token, suffix)
			break
		}
	}
	return birthdayDigits(token, 2)
}

// birthdayMonthToken finds a month by its exact lower-cased name: English first, then the group's language.
func birthdayMonthToken(token string, local [12][]string) (int, bool) {
	token = strings.TrimSuffix(token, ".")
	if token == "" {
		return 0, false
	}
	if month, ok := birthdayEnglishMonths[token]; ok {
		return month, true
	}
	for i, names := range local {
		for _, name := range names {
			if name == token {
				return i + 1, true
			}
		}
	}
	return 0, false
}

// birthdayParseNamed reads two or three tokens, connector words such as "de" and "of" aside: a day, a month name and an
// optional four-digit year, the day and the month in either order.
func birthdayParseNamed(text string, local [12][]string) (birthdayDate, birthdayParseOutcome) {
	tokens := strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || r == ',' })
	tokens = slices.DeleteFunc(tokens, func(token string) bool { return birthdayConnectors[token] })
	if len(tokens) == 3 {
		if _, ok := birthdayDigits(tokens[2], birthdayYearDigits); !ok || len(tokens[2]) != birthdayYearDigits {
			return birthdayDate{}, birthdayInvalid
		}
		tokens = tokens[:2]
	}
	if len(tokens) != 2 {
		return birthdayDate{}, birthdayInvalid
	}
	for _, order := range [][2]int{{0, 1}, {1, 0}} {
		day, okDay := birthdayDayToken(tokens[order[0]])
		month, okMonth := birthdayMonthToken(tokens[order[1]], local)
		if okDay && okMonth {
			return birthdayDate{month: month, day: day}, birthdayParsed
		}
	}
	return birthdayDate{}, birthdayInvalid
}
