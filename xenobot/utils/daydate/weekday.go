package daydate

import (
	"strings"
	"time"
)

// --- weekdays and days named with no month ---

// dayName is a weekday as written; cue says what else must be there for it to be one.
type dayName struct {
	day time.Weekday
	cue cue
}

type cue int

const (
	none     cue = iota
	lastSaid     // "sat", "sun", "mar" and the like are words: only "last sat", "el vie pasado"
	preposed     // Cyrillic abbreviations and "среду", which is also the environment: "в пт", "в среду"
	ordinal      // Portuguese "segunda" is also "second": "segunda-feira", "na segunda?"
	afterDay     // Indonesian "minggu" is also "week": "hari minggu"
	articled     // "Domingo" is also a name: "el domingo", "no domingo"
)

var dayNames = func() map[string]dayName {
	out := map[string]dayName{}
	// Monday first.
	add := func(c cue, names ...string) {
		for i, group := range names {
			for _, name := range strings.Fields(group) {
				out[name] = dayName{day: time.Weekday((i + 1) % 7), cue: c}
			}
		}
	}
	add(none, "monday lunes lundi senin सोमवार понеділок понеділка понеділку понеділком понедельник понедельника "+
		"понедельнику понедельником",
		"tuesday martes mardi selasa मंगलवार вівторок вівторка вівторку вівторком вторник вторника вторнику вторником",
		"wednesday miércoles miercoles mercredi rabu बुधवार середа середу середи середі середою",
		"thursday jueves jeudi kamis गुरुवार बृहस्पतिवार वीरवार четвер четверга четвергу четвергом четверг",
		"friday viernes vendredi jumat jum'at शुक्रवार п'ятниця п'ятницю п'ятниці п'ятницею пятниця пятницю пятниці "+
			"пятница пятницу пятницы пятнице пятницей",
		"saturday sábado sabado samedi sabtu शनिवार субота суботу суботи суботі суботою суббота субботу субботы "+
			"субботе субботой",
		"sunday dimanche रविवार इतवार неділя неділю неділі неділею воскресенье воскресенья воскресенью воскресеньем")
	add(articled, "", "", "", "", "", "", "domingo")
	add(lastSaid, "mon lun", "tue tues", "wed mié mie", "thu thurs jue", "fri vie ven", "sat sáb sam", "sun dim")
	add(preposed, "пн", "вт", "ср среда среду среды средой", "чт", "пт", "сб", "нд вс")
	add(ordinal, "segunda", "terça terca", "quarta", "quinta", "sexta")
	add(afterDay, "", "", "", "", "", "", "minggu")
	return out
}()

var (
	prepositions = set("в у во за з с на")
	nextBefore   = set("next наступного наступному наступний наступної наступну наступній наступна следующем " +
		"следующего следующий следующую следующей следующая próximo proximo próxima proxima prochain अगले अगली अगला")
	nextAfter = set("prochain prochaine depan")
	// Every week, or a day that may as well be the coming one, or a deadline.
	notPastBefore = set("every each кожну кожної кожен кожна щоразу каждую каждый каждой каждое cada todos todas todo " +
		"toda chaque setiap tiap हर this цю цього цієї ця эту этот этой este esta ce nesta neste इस by till until " +
		"before до к на antes até avant sebelum black santo santa happy los les по")
	// A sentence with one of these is about what is still to come.
	futureWords = set("will shall gonna tomorrow let's lets буде будемо будуть буду будеш будете завтра давай " +
		"давайте ходімо зустрінемось зустрінемося побачимось побачимося підемо приходь приходьте будет будем будут " +
		"будешь пойдем пойдём встретимся увидимся сходим приходи приходите iré iremos será habrá mañana vais vai " +
		"vamos vou vão voy va поїдемо поїдеш поїду поїдете поедем поеду поедешь полетим полетимо плануємо " +
		"планую планируем планирую йдемо йдем їдемо идем идём едем allons allez sera serons seront demain amanhã akan nanti besok ayo yuk होगा होगी होंगे")
	// The words of "can we", "see you" and the like.
	futurePairs  = set("can_we shall_we are_we are_you see_you see_u going_to")
	futureEnds   = []string{"тиму", "тимеш", "тиме", "тимемо", "тимем", "тимете", "тимуть", "ूंगा", "ूंगी", "ेंगे", "एगा", "एगी", "ओगे", "ओगी"}
	sentenceEnds = set(". ! ? ;")
)

// future reports that the sentence around word i is plainly about what is to come.
func (f *finder) future(i int) bool {
	if f.later[i] == 0 {
		f.readSentence(i)
	}
	return f.later[i] == 2
}

// readSentence marks every word of the sentence around i, so that a long one is read only once.
func (f *finder) readSentence(i int) {
	sameSentence := func(a, b int) bool {
		return a >= 0 && b < len(f.words) && !sentenceEnds[f.words[a].s] && !sentenceEnds[f.words[b].s] &&
			!strings.Contains(f.text[f.words[a].end:f.words[b].at], "\n")
	}
	from, to := i, i
	for sameSentence(from-1, from) {
		from--
	}
	for sameSentence(to, to+1) {
		to++
	}
	said := uint8(1)
	if f.comingWords(from, to) {
		said = 2
	}
	for j := from; j <= to; j++ {
		f.later[j] = said
	}
}

// comingWords reports a word about the future among the words from to to.
func (f *finder) comingWords(from, to int) bool {
	for j := from; j <= to; j++ {
		s := f.words[j].s
		// "ça va" is a greeting.
		if futureWords[s] && (s != "va" || f.at(j-1).s != "ça") || futurePairs[s+"_"+f.at(j+1).s] ||
			strings.HasSuffix(s, "'ll") {
			return true
		}
		verb := strings.TrimSuffix(strings.TrimSuffix(s, "ся"), "сь")
		for _, end := range futureEnds {
			if len(verb) > len(end)+2 && strings.HasSuffix(verb, end) {
				return true
			}
		}
	}
	return false
}

// weekdayEnd is the last word of the weekday at i ("sexta-feira"), and whether it is one here.
func (f *finder) weekdayEnd(i int, name dayName) (int, bool) {
	end, prev := i, f.at(i-1).s
	switch {
	case f.at(i+1).s == "-" && f.at(i+2).s == "feira":
		return i + 2, true
	case f.at(i+1).s == "feira":
		return i + 1, true
	}
	switch name.cue {
	case lastSaid:
		return end, f.saidLast(i, i)
	case preposed:
		return end, prepositions[prev] || f.saidLast(i, i)
	case ordinal:
		next := f.at(i + 1)
		return end, f.saidLast(i, i) || prev == "na" && (next.s == "" || next.sig)
	case afterDay:
		return end, prev == "hari"
	case articled:
		return end, prev == "el" || prev == "o" || prev == "no" || prev == "do" || f.saidLast(i, i)
	}
	return end, true
}

// pastWeekday reports that nothing around the weekday at words i to end makes it a coming or a repeated one.
func (f *finder) pastWeekday(i, end int) bool {
	prev, next := f.at(i-1).s, f.at(end+1).s
	for j := i - 3; j < i; j++ {
		if nextBefore[f.at(j).s] {
			return false
		}
	}
	// French "le vendredi" is every Friday, "le vendredi dernier" is not.
	if notPastBefore[prev] && (prev != "les" || !lastAfter[next]) || prev == "le" && !lastAfter[next] {
		return false
	}
	// "friday next week", "Sunday school".
	if nextAfter[next] || nextBefore[next] || next == "school" || next == "तक" || next == "ini" || next == "que" && (f.at(end+2).s == "vem" || f.at(end+2).s == "viene") {
		return false
	}
	if f.saidEarlier(i, end) {
		return false
	}
	before := lastRune(strings.TrimRight(f.text[:f.words[i].at], " "))
	return !strings.ContainsRune("«\"“„", before) && !f.future(i)
}

// besideDate reports a date a comma away, which says the day better than its weekday.
func (f *finder) besideDate(i, end int) bool {
	between := func(a, b int) bool {
		if b-a > 2 {
			return false
		}
		for j := a; j < b; j++ {
			switch f.at(j).s {
			case ",", "(", "-", "the", "le", "el":
			default:
				return false
			}
		}
		return true
	}
	for _, m := range f.found {
		if m.first > end && between(end+1, m.first) || m.last < i && between(m.last+1, i) {
			return true
		}
	}
	return false
}

func (f *finder) weekdays() {
	for i := range f.words {
		name, ok := dayNames[f.words[i].s]
		if !ok || f.used[i] {
			continue
		}
		end, is := f.weekdayEnd(i, name)
		if !is || !f.pastWeekday(i, end) || f.besideDate(i, end) {
			continue
		}
		back := (int(f.today.Weekday()) - int(name.day) + 7) % 7
		if back == 0 {
			back = 7
		}
		day := f.today.AddDate(0, 0, -back)
		first := i
		// "last week on Friday" is the Friday of that week, not the latest one.
		if p, taken := f.near(i, end, lastWeek, earlierWeek); p != 0 {
			ago := 7
			if p == earlierWeek {
				ago = 14
			}
			day = monday(f.today).AddDate(0, 0, (int(name.day)+6)%7-ago)
			first = min(first, taken[0])
			f.take(taken[0], taken[len(taken)-1])
		}
		f.add(first, end, day, day, day)
	}
}

var (
	deadline = set("на к до by until till before")
	// dayLeads are the words before a number that make it a day of the month, a space between them.
	dayLeads = []string{"on the", "el día", "el dia", "el", "le", "no dia", "do dia", "o dia", "tanggal", "tgl"}
	// After such a day comes the end of the thought, or one of these.
	afterDayWords = set("we i they what was were did there що что було был была было были ми мы ada apa को o que qué")
)

// bareDay reports the day of month at word i when the words around it name one: "20 числа", "25-го", "on the
// 20th", "el día 20", "20 तारीख". It also returns the first and last word of the phrase.
func (f *finder) bareDay(i int) (d, first, last int) {
	if d = f.dayNumber(i); d == 0 || f.used[i] {
		return 0, 0, 0
	}
	last = i
	k := i + 1
	if f.at(k).s == "-" && ordinals[f.at(k+1).s] {
		k++
	}
	suffix := ""
	if ordinals[f.at(k).s] {
		suffix, last = f.at(k).s, k
	}
	if s := f.at(last + 1).s; s == "числа" || s == "числі" || s == "तारीख" || s == "तारीख़" {
		return d, i, last + 1
	}
	after := f.at(last + 1)
	if after.s != "" && (!after.sig || after.s == ":") && !afterDayWords[after.s] {
		return 0, 0, 0
	}
	if suffix == "го" {
		return d, i, last
	}
	if first, led := f.ledDay(i, suffix != ""); led {
		return d, first, last
	}
	return 0, 0, 0
}

// ledDay reports the words before the number at i that make it a day, and where they start.
func (f *finder) ledDay(i int, suffixed bool) (int, bool) {
	for _, lead := range dayLeads {
		parts := strings.Fields(lead)
		start, fits := i-len(parts), true
		for n, part := range parts {
			fits = fits && f.at(start+n).s == part
		}
		// "on the 20" may be anything; "20th" is a date.
		if fits && (lead != "on the" || suffixed) {
			return start, true
		}
	}
	return 0, false
}

func (f *finder) bareDays() {
	for i := range f.words {
		d, first, last := f.bareDay(i)
		// "на 20-го", "by the 20th": a day to come.
		if d == 0 || deadline[f.at(first-1).s] || nextBefore[f.at(last+1).s] || f.future(i) {
			continue
		}
		back := 0
		if p, taken := f.near(first, last, lastMonth); p != 0 {
			back = 1
			first, last = min(first, taken[0]), max(last, taken[len(taken)-1])
		}
		// The latest such day; a 31st may be months back.
		for ; back < 4; back++ {
			day := date(f.today.Year(), f.today.Month()-time.Month(back), d)
			if day.Day() == d && !day.After(f.today) {
				f.add(first, last, day, day, time.Time{})
				break
			}
		}
	}
}
