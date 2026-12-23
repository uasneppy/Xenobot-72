package lookalike

import "regexp"

// What ordinary writing has and Fold counts as a disguise: ordinal and unit signs ("nº 5", "5 µg", "10 kΩ"), the
// two emoji made of a letter, the joiners Hindi and Persian are spelled with, and an abbreviation with a
// Cyrillic ending ("SMSка").
var (
	ordinarySigns   = regexp.MustCompile(`[ºªµμΩℹⓂ]`)
	ordinaryJoiners = regexp.MustCompile(`([^\p{Latin}\p{Cyrillic}\p{Greek}\s])[\x{200C}\x{200D}]+`)
	ordinaryEndings = regexp.MustCompile(`([A-Z]{2,})([а-яёіїєґ])`)
)

// LooksDisguised is HasDisguise for whoever is told of it rather than matching words: a text with
// nothing but the ordinary forms above has no disguise.
func LooksDisguised(s string) bool {
	if isASCII(s) {
		return false
	}
	s = ordinarySigns.ReplaceAllString(s, " ")
	s = ordinaryJoiners.ReplaceAllString(s, "$1")
	return Fold(ordinaryEndings.ReplaceAllString(s, "$1 $2")).HasDisguise()
}
