package daydate

import "time"

// --- "last summer", "взимку" ---

// seasonName is a season as written: the month it starts in, and whether the word is one only beside a
// preposition or "last".
type seasonName struct {
	start time.Month
	cued  bool
}

var seasonNames = func() map[string]seasonName {
	out := map[string]seasonName{}
	add := func(cued bool, spring, summer, autumn, winter string) {
		for start, words := range map[time.Month]string{
			time.March: spring, time.June: summer, time.September: autumn, time.December: winter,
		} {
			for name := range set(words) {
				out[name] = seasonName{start: start, cued: cued}
			}
		}
	}
	add(false, "навесні весною весной", "влітку літом летом", "восени осінню осенью", "взимку зимою зимой")
	add(true, "spring весна весну весни primavera printemps वसंत बसंत",
		"summer літо літа лето лета verano été l'été verão verao गर्मियों",
		"autumn fall осінь осені осень осени otoño otono automne l'automne outono पतझड़",
		"winter зима зиму зими зимы invierno hiver l'hiver inverno सर्दियों")
	return out
}()

var (
	// Indonesian seasons are two words: "musim panas".
	musim      = map[string]time.Month{"semi": time.March, "panas": time.June, "gugur": time.September, "dingin": time.December}
	seasonCues = set("in during over last this за з с в у en em no na au di pada pendant cet este " +
		"цього цієї цією цим этого этим этой esta neste nesta cette इस")
	seasonSkips = set("the el le")
	// Words that make a season a day to come.
	seasonDeadline = set("до к на by until till before antes avant sebelum hasta até")
)

// seasonAt is the season starting at word i and its last word.
func (f *finder) seasonAt(i int) (seasonName, int, bool) {
	if f.words[i].s == "musim" {
		start, ok := musim[f.at(i+1).s]
		return seasonName{start: start, cued: true}, i + 1, ok
	}
	name, ok := seasonNames[f.words[i].s]
	return name, i, ok
}

// seasonMeant reports a past season at the words first to last.
func (f *finder) seasonMeant(first, last int, name seasonName, said bool) bool {
	prev, j := f.at(first-1).s, first-1
	if seasonSkips[prev] {
		j--
		prev = f.at(j).s
	}
	next := f.at(last + 1).s
	// Indonesian puts "this" after the season.
	cue := said || seasonCues[prev] || next == "में" || next == "ini"
	// French "été" is also "been".
	if f.words[first].s == "été" {
		cue = prev == "en" || prev == "cet"
	}
	if name.cued && !cue || seasonDeadline[prev] || f.saidEarlier(first, last) {
		return false
	}
	coming := nextBefore[f.at(first-1).s] || nextBefore[f.at(first-2).s] || nextAfter[next] ||
		next == "que" && (f.at(last+2).s == "vem" || f.at(last+2).s == "viene")
	return !coming && !f.future(first)
}

// seasons adds the latest season of the name that has begun, three calendar months of it.
func (f *finder) seasons() {
	for i := range f.words {
		name, end, ok := f.seasonAt(i)
		if !ok || f.used[i] {
			continue
		}
		said := f.saidLast(i, end)
		back, taken := f.yearWord(i, end)
		if back > 0 || !f.seasonMeant(i, end, name, said || back != 0) {
			continue
		}
		f.takeAll(taken)
		at := end + 1
		if f.at(at).s == "of" {
			at++
		}
		year, hasYear := f.year(at)
		if !hasYear {
			year = f.yearOfSeason(name.start, back, said)
		}
		from := date(year, name.start, 1)
		f.add(i, end, from, from.AddDate(0, 3, -1), time.Time{})
	}
}

// yearOfSeason is the year in which the meant season started; winter starts in December.
func (f *finder) yearOfSeason(start time.Month, back int, last bool) int {
	year := f.today.Year() + back
	if date(year, start, 1).After(f.today) {
		year--
	}
	// "last summer" asked in summer is the one before, as is a running season "of last year".
	running := !date(year, start, 1).AddDate(0, 3, -1).Before(f.today)
	if running && (last || back < 0) {
		year--
	}
	return year
}
