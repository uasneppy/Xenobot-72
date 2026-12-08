package modules

import "testing"

// TestBirthdayParse holds the date grammar: unambiguous numeric and named dates in English and the group's own
// language parse to a month and day with the year discarded, a numeric date that reads two ways is ambiguous, and
// anything that is not a date or exists in no year is invalid.
func TestBirthdayParse(t *testing.T) {
	ukrainian := [12][]string{2: {"березня", "березень", "бер"}}
	shadow := [12][]string{3: {"mar", "квітня"}}
	spanish := [12][]string{2: {"marzo", "mar"}}
	portuguese := [12][]string{2: {"março", "marco", "mar"}}
	cases := []struct {
		name  string
		input string
		local [12][]string
		month int
		day   int
		want  birthdayParseOutcome
	}{
		{"day then month name", "14 March", [12][]string{}, 3, 14, birthdayParsed},
		{"month name then day", "March 14", [12][]string{}, 3, 14, birthdayParsed},
		{"abbreviation after the day", "14 mar", [12][]string{}, 3, 14, birthdayParsed},
		{"abbreviation before the day", "mar 14", [12][]string{}, 3, 14, birthdayParsed},
		{"ordinal and year", "14th March 1990", [12][]string{}, 3, 14, birthdayParsed},
		{"month, day, comma and year", "March 14, 1990", [12][]string{}, 3, 14, birthdayParsed},
		{"first of January", "1st January", [12][]string{}, 1, 1, birthdayParsed},
		{"sept", "sept 9", [12][]string{}, 9, 9, birthdayParsed},
		{"upper case and extra spaces", "  14   MARCH ", [12][]string{}, 3, 14, birthdayParsed},
		{"day first with dots", "14.03", [12][]string{}, 3, 14, birthdayParsed},
		{"month first with a slash", "03/14", [12][]string{}, 3, 14, birthdayParsed},
		{"iso date", "2000-03-14", [12][]string{}, 3, 14, birthdayParsed},
		{"day first with a year", "14.03.2000", [12][]string{}, 3, 14, birthdayParsed},
		{"day first with a short year", "14.03.00", [12][]string{}, 3, 14, birthdayParsed},
		{"equal parts", "05/05", [12][]string{}, 5, 5, birthdayParsed},
		{"first of January numerically", "1/1", [12][]string{}, 1, 1, birthdayParsed},
		{"29 February by name", "29 Feb", [12][]string{}, 2, 29, birthdayParsed},
		{"29 February in a common year", "29.02.2001", [12][]string{}, 2, 29, birthdayParsed},
		{"trailing full stop", "14.03.", [12][]string{}, 3, 14, birthdayParsed},
		{"local genitive", "14 березня", ukrainian, 3, 14, birthdayParsed},
		{"local month first", "Березня 14", ukrainian, 3, 14, birthdayParsed},
		{"local abbreviation", "14 бер", ukrainian, 3, 14, birthdayParsed},
		{"English names still work with a local table", "14 March", ukrainian, 3, 14, birthdayParsed},
		{"a local name never overrides an English one", "14 mar", shadow, 3, 14, birthdayParsed},
		{"spanish form the bot writes back", "14 de marzo", spanish, 3, 14, birthdayParsed},
		{"spanish form with a year", "14 de marzo de 1990", spanish, 3, 14, birthdayParsed},
		{"spanish del", "14 de marzo del 1990", spanish, 3, 14, birthdayParsed},
		{"portuguese form with a year", "14 de março de 1990", portuguese, 3, 14, birthdayParsed},
		{"english of", "14th of March", [12][]string{}, 3, 14, birthdayParsed},
		{"month, ordinal, comma and year", "March 14th, 1990", [12][]string{}, 3, 14, birthdayParsed},
		{"a local name of another month", "14 квітня", shadow, 4, 14, birthdayParsed},

		{"ambiguous slash", "03/04", [12][]string{}, 0, 0, birthdayAmbiguous},
		{"ambiguous dots with a year", "4.3.1999", [12][]string{}, 0, 0, birthdayAmbiguous},
		{"ambiguous short", "1/2", [12][]string{}, 0, 0, birthdayAmbiguous},

		{"31 April", "31 April", [12][]string{}, 0, 0, birthdayInvalid},
		{"30 February numerically", "30.02", [12][]string{}, 0, 0, birthdayInvalid},
		{"31 April numerically", "31.04", [12][]string{}, 0, 0, birthdayInvalid},
		{"both parts above 12", "13/13", [12][]string{}, 0, 0, birthdayInvalid},
		{"a zero part", "0.3", [12][]string{}, 0, 0, birthdayInvalid},
		{"a month name alone", "march", [12][]string{}, 0, 0, birthdayInvalid},
		{"empty", "", [12][]string{}, 0, 0, birthdayInvalid},
		{"blank", "   ", [12][]string{}, 0, 0, birthdayInvalid},
		{"words", "foo bar", [12][]string{}, 0, 0, birthdayInvalid},
		{"two day tokens", "14 14", [12][]string{}, 0, 0, birthdayInvalid},
		{"a trailing word", "14 March 1990 extra", [12][]string{}, 0, 0, birthdayInvalid},
		{"a year that is not four digits", "14 March 199", [12][]string{}, 0, 0, birthdayInvalid},
		{"mixed separators", "14.03/2000", [12][]string{}, 0, 0, birthdayInvalid},
		{"iso with a month above 12", "2000-13-01", [12][]string{}, 0, 0, birthdayInvalid},
		{"iso with an impossible day", "2000-02-30", [12][]string{}, 0, 0, birthdayInvalid},
		{"a three-digit part", "140.03", [12][]string{}, 0, 0, birthdayInvalid},
		{"a day above 31", "32 March", [12][]string{}, 0, 0, birthdayInvalid},
		{"a connector alone", "de", [12][]string{}, 0, 0, birthdayInvalid},
		{"a connector between two unknown words", "foo de bar", [12][]string{}, 0, 0, birthdayInvalid},
		{"connectors with no month", "14 de de", spanish, 0, 0, birthdayInvalid},
		{"a local name without a table", "14 березня", [12][]string{}, 0, 0, birthdayInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			date, outcome := birthdayParse(c.input, c.local)
			if outcome != c.want {
				t.Fatalf("birthdayParse(%q) outcome = %d, want %d", c.input, outcome, c.want)
			}
			if outcome == birthdayParsed && (date.month != c.month || date.day != c.day) {
				t.Fatalf("birthdayParse(%q) = %d/%d, want %d/%d", c.input, date.month, date.day, c.month, c.day)
			}
			if outcome != birthdayParsed && date != (birthdayDate{}) {
				t.Fatalf("birthdayParse(%q) returned a date %+v with outcome %d", c.input, date, outcome)
			}
		})
	}
}
