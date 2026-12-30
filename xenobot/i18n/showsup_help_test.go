//go:build testtools

package i18n

import (
	"strings"
	"testing"
)

// showsUpForgetMeWords are, per language, the words the /forgetme line of chat_help_msg must use for the three
// things the command deletes since Phase 39 (P39-19): a member's notes, follow-ups and reminders, in the words of
// chat_forgetme_done. The reminder word of ru and uk carries the conjunction before it, because the follow-up word
// contains it.
var showsUpForgetMeWords = map[string][]string{
	"en": {"notes", "follow-ups", "reminders"},
	"es": {"notas", "seguimientos", "recordatorios"},
	"fr": {"notes", "relances", "rappels"},
	"hi": {"नोट", "फ़ॉलो-अप", "रिमाइंडर"},
	"id": {"catatan", "tindak lanjut", "pengingat"},
	"pt": {"notas", "acompanhamentos", "lembretes"},
	"ru": {"заметки", "напоминания-вопросы", "и напоминания"},
	"uk": {"нотатки", "перепитування", "й нагадування"},
}

// showsUpKeptHistory is, per language, the words that tell a member /forgetme leaves the moderation history (Phase 51).
var showsUpKeptHistory = map[string]string{
	"en": "moderation history",
	"es": "historial de moderación",
	"fr": "historique de modération",
	"hi": "मॉडरेशन इतिहास",
	"id": "riwayat moderasi",
	"pt": "histórico de moderação",
	"ru": "стория модерации",
	"uk": "сторія модерації",
}

// forgetDailyMemoryWords are, per language, how the three /forgetme answers name the daily memory (phase 61).
var forgetDailyMemoryWords = map[string]string{
	"en": "daily memories",
	"es": "memoria diaria",
	"fr": "mémoire quotidienne",
	"hi": "रोज़ की याददाश्त",
	"id": "memori harian",
	"pt": "memórias diárias",
	"ru": "ежедневной памят",
	"uk": "щоденній пам'яті",
}

// TestForgetMeAnswersNameDailyMemories: whatever /forgetme answers, it says daily memories are among what it
// deletes.
func TestForgetMeAnswersNameDailyMemories(t *testing.T) {
	for _, lang := range staffLocales {
		data := loadStaffLocale(t, lang)
		want := forgetDailyMemoryWords[lang]
		if want == "" {
			t.Fatalf("%s: forgetDailyMemoryWords has no row", lang)
		}
		for _, key := range []string{"chat_forgetme_done", "chat_forgetme_nothing", "chat_forgetme_failed"} {
			if text, _ := data[key].(string); !strings.Contains(strings.ToLower(text), want) {
				t.Errorf("%s: %s %q does not name %q", lang, key, text, want)
			}
		}
	}
}

// TestShowsUpHelpTexts holds the help texts Phase 39 changed, in every language. The Presence help names the three
// reaction commands, /settings and the Gestures page by the page's own title, so a member can learn that 🫡 asks for a
// private reminder (the design's risk that 🫡 is used socially), and it fits one message. The /forgetme line of
// chat_help_msg names what the command deletes, chat_help_msg still fits one message, and that line and the command's
// three answers say the moderation history is kept.
func TestShowsUpHelpTexts(t *testing.T) {
	for _, lang := range staffLocales {
		data := loadStaffLocale(t, lang)
		presence, _ := data["presence_help_msg"].(string)
		title, _ := data["settings_pa_title"].(string)
		if title == "" {
			t.Fatalf("%s: settings_pa_title is empty", lang)
		}
		for _, want := range []string{"🤓", "🫡", "🏆", "/settings", title} {
			if !strings.Contains(presence, want) {
				t.Errorf("%s: presence_help_msg does not name %s", lang, want)
			}
		}
		if total := lockdownHelpLength(presence); total > lockdownHelpTelegramLimit {
			t.Errorf("%s: presence_help_msg is %d UTF-16 units, over Telegram's %d", lang, total, lockdownHelpTelegramLimit)
		}

		help, _ := data["chat_help_msg"].(string)
		var line string
		for _, l := range strings.Split(help, "\n") {
			if strings.HasPrefix(l, "• /forgetme — ") {
				line = l
			}
		}
		if line == "" {
			t.Errorf("%s: chat_help_msg has no /forgetme line", lang)
			continue
		}
		words, ok := showsUpForgetMeWords[lang]
		if !ok {
			t.Errorf("%s: showsUpForgetMeWords has no row", lang)
			continue
		}
		for _, want := range words {
			if !strings.Contains(line, want) {
				t.Errorf("%s: the /forgetme line %q does not name %q", lang, line, want)
			}
		}
		kept := showsUpKeptHistory[lang]
		if kept == "" {
			t.Errorf("%s: showsUpKeptHistory has no row", lang)
			continue
		}
		texts := map[string]string{"the /forgetme line": line}
		for _, key := range []string{"chat_forgetme_done", "chat_forgetme_nothing", "chat_forgetme_failed"} {
			texts[key], _ = data[key].(string)
		}
		for name, text := range texts {
			if !strings.Contains(strings.ToLower(text), kept) {
				t.Errorf("%s: %s %q does not say the moderation history is kept", lang, name, text)
			}
		}
		if total := lockdownHelpLength(help); total > lockdownHelpTelegramLimit {
			t.Errorf("%s: chat_help_msg is %d UTF-16 units, over Telegram's %d", lang, total, lockdownHelpTelegramLimit)
		} else if total > lockdownHelpTelegramLimit-100 {
			t.Errorf("%s: chat_help_msg is %d UTF-16 units, want <= %d (>= 100 units headroom)", lang, total, lockdownHelpTelegramLimit-100)
		}
	}
}
