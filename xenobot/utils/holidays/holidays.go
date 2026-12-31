// Package holidays is the table of festive days the bot greets a group on, per country. Days of mourning and
// remembrance are left out on purpose. It uses the standard library only.
package holidays

import (
	"slices"
	"time"
)

// Holiday is one festive day. Name is English, for the prompt and tests.
type Holiday struct {
	Name    string
	NewYear bool
}

// Countries lists the supported country codes, in the order of the settings page.
var Countries = []string{"ua", "pl", "de", "cz", "gb", "us", "ca", "fr", "es", "pt", "br"}

// names holds the English country names the prompt uses.
var names = map[string]string{
	"ua": "Ukraine", "pl": "Poland", "de": "Germany", "cz": "Czechia", "gb": "the United Kingdom",
	"us": "the United States", "ca": "Canada", "fr": "France", "es": "Spain", "pt": "Portugal", "br": "Brazil",
}

// Valid reports whether code is a supported country.
func Valid(code string) bool { return slices.Contains(Countries, code) }

// Name returns the English name of the country, or "" for an unknown code.
func Name(code string) string { return names[code] }

// On returns the country's festive days on that date, or nil on an ordinary day or for an unknown code.
func On(code string, year int, month time.Month, day int) []Holiday {
	if !Valid(code) {
		return nil
	}
	var out []Holiday
	if month == time.January && day == 1 {
		out = append(out, Holiday{Name: "New Year", NewYear: true})
	}
	for _, r := range rules[code] {
		if d := r.date(year); d.Month() == month && d.Day() == day {
			out = append(out, Holiday{Name: r.name})
		}
	}
	return out
}

// rule is one holiday of a country and how to find its date in a year.
type rule struct {
	name string
	date func(year int) time.Time
}

func ymd(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func fixed(name string, month time.Month, day int) rule {
	return rule{name, func(y int) time.Time { return ymd(y, month, day) }}
}

// nth is the n-th given weekday of a month.
func nth(name string, n int, wd time.Weekday, month time.Month) rule {
	return rule{name, func(y int) time.Time {
		first := ymd(y, month, 1)
		return first.AddDate(0, 0, (int(wd-first.Weekday())+7)%7+7*(n-1))
	}}
}

// lastBefore is the last given weekday strictly before month/day; day may overflow into the next month.
func lastBefore(name string, wd time.Weekday, month time.Month, day int) rule {
	return rule{name, func(y int) time.Time {
		prev := ymd(y, month, day-1)
		return prev.AddDate(0, 0, -((int(prev.Weekday()-wd) + 7) % 7))
	}}
}

// western is a day counted from Easter Sunday of the western churches.
func western(name string, offset int) rule {
	return rule{name, func(y int) time.Time { return westernEaster(y).AddDate(0, 0, offset) }}
}

// orthodox is a day counted from Orthodox Easter Sunday.
func orthodox(name string, offset int) rule {
	return rule{name, func(y int) time.Time { return orthodoxEaster(y).AddDate(0, 0, offset) }}
}

// westernEaster is the Gregorian computus.
func westernEaster(y int) time.Time {
	a, b, c := y%19, y/100, y%100
	h := (19*a + b - b/4 - (b-(b+8)/25+1)/3 + 15) % 30
	l := (32 + 2*(b%4) + 2*(c/4) - h - c%4) % 7
	m := (a + 11*h + 22*l) / 451
	n := h + l - 7*m + 114
	return ymd(y, time.Month(n/31), n%31+1)
}

// orthodoxEaster is the Julian computus, moved to the Gregorian calendar by 13 days (right for 1900 to 2099).
func orthodoxEaster(y int) time.Time {
	d := (19*(y%19) + 15) % 30
	e := (2*(y%4) + 4*(y%7) - d + 34) % 7
	n := d + e + 114
	return ymd(y, time.Month(n/31), n%31+1+13)
}

var (
	labourMayDay = fixed("Labour Day", time.May, 1)
	christmas    = fixed("Christmas", time.December, 25)
	christmasEve = fixed("Christmas Eve", time.December, 24)
	easter       = western("Easter", 0)
	nicholasDay  = fixed("Saint Nicholas Day", time.December, 6)
)

var rules = map[string][]rule{
	"ua": {
		fixed("International Women's Day", time.March, 8), orthodox("Easter", 0), labourMayDay,
		nth("Vyshyvanka Day", 3, time.Thursday, time.May), orthodox("Trinity Sunday", 49),
		fixed("Constitution Day", time.June, 28), fixed("Ukrainian Statehood Day", time.July, 15),
		fixed("Independence Day", time.August, 24), fixed("Defenders of Ukraine Day", time.October, 1),
		nicholasDay, christmas,
	},
	"pl": {
		fixed("Epiphany (Three Kings)", time.January, 6), easter, labourMayDay, fixed("Constitution Day", time.May, 3),
		fixed("Polish Armed Forces Day and Assumption", time.August, 15), fixed("Independence Day", time.November, 11),
		fixed("Christmas Eve (Wigilia)", time.December, 24),
	},
	"de": {easter, labourMayDay, fixed("German Unity Day", time.October, 3), nicholasDay, christmasEve},
	"cz": {
		western("Easter Monday", 1), labourMayDay, fixed("Liberation Day", time.May, 8),
		fixed("Saints Cyril and Methodius Day", time.July, 5), fixed("Czech Statehood Day", time.September, 28),
		fixed("Independent Czechoslovak State Day", time.October, 28),
		fixed("Struggle for Freedom and Democracy Day", time.November, 17), christmasEve,
	},
	"gb": {
		easter, nth("Early May bank holiday", 1, time.Monday, time.May),
		lastBefore("Spring bank holiday", time.Monday, time.May, 32), christmas, fixed("Boxing Day", time.December, 26),
	},
	"us": {
		nth("Martin Luther King Jr. Day", 3, time.Monday, time.January), easter, fixed("Juneteenth", time.June, 19),
		fixed("Independence Day", time.July, 4), nth("Labor Day", 1, time.Monday, time.September),
		fixed("Veterans Day", time.November, 11), nth("Thanksgiving", 4, time.Thursday, time.November), christmas,
	},
	"ca": {
		easter, lastBefore("Victoria Day", time.Monday, time.May, 25), fixed("Canada Day", time.July, 1),
		nth("Labour Day", 1, time.Monday, time.September), nth("Thanksgiving", 2, time.Monday, time.October), christmas,
	},
	"fr": {easter, labourMayDay, fixed("Bastille Day", time.July, 14), fixed("Assumption", time.August, 15), christmas},
	"es": {
		fixed("Three Kings Day", time.January, 6), easter, labourMayDay, fixed("National Day", time.October, 12),
		fixed("Constitution Day", time.December, 6), christmas,
	},
	"pt": {
		easter, fixed("Freedom Day", time.April, 25), labourMayDay, fixed("Portugal Day", time.June, 10),
		fixed("Republic Day", time.October, 5), fixed("Restoration of Independence", time.December, 1), christmas,
	},
	"br": {
		western("Carnival", -47), easter, labourMayDay, fixed("Independence Day", time.September, 7),
		fixed("Our Lady of Aparecida and Children's Day", time.October, 12), fixed("Republic Day", time.November, 15),
		fixed("Black Awareness Day", time.November, 20), christmas,
	},
}
