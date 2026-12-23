//go:build testtools

package chatreply

import (
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// TestAssemble holds which section of a conversation request goes to which of the four strings, and the
// order inside the user text.
func TestAssemble(t *testing.T) {
	c := Conversation{
		Code: "uk", Language: "Українська", Date: "2026-12-01", BotUsername: "xeno_bot", Title: "Лабораторія",
		Trust:   chatprompt.TrustTrusted,
		Summary: "SUMMARY", Lore: []string{"LORE"},
		MemoryNotes: []string{"NOTE"}, RecallChunks: []chatprompt.Recalled{{Text: "RECALL"}}, KnowledgeChunks: []string{"KNOWLEDGE"},
		Ambient: []chatprompt.Turn{{Name: "A", Text: "AMBIENT"}}, History: []chatprompt.Turn{{Bot: true, Text: "HISTORY"}},
		Quoted: &chatprompt.Turn{Name: "B", Text: "QUOTED"}, Message: chatprompt.Turn{Name: "C", Text: "MESSAGE"},
		ActiveFloor: true, MediaNotes: []string{"FRAME"},
		Now: time.Date(2026, 12, 1, 21, 40, 0, 0, time.UTC),
	}
	p := Assemble(c)
	if p.Static != chatprompt.StaticFor("uk") {
		t.Error("Static is not the persona of the language")
	}
	if want := Background("SUMMARY", []string{"LORE"}, nil); p.Background != want || !strings.Contains(want, "LORE") {
		t.Errorf("Background = %q, want %q", p.Background, want)
	}
	for _, want := range []string{"Лабораторія", "Українська", "2026-12-01", "xeno_bot", "[TRUSTED]"} {
		if !strings.Contains(p.Dynamic, want) {
			t.Errorf("Dynamic lacks %q: %s", want, p.Dynamic)
		}
	}
	// The time changes with every message, so it stands after everything a provider caches.
	if clock := chatprompt.ClockLine(c.Now); clock == "" || strings.Contains(p.Dynamic+p.Background, "21:40") {
		t.Errorf("the time is in a cached part:\n%s\n%s", p.Dynamic, p.Background)
	}
	order := []string{chatprompt.ClockLine(c.Now), "RECALL", "KNOWLEDGE", "NOTE", "AMBIENT", "HISTORY", "QUOTED", "MESSAGE", "FRAME",
		chatprompt.PersonaReminder("uk"), chatprompt.ReplyNote, chatprompt.ActiveFloorNote,
		chatprompt.ReplyLanguagePrefix + "Ukrainian"}
	at := 0
	for _, part := range order {
		i := strings.Index(p.User[at:], part)
		if i < 0 {
			t.Fatalf("%q is missing or out of order in:\n%s", part, p.User)
		}
		at += i + len(part)
	}
	if p.UserNoMedia != "" {
		t.Errorf("UserNoMedia = %q without media", p.UserNoMedia)
	}
	c.HasMedia, c.NoMediaNotes = true, []string{"BLIND"}
	if p = Assemble(c); !strings.Contains(p.UserNoMedia, "BLIND") || strings.Contains(p.UserNoMedia, "FRAME") {
		t.Errorf("UserNoMedia = %q", p.UserNoMedia)
	}
}
