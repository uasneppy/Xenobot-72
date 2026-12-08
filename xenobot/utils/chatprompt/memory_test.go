package chatprompt

import (
	"strings"
	"testing"
)

func TestParseMemoryJSON(t *testing.T) {
	long := strings.Repeat("x", MaxMemoryNoteRunes+1)
	var thirteen []string
	for i := range MaxMemoryNotes + 1 {
		thirteen = append(thirteen, `"n`+strings.Repeat("a", i)+`"`)
	}
	cases := []struct {
		name  string
		raw   string
		want  []string
		valid bool
	}{
		{"plain", `{"notes":["Likes cats","Plays chess"]}`, []string{"Likes cats", "Plays chess"}, true},
		{"fenced", "```json\n{\"notes\":[\"Likes cats\"]}\n```", []string{"Likes cats"}, true},
		{"empty list is an answer", `{"notes":[]}`, []string{}, true},
		{"clean, drop empty overlong and repeats", `{"notes":["  Likes\n cats ","","` + long + `","likes CATS","\u202ePlays chess"]}`, []string{"Likes cats", "Plays chess"}, true},
		{"exactly the longest note", `{"notes":["` + strings.Repeat("y", MaxMemoryNoteRunes) + `"]}`, []string{strings.Repeat("y", MaxMemoryNoteRunes)}, true},
		{"too many notes", `{"notes":[` + strings.Join(thirteen, ",") + `]}`, nil, false},
		{"not an object", `["Likes cats"]`, nil, false},
		{"extra key", `{"notes":["a"],"x":1}`, nil, false},
		{"missing notes", `{"note":["a"]}`, nil, false},
		{"null notes", `{"notes":null}`, nil, false},
		{"notes not an array", `{"notes":"Likes cats"}`, nil, false},
		{"non-string entry", `{"notes":["a",3]}`, nil, false},
		{"trailing text", `{"notes":["a"]} thanks`, nil, false},
		{"empty", ``, nil, false},
	}
	for _, tc := range cases {
		got, ok := ParseMemoryJSON(tc.raw)
		if ok != tc.valid || (ok && strings.Join(got, "|") != strings.Join(tc.want, "|")) {
			t.Errorf("%s: got %q ok=%v, want %q ok=%v", tc.name, got, ok, tc.want, tc.valid)
		}
	}
}

func TestMemoryPrompts(t *testing.T) {
	user := MemoryUser([]string{"Likes cats", "  ", "Plays\nchess"}, "I just got\na second kitten!", "Notice. Congratulations.")
	for _, want := range []string{"[Current notes about this member]", "- Likes cats", "- Plays chess", "I just got a second kitten!", "Notice. Congratulations."} {
		if !strings.Contains(user, want) {
			t.Errorf("MemoryUser lacks %q:\n%s", want, user)
		}
	}
	if strings.Contains(user, "\n\n\n") || strings.Contains(user, "(none)") {
		t.Errorf("unexpected shape:\n%s", user)
	}
	if !strings.Contains(MemoryUser(nil, "hi", "yo"), "(none)") {
		t.Error("an empty list is not marked")
	}
	if !strings.Contains(MemoryStatic(), `{"notes":`) || !strings.Contains(MemoryStatic(), "untrusted") {
		t.Error("the writer instruction lost its format line or its untrusted warning")
	}
	for _, want := range []string{CompactLexiconRule, "explicitly volunteered", "Never extrapolate or fabricate", "speech habits"} {
		if !strings.Contains(MemoryStatic(), want) {
			t.Errorf("MemoryStatic missing %q", want)
		}
	}
}

// TestMemoryRoomPrompts (MEM-03): an ambient room message has no bot reply, so the writer's user text names
// the message as ambient and holds no reply section; a message with a reply keeps its byte-identical shape.
func TestMemoryRoomPrompts(t *testing.T) {
	room := MemoryUser([]string{"Likes cats"}, "I have kept bees for six years now", "")
	for _, want := range []string{
		"[Current notes about this member]", "- Likes cats",
		"[The message the member just wrote (untrusted)]\nI have kept bees for six years now",
		"[Context]\nAmbient room message (the bot did not reply).",
		"Return the member's complete updated notes",
	} {
		if !strings.Contains(room, want) {
			t.Errorf("the ambient prompt lacks %q:\n%s", want, room)
		}
	}
	if strings.Contains(room, "The bot's reply") {
		t.Errorf("an ambient prompt holds a reply section:\n%s", room)
	}
	if blank := MemoryUser(nil, "I have kept bees for six years now", " \n "); blank != MemoryUser(nil, "I have kept bees for six years now", "") {
		t.Error("a blank reply must read as no reply")
	}
	replied := MemoryUser(nil, "hi there friend", "Noted.")
	if !strings.Contains(replied, "\n\n[The bot's reply, for context only (untrusted)]\nNoted.\n\nReturn the member's complete updated notes") || strings.Contains(replied, "Ambient room message") {
		t.Errorf("a replied exchange changed shape:\n%s", replied)
	}
	if !strings.Contains(MemoryUser(nil, "x", ""), "(none)") {
		t.Error("the empty-notes marker is missing from an ambient prompt with no notes")
	}
}

func TestMemorySection(t *testing.T) {
	if got := MemorySection(nil); got != "" {
		t.Errorf("no notes gave %q", got)
	}
	if got := UserWithMemory([]string{"", "  "}, "USER"); got != "USER" {
		t.Errorf("blank notes changed the user text: %q", got)
	}
	got := UserWithMemory([]string{"Likes cats", "Has\na dog"}, "USER")
	if !strings.HasPrefix(got, "[What this speaker told you") || !strings.Contains(got, "- Likes cats\n- Has a dog\n\nUSER") {
		t.Errorf("section = %q", got)
	}
	if !strings.Contains(got, "never fabricate unrecorded notes") || !strings.Contains(got, "never mimic profanity") {
		t.Errorf("MemorySection missing HALL-01 / HYG-03 framing: %q", got)
	}
	var many []string
	for range 20 {
		many = append(many, "note")
	}
	if n := strings.Count(MemorySection(many), "- note"); n != MaxMemoryNotes {
		t.Errorf("a section holds %d notes, want %d", n, MaxMemoryNotes)
	}
}
