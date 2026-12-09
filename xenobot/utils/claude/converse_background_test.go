package claude

import (
	"encoding/json"
	"testing"
)

func marshalBody(t *testing.T, in ConverseRequest) map[string]any {
	t.Helper()
	raw, err := json.Marshal(buildConverseBody("m", in))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func userBlocks(t *testing.T, body map[string]any) []any {
	t.Helper()
	msgs := body["messages"].([]any)
	return msgs[0].(map[string]any)["content"].([]any)
}

func TestConverseBackgroundEmptyIsUnchanged(t *testing.T) {
	in := ConverseRequest{Static: "S", Dynamic: "D", User: "U", MaxTokens: 10}
	blocks := userBlocks(t, marshalBody(t, in))
	if len(blocks) != 1 {
		t.Fatalf("want one user block, got %d", len(blocks))
	}
	b := blocks[0].(map[string]any)
	if b["text"] != "U" {
		t.Fatalf("text = %v", b["text"])
	}
	if _, ok := b["cache_control"]; ok {
		t.Fatal("unexpected cache_control")
	}
}

func TestConverseBackgroundIsCached(t *testing.T) {
	plain := marshalBody(t, ConverseRequest{Static: "S", Dynamic: "D", User: "U", MaxTokens: 10})
	with := marshalBody(t, ConverseRequest{Static: "S", Dynamic: "D", Background: "B", User: "U", MaxTokens: 10})
	blocks := userBlocks(t, with)
	if len(blocks) != 2 {
		t.Fatalf("want two user blocks, got %d", len(blocks))
	}
	first := blocks[0].(map[string]any)
	cc, _ := first["cache_control"].(map[string]any)
	if first["type"] != "text" || first["text"] != "B" || cc["type"] != "ephemeral" {
		t.Fatalf("first block = %v", first)
	}
	if second := blocks[1].(map[string]any); second["text"] != "U" {
		t.Fatalf("second block = %v", second)
	}
	a, _ := json.Marshal(plain["system"])
	b, _ := json.Marshal(with["system"])
	if string(a) != string(b) {
		t.Fatalf("system changed: %s vs %s", a, b)
	}
}
