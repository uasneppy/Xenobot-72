package lookalike

import (
	"testing"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

func TestFold(t *testing.T) {
	contains := []struct {
		name, text, word string
		want             bool
	}{
		{"Cyrillic a inside Latin", "cаsino", "casino", true},
		{"upper-case look-alikes", "САSINO", "casino", true},
		{"Greek omicron", "casinο", "casino", true},
		{"zero-width space inside", "ca\u200bsino", "casino", true},
		{"soft hyphen inside", "ca\u00adsino", "casino", true},
		{"full-width letters", "ｃａｓｉｎｏ", "casino", true},
		{"mathematical bold", "𝐜𝐚𝐬𝐢𝐧𝐨", "casino", true},
		{"circled letter", "cⓐsino", "casino", true},
		{"Latin letters in a Cyrillic word", "кaзинo", "казино", true},
		{"Ukrainian i", "пiвo", "пі", true},
		{"pure Cyrillic is not Latin", "сор", "cop", false},
		{"pure Latin is not Cyrillic", "cop", "сор", false},
		{"a plain word is not a disguise", "casino", "casino", false},
		{"emoji selector after the word", "casino❤️", "casino", false},
		{"trademark sign after the word", "casino™", "casino", false},
		{"accented letter", "é cafe", "cafe", false},
		{"undisguised then disguised", "casino and cаsino", "casino", true},
		{"disguise in another word only", "casino аnd more", "casino", false},
		{"phrase over a disguised word", "frее money now", "free money", true},
		{"empty pattern", "cаsino", "", false},
		{"not there", "cаsino", "poker", false},
		{"micro sign is not m", "10\u00b5g", "mg", false},
		{"Greek mu is not m", "10\u03bcg", "mg", false},
		{"capital Greek mu is m", "\u039coney", "money", true},
		{"disguise after a modifier apostrophe", "м\u02bcяco", "яco", true},
	}
	for _, c := range contains {
		t.Run(c.name, func(t *testing.T) {
			if got := Fold(c.text).Contains(Fold(c.word).Text()); got != c.want {
				t.Errorf("Fold(%q).Contains(%q) = %v, want %v (folded %q)", c.text, c.word, got, c.want, Fold(c.text).Text())
			}
		})
	}

	disguised := map[string]bool{
		"cаsino": true, "ca\u200bsino": true, "ｃａsino": true,
		"casino": false, "casino❤️": false, "é": false, "e\u0301": false, "сор": false, "ἀγάπη": false,
		"привіт, world": false, "👨\u200d👩\u200d👧": false, "a \u200b b": false, "casino\u200b": false, "": false,
		"Telegram\u02bcу": false, "м\u02bcяч": false,
	}
	for text, want := range disguised {
		if got := Fold(text).HasDisguise(); got != want {
			t.Errorf("Fold(%q).HasDisguise() = %v, want %v", text, got, want)
		}
	}
}

// TestContainsWhere: an occurrence the caller refuses is passed over for the next one, and only an
// occurrence over a disguised word is offered.
func TestContainsWhere(t *testing.T) {
	folded := Fold("casino superc\u0430sino c\u0430sino") // the last two hold a Cyrillic a
	var offered []int
	alone := func(text string, start, end int) bool {
		offered = append(offered, start)
		if text[start:end] != "casino" {
			t.Errorf("offered %q", text[start:end])
		}
		return text[start-1] == ' '
	}
	if !folded.ContainsWhere("casino", alone) || len(offered) != 2 {
		t.Errorf("offered at %v, want the two disguised words and the second accepted", offered)
	}
	if folded.ContainsWhere("casino", func(string, int, int) bool { return false }) {
		t.Error("every occurrence was refused, want no match")
	}
}

// TestPlainCyrillicNeedsNoNormalisation holds the shortcut for the basic Cyrillic letters.
func TestPlainCyrillicNeedsNoNormalisation(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() { disguisedWord("Привітання") }); n != 0 {
		t.Errorf("disguisedWord of a Cyrillic word allocates %v times, want 0", n)
	}
}

// TestFoldStable holds the output a fingerprint is built on: joiners of Hindi and Persian do not
// break it, the same input gives the same text and folding a folded text changes nothing.
func TestFoldStable(t *testing.T) {
	for text, want := range map[string]string{
		"Cаsino ❤️ NOW":    "casino ❤ now",
		"क्\u200dष":        "क्ष",
		"می\u200cروم":      "میروم",
		"о\u0301":          "ó",
		"e\u200b\u0301":    "é",
		"ї":                "ï",
		"\xff\u200bbroken": "\ufffdbroken",
	} {
		got := Fold(text).Text()
		if got != want {
			t.Errorf("Fold(%q).Text() = %q, want %q", text, got, want)
		}
		if again := Fold(got).Text(); again != got {
			t.Errorf("folding %q again gives %q", got, again)
		}
	}
}

// TestLookalikeTable holds the table: every entry is one lower-case composed letter mapping to one
// other letter of one of the three alphabets, no entry is listed twice and no target is folded again.
func TestLookalikeTable(t *testing.T) {
	seen := map[rune]rune{}
	for _, pair := range lookalikes {
		from, to := []rune(pair.from), []rune(pair.to)
		if len(from) != 1 || len(to) != 1 {
			t.Errorf("%q -> %q: each side is one letter", pair.from, pair.to)
			continue
		}
		if _, dup := seen[from[0]]; dup {
			t.Errorf("%q is listed twice", pair.from)
		}
		seen[from[0]] = to[0]
		for _, r := range []rune{from[0], to[0]} {
			if !unicode.IsLower(r) || norm.NFKC.String(string(r)) != string(r) || alphabetOf(r) == 0 {
				t.Errorf("%q -> %q: %q is not a lower-case composed Latin, Cyrillic or Greek letter", pair.from, pair.to, r)
			}
		}
		if alphabetOf(from[0]) == alphabetOf(to[0]) {
			t.Errorf("%q -> %q stays in one alphabet", pair.from, pair.to)
		}
	}
	for from, to := range seen {
		if _, again := seen[to]; again {
			t.Errorf("%q maps to %q, which is mapped again", from, to)
		}
	}
}
