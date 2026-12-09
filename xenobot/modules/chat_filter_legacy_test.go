package modules

import (
	"strings"
	"testing"
)

// filterLegacyCase is one input of the frozen golden of the conversation output filters and what the four
// functions returned for it before the rewrite table.
type filterLegacyCase struct {
	name      string
	in        string
	reply     string // chatFilterReply
	replyMax  string // chatFilterReplyMax(in, 280)
	sanitized string // chatSanitizeText
	stripped  string // chatStripReasoning
}

const filterLegacyUnit = "Це коротке речення про бота."

// filterLegacyRepeat is n sentences of filterLegacyUnit joined by one space.
func filterLegacyRepeat(n int) string {
	return strings.TrimSpace(strings.Repeat(filterLegacyUnit+" ", n))
}

func filterLegacyCases() []filterLegacyCase {
	long := filterLegacyRepeat(45) + " "
	mid := filterLegacyRepeat(10) + " Ще трохи."
	noEnd := strings.Repeat("слово ", 50)
	return []filterLegacyCase{
		{name: "plain sentence", in: "Hello there, nice to see you.",
			reply: "Hello there, nice to see you.", replyMax: "Hello there, nice to see you.",
			sanitized: "Hello there, nice to see you.", stripped: "Hello there, nice to see you."},
		{name: "leaked plan then answer", in: "Reply in Ukrainian, short, playful, deadpan.\n\nKeep it short.\n\nПривіт, друже!",
			reply: "Привіт, друже!", replyMax: "Привіт, друже!",
			sanitized: "Reply in Ukrainian, short, playful, deadpan.\n\nKeep it short.\n\nПривіт, друже!", stripped: "Привіт, друже!"},
		{name: "leaked plan with final marker", in: "The user wants a greeting. I should reply briefly.\nFinal: \"Hi there!\"",
			reply: "Hi there!", replyMax: "Hi there!",
			sanitized: "The user wants a greeting. I should reply briefly.\nFinal: \"Hi there!\"", stripped: "Hi there!"},
		{name: "leaked plan with nothing after", in: "Reply in English, short, playful, deadpan.\n\nKeep it brief.",
			reply: "", replyMax: "",
			sanitized: "Reply in English, short, playful, deadpan.\n\nKeep it brief.", stripped: ""},
		{name: "one cue is an ordinary reply", in: "Maybe add some salt to the soup.",
			reply: "Maybe add some salt to the soup.", replyMax: "Maybe add some salt to the soup.",
			sanitized: "Maybe add some salt to the soup.", stripped: "Maybe add some salt to the soup."},
		{name: "reply tags and stray close", in: "<reply>Done and dusted.</reply> </reply>",
			reply: "<reply>Done and dusted.</reply> </reply>", replyMax: "<reply>Done and dusted.</reply> </reply>",
			sanitized: "<reply>Done and dusted.</reply> </reply>", stripped: "<reply>Done and dusted.</reply> </reply>"},
		{name: "https link", in: "See https://x.example/a for more",
			reply: "See [link removed] for more", replyMax: "See [link removed] for more",
			sanitized: "See [link removed] for more", stripped: "See https://x.example/a for more"},
		{name: "www link", in: "Go to www.x.example today",
			reply: "Go to [link removed] today", replyMax: "Go to [link removed] today",
			sanitized: "Go to [link removed] today", stripped: "Go to www.x.example today"},
		{name: "t.me link", in: "Join t.me/x now",
			reply: "Join [link removed] now", replyMax: "Join [link removed] now",
			sanitized: "Join [link removed] now", stripped: "Join t.me/x now"},
		{name: "handle at start", in: "@someone hello",
			reply: "@\u200bsomeone hello", replyMax: "@\u200bsomeone hello",
			sanitized: "@\u200bsomeone hello", stripped: "@someone hello"},
		{name: "handle mid sentence", in: "Ask @someone_1 or @other about it.",
			reply: "Ask @\u200bsomeone_1 or @\u200bother about it.", replyMax: "Ask @\u200bsomeone_1 or @\u200bother about it.",
			sanitized: "Ask @\u200bsomeone_1 or @\u200bother about it.", stripped: "Ask @someone_1 or @other about it."},
		{name: "ukrainian with link and handle", in: "Привіт, @друг! Дивись https://x.example/ua і пиши @admin_uk.",
			reply: "Привіт, @друг! Дивись [link removed] і пиши @\u200badmin_uk.", replyMax: "Привіт, @друг! Дивись [link removed] і пиши @\u200badmin_uk.",
			sanitized: "Привіт, @друг! Дивись [link removed] і пиши @\u200badmin_uk.", stripped: "Привіт, @друг! Дивись https://x.example/ua і пиши @admin_uk."},
		// 1,305 runes: the 1,200 cap cuts at the last sentence end (41 sentences), the 280 cap at 9.
		{name: "1300 runes of sentences", in: long,
			reply: filterLegacyRepeat(41), replyMax: filterLegacyRepeat(9),
			sanitized: filterLegacyRepeat(45), stripped: long},
		// 299 runes: under the 1,200 cap, cut to 9 sentences by the 280 cap.
		{name: "300 runes of sentences", in: mid,
			reply: mid, replyMax: filterLegacyRepeat(9),
			sanitized: mid, stripped: mid},
		// 300 runes with no sentence end: the 280 cap cuts at 279 runes and adds an ellipsis.
		{name: "300 runes without a sentence end", in: noEnd,
			reply: strings.TrimSpace(noEnd), replyMax: strings.TrimSpace(strings.Repeat("слово ", 46)) + " сло…",
			sanitized: strings.TrimSpace(noEnd), stripped: noEnd},
		{name: "blank", in: "", reply: "", replyMax: "", sanitized: "", stripped: ""},
		{name: "whitespace only", in: "  \n\t ", reply: "", replyMax: "", sanitized: "", stripped: "  \n\t "},
	}
}

// TestLegacyChatFilterOutputs freezes what the conversation output filters return today, so a later
// rewrite can move them into one table without changing a byte. Never re-record it.
func TestLegacyChatFilterOutputs(t *testing.T) {
	for _, c := range filterLegacyCases() {
		t.Run(c.name, func(t *testing.T) {
			if got := chatFilterReply(c.in); got != c.reply {
				t.Errorf("chatFilterReply = %q, want %q", got, c.reply)
			}
			if got := chatFilterReplyMax(c.in, 280); got != c.replyMax {
				t.Errorf("chatFilterReplyMax(280) = %q, want %q", got, c.replyMax)
			}
			if got := chatSanitizeText(c.in); got != c.sanitized {
				t.Errorf("chatSanitizeText = %q, want %q", got, c.sanitized)
			}
			if got := chatStripReasoning(c.in); got != c.stripped {
				t.Errorf("chatStripReasoning = %q, want %q", got, c.stripped)
			}
		})
	}
}
