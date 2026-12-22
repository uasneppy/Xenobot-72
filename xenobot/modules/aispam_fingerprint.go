package modules

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/lookalike"
)

// spamFingerprintMinRunes is the shortest folded text that gets a fingerprint: a shorter one ("hi",
// an emoji) is said by too many people for one verdict to speak for all of them.
const spamFingerprintMinRunes = 20

// spamFingerprint is what a "good" or "bad" mark (chat_spam_marks) is about: 32 hex digits over the
// judged text, folded once (case and look-alike letters count as one) with its white space
// collapsed, and over every word of it that looks like a link, as written. A link is never folded,
// so a look-alike domain is another text. It is "" for a text shorter than 20 characters. It holds
// no key, and what it means changes with lookalike.Fold.
func spamFingerprint(v moderationView) string {
	raw := v.MatchText()
	folded := strings.Join(strings.Fields(lookalike.Fold(raw).Text()), " ")
	if utf8.RuneCountInString(folded) < spamFingerprintMinRunes {
		return ""
	}
	var links []string
	for _, word := range strings.Fields(raw) {
		word = strings.Trim(word, ".,;:!?()[]{}<>\"'«»…")
		if i := strings.IndexAny(word, "./"); i > 0 && i < len(word)-1 {
			links = append(links, word)
		}
	}
	slices.Sort(links)
	buf := fmt.Appendf(nil, "%d:%s", len(folded), folded)
	for _, link := range slices.Compact(links) {
		buf = fmt.Appendf(buf, "%d:%s", len(link), link)
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:16])
}
