package gemini

import (
	"encoding/json"
	"testing"
)

func TestGeminiBackgroundFirstPart(t *testing.T) {
	build := func(bg string) *body {
		return buildBody(Request{Static: "S", Dynamic: "D", Background: bg, User: "U", MaxTokens: 10}, Options{})
	}
	plain, with := build(""), build("B")
	blank := build("  \n")
	pa, _ := json.Marshal(plain)
	ba, _ := json.Marshal(blank)
	if string(pa) != string(ba) {
		t.Fatalf("whitespace background changed the body: %s vs %s", pa, ba)
	}
	if got := plain.Contents[0].Parts; len(got) != 1 || got[0].Text != "U" {
		t.Fatalf("plain parts = %+v", got)
	}
	got := with.Contents[0].Parts
	if len(got) != 2 || got[0].Text != "B" || got[1].Text != "U" {
		t.Fatalf("parts = %+v", got)
	}
	a, _ := json.Marshal(plain.SystemInstruction)
	b, _ := json.Marshal(with.SystemInstruction)
	if string(a) != string(b) {
		t.Fatalf("system changed: %s vs %s", a, b)
	}
}
