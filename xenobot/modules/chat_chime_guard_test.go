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
func chimeGuardViolations(t *testing.T, name, src string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	forbidden := map[string]bool{"UserWithMemory": true, "MemorySection": true, "memoryNotes": true, "chatRecordFailure": true, "chatSayGated": true}
	var found []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.Ident:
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
	_ = chatMemoryOffer
	b.SendMessageWithContext(ctx, 1, "x", nil)
}`
	found := chimeGuardViolations(t, "bad.go", bad)
	for _, want := range []string{"UserWithMemory", "chatRecordFailure", "chatSayGated", "chatMemoryOffer", ".SendMessageWithContext"} {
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
}
