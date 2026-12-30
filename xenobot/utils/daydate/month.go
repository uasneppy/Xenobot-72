package daydate

import (
	"strings"
	"time"
)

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
				if name != "_" {
					out[name] = monthName{month: i + 1, form: f}
				}
			}
		}
	}
	// Abbreviations that are no everyday word; full names added below win.
	add(short, "jan|ene|січ|янв feb|fev|фев _|бер apr|abr|квіт|апр _ jun|черв jul|juil _|авг|agt|agu "+
		"sep|sept|серп|сен|сент oct|okt|жовт|окт nov|ноя dec|dic|déc|dez|груд|дек")
	add(plain, "january february march april may june july august september october november december")
	add(plain, "enero febrero marzo abril mayo junio julio agosto septiembre|setiembre octubre noviembre diciembre")
	add(plain, "janvier février|fevrier mars avril mai juin juillet août|aout septembre octobre novembre décembre|decembre")
	add(plain, "janeiro fevereiro março|marco abril maio junho julho agosto setembro outubro novembro dezembro")
	add(plain, "januari februari maret april mei juni juli agustus september oktober november desember")
	add(plain, "जनवरी फरवरी|फ़रवरी मार्च अप्रैल मई जून जुलाई अगस्त सितंबर|सितम्बर अक्टूबर|अक्तूबर नवंबर|नवम्बर दिसंबर|दिसम्बर")
	add(genitive, "січня лютого березня квітня травня червня липня серпня вересня жовтня листопада грудня")
	add(genitive, "января февраля марта апреля мая июня июля августа сентября октября ноября декабря")
	add(locative, "січні лютому березні квітні травні червні липні серпні вересні жовтні листопаді грудні")
	add(locative, "январе феврале марте апреле мае июне июле августе сентябре октябре ноябре декабре")
	add(nomSlav, "січень лютий березень квітень травень червень липень серпень вересень жовтень листопад грудень")
	add(nomSlav, "январь февраль март апрель май июнь июль август сентябрь октябрь ноябрь декабрь")
	return out
}()

var (
	// alone are the month names that are no other word, so they need neither a number nor "in".
	alone = set("january february september october november december січень березень квітень травень червень " +
		"липень серпень вересень жовтень грудень январь февраль апрель июнь июль сентябрь октябрь ноябрь декабрь " +
		"enero febrero junio septiembre setiembre octubre noviembre diciembre janvier février septembre octobre " +
		"novembre décembre juillet fevereiro setembro outubro novembro dezembro januari februari oktober desember " +
		"जनवरी फरवरी सितंबर अक्टूबर नवंबर दिसंबर")
	inWords = set("in during last в у во за минулому минулого минулий прошлом прошлого прошлый en em di pada bulan " +
		"початку кінці середині начале конце середине")
	// eager are the names that with a number still read as ordinary words: "you may 2", "2 mayo".
	eager = set("may march mar mars mayo sept")
)

func (f *finder) named() {
	for i, w := range f.words {
		name, ok := monthNames[w.s]
		if !ok || f.used[i] || nextBefore[f.at(i-1).s] || nextAfter[f.at(i+1).s] {
			continue
		}
		if f.dayBefore(i, name) || f.dayAfter(i, name) {
			continue
		}
		f.wholeMonth(i, name)
	}
}

// wholeMonth reads a month named with no day.
func (f *finder) wholeMonth(i int, name monthName) {
	last := f.saidLast(i, i)
	back, taken := f.yearWord(i, i)
	if f.saidEarlier(i, i) && back == 0 || !f.monthMeant(i, name, last || back != 0) {
		return
	}
	f.takeAll(taken)
	f.take(i, i)
	year, hasYear := f.year(i + 1)
	if !hasYear {
		if back > 0 {
			return
		}
		year = f.yearOfMonth(time.Month(name.month), back, last)
	}
	from, to := monthRange(year, name.month)
	f.add(i, i, from, to, time.Time{})
}

// monthMeant reports that the month at word i is one, not another word or a bare mention; said is "last" or
// "last year" beside it.
func (f *finder) monthMeant(i int, name monthName, said bool) bool {
	w, prev, next := f.words[i].s, f.at(i-1).s, f.at(i+1).s
	in := inWords[prev] || next == "में" || (next == "के" && f.at(i+2).s == "महीने")
	switch {
	case name.form == short:
		return false
	case name.form == genitive:
		return (said || inWords[prev]) && prev != "за"
	case name.form == locative:
		return in || said
	case eager[w] && prev == "last" && f.at(i-2).s == "the":
		return false
	}
	return in || said || alone[w]
}

// yearOfMonth is the year of the latest such month that "last year" or "last" allows.
func (f *finder) yearOfMonth(m time.Month, back int, last bool) int {
	year := f.today.Year()
	if back < 0 {
		return year + back
	}
	// "last December" asked in December is not the running one.
	if m > f.today.Month() || (last && m == f.today.Month()) {
		year--
	}
	return year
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

// number is the day of month the digits at word i can be, or 0.
func (f *finder) number(i int) int {
	w := f.at(i)
	if !w.num || len(w.s) > 2 {
		return 0
	}
	if d := atoi(w.s); d <= 31 {
		return d
	}
	return 0
}

// dayNumber is number for digits that are not part of something longer.
func (f *finder) dayNumber(i int) int {
	if f.glued(i) {
		return 0
	}
	return f.number(i)
}

var (
	ordinals = set("st nd rd th er º ° го е ого")
	dashes   = set("- – —")
	andWords = set("and та і й и y e et dan और")
)

// spoken is a day, or two, read beside a month name.
type spoken struct {
	first, last  int // word indexes
	d, other     int // the day, and the earlier one of a pair
	isRange, two bool
}

// pairBefore reads the day at word j and another one before it: the other end of "24-25", or a second day.
func (f *finder) pairBefore(j int) spoken {
	k, _ := f.skipOrdinal(j - 2)
	joiner := f.at(j - 1).s
	out := spoken{first: j, d: f.dayNumber(j)}
	// The ends of "24-25" are glued to each other, but the first must not be glued to anything further left.
	left := f.number(k)
	if dashes[joiner] && left > 0 && left < f.number(j) && (!f.at(k-1).sig || !f.at(k-2).num) {
		out = spoken{first: k, d: f.number(j), other: left, isRange: true, two: true}
	} else if other := f.dayNumber(k); andWords[joiner] && other > 0 {
		out.first, out.other, out.two = k, other, true
	}
	return out
}

// dayBefore reads "25 December", "25th of May", "3-го січня", "25 de diciembre", "24-25 грудня".
func (f *finder) dayBefore(i int, name monthName) bool {
	if name.form == locative || name.form == nomSlav {
		return false
	}
	j, linked := i-1, false
	if s := f.at(j).s; s == "of" || s == "de" || s == "числа" || s == "числі" {
		j, linked = j-1, true
	}
	j, ordinal := f.skipOrdinal(j)
	said := f.pairBefore(j)
	if said.d == 0 {
		return false
	}
	year, hasYear := f.year(i + 1)
	if eager[f.words[i].s] && !ordinal && !linked && !hasYear && !f.dated(f.words[i].s, f.at(j-1).s, i+1) {
		return false
	}
	if nextBefore[f.at(j-1).s] {
		f.take(j, i)
		return true
	}
	said.last = i
	f.days(said, name.month, year)
	return true
}

// days adds the day said, and with two the other one, as a range or on its own.
func (f *finder) days(said spoken, month, year int) {
	back := 0
	if year == 0 {
		var taken []int
		back, taken = f.yearWord(said.first, said.last)
		f.takeAll(taken)
	}
	before := len(f.found)
	if said.two {
		f.day(said.first, said.last, said.other, month, year, back)
	}
	f.day(said.first, said.last, said.d, month, year, back)
	if said.isRange && len(f.found) == before+2 {
		from, to := &f.found[before].r, f.found[before+1].r.To
		// An end still to come was read as last year's: the range has begun and runs to today.
		if to.Before(from.From) {
			to, from.ComesSoon = f.today, false
		}
		from.To = to
		f.found = f.found[:before+1]
	}
}

// skipOrdinal steps back over "th", "-го" and the like before word j.
func (f *finder) skipOrdinal(j int) (int, bool) {
	if !ordinals[f.at(j).s] {
		return j, false
	}
	j--
	if f.at(j).s == "-" {
		j--
	}
	return j, true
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

// pairAfter reads the day at word at and another one after it.
func (f *finder) pairAfter(at int) spoken {
	joiner := at + 1
	if ordinals[f.at(joiner).s] {
		joiner++
	}
	second := f.number(joiner + 1)
	out := spoken{d: f.dayNumber(at), last: at}
	if ordinals[f.at(at+1).s] {
		out.last = at + 1
	}
	switch first := f.number(at); {
	case dashes[f.at(joiner).s] && first > 0 && second > first:
		out = spoken{d: second, other: first, isRange: true, two: true}
	case andWords[f.at(joiner).s] && out.d > 0 && second > out.d && !unitWords[f.at(joiner+2).s]:
		out = spoken{d: second, other: out.d, two: true}
	default:
		return out
	}
	out.last = joiner + 1
	if ordinals[f.at(out.last+1).s] {
		out.last++
	}
	return out
}

// dayAfter reads the English "December 25th", "Dec. 20" and "Dec 24-25".
func (f *finder) dayAfter(i int, name monthName) bool {
	w := f.words[i]
	english := name.form == short || (name.form == plain && englishMonth(w.s))
	at := i + 1
	if name.form == short && f.at(at).s == "." {
		at++
	}
	said := f.pairAfter(at)
	if !english || said.d == 0 || inWords[f.at(i-1).s] || unitWords[f.at(at+1).s] {
		return false
	}
	year, hasYear := f.year(said.last + 1)
	// "may 5th" is a date; "may 5 people" may not be.
	ordinal := ordinals[f.at(at+1).s]
	if eager[w.s] && !ordinal && !hasYear && !f.dated(w.s, f.at(i-1).s, said.last+1) {
		return false
	}
	said.first = i
	f.days(said, name.month, year)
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
