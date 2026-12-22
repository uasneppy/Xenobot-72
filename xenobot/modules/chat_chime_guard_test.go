//go:build testtools

package modules

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// chimeGuardViolations returns what a chime-in source file must never name: a member's notes (Phase 36
// keeps them in the conversation request alone), the provider breaker's failure record and the canned
// "something went wrong" line (an unprompted feature never says it), and a raw send (every chime-in line
// goes through chatSendReply, which never sends without its reply target and is paced).
//
// Since Phase 46 (MEM-01) the chime-in request builder, chat_chime.go alone, may carry the triggering
// speaker's own notes: it may name UserWithMemory, memoryNotes and the two reads that fill them
// (chatMemoriesOn, chatMemoryNotesFor). Since MEM-03 it may also hand a posted exchange to the writer lane
// through the one hook the conversation lane uses (chatMemoryOfferHook). Everything else of the memory writer
// (chatMemoryOffer, the queue, MemorySection) stays forbidden there, and the other chime files may name none
// of it.
// chimeMemoryReaderFile is the one chime source file allowed to read and pass the speaker's notes.
const chimeMemoryReaderFile = "chat_chime.go"

func chimeGuardViolations(t *testing.T, name, src string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	forbidden := map[string]bool{"UserWithMemory": true, "MemorySection": true, "memoryNotes": true, "chatRecordFailure": true, "chatSayGated": true,
		// chatreply.Assemble takes a speaker's notes, so no chime file may assemble a conversation request.
		"Assemble": true}
	allowedHere := map[string]bool{}
	if name == chimeMemoryReaderFile {
		for _, ok := range []string{"UserWithMemory", "memoryNotes", "chatMemoriesOn", "chatMemoryNotesFor", "chatMemoryOfferHook"} {
			allowedHere[ok] = true
		}
	}
	var found []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.Ident:
			if allowedHere[node.Name] {
				return true
			}
			if forbidden[node.Name] || strings.HasPrefix(node.Name, "chatMemory") {
				found = append(found, node.Name)
			}
		case *ast.SelectorExpr:
			if strings.HasPrefix(node.Sel.Name, "SendMessage") {
				found = append(found, "."+node.Sel.Name)
			}
		}
		return true
	})
	return found
}

func TestChimeGuards(t *testing.T) {
	files, err := filepath.Glob("chat_chime*.go")
	if err != nil {
		t.Fatal(err)
	}
	var scanned int
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		scanned++
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if found := chimeGuardViolations(t, name, string(raw)); len(found) > 0 {
			t.Errorf("%s names what the chime lane must never use: %v", name, found)
		}
	}
	if scanned < 2 {
		t.Fatalf("the scan saw %d chime source files, want at least the gate and the lane", scanned)
	}
}

func TestChimeGuardsGuardFails(t *testing.T) {
	bad := `package modules
func f(b *Bot) {
	_ = chatprompt.UserWithMemory(nil, "")
	chatRecordFailure(job, err)
	chatSayGated()
	_ = chatreply.Assemble(chatreply.Conversation{})
	_ = chatMemoryOffer
	b.SendMessageWithContext(ctx, 1, "x", nil)
}`
	found := chimeGuardViolations(t, "bad.go", bad)
	for _, want := range []string{"UserWithMemory", "chatRecordFailure", "chatSayGated", "chatMemoryOffer", ".SendMessageWithContext", "Assemble"} {
		var seen bool
		for _, f := range found {
			seen = seen || f == want
		}
		if !seen {
			t.Errorf("the guard missed %s (found %v)", want, found)
		}
	}
	if clean := chimeGuardViolations(t, "ok.go", "package modules\nfunc f() { chatSendReply() }"); len(clean) != 0 {
		t.Errorf("a clean file was flagged: %v", clean)
	}

	// Phase 46: chat_chime.go may pass the speaker's notes, but not the rest of the writer, and no other
	// chime file may pass any note.
	reader := `package modules
func f() {
	notes := chatMemoryNotesFor(ctx, 1, 2)
	_ = chatMemoriesOn(ctx, 1)
	_ = chatprompt.UserWithMemory(notes, "")
	_ = job.memoryNotes
}`
	if got := chimeGuardViolations(t, chimeMemoryReaderFile, reader); len(got) != 0 {
		t.Errorf("%s was flagged for the speaker-notes read it is allowed: %v", chimeMemoryReaderFile, got)
	}
	if got := chimeGuardViolations(t, "chat_chime_other.go", reader); len(got) == 0 {
		t.Error("another chime file passed the speaker's notes unflagged")
	}
	hook := "package modules\nfunc f() { chatMemoryOfferHook(job, \"\") }"
	if got := chimeGuardViolations(t, chimeMemoryReaderFile, hook); len(got) != 0 {
		t.Errorf("%s was flagged for the offer hook it is allowed: %v", chimeMemoryReaderFile, got)
	}
	if got := chimeGuardViolations(t, "chat_chime_other.go", hook); len(got) == 0 {
		t.Error("another chime file named the offer hook unflagged")
	}
	writer := "package modules\nfunc f() { _ = chatMemoryOffer; _ = chatprompt.MemorySection(nil) }"
	got := chimeGuardViolations(t, chimeMemoryReaderFile, writer)
	for _, want := range []string{"chatMemoryOffer", "MemorySection"} {
		var seen bool
		for _, f := range got {
			seen = seen || f == want
		}
		if !seen {
			t.Errorf("%s may pass notes but the guard missed %s (found %v)", chimeMemoryReaderFile, want, got)
		}
	}
}
