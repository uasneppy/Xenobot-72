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

// TestShowsUpHelpTexts holds the help texts Phase 39 changed, in every language. The Presence help names the three
// reaction commands, /settings and the Gestures page by the page's own title, so a member can learn that 🫡 asks for a
// private reminder (the design's risk that 🫡 is used socially), and it fits one message. The /forgetme line of
// chat_help_msg names what the command deletes, and chat_help_msg still fits one message.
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
		if total := lockdownHelpLength(help); total > lockdownHelpTelegramLimit {
			t.Errorf("%s: chat_help_msg is %d UTF-16 units, over Telegram's %d", lang, total, lockdownHelpTelegramLimit)
		} else if lang == "es" && total > lockdownHelpTelegramLimit-100 {
			t.Errorf("es: chat_help_msg is %d UTF-16 units, want <= %d (>= 100 units headroom)", total, lockdownHelpTelegramLimit-100)
		}
	}
}
