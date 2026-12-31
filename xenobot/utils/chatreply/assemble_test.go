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
		History: []chatprompt.Turn{{Name: "A", Text: "ROOM"}, {Bot: true, Text: "HISTORY"}},
		Quoted:  &chatprompt.Turn{Name: "B", Text: "QUOTED"}, Message: chatprompt.Turn{Name: "C", Text: "MESSAGE"},
		ActiveFloor: true, MediaNotes: []string{"FRAME"},
		Now:        time.Date(2026, 12, 1, 21, 40, 0, 0, time.UTC),
		TodayNotes: []string{"TODAYNOTE"},
		OlderDays:  []chatprompt.DayMemory{{Date: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Points: []string{"OLDERDAY"}}},
	}
	c.Days = chatprompt.DaysView{Now: c.Now, Days: []chatprompt.DayMemory{{Date: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), Points: []string{"PASTDAY"}}}}
	p := Assemble(c)
	if p.Static != chatprompt.StaticFor("uk") {
		t.Error("Static is not the persona of the language")
	}
	if want := Background(c.Days, "SUMMARY", []string{"LORE"}, nil); p.Background != want || strings.Index(want, "PASTDAY") > strings.Index(want, "SUMMARY") || !strings.Contains(want, "PASTDAY") {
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
	order := []string{chatprompt.ClockLine(c.Now), "TODAYNOTE", "OLDERDAY", "RECALL", "KNOWLEDGE", "NOTE", "ROOM", "HISTORY", "QUOTED", "MESSAGE", "FRAME",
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

// TestAssembleRules: the group's rules end the cached part and reach nothing else.
func TestAssembleRules(t *testing.T) {
	c := Conversation{Code: "en", Lore: []string{"LORE"}, Message: chatprompt.Turn{Name: "C", Text: "MESSAGE"}}
	without := Assemble(c)
	c.Rules = "<b>No ads</b>"
	with := Assemble(c)
	if with.Background != without.Background+chatprompt.RulesSection(c.Rules) {
		t.Errorf("Background = %q", with.Background)
	}
	if with.Static != without.Static || with.Dynamic != without.Dynamic || with.User != without.User {
		t.Error("the rules changed more than the background")
	}
}
