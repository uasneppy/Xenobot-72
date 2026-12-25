package jev

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Telegram takes texts and captions of at most 4096 characters, so none of them is cut.
func TestMessageTextKeepsEveryTelegramText(t *testing.T) {
	text := strings.Repeat("a", 2048) + "middle" + strings.Repeat("b", 4096-2048-len("middle"))
	if got := MessageText(text); got != text {
		t.Fatalf("MessageText kept %d of 4096 characters", len([]rune(got)))
	}
}

func TestMessageText(t *testing.T) {
	half := MaxMessageRunes / 2
	for name, tc := range map[string]struct{ in, want string }{
		"empty":           {"", ""},
		"short":           {"buy coins", "buy coins"},
		"exactly the cap": {strings.Repeat("ї", MaxMessageRunes), strings.Repeat("ї", MaxMessageRunes)},
		"one over": {
			strings.Repeat("ї", half) + "x" + strings.Repeat("я", half),
			strings.Repeat("ї", half) + CutMark + strings.Repeat("я", half),
		},
		"an advertisement behind a wall of text": {
			strings.Repeat("a", 3*MaxMessageRunes) + "buy coins",
			strings.Repeat("a", half) + CutMark + strings.Repeat("a", half-len("buy coins")) + "buy coins",
		},
	} {
		if got := MessageText(tc.in); got != tc.want {
			t.Errorf("%s: MessageText = %d characters, want %d", name, len([]rune(got)), len([]rune(tc.want)))
		}
	}
}

// The model is told of look-alike letters only when a text has them.
func TestDecideNamesDisguisedLetters(t *testing.T) {
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	client := Client{Endpoint: server.URL, Key: "k-123456"}
	for _, disguised := range []bool{false, true} {
		_, _ = client.Decide(context.Background(), State{Message: MessageState{Text: "x", HasDisguisedLetters: disguised}})
		var sent struct {
			State struct {
				Message map[string]any `json:"message"`
			} `json:"state"`
			Questions map[string]Question `json:"questions"`
		}
		if err := json.Unmarshal([]byte(body), &sent); err != nil {
			t.Fatal(err)
		}
		_, there := sent.State.Message["has_disguised_letters"]
		told := strings.Contains(sent.Questions["decision"].Instructions, "message.has_disguised_letters")
		if there != disguised || told != disguised {
			t.Errorf("disguised %v: field sent = %v, explained = %v", disguised, there, told)
		}
	}
}
