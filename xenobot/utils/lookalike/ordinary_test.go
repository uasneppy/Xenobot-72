package lookalike

import "testing"

// TestLooksDisguised: what people write every day in the bot's languages is no disguise, although a word
// list folds it; look-alike letters and hidden characters are.
func TestLooksDisguised(t *testing.T) {
	for text, want := range map[string]bool{
		"Quedó en 1º lugar, el nº 5":    false,
		"Mª José, la 2ª vuelta":         false,
		"प्रत्\u200dयेक सदस्य":          false,
		"می\u200cخواهم":                 false,
		"5 µg, 7 \u03bcg, 10 kΩ":        false,
		"ℹ️ розклад, Ⓜ️ метро":          false,
		"скинь PDFку, прийшла SMSка":    false,
		"через VPNом і IT-шник":         false,
		"hello there":                   false,
		"привіт усім":                   false,
		"cаsino":                        true, // Cyrillic а
		"Зapaбoтoк щодня":               true, // Latin a, p, o
		"KAЗИHО":                        true,
		"ca\u200bsino and ca\u200dsino": true,
		"каз\u200dино":                  true,
		"𝐜𝐚𝐬𝐢𝐧𝐨":                        true,
		"nº 5: еаsy mоney":              true, // Cyrillic е, а, о
	} {
		if got := LooksDisguised(text); got != want {
			t.Errorf("LooksDisguised(%q) = %v, want %v", text, got, want)
		}
	}
}
