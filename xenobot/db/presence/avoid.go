package presence

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// Avoided phrases (Phase 48): short phrases a group's admins ask the bot not to use, each with the
// action taken when a reply contains one. An empty stored text is no phrases, which is what a chat has
// today.
const (
	// AvoidCut removes the phrase from a reply.
	AvoidCut = "cut"
	// AvoidRetry asks for the reply once more.
	AvoidRetry = "retry"
	// AvoidSilent drops the reply.
	AvoidSilent = "silent"

	// MaxAvoidPhrases bounds the list.
	MaxAvoidPhrases = 20
	// MinAvoidPhraseRunes and MaxAvoidPhraseRunes bound one phrase.
	MinAvoidPhraseRunes = 2
	MaxAvoidPhraseRunes = 60
)

// AvoidPhrase is one avoided phrase and the action taken when a reply holds it.
type AvoidPhrase struct {
	Action string
	Phrase string
}

func validAvoidAction(a string) bool {
	return a == AvoidCut || a == AvoidRetry || a == AvoidSilent
}

// NormalizeAvoidPhrase trims a typed phrase and collapses its white space. It returns ErrInvalidValue
// for a phrase with a line break or tab, or under MinAvoidPhraseRunes or over MaxAvoidPhraseRunes runes,
// and ErrLexicalViolation for wording blocked by lexical policy.
func NormalizeAvoidPhrase(s string) (string, error) {
	if strings.ContainsAny(s, "\n\r\t") {
		return "", ErrInvalidValue
	}
	p := cleanListEntry(s)
	if n := utf8.RuneCountInString(p); n < MinAvoidPhraseRunes || n > MaxAvoidPhraseRunes {
		return "", ErrInvalidValue
	}
	if lexguard.Check(p).Blocked {
		return "", ErrLexicalViolation
	}
	return p, nil
}

// ParseAvoidPhrases reads the stored text: one "action<TAB>phrase" per line. Lines with an unknown action
// or no phrase are dropped.
func ParseAvoidPhrases(stored string) []AvoidPhrase {
	if strings.TrimSpace(stored) == "" {
		return nil
	}
	var out []AvoidPhrase
	for _, line := range strings.Split(stored, "\n") {
		action, phrase, ok := strings.Cut(line, "\t")
		if !ok || !validAvoidAction(action) || strings.TrimSpace(phrase) == "" {
			continue
		}
		out = append(out, AvoidPhrase{Action: action, Phrase: phrase})
	}
	return out
}

// FormatAvoidPhrases is the stored text of list.
func FormatAvoidPhrases(list []AvoidPhrase) string {
	lines := make([]string, 0, len(list))
	for _, p := range list {
		lines = append(lines, p.Action+"\t"+p.Phrase)
	}
	return strings.Join(lines, "\n")
}

// AvoidPhraseList is the stored avoided phrases as a list (empty for none).
func (s Settings) AvoidPhraseList() []AvoidPhrase { return ParseAvoidPhrases(s.AvoidPhrases) }

// normalizedAvoidPhrases returns stored with every entry that no longer validates dropped and the list
// cut to MaxAvoidPhrases: an imported or hand-written value never reaches a prompt unvalidated.
func normalizedAvoidPhrases(stored string) string {
	var kept []AvoidPhrase
	for _, p := range ParseAvoidPhrases(stored) {
		phrase, err := NormalizeAvoidPhrase(p.Phrase)
		if err != nil || len(kept) >= MaxAvoidPhrases {
			continue
		}
		kept = append(kept, AvoidPhrase{Action: p.Action, Phrase: phrase})
	}
	return FormatAvoidPhrases(kept)
}

// ValidateAvoidPhrases reports why list could not be stored, or nil.
func ValidateAvoidPhrases(list []AvoidPhrase) error {
	_, err := cleanAvoidPhrases(list)
	return err
}

func cleanAvoidPhrases(list []AvoidPhrase) ([]AvoidPhrase, error) {
	if len(list) > MaxAvoidPhrases {
		return nil, ErrListTooMany
	}
	clean := make([]AvoidPhrase, 0, len(list))
	for _, p := range list {
		if !validAvoidAction(p.Action) {
			return nil, ErrInvalidValue
		}
		phrase, err := NormalizeAvoidPhrase(p.Phrase)
		if err != nil {
			return nil, err
		}
		clean = append(clean, AvoidPhrase{Action: p.Action, Phrase: phrase})
	}
	return clean, nil
}

// SetAvoidPhrases validates every entry and the count before any write, then stores the list (empty
// clears it) with a column-targeted upsert, dropping the cache key.
func SetAvoidPhrases(ctx context.Context, chatID int64, list []AvoidPhrase, by int64) error {
	clean, err := cleanAvoidPhrases(list)
	if err != nil {
		return err
	}
	row := defaultRow(chatID, by)
	row.AvoidPhrases = FormatAvoidPhrases(clean)
	return upsertColumns(ctx, row, []string{"avoid_phrases"})
}
