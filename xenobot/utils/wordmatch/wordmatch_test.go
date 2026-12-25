package wordmatch

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/lookalike"
)

// matches reads token as a typed entry and asks whether it occurs in text, as the word list does.
func matches(token, text string) bool {
	return slices.ContainsFunc(Views(strings.ToLower(text)), Parse(token).In)
}

func TestWholeWords(t *testing.T) {
	cases := []struct {
		name, token, text string
		want              bool
	}{
		{"alone", "бот", "бот", true},
		{"another letter case", "бот", "Цей БОТ продає", true},
		{"inside a word", "бот", "У суботу в мене робота", false},
		{"inside one word and whole later", "бот", "у суботу прийде бот", true},
		{"an ending", "бот", "напиши ботові", false},
		{"a beginning", "ass", "a class of people", false},
		{"punctuation around", "бот", "(бот), «бот»!", true},
		{"a hyphen is no letter", "бот", "бот-канал", true},
		{"a digit joins", "бот", "бот2", false},
		{"an underscore joins", "bot", "my_bot", false},
		{"in a link", "casino", "https://casino-bonus.com/x", true},
		{"inside a link's word", "casino", "https://supercasino.com", false},

		{"open right", "спам*", "це спамер", true},
		{"open right keeps the left closed", "спам*", "антиспам", false},
		{"open left", "*бот", "чатбот тут", true},
		{"open left keeps the right closed", "*бот", "роботи", false},
		{"both open", "*бот*", "У суботу", true},
		{"a star inside is a star", "c*ck", "you c*ck", true},
		{"a star inside is no wildcard", "c*ck", "you cock", false},

		{"an edge that is no letter needs no boundary", "$$$", "заробіток$$$тут", true},
		{"a name with a sign", "@name", "пиши@name зараз", true},
		{"the other edge still does", "@name", "@names", false},
		{"a link", "t.me/x", "https://t.me/x", true},
		{"a longer link", "t.me/x", "https://t.me/xyz", false},
		{"an emoji", "🎰", "казино🎰🎰", true},

		{"an apostrophe between letters", "ять", "п'ять", false},
		{"a typographic apostrophe", "ять", "п\u2019ять", false},
		{"a modifier apostrophe", "ять", "п\u02bcять", false},
		{"an apostrophe after the word", "бот", "бот'и", false},
		{"apostrophes as quotes", "бот", "'бот' і \u2019бот\u2019 і \u02bcбот\u02bc", true},
		{"a word with an apostrophe", "п'ять", "дай п'ять", true},

		{"a mark on the last letter", "cafe", "cafe\u0301", false},
		{"a mark on the letter before", "на", "е\u0301на", false},
		{"an emoji selector before", "casino", "❤\ufe0fcasino", true},
		{"an emoji selector after", "casino", "casino\ufe0f", true},
		{"a keycap before", "casino", "1\ufe0f\u20e3casino", true},
		{"a soft hyphen hides no boundary", "кур", "кур\u00adси", false},
		{"a zero-width space hides no boundary", "кур", "до\u200bкур", false},
		{"an invisible character at the end", "кур", "кур\u200b!", true},

		{"blank characters around the word", "кур", "до\u2800кур\u3164сі", true},
		{"a blank character inside a word", "кур", "к\u2800ур", false},
		{"a phrase over blank characters", `"free money"`, "get free\u2800 \uffa0money", true},
		{"a blank character as the entry", "\u2800", "a\u2800b", true},

		{"a script without spaces", "免费", "点击免费领取", true},
		{"a word beside such a script", "casino", "免费casino领取", true},

		{"a phrase", `"free money"`, "Get FREE money now", true},
		{"a phrase over a line break", `"free money"`, "free \n\t money", true},
		{"a phrase over a no-break space", `"free money"`, "free\u00a0money", true},
		{"a phrase is whole words", `"free money"`, "carefree money", false},
		{"a phrase's words apart", `"free money"`, "free your money", false},
		{"a phrase with an open end", `"free mone*"`, "free moneyyy", true},
		{"the star outside the quotes", `"free mone"*`, "free moneyyy", true},
		{"nothing typed", "**", "anything", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := matches(c.token, c.text); got != c.want {
				t.Errorf("%q in %q = %v, want %v", c.token, c.text, got, c.want)
			}
		})
	}
}

// TestAnywhere: an entry stored before whole words existed has no mode and matches inside words, as it did.
func TestAnywhere(t *testing.T) {
	old := Entry{Word: "бот"}
	if !old.In("у суботу") || old.In("у неділю") {
		t.Error("an old entry must match anywhere and only where it occurs")
	}
	if got := old.Shown(); got != "*бот*" {
		t.Errorf("shown = %q, want *бот*", got)
	}
	if (Entry{}).In("text") {
		t.Error("an empty entry matches nothing")
	}
}

func TestSplit(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"", nil},
		{" \n\t ", nil},
		{"spam  scam\neggs", []string{"spam", "scam", "eggs"}},
		{`one "free money" two`, []string{"one", `"free money"`, "two"}},
		{"\u201cfree money\u201d \u201eшвидкі гроші\u201c \u201eszybka kasa\u201d «легкі гроші»",
			[]string{"\u201cfree money\u201d", "\u201eшвидкі гроші\u201c", "\u201eszybka kasa\u201d", "«легкі гроші»"}},
		{`*"free money"* x`, []string{`*"free money"*`, "x"}},
		{`"free money"spam`, []string{`"free money"`, "spam"}},
		// A quote that is never closed holds the rest of its line, never the lines after it.
		{"\"free money \nspam", []string{`"free money`, "spam"}},
		{"\"free money\n\"easy cash\"", []string{`"free money`, `"easy cash"`}},
		// A phrase pasted over several lines is one entry: its small words are never entries of their own.
		{"\"заробіток\nбез вкладень\" x", []string{"\"заробіток\nбез вкладень\"", "x"}},
		{"*«заробіток\nбез\nвкладень»* x", []string{"*«заробіток\nбез\nвкладень»*", "x"}},
		{"\u201eшвидкі\nгроші\u201c", []string{"\u201eшвидкі\nгроші\u201c"}},
		// The next quote opens another phrase, so the one before was never closed.
		{"«free money\n«easy cash»", []string{"«free money", "«easy cash»"}},
		{"\"free money\nspam \"easy cash\"", []string{`"free money`, "spam", `"easy cash"`}},
		// A quote inside a word is a character of the word.
		{`5" pipe`, []string{`5"`, "pipe"}},
	}
	for _, c := range cases {
		if got := Split(c.text); !slices.Equal(got, c.want) {
			t.Errorf("Split(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}

func TestParseAndShown(t *testing.T) {
	cases := []struct {
		token string
		want  Entry
		shown string
	}{
		{"SpAm", Entry{"spam", Whole}, "spam"},
		{"спам*", Entry{"спам", Listed | LeftClosed}, "спам*"},
		{"*бот", Entry{"бот", Listed | RightClosed}, "*бот"},
		{"*бот*", Entry{"бот", Listed}, "*бот*"},
		{"**бот***", Entry{"бот", Listed}, "*бот*"},
		{`"Free   Money"`, Entry{"free money", Whole}, `"free money"`},
		{`"free money*"`, Entry{"free money", Listed | LeftClosed}, `"free money*"`},
		{`*"free money"`, Entry{"free money", Listed | RightClosed}, `"*free money"`},
		{`"free money`, Entry{"free money", Whole}, `"free money"`},
		{`"* free money *"`, Entry{"free money", Listed}, `"*free money*"`},
		{`"spam"`, Entry{"spam", Whole}, "spam"},
		{`"«spam»"`, Entry{"spam", Whole}, "spam"},
		{`«5" pipe»`, Entry{`5" pipe`, Whole}, `«5" pipe»`},
		{"***", Entry{"", Listed}, "**"},
		{`""`, Entry{"", Whole}, ""},
	}
	for _, c := range cases {
		got := Parse(c.token)
		if got != c.want {
			t.Errorf("Parse(%q) = %+v, want %+v", c.token, got, c.want)
		}
		if shown := got.Shown(); shown != c.shown {
			t.Errorf("Parse(%q).Shown() = %q, want %q", c.token, shown, c.shown)
		}
		if c.want.Word == "" {
			continue
		}
		// What a list shows can be typed back.
		tokens := Split(got.Shown())
		if len(tokens) != 1 || Parse(tokens[0]) != got {
			t.Errorf("%q typed back = %q, want %+v", got.Shown(), tokens, got)
		}
	}
}

func TestValidMode(t *testing.T) {
	for mode, want := range map[int]bool{-1: false, 0: true, 1: false, 2: false, 3: false, 4: true, 5: true, 6: true, 7: true, 8: false} {
		if got := ValidMode(mode); got != want {
			t.Errorf("ValidMode(%d) = %v, want %v", mode, got, want)
		}
	}
}

// referenceFits and the functions under it are the edge check as it was before the one-pass index,
// kept to compare the two.
func referenceFits(e Entry, text string, start, end int) bool {
	first, _ := utf8.DecodeRuneInString(text[start:end])
	last, _ := utf8.DecodeLastRuneInString(text[start:end])
	if e.Mode&LeftClosed != 0 && !lookalike.Invisible(first) && referenceJoined(text[:start], text[start:]) {
		return false
	}
	return e.Mode&RightClosed == 0 || lookalike.Invisible(last) || !referenceJoined(text[:end], text[end:])
}

func referenceJoined(left, right string) bool {
	last, before := referenceLastRune(left)
	next, after := referenceFirstRune(right)
	switch {
	case apostrophe(last):
		last, _ = referenceLastRune(before)
		return letter(last) && letter(next)
	case apostrophe(next):
		next, _ = referenceFirstRune(after)
		return letter(last) && letter(next)
	}
	return wordRune(last) && (wordRune(next) || unicode.In(next, unicode.Mn, unicode.Mc))
}

func referenceLastRune(s string) (last rune, before string) {
	for s != "" {
		r, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
		if !lookalike.Invisible(r) && !unicode.In(r, unicode.Mn, unicode.Mc) {
			return r, s
		}
	}
	return 0, ""
}

func referenceFirstRune(s string) (first rune, after string) {
	for s != "" {
		r, size := utf8.DecodeRuneInString(s)
		s = s[size:]
		if !lookalike.Invisible(r) {
			return r, s
		}
	}
	return 0, ""
}

func referenceIn(e Entry, text string) bool {
	for from := 0; e.Word != ""; {
		i := strings.Index(text[from:], e.Word)
		if i < 0 {
			return false
		}
		start := from + i
		if referenceFits(e, text, start, start+len(e.Word)) {
			return true
		}
		from = start + 1
	}
	return false
}

// TestEdgesMatchReference compares In with the old edge check over random texts made of everything the
// check tells apart.
func TestEdgesMatchReference(t *testing.T) {
	alphabet := []rune{'a', 'b', 'я', '1', '_', ' ', '!', '$', '\'', '’', 'ʼ', '\u0301', '\u0903',
		'\ufe0f', '\u200b', '\u00ad', '\u2800', '\u3164', '漢', '🎰'}
	rng := rand.New(rand.NewPCG(1, 2))
	draw := func(n int) string {
		runes := make([]rune, n)
		for i := range runes {
			runes[i] = alphabet[rng.IntN(len(alphabet))]
		}
		return string(runes)
	}
	modes := []int{Anywhere, Listed, Listed | LeftClosed, Listed | RightClosed, Whole}
	for range 200000 {
		e := Entry{Word: draw(1 + rng.IntN(3)), Mode: modes[rng.IntN(len(modes))]}
		text := draw(rng.IntN(16))
		if got, want := e.In(text), referenceIn(e, text); got != want {
			t.Fatalf("%+q mode %d in %+q = %v, want %v", e.Word, e.Mode, text, got, want)
		}
		// One Fitter is asked about several texts, as the disguised-word look asks it.
		fits := e.Fitter()
		for _, other := range []string{text, draw(4) + e.Word + draw(4), text} {
			if i := strings.Index(other, e.Word); i >= 0 {
				end := i + len(e.Word)
				if got, want := fits(other, i, end), referenceFits(e, other, i, end); got != want {
					t.Fatalf("%+q mode %d at %d of %+q = %v, want %v", e.Word, e.Mode, i, other, got, want)
				}
			}
		}
	}
}

// TestInIsFastOnLongMarkRuns: entries of marks over a message that is one long run of marks used to
// take seconds, because every occurrence walked back over the whole text.
func TestInIsFastOnLongMarkRuns(t *testing.T) {
	text := "a" + strings.Repeat("\u0301", 4090)
	start := time.Now()
	for i := range 30 {
		marks := 2 + i*98/29
		e := Entry{Word: strings.Repeat("\u0301", marks), Mode: Whole}
		if e.In(text) {
			t.Fatalf("a run of %d marks after a letter is no whole word", marks)
		}
	}
	// Wide enough to hold under -race with coverage on a slow runner.
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("30 entries took %v", took)
	}
}
