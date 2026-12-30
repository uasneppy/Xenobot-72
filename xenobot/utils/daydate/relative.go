package daydate

import (
	"slices"
	"strings"
	"time"
)

// --- "last year", "last week", "two weeks ago" ---

func set(words string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(words) {
		out[w] = true
	}
	return out
}

func set2(phrases ...string) map[string]bool {
	out := map[string]bool{}
	for _, p := range phrases {
		out[p] = true
	}
	return out
}

func table[T comparable](values map[T]string) map[string]T {
	out := map[string]T{}
	for value, words := range values {
		for _, w := range strings.Fields(words) {
			out[w] = value
		}
	}
	return out
}

type period int

const (
	lastWeek period = iota + 1
	lastMonth
	lastYear
	nextYear
	// The one before the last.
	earlierWeek
	earlierYear
)

// phrases are word sequences of at most maxPhrase words, as split cuts them.
var phrases = func() map[string]period {
	out := map[string]period{}
	for p, list := range map[period][]string{
		lastWeek: {
			"last week", "минулого тижня", "минулому тижні", "минулий тиждень", "минулим тижнем",
			"прошлой неделе", "прошлая неделя", "прошлую неделю", "прошлой недели", "прошлой неделей",
			"semana pasada", "pasada semana", "semaine dernière", "semaine derniere", "semaine passée",
			"semaine passee", "semana passada", "minggu lalu", "minggu kemarin", "minggu yang lalu",
			"पिछले हफ्ते", "पिछले हफ़्ते", "पिछले सप्ताह", "पिछला हफ्ता", "पिछला हफ़्ता",
		},
		lastMonth: {
			"last month", "минулого місяця", "минулому місяці", "минулий місяць", "прошлом месяце",
			"прошлого месяца", "прошлый месяц", "mes pasado", "pasado mes", "mois dernier", "mois passé",
			"mois passe", "mês passado", "mes passado", "bulan lalu", "bulan kemarin", "bulan yang lalu",
			"पिछले महीने", "पिछला महीना",
		},
		lastYear: {
			"last year", "минулого року", "минулому році", "минулий рік", "торік", "прошлого года",
			"прошлом году", "прошлый год", "año pasado", "ano pasado", "pasado año", "année dernière",
			"annee derniere", "année passée", "annee passee", "an dernier", "l'année dernière",
			"l'annee derniere", "l'année passée", "l'an dernier", "ano passado", "tahun lalu",
			"tahun kemarin", "tahun yang lalu", "पिछले साल", "पिछले वर्ष",
		},
		earlierWeek: {
			"week before last", "позаминулого тижня", "позаминулому тижні", "позаминулий тиждень",
			"позаминулим тижнем", "позапрошлая неделя", "позапрошлой неделе", "позапрошлую неделю",
			"позапрошлой недели", "позапрошлой неделей", "semana antepasada", "semana retrasada",
			"semana antepassada", "avant-dernière semaine", "l'avant-dernière semaine",
			"avant-derniere semaine", "l'avant-derniere semaine", "पिछले से पिछले हफ्ते",
			"पिछले से पिछले हफ़्ते", "पिछले से पिछले सप्ताह",
		},
		earlierYear: {
			"year before last", "позаминулого року", "позаминулому році", "позаминулий рік", "позаторік",
			"позапрошлого года", "позапрошлом году", "позапрошлый год", "año antepasado", "ano antepasado",
			"año antepasada", "ano retrasado", "ano antepassado", "avant-dernière année",
			"l'avant-dernière année", "avant-derniere annee", "l'avant-derniere annee", "पिछले से पिछले साल",
		},
		nextYear: {
			"next year", "наступного року", "наступному році", "наступний рік", "следующем году",
			"следующего года", "следующий год", "año que viene", "ano que viene", "próximo año",
			"proximo año", "ano que vem", "próximo ano", "proximo ano", "année prochaine",
			"annee prochaine", "l'année prochaine", "l'annee prochaine", "an prochain", "l'an prochain",
			"tahun depan", "अगले साल", "अगले वर्ष",
		},
	} {
		for _, phrase := range list {
			// split cuts a hyphen off as a word of its own.
			out[strings.ReplaceAll(phrase, "-", " - ")] = p
		}
	}
	return out
}()

const maxPhrase = 4

// phraseStarts spares building word groups that can begin no phrase.
var phraseStarts = func() map[string]bool {
	out := map[string]bool{}
	for phrase := range phrases {
		first, _, _ := strings.Cut(phrase, " ")
		out[first] = true
	}
	return out
}()

// phraseAt is the period named by the words starting at i, and their number.
func (f *finder) phraseAt(i int) (period, int) {
	if !phraseStarts[f.at(i).s] {
		return 0, 0
	}
	joined, found, n := "", period(0), 0
	for k := 0; k < maxPhrase && i+k < len(f.words); k++ {
		if k > 0 {
			joined += " "
		}
		joined += f.words[i+k].s
		if p := phrases[joined]; p != 0 {
			found, n = p, k+1
		}
	}
	return found, n
}

// phraseEnding is the period named by the words ending at i, the longest first, and where it starts.
func (f *finder) phraseEnding(i int) (period, int) {
	for start := max(i-maxPhrase+1, 0); start <= i; start++ {
		if p, n := f.phraseAt(start); p != 0 && start+n-1 == i {
			return p, start
		}
	}
	return 0, 0
}

var (
	// What may stand between a date and the words about its year or week.
	beforeDate = set("in on у в во en em di pada el le the , at за of bulan")
	afterDate  = set(", of de del do da в у on में the bulan di pada")
)

// near finds a phrase of one of the wanted periods just before the word first or just after the word last,
// and returns the period and the words of the phrase.
func (f *finder) near(first, last int, wanted ...period) (period, []int) {
	span := func(from, to int) []int {
		var out []int
		for i := from; i <= to; i++ {
			out = append(out, i)
		}
		return out
	}
	j := first - 1
	for skipped := 0; skipped < 2 && beforeDate[f.at(j).s]; skipped++ {
		j--
	}
	if p, start := f.phraseEnding(j); slices.Contains(wanted, p) {
		return p, span(start, j)
	}
	k := last + 1
	for skipped := 0; skipped < 2 && afterDate[f.at(k).s]; skipped++ {
		k++
	}
	if p, n := f.phraseAt(k); slices.Contains(wanted, p) {
		return p, span(k, k+n-1)
	}
	return 0, nil
}

// yearWord reads "last year", "the year before last", "next year" or "two years ago" beside a date: -1, -2,
// 1, the number of years back or 0, and the words that said it.
func (f *finder) yearWord(first, last int) (int, []int) {
	p, words := f.near(first, last, lastYear, earlierYear, nextYear)
	switch p {
	case earlierYear:
		return -2, words
	case lastYear:
		return -1, words
	case nextYear:
		return 1, words
	}
	return f.yearsAgo(first, last)
}

// yearsAgo reads "a year ago" just before or just after the words first to last, so that "in May two years
// ago" is that May and not two ranges.
func (f *finder) yearsAgo(first, last int) (int, []int) {
	for i := range f.words {
		if f.used[i] || (i >= first && i <= last) {
			continue
		}
		n, from, to := f.yearsAgoAt(i)
		before := to < first && f.gap(to+1, first-1)
		after := from > last && f.gap(last+1, from-1)
		if n == 0 || (!before && !after) {
			continue
		}
		var words []int
		for k := from; k <= to; k++ {
			words = append(words, k)
		}
		return -n, words
	}
	return 0, nil
}

// yearsAgoAt is the number of years ago said with the unit at word i, and the words from to to that say it;
// 0 when that word says none.
func (f *finder) yearsAgoAt(i int) (n, from, to int) {
	s, start := f.words[i].s, i
	switch {
	case joined[s] == years:
		n = 1
	case units[s] == years:
		n, start = f.amount(i)
	}
	if n < 1 || n > maxAgo[years] || !f.isAgo(start, i) || f.notJustThat(start, i) {
		return 0, 0, 0
	}
	from, to = f.agoSpan(start, i)
	return n, from, to
}

// gap reports that the words from to to may stand between a date and the words about its year.
func (f *finder) gap(from, to int) bool {
	if to-from > 1 {
		return false
	}
	for i := from; i <= to; i++ {
		s := f.at(i).s
		if !beforeDate[s] && !afterDate[s] && !seasonCues[s] && !seasonSkips[s] {
			return false
		}
	}
	return true
}

// agoSpan widens the amount at the words start to end by the words that say "ago".
func (f *finder) agoSpan(start, end int) (int, int) {
	switch f.at(end + 1).s {
	case "ago", "тому", "назад", "atrás", "atras", "lalu", "पहले":
		return start, end + 1
	case "yang":
		return start, end + 2
	}
	if f.at(start-1).s == "a" {
		return start - 3, end // "il y a"
	}
	return start - 1, end
}

var (
	lastBefore = set("last минулого минулому минулий минулим минулої минулій минулу прошлого прошлом прошлый " +
		"прошлую прошлой прошлым pasado pasada último última ultimo ultima dernier dernière derniere passada " +
		"passado पिछले पिछली पिछला")
	lastAfter = set("pasado pasada passado passada dernier dernière derniere passé passée lalu kemarin")
)

var earlierWords = set("позаминулого позаминулому позаминулий позаминулої позаминулу позаминулим позапрошлый " +
	"позапрошлую позапрошлой позапрошлом позапрошлого antepasado antepasada antepassado antepassada retrasado " +
	"retrasada")

// saidEarlier reports "before last" beside the words first to last. Only weeks and years are read that way; a
// Friday or a December so named is left alone.
func (f *finder) saidEarlier(first, last int) bool {
	prev := f.at(first - 1).s
	return earlierWords[prev] || earlierWords[f.at(last+1).s] || f.at(last+1).s == "before" && f.at(last+2).s == "last" ||
		prev == "पिछले" && f.at(first-2).s == "से"
}

// saidLast reports "last" right before or right after the words first to last.
func (f *finder) saidLast(first, last int) bool {
	return lastBefore[f.at(first-1).s] || lastAfter[f.at(last+1).s]
}

// periods reads "last week", "last month" and "last year" that no date took.
func (f *finder) periods() {
	for i := range f.words {
		p, n := f.phraseAt(i)
		if p == 0 || p == nextYear || slices.Contains(f.used[i:i+n], true) {
			continue
		}
		prev, next := f.at(i-1), f.at(i+n).s
		// "2 minggu lalu" is two weeks ago, "hari minggu lalu" a Sunday, "last week of May" part of May.
		if prev.num || counts[prev.s] != 0 || prev.s == "hari" || next == "of" {
			continue
		}
		y, m := f.today.Year(), int(f.today.Month())
		switch p {
		case lastWeek:
			from := monday(f.today).AddDate(0, 0, -7)
			f.add(i, i+n-1, from, from.AddDate(0, 0, 6), time.Time{})
		case lastMonth:
			from, to := monthRange(y, m-1)
			f.add(i, i+n-1, from, to, time.Time{})
		case earlierWeek:
			from := monday(f.today).AddDate(0, 0, -14)
			f.add(i, i+n-1, from, from.AddDate(0, 0, 6), time.Time{})
		case lastYear:
			f.add(i, i+n-1, date(y-1, time.January, 1), date(y-1, time.December, 31), time.Time{})
		case earlierYear:
			f.add(i, i+n-1, date(y-2, time.January, 1), date(y-2, time.December, 31), time.Time{})
		}
	}
}

func monday(d time.Time) time.Time { return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7)) }

type unit int

const (
	days unit = iota + 1
	weeks
	months
	years
)

var (
	units = table(map[unit]string{
		days: "day days день дні днів дня дней día días dia dias jour jours hari दिन",
		weeks: "week weeks тиждень тижня тижні тижнів неделю недели недель semana semanas semaine semaines minggu " +
			"हफ्ते हफ़्ते हफ्ता सप्ताह",
		months: "month months місяць місяці місяця місяців месяц месяца месяцев mes meses mês mois bulan महीने महीना",
		years:  "year years рік року роки років год года лет año años ano anos an ans tahun साल वर्ष",
	})
	counts = table(map[int]string{
		1: "a an one один одну одна un une una um uma satu एक",
		// The loose amounts count as two or three.
		2: "two два дві две dos deux dois duas dua दो couple par пару пара",
		3: "three три tres trois três tiga तीन few кілька декілька несколько unos unas varios quelques beberapa कुछ " +
			"alguns algumas uns umas",
		4:  "four чотири четыре cuatro quatre quatro empat चार",
		5:  "five п'ять пять cinco cinq lima पांच पाँच",
		6:  "six шість шесть seis enam छह",
		7:  "seven сім семь siete sept sete tujuh सात",
		8:  "eight вісім восемь ocho huit oito delapan आठ",
		9:  "nine дев'ять девять nueve neuf nove sembilan नौ",
		10: "ten десять diez dix dez sepuluh दस",
	})
	// Indonesian joins "one" to the unit.
	joined      = map[string]unit{"sehari": days, "seminggu": weeks, "sebulan": months, "setahun": years}
	alonePer    = set("тиждень неделю місяць месяц рік год")
	portuguese  = set("dia dias semana semanas mes mês meses ano anos")
	happened    = set("було були сталося сталось відбулося відбулось відбувалося")
	maxAgo      = map[unit]int{days: 366, weeks: 104, months: 60, years: 8}
	looseAmount = set("couple few par")
	halves      = set("half пів medio meio setengah आधा आधे")
	andHalf     = set2("y medio", "et demi", "e meio", "and a")
)

func (f *finder) ago() {
	for i, w := range f.words {
		u, n, start := units[w.s], 0, i
		if one, ok := joined[w.s]; ok {
			u, n = one, 1
		} else if from, ok := f.halfYear(i); ok {
			u, n, start = months, 6, from
		} else if u != 0 {
			n, start = f.amount(i)
		}
		if u == 0 || n < 1 || n > maxAgo[u] || f.used[i] || !f.isAgo(start, i) || f.notJustThat(start, i) {
			continue
		}
		f.back(start, i, n, u)
	}
}

// halfYear reports "half a year" ending at word i, and where it starts.
func (f *finder) halfYear(i int) (int, bool) {
	switch w := f.words[i].s; {
	case w == "півроку" || w == "полгода":
		return i, true
	case units[w] != years:
		return 0, false
	}
	start := i - 1
	switch {
	case halves[f.at(start).s]:
		if f.at(start-1).s == "a" {
			start--
		}
	case f.at(start).s == "a" && f.at(start-1).s == "half":
		start--
	default:
		return 0, false
	}
	// "two and a half years" is not half a year.
	return start, !andWords[f.at(start-1).s]
}

// notJustThat reports words beside "... ago" that make it another length of time, or none.
func (f *finder) notJustThat(start, i int) bool {
	w, next := f.words[i].s, f.at(i+1).s
	// Ukrainian "2 год тому" is two hours; Russian counts years in "год" only with no digit.
	if w == "год" && f.at(i-1).num {
		return true
	}
	// "half a month ago" is not a month ago, "un año y medio" not a year.
	if s := f.at(start - 1).s; s == "half" || s == "пів" || andHalf[next+" "+f.at(i+2).s] {
		return true
	}
	// "тиждень тому що..." is "because", unless what follows asks what happened.
	return start == i && next == "тому" && f.at(i+2).s == "що" && !happened[f.at(i+3).s]
}

// amount is how many units stand before the unit at word i, and the word where the amount begins.
func (f *finder) amount(i int) (int, int) {
	prev, at := f.at(i-1), i-1
	if (prev.s == "of" || prev.s == "de") && looseAmount[f.at(i-2).s] {
		prev, at = f.at(i-2), i-2
	}
	switch {
	case prev.num && !f.glued(at):
		return atoi(prev.s), at
	case counts[prev.s] != 0:
		if s := f.at(at - 1).s; looseAmount[prev.s] && (s == "a" || s == "un" || s == "um" || s == "una") {
			at--
		}
		return counts[prev.s], at
	case alonePer[f.words[i].s]:
		return 1, i
	}
	return 0, i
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
	case "ha":
		return portuguese[f.at(end).s]
	case "a":
		return f.at(start-2).s == "y" && f.at(start-3).s == "il"
	}
	return false
}

// back adds the day, week or month that long ago, with that very day as the one meant most.
func (f *finder) back(first, last, n int, u unit) {
	switch u {
	case days:
		d := f.today.AddDate(0, 0, -n)
		f.add(first, last, d, d, d)
	case weeks:
		// The whole week, Monday to Sunday, of the day that long ago: people say it loosely.
		d := f.today.AddDate(0, 0, -7*n)
		f.add(first, last, monday(d), monday(d).AddDate(0, 0, 6), d)
	case months, years:
		if u == years {
			n *= 12
		}
		from, to := monthRange(f.today.Year(), int(f.today.Month())-n)
		// A month ago on 31 March is the last day of February, not early March.
		near := date(from.Year(), from.Month(), min(f.today.Day(), to.Day()))
		f.add(first, last, from, to, near)
	}
}
