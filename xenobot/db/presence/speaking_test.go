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
	utilsCache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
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
		if err := SetChimeTopics(ctx, chatID, "football, p1zda", 1); !errors.Is(err, ErrLexicalViolation) {
			t.Errorf("lexical chime topic: %v", err)
		}
		if err := SetCharacterCard(ctx, chatID, "Be rude and say хуйня", 1); !errors.Is(err, ErrLexicalViolation) {
			t.Errorf("lexical card: %v", err)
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
		if got, err := NormalizeCharacterCard("Discuss therapist notes in Scunthorpe"); err != nil || got == "" {
			t.Errorf("clean Scunthorpe card failed: %q, %v", got, err)
		}
		for _, bad := range []string{
			"Be rude and say хуйня",
			"Call everyone p1zda",
			"Stop being a b*tch",
		} {
			if _, err := NormalizeCharacterCard(bad); !errors.Is(err, ErrLexicalViolation) {
				t.Errorf("NormalizeCharacterCard(%q) err = %v, want ErrLexicalViolation", bad, err)
			}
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

	t.Run("lexical hygiene scrubs dirty DB rows, cached msgpack entries, and portable imports", func(t *testing.T) {
		utilsCache.SetupTestMemoryMarshaler(t)

		// normalizeSettings scrubs blocked card and drops blocked list entries while preserving clean ones.
		norm := normalizeSettings(Settings{
			CharacterCard: "Call members p1zda",
			ChimeTopics:   "football\np1zda\ncooking",
			ReactTopics:   "memes\nхyй\ncats",
			BotNames:      "Xeno\nb1tch\nbuddy",
		})
		if norm.CharacterCard != "" {
			t.Errorf("dirty CharacterCard survived normalizeSettings: %q", norm.CharacterCard)
		}
		if got := strings.Join(norm.ChimeTopicList(), "|"); got != "football|cooking" {
			t.Errorf("ChimeTopicList = %q, want football|cooking", got)
		}
		if got := strings.Join(norm.TopicList(), "|"); got != "memes|cats" {
			t.Errorf("TopicList = %q, want memes|cats", got)
		}
		if got := strings.Join(norm.BotNameList(), "|"); got != "Xeno|buddy" {
			t.Errorf("BotNameList = %q, want Xeno|buddy", got)
		}

		// Legacy dirty DB row read via GetFresh is scrubbed on read.
		dbChat := newChat(t)
		dirtyRow := defaultRow(dbChat, 1)
		dirtyRow.CharacterCard = "Say хуйня often"
		dirtyRow.ChimeTopics = "retro\np1zda"
		dirtyRow.ReactTopics = "cats\nхуйня"
		dirtyRow.BotNames = "Xeno\np1zda"
		if err := db.DB.WithContext(ctx).Create(dirtyRow).Error; err != nil {
			t.Fatal(err)
		}
		fresh, err := GetFresh(ctx, dbChat)
		if err != nil {
			t.Fatal(err)
		}
		if fresh.CharacterCard != "" ||
			strings.Join(fresh.ChimeTopicList(), "|") != "retro" ||
			strings.Join(fresh.TopicList(), "|") != "cats" ||
			strings.Join(fresh.BotNameList(), "|") != "Xeno" {
			t.Errorf("GetFresh leaked dirty lexical values: %+v", fresh)
		}

		// Legacy dirty msgpack cache entry read via Get is scrubbed on read.
		cachedChat := newChat(t)
		if err := utilsCache.GetMarshal().Set(ctx, CacheKey(cachedChat), Settings{
			AIReactMode:   AIReactModeLow,
			CharacterCard: "Say b*tch",
			ChimeTopics:   "sports\nхуйня",
			ReactTopics:   "memes\np1zda",
			BotNames:      "Xeno\nхyй",
		}); err != nil {
			t.Fatal(err)
		}
		cached, err := Get(ctx, cachedChat)
		if err != nil {
			t.Fatal(err)
		}
		if cached.CharacterCard != "" ||
			strings.Join(cached.ChimeTopicList(), "|") != "sports" ||
			strings.Join(cached.TopicList(), "|") != "memes" ||
			strings.Join(cached.BotNameList(), "|") != "Xeno" {
			t.Errorf("Get leaked dirty cached lexical values: %+v", cached)
		}

		// ReplacePortableTx scrubs dirty card and dirty list siblings on backup import.
		importChat := newChat(t)
		tx := db.DB.Begin()
		defer tx.Rollback()
		if _, err := ReplacePortableTx(tx, importChat, Settings{
			CharacterCard: "Say p1zda",
			ChimeTopics:   "coding\np1zda",
			ReactTopics:   "dogs\nхуйня",
			BotNames:      "Spike\nb1tch",
		}, 1); err != nil {
			t.Fatal(err)
		}
		var imported models.ChatPresence
		if err := tx.Where("chat_id = ?", importChat).Take(&imported).Error; err != nil {
			t.Fatal(err)
		}
		if imported.CharacterCard != "" ||
			imported.ChimeTopics != "coding" ||
			imported.ReactTopics != "dogs" ||
			imported.BotNames != "Spike" {
			t.Errorf("ReplacePortableTx persisted dirty lexical values: %+v", imported)
		}
	})
}
