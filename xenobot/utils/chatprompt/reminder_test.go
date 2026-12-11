//go:build testtools

package chatprompt

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// TestPersonaReminder holds the two late persona reminders to their contract: short, code-owned, clean
// and free of placeholders, the chime-in one never naming the reply tags (a chime-in answers JSON).
func TestPersonaReminder(t *testing.T) {
	for _, code := range []string{"en", "uk"} {
		for name, text := range map[string]string{
			"PersonaReminder":      PersonaReminder(code),
			"PersonaReminderChime": PersonaReminderChime(code),
		} {
			if strings.TrimSpace(text) == "" {
				t.Errorf("%s(%q) is empty", name, code)
				continue
			}
			if n := utf8.RuneCountInString(text); n > 300 {
				t.Errorf("%s(%q) is %d runes, want at most 300", name, code, n)
			}
			if res := lexguard.Check(text); res.Blocked {
				t.Errorf("%s(%q) is blocked by lexguard: %s", name, code, res.Category)
			}
			if strings.Contains(text, "{") {
				t.Errorf("%s(%q) holds a placeholder: %q", name, code, text)
			}
		}
		if strings.Contains(PersonaReminderChime(code), ReplyOpen) {
			t.Errorf("PersonaReminderChime(%q) names the reply tags", code)
		}
		if !strings.Contains(PersonaReminder(code), ReplyOpen) {
			t.Errorf("PersonaReminder(%q) does not name the reply tags", code)
		}
	}
}

// TestUserWithMediaReminderPlacement proves the reminder lands after the message to answer and right
// before the reply note, and that no reminder leaves UserWithMedia byte-identical.
func TestUserWithMediaReminderPlacement(t *testing.T) {
	history := []Turn{{Name: "Olena", Text: "Who built you?"}, {Bot: true, Text: "Jaya Utomo."}}
	msg := Turn{Name: "Olena", Text: "what do you think?"}
	files := []File{{Name: "note.txt", Content: "hello"}}
	notes := []string{"a note"}
	reminder := PersonaReminder("en")

	plain := UserWithMedia(nil, history, nil, msg, files, notes)
	if plain != UserWithMediaReminder(nil, history, nil, msg, files, notes, "") {
		t.Fatal("UserWithMedia differs from UserWithMediaReminder with no reminder")
	}
	got := UserWithMediaReminder(nil, history, nil, msg, files, notes, reminder)
	if !strings.HasSuffix(got, "\n\n"+reminder+"\n\n"+ReplyNote) {
		t.Fatalf("the reminder is not right before the reply note:\n%s", got)
	}
	if strings.Index(got, "Olena: what do you think?") > strings.Index(got, reminder) {
		t.Error("the reminder comes before the message to answer")
	}
	if strings.Contains(got, " \n") {
		t.Error("a line ends with a trailing space")
	}
	if strings.Count(got, ReplyNote) != 1 {
		t.Error("the reply note is not written exactly once")
	}
	if strings.TrimSuffix(got, "\n\n"+reminder+"\n\n"+ReplyNote) != strings.TrimRight(strings.TrimSuffix(plain, ReplyNote), " ") {
		t.Error("the reminder changed the text before it")
	}
}
