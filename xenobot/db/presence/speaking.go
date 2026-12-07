package presence

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// Speaking settings (Phase 37): how often the bot speaks up unprompted, its tone, whether it follows
// the group's own message style, the topics it speaks up about and a short character card. Zero is the
// value a chat has today, so an unset column and an old cached value read as off, deadpan, no voice
// matching, no topics and no card.
const (
	// ChimeModeOff never speaks up unprompted (the stored default).
	ChimeModeOff = 0
	// ChimeModeRare speaks up now and then: a high bar and long quiet periods.
	ChimeModeRare = 1
	// ChimeModeSometimes is the middle setting.
	ChimeModeSometimes = 2
	// ChimeModeOften speaks up most readily, still with cooldowns and a daily cap.
	ChimeModeOften = 3

	// ToneDeadpan is the persona as it is (the stored default).
	ToneDeadpan = 0
	// ToneWarm is warmer and friendlier than the persona.
	ToneWarm = 1
	// TonePlayful is lighter and jokier than the persona.
	TonePlayful = 2
	// ToneFormal is more formal and restrained than the persona.
	ToneFormal = 3

	// MaxCardRunes bounds the character card.
	MaxCardRunes = 400
)

// ValidChimeMode reports whether n is a stored chime-in mode.
func ValidChimeMode(n int) bool {
	return n >= ChimeModeOff && n <= ChimeModeOften
}

// ValidTone reports whether n is a stored tone.
func ValidTone(n int) bool {
	return n >= ToneDeadpan && n <= ToneFormal
}

func normalizeChimeMode(n int) int {
	if ValidChimeMode(n) {
		return n
	}
	return ChimeModeOff
}

func normalizeTone(n int) int {
	if ValidTone(n) {
		return n
	}
	return ToneDeadpan
}

// ChimeTopicList is the stored chime-in topics as a list (empty for none).
func (s Settings) ChimeTopicList() []string { return splitStoredList(s.ChimeTopics) }

// NormalizeCharacterCard cleans a typed character card: control, format and private-use characters are
// dropped and every run of white space becomes one space, so the card is one plain line. A blank card is
// valid and means no card. It returns ErrListTooLong for a card of more than MaxCardRunes runes, and
// ErrLexicalViolation when the card contains wording blocked by lexical policy. The card is shown to a
// model, so it is only ever stored through this function.
func NormalizeCharacterCard(raw string) (string, error) {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case unicode.IsSpace(r):
			b.WriteRune(' ')
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Co, r):
		default:
			b.WriteRune(r)
		}
	}
	card := strings.Join(strings.Fields(b.String()), " ")
	if utf8.RuneCountInString(card) > MaxCardRunes {
		return "", ErrListTooLong
	}
	if lexguard.Check(card).Blocked {
		return "", ErrLexicalViolation
	}
	return card, nil
}

// normalizedCard returns stored cleaned by NormalizeCharacterCard, or "" when it does not pass: an
// imported or hand-written card never reaches the table unvalidated.
func normalizedCard(stored string) string {
	card, err := NormalizeCharacterCard(stored)
	if err != nil {
		return ""
	}
	return card
}

// SetChimeMode writes the chime-in mode with a column-targeted upsert and drops the cache key.
func SetChimeMode(ctx context.Context, chatID int64, mode int, by int64) error {
	if !ValidChimeMode(mode) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.ChimeMode = int16(mode) // #nosec G115 -- validated as 0 to 3
	return upsertColumns(ctx, row, []string{"chime_mode"})
}

// SetTone writes the tone with a column-targeted upsert and drops the cache key.
func SetTone(ctx context.Context, chatID int64, tone int, by int64) error {
	if !ValidTone(tone) {
		return ErrInvalidValue
	}
	row := defaultRow(chatID, by)
	row.Tone = int16(tone) // #nosec G115 -- validated as 0 to 3
	return upsertColumns(ctx, row, []string{"tone"})
}

// SetVoiceMatch writes voice_match with a column-targeted upsert and drops the cache key.
func SetVoiceMatch(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.VoiceMatch = on
	return upsertColumns(ctx, row, []string{"voice_match"})
}

// SetChimeTopics validates raw with NormalizeTopics and stores the topics (one per line; empty clears
// them) with a column-targeted upsert, dropping the cache key.
func SetChimeTopics(ctx context.Context, chatID int64, raw string, by int64) error {
	list, err := NormalizeTopics(raw)
	if err != nil {
		return err
	}
	row := defaultRow(chatID, by)
	row.ChimeTopics = strings.Join(list, "\n")
	return upsertColumns(ctx, row, []string{"chime_topics"})
}

// SetCharacterCard validates raw with NormalizeCharacterCard and stores the card (empty clears it) with
// a column-targeted upsert, dropping the cache key.
func SetCharacterCard(ctx context.Context, chatID int64, raw string, by int64) error {
	card, err := NormalizeCharacterCard(raw)
	if err != nil {
		return err
	}
	row := defaultRow(chatID, by)
	row.CharacterCard = card
	return upsertColumns(ctx, row, []string{"character_card"})
}

// SetActiveFloor writes active_floor with a column-targeted upsert and drops the cache key.
func SetActiveFloor(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.ActiveFloor = on
	return upsertColumns(ctx, row, []string{"active_floor"})
}

// SetChimeMedia writes chime_media with a column-targeted upsert and drops the cache key.
func SetChimeMedia(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.ChimeMedia = on
	return upsertColumns(ctx, row, []string{"chime_media"})
}

// SetChimeMediaDrop writes chime_media_drop with a column-targeted upsert and drops the cache key.
func SetChimeMediaDrop(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.ChimeMediaDrop = on
	return upsertColumns(ctx, row, []string{"chime_media_drop"})
}

