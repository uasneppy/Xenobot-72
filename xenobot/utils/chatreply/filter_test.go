package chatreply

import (
	"strings"
	"testing"
)

func TestSanitizeLeavesNothingToClick(t *testing.T) {
	for in, want := range map[string]string{
		"go to evil.com/free now":          "go to [link removed] now",
		"join telegram.dog/spamchan":       "join [link removed]",
		"join T.ME/spamchan":               "join [link removed]",
		"see shop.evil.co.uk:8080/x?y=1 .": "see [link removed] .",
		"see сайт.укр/акція":               "see [link removed]",
		"win at evil.com?ref=1":            "win at [link removed]",
		"ton://transfer/abc":               "[link removed]",
		// Alone, a name stays readable and is no link: every dot is followed by a zero-width space.
		"visit evil.com.ua today": "visit evil.\u200bcom.\u200bua today",
		"edit main.py, then stop": "edit main.\u200bpy, then stop",
		"spamchan.t.me":           "spamchan.\u200bt.\u200bme",
		// Ordinary text is left alone.
		"version 1.2.3 costs 4.50, e.g. here... ok": "version 1.2.3 costs 4.50, e.g. here... ok",
		"Привіт. Як ти?":                            "Привіт. Як ти?",
		"use Node.js/React and/or Go":               "use Node.\u200bjs/React and/or Go",
	} {
		got := Sanitize(in)
		if got != want {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
		if again := Sanitize(got); again != got {
			t.Errorf("Sanitize is not idempotent on %q: %q", got, again)
		}
		if wantLink := strings.Contains(want, LinkRemoved); HasLink(in) != wantLink {
			t.Errorf("HasLink(%q) = %v", in, !wantLink)
		}
	}
}
