package wordmatch

import (
	"slices"
	"strings"
	"testing"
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
