package claude

import (
	"encoding/json"
	"testing"
)

const pinnedNoBackgroundBody = `{"model":"m","max_tokens":10,"system":[{"type":"text","text":"S","cache_control":{"type":"ephemeral"}},{"type":"text","text":"D"}],"messages":[{"role":"user","content":[{"type":"text","text":"U"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AQID"}}]}],"output_config":{"effort":"low"}}`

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
	att := []ConverseAttachment{{MIMEType: "image/png", Data: []byte{1, 2, 3}}}
	base := ConverseRequest{Static: "S", Dynamic: "D", User: "U", MaxTokens: 10, Attachments: att}
	raw, err := json.Marshal(buildConverseBody("m", base))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != pinnedNoBackgroundBody {
		t.Fatalf("body changed:\n%s", raw)
	}
	blank := base
	blank.Background = "  \n\t"
	raw2, _ := json.Marshal(buildConverseBody("m", blank))
	if string(raw2) != pinnedNoBackgroundBody {
		t.Fatalf("whitespace background changed the body:\n%s", raw2)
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
