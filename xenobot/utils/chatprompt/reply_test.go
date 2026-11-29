package chatprompt

import (
	"strings"
	"testing"
)

func TestExtractReply(t *testing.T) {
	cases := []struct {
		name, in, want string
		found          bool
	}{
		{"the answer inside the tags, a plan before it", "Reply in Ukrainian, short.\n\n<reply>Зафіксовано.</reply>", "Зафіксовано.", true},
		{"nothing outside the tags is kept", "<reply>Одне.</reply>\n\nNotes after the answer.", "Одне.", true},
		{"the last block wins", "<reply>draft one</reply>\nthinking again\n<reply>final one</reply>", "final one", true},
		{"tags in any letter case", "plan\n<REPLY>Так.</Reply>", "Так.", true},
		{"an unclosed block is an answer cut by the output cap", "plan <reply>Початок відповіді", "Початок відповіді", true},
		{"an empty block is an empty answer", "plan <reply>  </reply>", "", true},
		{"white space around the answer is trimmed", "<reply>\n\n  Так.  \n</reply>", "Так.", true},
		{"a multi-line answer stays whole", "<reply>Рядок один.\nРядок два.</reply>", "Рядок один.\nРядок два.", true},
		{"no tag leaves the text alone", "Зафіксовано.", "Зафіксовано.", false},
		{"a closing tag alone is no block", "plan</reply> answer", "plan</reply> answer", false},
		{"a block opened after an unclosed one starts over", "<reply>half <reply>whole</reply>", "whole", true},
		{"spaces inside the tags", "plan\n< reply >Так.</ reply >", "Так.", true},
		{"an attribute on the opening tag", "plan\n<reply lang=\"uk\">Так.</reply>", "Так.", true},
		{"a self-closing tag is no block", "plan <reply/> answer", "plan <reply/> answer", false},
	}
	for _, tc := range cases {
		got, found := ExtractReply(tc.in)
		if got != tc.want || found != tc.found {
			t.Errorf("%s: ExtractReply(%q) = %q, %v; want %q, %v", tc.name, tc.in, got, found, tc.want, tc.found)
		}
	}
}

// TestReplyNoteEndsEveryPlainTextPrompt: a reply, a ruling and a brief are plain text a member reads,
// so each request tells the model where its final message goes. The JSON lanes (a chime-in, a reaction,
// a verdict object) have their own strict format and never carry the note.
func TestReplyNoteEndsEveryPlainTextPrompt(t *testing.T) {
	message := Turn{Name: "Huntress", Text: "is that true?"}
	plain := map[string]string{
		"conversation":        UserWithMedia(nil, nil, nil, message, nil, nil),
		"conversation, files": UserWithMedia(nil, nil, nil, message, []File{{Name: "a.txt", Content: "x"}}, []string{"a note"}),
		"tie-breaker":         TieBreakerUser("Pizza or soup?", []string{"Pizza", "Soup"}, 3, 6),
	}
	for name, prompt := range plain {
		if !strings.HasSuffix(prompt, ReplyNote) {
			t.Errorf("%s prompt does not end with the reply note:\n%s", name, prompt)
		}
	}
	jsonLanes := map[string]string{
		"chime":    ChimeUser(nil, nil, message, ChimeMessage, 0),
		"reaction": ReactionUser(nil, nil, "", message),
		"inspect":  InspectUser(message, nil, "", ""),
	}
	for name, prompt := range jsonLanes {
		if strings.Contains(prompt, ReplyOpen) || strings.Contains(prompt, ReplyClose) {
			t.Errorf("%s prompt carries the reply tags, but its answer is JSON:\n%s", name, prompt)
		}
	}
}

// TestStripReplyTags: the model is told to emit the tags, so a stray one (a closing tag it never opened,
// a spaced or self-closing form) must never reach a member as text.
func TestStripReplyTags(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"a closing tag it never opened", "Фото схоже на правду.</reply>", "Фото схоже на правду."},
		{"an opening tag it never closed", "<reply>Фото схоже на правду.", "Фото схоже на правду."},
		{"a closing tag in the middle", "plan</reply> answer", "plan answer"},
		{"spaced tags", "< reply >Так.</ reply >", "Так."},
		{"an attribute", "<reply lang=\"uk\">Так.", "Так."},
		{"a self-closing tag", "Так.<reply/>", "Так."},
		{"upper case", "Так.</REPLY>", "Так."},
		{"a word that only starts like the tag stays", "<replyto>x</replyto> and a reply", "<replyto>x</replyto> and a reply"},
		{"no tag, no change", "Зафіксовано.", "Зафіксовано."},
	}
	for _, tc := range cases {
		if got := StripReplyTags(tc.in); got != tc.want {
			t.Errorf("%s: StripReplyTags(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestReplyNoteSaysWhatItDoes(t *testing.T) {
	for _, want := range []string{ReplyOpen, ReplyClose, "discarded", "removed before anyone sees"} {
		if !strings.Contains(ReplyNote, want) {
			t.Errorf("the reply note does not mention %q: %s", want, ReplyNote)
		}
	}
}
