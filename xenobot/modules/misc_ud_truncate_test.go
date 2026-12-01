package modules

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestUrbanDictionaryTruncatesByRunes proves /ud cuts a long definition on a rune boundary,
// so a multi-byte character near the cut never leaves invalid UTF-8 (MMZ-08).
func TestUrbanDictionaryTruncatesByRunes(t *testing.T) {
	// "a" then Cyrillic letters (two bytes each): byte 700 falls inside a letter.
	definition := "a" + strings.Repeat("ж", 800)
	body, err := json.Marshal(map[string]any{"list": []map[string]string{{"word": "w", "definition": definition}}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	withMiscHTTPClient(t, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body))), Header: make(http.Header)}, nil
	})})

	out, err := lookupUrbanDictionary("w")
	if err != nil {
		t.Fatalf("lookupUrbanDictionary: %v", err)
	}
	if !utf8.ValidString(out) {
		t.Fatalf("definition is not valid UTF-8: %q", out)
	}
	want := "a" + strings.Repeat("ж", 699) + "…"
	if !strings.HasSuffix(out, want) {
		t.Fatalf("definition = %q, want it to end with 700 runes and an ellipsis", out)
	}
}
