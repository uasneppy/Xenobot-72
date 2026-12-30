package daydate

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// --- numbers: 25.12, 3.05, 25/12, 25.12.2026, 2026-12-25 ---

var (
	numberRun = regexp.MustCompile(`[0-9]+(?:[./-][0-9]+)*`)
	isoDate   = regexp.MustCompile(`^(20[0-9]{2})-([0-9]{2})-([0-9]{2})$`)
	longDate  = regexp.MustCompile(`^([0-9]{1,2})[./]([0-9]{1,2})[./](20[0-9]{2})$`)
	shortYear = regexp.MustCompile(`^([0-9]{2})[./]([0-9]{2})[./]([0-9]{2})$`)
	noYear    = regexp.MustCompile(`^([0-9]{1,2})([./])([0-9]{2})$`)
)

var (
	// unitWords after a number make it a measure, a price or a time of day.
	unitWords = set("km км kg кг m м cm см mm мм g г gram грам l л ml мл gb гб tb тб mb мб mbps ghz mhz px fps " +
		"грн гривень гривні гривнях uah usd usdt btc eur руб рублей рублів р zł zl злотих злотых zloty євро евро " +
		"долар долари доларів долларов рупий rubles pounds rs rp rupees rupiah ribu juta dollars euros euro dolares " +
		"reais k x h год годин годины hours hrs heure heures horas часов часа mins min хв мин uhr am pm вечора " +
		"вечера вечора ранку утра ночі ночи дня people людей раз разів раза шт бал бала балла балів баллов points кіло kilos lbs " +
		"mph відсотків процентов percent")
	// versionWords before one make it a version, a room, a price or a score.
	versionWords = set("v ver version версія версії версия версии versión versão versi python ios android go node " +
		"php rp rs windows win macos ubuntu debian java ruby rust kotlin swift postgres mysql unity blender iphone " +
		"patch build release chapter глава розділ room кімната комната каб кабінет кабинет аудиторія аудитория " +
		"apartment квартира habitación chambre salle ruang kamar कमरा score rating rate рахунок счет счёт " +
		"price ціна цена prix precio preço harga")
	timeWords = set("at о об в jam pukul las à às as")
	// dayCues before "3.05" make it a date: with one digit for the day it is as often a price or a number.
	dayCues = set("було був була были был была было за від с з після до про on el le du em del pada tanggal")
)

func (f *finder) numeric() {
	question := strings.ContainsAny(f.text, "?？")
	for _, loc := range numberRun.FindAllStringIndex(f.text, -1) {
		before, after := f.text[:loc[0]], f.text[loc[1]:]
		if !standsAlone(before, after) {
			continue
		}
		d, m, year, ok := readDate(f.text[loc[0]:loc[1]], before, after, question)
		if !ok {
			continue
		}
		first, last := f.wordAt(loc[0]), f.wordAt(loc[1]-1)
		back := 0
		if year == 0 {
			var taken []int
			back, taken = f.yearWord(first, last)
			f.takeAll(taken)
		}
		f.day(first, last, d, m, year, back)
	}
}

// readDate reads one run of digits and separators; year is 0 when none is written.
func readDate(run, before, after string, question bool) (d, m, year int, ok bool) {
	if p := isoDate.FindStringSubmatch(run); p != nil {
		return atoi(p[3]), atoi(p[2]), atoi(p[1]), true
	}
	if p := longDate.FindStringSubmatch(run); p != nil {
		return atoi(p[1]), atoi(p[2]), atoi(p[3]), true
	}
	if p := shortYear.FindStringSubmatch(run); p != nil {
		return atoi(p[1]), atoi(p[2]), 2000 + atoi(p[3]), true
	}
	p := noYear.FindStringSubmatch(run)
	if p == nil {
		return 0, 0, 0, false
	}
	d, m = atoi(p[1]), atoi(p[3])
	prev, next := lastWord(before), firstWord(after)
	// A slash with a small first number is a fraction, a rating or a month written first.
	if (p[2] == "/" && d <= 12) || unitWords[next] || versionWords[prev] || (d <= 23 && timeWords[prev]) ||
		priceOrTime(before, after) {
		return 0, 0, 0, false
	}
	if len(p[1]) == 1 && (p[2] != "." || (!question && !dayCues[prev] && next != "को")) {
		return 0, 0, 0, false
	}
	return d, m, 0, true
}

// wordAt is the index of the word that holds the byte at offset.
func (f *finder) wordAt(offset int) int {
	i, _ := slices.BinarySearchFunc(f.words, offset, func(w word, at int) int {
		switch {
		case w.end <= at:
			return -1
		case w.at > at:
			return 1
		}
		return 0
	})
	return i
}

// priceOrTime reports a currency sign or "a.m." a space away from the number.
func priceOrTime(before, after string) bool {
	after = strings.TrimLeft(after, " \t\u00a0")
	sign := func(r rune) bool { return unicode.Is(unicode.Sc, r) || r == '%' }
	return sign(lastRune(strings.TrimRight(before, " \t\u00a0"))) || sign(firstRune(after)) ||
		strings.HasPrefix(after, "a.m") || strings.HasPrefix(after, "p.m")
}

func firstRune(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

func lastRune(s string) rune {
	r, _ := utf8.DecodeLastRuneInString(s)
	return r
}

// standsAlone reports that a number is no part of a longer token: a version, a price, a path or a time.
func standsAlone(before, after string) bool {
	if r, size := utf8.DecodeLastRuneInString(before); size > 0 {
		if unicode.IsLetter(r) || unicode.IsSymbol(r) || strings.ContainsRune("/\\.-_:#№", r) {
			return false
		}
		if r == ',' && unicode.IsDigit(lastRune(before[:len(before)-size])) {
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
	return (r != ':' && r != ',') || !unicode.IsDigit(firstRune(after[size:]))
}

// lastWord and firstWord are the nearest run of letters, without reading the rest of the message.
func lastWord(s string) string {
	s = strings.TrimRightFunc(s, notLetter)
	i := strings.LastIndexFunc(s, notLetter)
	if i < 0 {
		return s
	}
	_, size := utf8.DecodeRuneInString(s[i:])
	return s[i+size:]
}

func firstWord(s string) string {
	s = strings.TrimLeftFunc(s, notLetter)
	if end := strings.IndexFunc(s, notLetter); end >= 0 {
		return s[:end]
	}
	return s
}

func notLetter(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) }

func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}
