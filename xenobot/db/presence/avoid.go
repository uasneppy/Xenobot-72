package presence

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	xenoerrors "github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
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
// clears it) with a column-targeted upsert, dropping the cache key. It replaces the whole list: a caller
// that changes one entry of the stored list uses ModifyAvoidPhrases, or it loses a change made meanwhile.
func SetAvoidPhrases(ctx context.Context, chatID int64, list []AvoidPhrase, by int64) error {
	clean, err := cleanAvoidPhrases(list)
	if err != nil {
		return err
	}
	row := defaultRow(chatID, by)
	row.AvoidPhrases = FormatAvoidPhrases(clean)
	return upsertColumns(ctx, row, []string{"avoid_phrases"})
}

// ModifyAvoidPhrases reads the chat's avoided phrases inside one locked transaction, hands mutate a copy,
// validates the list mutate returns and stores it with the column-targeted upsert, so an add, a delete and an
// action change that two admins make at one moment are all kept. A mutate that returns false writes nothing.
// It returns the list as it is stored when it returns and whether it wrote. A list that does not validate is
// the validation error (ErrInvalidValue, ErrListTooMany, ErrLexicalViolation) with nothing written.
func ModifyAvoidPhrases(ctx context.Context, chatID, by int64, mutate func([]AvoidPhrase) ([]AvoidPhrase, bool)) ([]AvoidPhrase, bool, error) {
	if mutate == nil {
		return nil, false, ErrInvalidValue
	}
	if db.DB == nil {
		return nil, false, xenoerrors.Wrap(errNoDatabase, "write chat presence setting")
	}
	var (
		list    []AvoidPhrase
		invalid error
		written bool
	)
	unlock := lockAvoidWrites()
	defer unlock()
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockAvoidChat(tx, chatID); err != nil {
			return err
		}
		var stored []string
		if err := tx.Model(&models.ChatPresence{}).Where("chat_id = ?", chatID).Limit(1).Pluck("avoid_phrases", &stored).Error; err != nil {
			return err
		}
		if len(stored) > 0 {
			list = ParseAvoidPhrases(normalizedAvoidPhrases(stored[0]))
		}
		next, ok := mutate(append([]AvoidPhrase(nil), list...))
		if !ok {
			return nil
		}
		clean, err := cleanAvoidPhrases(next)
		if err != nil {
			invalid = err
			return nil
		}
		row := defaultRow(chatID, by)
		row.AvoidPhrases = FormatAvoidPhrases(clean)
		if err := upsertColumnsTx(tx, row, []string{"avoid_phrases"}); err != nil {
			return err
		}
		list, written = clean, true
		return nil
	})
	if err != nil {
		return nil, false, xenoerrors.Wrapf(err, "change the avoided phrases of chat %d", chatID)
	}
	if invalid != nil {
		return nil, false, invalid
	}
	if written {
		cache.DeleteCache(CacheKey(chatID))
	}
	return list, written, nil
}

// nonPostgresAvoidMu serializes ModifyAvoidPhrases on non-Postgres drivers (SQLite in unit tests), where
// pg_advisory_xact_lock is unavailable.
var nonPostgresAvoidMu sync.Mutex

func lockAvoidWrites() func() {
	if db.DB != nil && db.DB.Name() != "postgres" {
		nonPostgresAvoidMu.Lock()
		return nonPostgresAvoidMu.Unlock
	}
	return func() {}
}

// lockAvoidChat serializes one chat's ModifyAvoidPhrases calls on PostgreSQL. An advisory lock and not a row
// lock, because a chat that never changed a Presence setting has no chat_presence row to lock.
func lockAvoidChat(tx *gorm.DB, chatID int64) error {
	if tx.Name() != "postgres" {
		return nil
	}
	return tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", fmt.Sprintf("xenobot:chat_presence_avoid:%d", chatID)).Error
}
