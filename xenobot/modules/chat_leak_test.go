package modules

import (
	"strings"
	"testing"
)

// styleLinePlan is the planning paragraph a model wrote at the top of a reply (Anthropic, from a
// group's screenshot). It paraphrases the dynamic block: the language line, the tone and the style line
// ("very short messages (about 20 characters), mostly sentence case, rarely ends with a full stop").
const styleLinePlan = "Huntress asks if Ray really is a cat. Reply in Ukrainian, short, playful, deadpan. " +
	"Ray posted a cat photo claim; no need to verify. Keep to about 20 characters, sentence case, no full stop."

func TestChatStripReasoning(t *testing.T) {
	leak := "Ukrainian reply, short, in character. Huntress says \"з себе посміявся\".\n\n" +
		"Something like: \"Запит відхилено. Це не моя заслуга.\" Maybe add a dry line. Keep it brief.\n\n" +
		"Avoid gendered forms for the user. Use «ви».\n\nFinal:\n\n" +
		"Зафіксовано. Смішний результат пов'язаний із формулюванням запиту. Наступного разу формулюйте точніше."
	cases := []struct{ name, in, want string }{
		{"leak with final marker", leak, "Зафіксовано. Смішний результат пов'язаний із формулюванням запиту. Наступного разу формулюйте точніше."},
		{"leak without marker is dropped", "Ukrainian reply, short, in character. Something like: \"Запит відхилено.\"", ""},
		{"clean reply untouched", "Зафіксовано. Запит відхилено.", "Зафіксовано. Запит відхилено."},
		{"final word in normal reply untouched", "Final: procedure complete.", "Final: procedure complete."},
		{"one ordinary cue is a normal reply", "Maybe add some salt, then taste it.", "Maybe add some salt, then taste it."},
		{"the user wants is a normal reply", "The user wants more? Then ask nicely.", "The user wants more? Then ask nicely."},
		{"two cues deep in a long answer are not a leak", "Зафіксовано. " + strings.Repeat("Процедура триває. ", 30) + "Maybe add a form. Keep it brief.", "Зафіксовано. " + strings.Repeat("Процедура триває. ", 30) + "Maybe add a form. Keep it brief."},
		// The plan of a real leak (Anthropic, a group with voice matching and a tone on): it restates the
		// group's style line and the language line, and none of the older cues are in it.
		{"a plan that restates the style line, the answer after the blank line", styleLinePlan + "\n\nПосвідчення котячого статусу не перевіряю. Фото схоже на правду", "Посвідчення котячого статусу не перевіряю. Фото схоже на правду"},
		{"the same plan with nothing after it is dropped", styleLinePlan, ""},
		{"a plan whose last paragraph is planning too is dropped", "Reply in Ukrainian, short, playful, deadpan.\n\nKeep to about 20 characters, sentence case, no full stop.", ""},
		{"one cue of the style plan is a normal reply", "Ви просили відповісти українською. Reply in Ukrainian? Ось так.", "Ви просили відповісти українською. Reply in Ukrainian? Ось так."},
		{"talking about style is a normal reply", "I write in sentence case and keep it short.", "I write in sentence case and keep it short."},
	}
	for _, tc := range cases {
		if got := chatFilterReply(tc.in); got != tc.want {
			t.Fatalf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestChatSanitizeTextKeepsMemberQuotes: a brief, a verdict or a poll text is never run through the
// reasoning guard, so a summary that quotes a member's "maybe add ..." and a quiz thread's "Answer:"
// lines arrive whole.
func TestChatSanitizeTextKeepsMemberQuotes(t *testing.T) {
	brief := "Alex said maybe add a rules channel and keep it short.\nAnswer: 42\nReply: no."
	if got := chatSanitizeText(brief); got != brief {
		t.Fatalf("sanitize changed a brief: %q", got)
	}
	if got := chatSanitizeText("see https://evil.example @bob"); got != "see [link removed] @\u200bbob" {
		t.Fatalf("links and handles not neutralised: %q", got)
	}
}
