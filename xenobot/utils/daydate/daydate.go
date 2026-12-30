// Package daydate finds the past dates a chat message names, in the bot's 8 languages. It reads short messages
// with typos and lower case, and misses a date rather than invent one.
package daydate

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Range is a stretch of whole calendar days, both ends included, each at 00:00 UTC.
type Range struct{ From, To time.Time }

const maxRanges = 3

// Find returns at most three past ranges named in text, in the order they are named. today is the caller's
// current date; a date without a year is its most recent past match, and nothing after today is returned.
func Find(text string, today time.Time) []Range {
	text = strings.Map(normalize, text)
	y, m, d := today.Date()
	f := finder{text: text, words: split(text), today: date(y, m, d)}
	f.numeric()
	f.named()
	f.ago()
	slices.SortStableFunc(f.found, func(a, b match) int { return a.at - b.at })
	var out []Range
	for _, found := range f.found {
		if len(out) < maxRanges && !slices.Contains(out, found.r) {
			out = append(out, found.r)
		}
	}
	return out
}

type match struct {
	at int // byte offset in the text
	r  Range
}

type finder struct {
	text  string
	words []word
	today time.Time
	found []match
}

// normalize lowers case and writes Devanagari digits as ASCII ones.
func normalize(r rune) rune {
	switch {
	case r >= '०' && r <= '९':
		return '0' + r - '०'
	case r == '’' || r == 'ʼ':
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
	class := func(r rune) int {
		switch {
		case unicode.IsSpace(r):
			return 0
		case unicode.IsDigit(r):
			return 1
		case unicode.IsLetter(r) || unicode.IsMark(r):
			return 2
		}
		return 3
	}
	start, last := 0, 0
	flush := func(end int) {
		if last != 0 {
			out = append(out, word{s: text[start:end], at: start, end: end, num: last == 1, sig: last == 3})
		}
	}
	for i, r := range text {
		c := class(r)
		if c != last || c == 3 {
			flush(i)
			start, last = i, c
		}
	}
	flush(len(text))
	return out
}

// at returns the word at i, or an empty one outside the message.
func (f *finder) at(i int) word {
	if i < 0 || i >= len(f.words) {
		return word{}
	}
	return f.words[i]
}

func (f *finder) add(at int, from, to time.Time) {
	if from.After(f.today) {
		return
	}
	if to.After(f.today) {
		to = f.today
	}
	f.found = append(f.found, match{at: at, r: Range{From: from, To: to}})
}

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// day adds one day; year 0 means the most recent past one with that day and month.
func (f *finder) day(at, d, m, year int) {
	if m < 1 || m > 12 || d < 1 || d > 31 {
		return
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
		if got.Day() == d && !got.After(f.today) {
			f.add(at, got, got)
			return
		}
	}
}

// month adds a whole month; year 0 means the most recent one that has begun.
func (f *finder) month(at, m, year int) {
	if year == 0 {
		year = f.today.Year()
		if time.Month(m) > f.today.Month() {
			year--
		}
	}
	from := date(year, time.Month(m), 1)
	f.add(at, from, from.AddDate(0, 1, -1))
}

// --- numbers: 25.12, 25/12, 25.12.2026, 2026-12-25 ---

var (
	numberRun = regexp.MustCompile(`[0-9]+(?:[./-][0-9]+)*`)
	isoDate   = regexp.MustCompile(`^(20[0-9]{2})-([0-9]{2})-([0-9]{2})$`)
	longDate  = regexp.MustCompile(`^([0-9]{1,2})[./]([0-9]{1,2})[./](20[0-9]{2})$`)
	shortYear = regexp.MustCompile(`^([0-9]{2})[./]([0-9]{2})[./]([0-9]{2})$`)
	noYear    = regexp.MustCompile(`^([0-9]{2})([./])([0-9]{2})$`)
)

func set(words string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(words) {
		out[w] = true
	}
	return out
}

var (
	// unitWords after a number make it a measure or a price.
	unitWords = set("km км kg кг m м cm см l л ml мл gb гб mb мб ghz mhz грн гривень uah usd eur руб рублей р рублів " +
		"rs rp rupees ribu juta dollars euros euro dolares reais k x h год hours mins min хв мин people людей")
	// versionWords before one make it a version; timeWords make it a time of day.
	versionWords = set("v ver version версія версії версия версии versión versão versi python ios android go node php rp rs")
	timeWords    = set("at о об в jam pukul las à às as")
)

func (f *finder) numeric() {
	for _, loc := range numberRun.FindAllStringIndex(f.text, -1) {
		run, before, after := f.text[loc[0]:loc[1]], f.text[:loc[0]], f.text[loc[1]:]
		if !standsAlone(before, after) {
			continue
		}
		if p := isoDate.FindStringSubmatch(run); p != nil {
			f.day(loc[0], atoi(p[3]), atoi(p[2]), atoi(p[1]))
		} else if p := longDate.FindStringSubmatch(run); p != nil {
			f.day(loc[0], atoi(p[1]), atoi(p[2]), atoi(p[3]))
		} else if p := shortYear.FindStringSubmatch(run); p != nil {
			f.day(loc[0], atoi(p[1]), atoi(p[2]), 2000+atoi(p[3]))
		} else if p := noYear.FindStringSubmatch(run); p != nil {
			d, m := atoi(p[1]), atoi(p[3])
			prev, next := lastWord(before), firstWord(after)
			// A slash with a small first number is a fraction, a rating or a month written first.
			if (p[2] == "/" && d <= 12) || unitWords[next] || versionWords[prev] || (d <= 23 && timeWords[prev]) {
				continue
			}
			f.day(loc[0], d, m, 0)
		}
	}
}

// standsAlone reports that a number is no part of a longer token: a version, a price, a path or a time.
func standsAlone(before, after string) bool {
	if r, size := utf8.DecodeLastRuneInString(before); size > 0 {
		if unicode.IsLetter(r) || unicode.IsSymbol(r) || strings.ContainsRune("/\\.-_:#№", r) {
			return false
		}
		prev, _ := utf8.DecodeLastRuneInString(before[:len(before)-size])
		if r == ',' && unicode.IsDigit(prev) {
			return false
		}
	}
	r, size := utf8.DecodeRuneInString(after)
	if size == 0 {
		return true
	}
	if unicode.IsLetter(r) || unicode.IsSymbol(r) || strings.ContainsRune("%/\\_", r) {
		return false
	}
	next, _ := utf8.DecodeRuneInString(after[size:])
	return (r != ':' && r != ',') || !unicode.IsDigit(next)
}

func lastWord(s string) string {
	words := strings.FieldsFunc(s, notLetter)
	if len(words) == 0 {
		return ""
	}
	return words[len(words)-1]
}

func firstWord(s string) string {
	words := strings.FieldsFunc(s, notLetter)
	if len(words) == 0 {
		return ""
	}
	return words[0]
}

func notLetter(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) }

func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// --- month names ---

type form int

const (
	plain    form = iota // a month name as it follows a day or "in"
	genitive             // Ukrainian and Russian "25 грудня"
	locative             // "в грудні"
	nomSlav              // "грудень"
	short                // "dec", only with a day
)

type monthName struct {
	month int
	form  form
}

var monthNames = func() map[string]monthName {
	out := map[string]monthName{}
	add := func(f form, names string) {
		for i, group := range strings.Fields(names) {
			for _, name := range strings.Split(group, "|") {
				out[name] = monthName{month: i + 1, form: f}
			}
		}
	}
	add(plain, "january february march april may june july august september october november december")
	add(plain, "enero febrero marzo abril mayo junio julio agosto septiembre|setiembre octubre noviembre diciembre")
	add(plain, "janvier février|fevrier mars avril mai juin juillet août|aout septembre octobre novembre décembre|decembre")
	add(plain, "janeiro fevereiro março abril maio junho julho agosto setembro outubro novembro dezembro")
	add(plain, "januari februari maret april mei juni juli agustus september oktober november desember")
	add(plain, "जनवरी फरवरी|फ़रवरी मार्च अप्रैल मई जून जुलाई अगस्त सितंबर|सितम्बर अक्टूबर|अक्तूबर नवंबर|नवम्बर दिसंबर|दिसम्बर")
	add(genitive, "січня лютого березня квітня травня червня липня серпня вересня жовтня листопада грудня")
	add(genitive, "января февраля марта апреля мая июня июля августа сентября октября ноября декабря")
	add(locative, "січні лютому березні квітні травні червні липні серпні вересні жовтні листопаді грудні")
	add(locative, "январе феврале марте апреле мае июне июле августе сентябре октябре ноябре декабре")
	add(nomSlav, "січень лютий березень квітень травень червень липень серпень вересень жовтень листопад грудень")
	add(nomSlav, "январь февраль март апрель май июнь июль август сентябрь октябрь ноябрь декабрь")
	add(short, "jan feb _ apr _ jun jul aug sep|sept oct nov dec")
	return out
}()

var (
	// alone are the month names that are no other word, so they need neither a number nor "in".
	alone = set("january february september october november december січень березень квітень травень червень " +
		"липень серпень вересень жовтень грудень январь февраль апрель июнь июль сентябрь октябрь ноябрь декабрь " +
		"enero febrero junio septiembre setiembre octubre noviembre diciembre janvier février septembre octobre " +
		"novembre décembre juillet fevereiro setembro outubro novembro dezembro januari februari oktober desember " +
		"जनवरी फरवरी सितंबर अक्टूबर नवंबर दिसंबर")
	inWords = set("in during last в у во за минулому минулого минулий прошлом прошлого прошлый en em di pada bulan")
	// minulo are the words that make a genitive a month of its own: "минулого листопада".
	lastWords  = set("минулого прошлого")
	nextBefore = set("next наступному наступного наступний следующем следующего следующий próximo proximo अगले")
	nextAfter  = set("prochain depan")
	// eager are the names that with a number still read as ordinary words: "you may 2", "2 mayo".
	eager = set("may march mar mars mayo")
)

func (f *finder) named() {
	for i, w := range f.words {
		name, ok := monthNames[w.s]
		if !ok || nextBefore[f.at(i-1).s] || nextAfter[f.at(i+1).s] {
			continue
		}
		if f.dayBefore(i, name) || f.dayAfter(i, name) {
			continue
		}
		prev, next := f.at(i-1).s, f.at(i+1).s
		in := inWords[prev] || next == "में" || (next == "के" && f.at(i+2).s == "महीने")
		switch {
		case name.form == short, name.form == genitive && !lastWords[prev], name.form == locative && !in:
			continue
		case !in && !alone[w.s] && !lastWords[prev]:
			continue
		}
		year, _ := f.year(i + 1)
		f.month(w.at, name.month, year)
	}
}

// year reads a four-digit year at word i, after an optional comma or "de".
func (f *finder) year(i int) (int, bool) {
	if s := f.at(i).s; s == "," || s == "de" {
		i++
	}
	w := f.at(i)
	if !w.num || len(w.s) != 4 || !strings.HasPrefix(w.s, "20") || f.glued(i) {
		return 0, false
	}
	return atoi(w.s), true
}

// glued reports that the number at word i is part of a time, a decimal or a fraction.
func (f *finder) glued(i int) bool {
	w := f.at(i)
	joined := func(sign, other word, adjacent bool) bool {
		return adjacent && sign.sig && strings.Contains(":.,/-", sign.s) && other.num
	}
	before, after := f.at(i-1), f.at(i+1)
	return joined(before, f.at(i-2), before.end == w.at && f.at(i-2).end == before.at) ||
		joined(after, f.at(i+2), after.at == w.end && f.at(i+2).at == after.end)
}

// dayNumber is the day of month the number at word i can be, or 0.
func (f *finder) dayNumber(i int) int {
	w := f.at(i)
	if !w.num || len(w.s) > 2 || f.glued(i) {
		return 0
	}
	if d := atoi(w.s); d <= 31 {
		return d
	}
	return 0
}

var ordinals = set("st nd rd th er º ° го е ого")

// dayBefore reads "25 December", "25th of May", "3-го січня", "25 de diciembre".
func (f *finder) dayBefore(i int, name monthName) bool {
	if name.form == locative || name.form == nomSlav {
		return false
	}
	j, ordinal, linked := i-1, false, false
	if s := f.at(j).s; s == "of" || s == "de" {
		j, linked = j-1, true
	}
	if ordinals[f.at(j).s] {
		j, ordinal = j-1, true
		if f.at(j).s == "-" {
			j--
		}
	}
	d := f.dayNumber(j)
	if d == 0 {
		return false
	}
	year, hasYear := f.year(i + 1)
	if eager[f.words[i].s] && !ordinal && !linked && !hasYear && !f.dated(f.words[i].s, f.at(j-1).s, i+1) {
		return false
	}
	f.day(f.words[j].at, d, name.month, year)
	return true
}

// dated reports that the words around an eager month name read as a date: "on 5 may", "le 2 mars", or nothing
// but punctuation after an English one.
func (f *finder) dated(name, prev string, after int) bool {
	switch name {
	case "mars":
		return prev == "le" || prev == "du" || prev == "au"
	case "mayo":
		return prev == "el"
	}
	next := f.at(after)
	return prev == "on" || prev == "since" || next.s == "" || next.sig
}

// dayAfter reads the English "December 25th".
func (f *finder) dayAfter(i int, name monthName) bool {
	w := f.words[i]
	english := name.form == short || (name.form == plain && englishMonth(w.s))
	d := f.dayNumber(i + 1)
	if !english || d == 0 || inWords[f.at(i-1).s] || unitWords[f.at(i+2).s] {
		return false
	}
	j, ordinal := i+2, false
	if ordinals[f.at(j).s] {
		j, ordinal = j+1, true
	}
	year, hasYear := f.year(j)
	if eager[w.s] && !ordinal && !hasYear && !f.dated(w.s, f.at(i-1).s, j) {
		return false
	}
	f.day(w.at, d, name.month, year)
	return true
}

func englishMonth(s string) bool {
	for m := time.January; m <= time.December; m++ {
		if strings.EqualFold(m.String(), s) {
			return true
		}
	}
	return false
}

// --- "two weeks ago" ---

type unit int

const (
	days unit = iota + 1
	weeks
	months
)

func table[T comparable](values map[T]string) map[string]T {
	out := map[string]T{}
	for value, words := range values {
		for _, w := range strings.Fields(words) {
			out[w] = value
		}
	}
	return out
}

var (
	units = table(map[unit]string{
		days:   "day days день дні днів дня дней día días dia dias jour jours hari दिन",
		weeks:  "week weeks тиждень тижні тижнів неделю недели недель semana semanas semaine semaines minggu हफ्ते हफ़्ते हफ्ता सप्ताह",
		months: "month months місяць місяці місяців месяц месяца месяцев mes meses mês mois bulan महीने महीना",
	})
	counts = table(map[int]string{
		1:  "a an one один одну одна un une una um uma satu एक",
		2:  "two два дві две dos deux dois duas dua दो",
		3:  "three три tres trois três tiga तीन",
		4:  "four чотири четыре cuatro quatre quatro empat चार",
		5:  "five п'ять пять cinco cinq lima पांच पाँच",
		6:  "six шість шесть seis enam छह",
		7:  "seven сім семь siete sept sete tujuh सात",
		8:  "eight вісім восемь ocho huit oito delapan आठ",
		9:  "nine дев'ять девять nueve neuf nove sembilan नौ",
		10: "ten десять diez dix dez sepuluh दस",
	})
	// Indonesian joins "one" to the unit.
	joined   = map[string]unit{"sehari": days, "seminggu": weeks, "sebulan": months}
	alonePer = set("тиждень неделю місяць месяц")
	maxAgo   = map[unit]int{days: 366, weeks: 104, months: 60}
)

func (f *finder) ago() {
	for i, w := range f.words {
		u, n, start := units[w.s], 0, i
		if one, ok := joined[w.s]; ok {
			u, n = one, 1
		} else if u != 0 {
			prev := f.at(i - 1)
			switch {
			case prev.num && !f.glued(i-1):
				n, start = atoi(prev.s), i-1
			case counts[prev.s] != 0:
				n, start = counts[prev.s], i-1
				// "п'ять" is split at its apostrophe.
			case prev.s == "ять" && f.at(i-2).s == "'":
				n, start = counts[f.at(i-3).s+"'ять"], i-3
			case alonePer[w.s]:
				n = 1
			}
		}
		if u == 0 || n < 1 || n > maxAgo[u] || !f.isAgo(start, i) {
			continue
		}
		f.back(f.at(start).at, n, u)
	}
}

// isAgo reports the words that put the amount in the past: before it in Spanish, French and Portuguese, after it
// elsewhere.
func (f *finder) isAgo(start, end int) bool {
	before, after := f.at(start-1).s, f.at(end+1).s
	switch after {
	case "ago", "тому", "назад", "atrás", "atras", "lalu", "पहले":
		return true
	case "yang":
		return f.at(end+2).s == "lalu"
	}
	switch before {
	case "hace", "há":
		return true
	case "a":
		return f.at(start-2).s == "y" && f.at(start-3).s == "il"
	}
	return false
}

func (f *finder) back(at, n int, u unit) {
	switch u {
	case days:
		d := f.today.AddDate(0, 0, -n)
		f.add(at, d, d)
	case weeks:
		// The whole week, Monday to Sunday, of the day that long ago: people say it loosely.
		d := f.today.AddDate(0, 0, -7*n)
		from := d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
		f.add(at, from, from.AddDate(0, 0, 6))
	case months:
		from := date(f.today.Year(), f.today.Month()-time.Month(n), 1)
		f.add(at, from, from.AddDate(0, 1, -1))
	}
}
