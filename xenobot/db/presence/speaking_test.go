//go:build testtools

package presence

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/vmihailenco/msgpack/v5"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestSpeakingSettings(t *testing.T) {
	ctx := context.Background()

	t.Run("a chat with no row has chime-ins off, the default tone, no voice matching, no topics and no card", func(t *testing.T) {
		chatID := newChat(t)
		s, err := GetFresh(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if s.ChimeMode != ChimeModeOff || s.Tone != ToneDeadpan || s.VoiceMatch || s.ChimeTopics != "" || s.CharacterCard != "" {
			t.Errorf("defaults = %+v", s)
		}
		if len(s.ChimeTopicList()) != 0 {
			t.Errorf("topic list = %v, want none", s.ChimeTopicList())
		}
		if rowCount(t, chatID) != 0 {
			t.Fatal("a read created a row")
		}
	})

	t.Run("each setter changes only its own column", func(t *testing.T) {
		chatID := newChat(t)
		if err := SetChimeMode(ctx, chatID, ChimeModeOften, 7); err != nil {
			t.Fatal(err)
		}
		if err := SetTone(ctx, chatID, TonePlayful, 7); err != nil {
			t.Fatal(err)
		}
		if err := SetVoiceMatch(ctx, chatID, true, 7); err != nil {
			t.Fatal(err)
		}
		if err := SetChimeTopics(ctx, chatID, "football, cooking", 7); err != nil {
			t.Fatal(err)
		}
		if err := SetCharacterCard(ctx, chatID, "We love football.\nNo politics.", 7); err != nil {
			t.Fatal(err)
		}
		s, err := Get(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if s.ChimeMode != ChimeModeOften || s.Tone != TonePlayful || !s.VoiceMatch {
			t.Errorf("modes = %d/%d/%v", s.ChimeMode, s.Tone, s.VoiceMatch)
		}
		if got := strings.Join(s.ChimeTopicList(), "|"); got != "football|cooking" {
			t.Errorf("topics = %q", got)
		}
		if s.CharacterCard != "We love football. No politics." {
			t.Errorf("card = %q", s.CharacterCard)
		}
		// A later write to one column keeps the others, and a Go zero and false are written.
		if err := SetChimeMode(ctx, chatID, ChimeModeOff, 7); err != nil {
			t.Fatal(err)
		}
		if err := SetVoiceMatch(ctx, chatID, false, 7); err != nil {
			t.Fatal(err)
		}
		if err := SetChimeTopics(ctx, chatID, "", 7); err != nil {
			t.Fatal(err)
		}
		s, _ = Get(ctx, chatID)
		if s.ChimeMode != ChimeModeOff || s.VoiceMatch || len(s.ChimeTopicList()) != 0 {
			t.Errorf("clear did not write: %+v", s)
		}
		if s.Tone != TonePlayful || s.CharacterCard == "" {
			t.Errorf("a write to another column lost its value: tone %d card %q", s.Tone, s.CharacterCard)
		}
	})

	t.Run("invalid values are refused before any write", func(t *testing.T) {
		chatID := newChat(t)
		if err := SetChimeMode(ctx, chatID, 4, 1); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("chime mode 4: %v", err)
		}
		if err := SetTone(ctx, chatID, -1, 1); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("tone -1: %v", err)
		}
		if err := SetChimeTopics(ctx, chatID, "a1,a2,a3,a4,a5,a6,a7,a8,a9,a10,a11", 1); !errors.Is(err, ErrListTooMany) {
			t.Errorf("eleven topics: %v", err)
		}
		if err := SetChimeTopics(ctx, chatID, "<b>x</b>", 1); !errors.Is(err, ErrListInvalid) {
			t.Errorf("markup topic: %v", err)
		}
		if err := SetCharacterCard(ctx, chatID, strings.Repeat("x", MaxCardRunes+1), 1); !errors.Is(err, ErrListTooLong) {
			t.Errorf("a 401-rune card: %v", err)
		}
		if rowCount(t, chatID) != 0 {
			t.Fatal("a refused write created a row")
		}
	})

	t.Run("a card is cleaned of control and format characters and white space is collapsed", func(t *testing.T) {
		got, err := NormalizeCharacterCard("a\u202eb\x00  c\n\n d\t\te")
		if err != nil {
			t.Fatal(err)
		}
		if got != "ab c d e" {
			t.Errorf("card = %q, want %q", got, "ab c d e")
		}
		if got, err := NormalizeCharacterCard("  \n\t "); err != nil || got != "" {
			t.Errorf("blank card = %q, %v; want empty and no error", got, err)
		}
		if _, err := NormalizeCharacterCard(strings.Repeat("я", MaxCardRunes)); err != nil {
			t.Errorf("a card of exactly %d runes was refused: %v", MaxCardRunes, err)
		}
	})

	t.Run("the table refuses an out-of-range mode or tone and an oversized card or topic list", func(t *testing.T) {
		chatID := newChat(t)
		if err := SetChimeMode(ctx, chatID, ChimeModeRare, 1); err != nil {
			t.Fatal(err)
		}
		for col, val := range map[string]any{
			"chime_mode":     4,
			"tone":           4,
			"character_card": strings.Repeat("x", 401),
			"chime_topics":   strings.Repeat("x", 401),
		} {
			if err := db.DB.Model(&models.ChatPresence{}).Where("chat_id = ?", chatID).Update(col, val).Error; err == nil {
				t.Errorf("%s = %.12v was accepted by the table", col, val)
			}
		}
	})

	t.Run("a value cached by the previous build decodes to the off values", func(t *testing.T) {
		// The previous build's Settings had none of the new fields; msgpack leaves them at zero.
		type previous struct {
			ConsensusEnabled bool   `msgpack:"ce"`
			AIReactMode      string `msgpack:"ar"`
		}
		raw, err := msgpack.Marshal(previous{ConsensusEnabled: true, AIReactMode: AIReactModeLow})
		if err != nil {
			t.Fatal(err)
		}
		var s Settings
		if err := msgpack.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		s = normalizeSettings(s)
		if s.ChimeMode != ChimeModeOff || s.Tone != ToneDeadpan || s.VoiceMatch || s.ChimeTopics != "" || s.CharacterCard != "" {
			t.Errorf("old cached value = %+v", s)
		}
	})

	t.Run("an out-of-range stored mode or tone reads as the off value", func(t *testing.T) {
		s := normalizeSettings(Settings{ChimeMode: 9, Tone: -2})
		if s.ChimeMode != ChimeModeOff || s.Tone != ToneDeadpan {
			t.Errorf("normalised = %d/%d", s.ChimeMode, s.Tone)
		}
	})
}
