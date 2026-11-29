package modules

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
)

// TestTranslateEscapesTargetLanguage proves /tr escapes the target language it puts in the
// outbound query, so a crafted language cannot add or override query parameters (MMZ-09).
func TestTranslateEscapesTargetLanguage(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Misc Chat"}
	user := gotgbot.User{Id: 42, FirstName: "Member"}
	var seen *http.Request
	withMiscHTTPClient(t, &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		seen = req
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`[["x","en"]]`)), Header: make(http.Header)}, nil
	})})

	if err := miscModule.translate(bot, newModuleMessageContext(bot, chat, user, "/tr uk&q=foo# real text")); err != ext.EndGroups {
		t.Fatalf("translate() error = %v, want EndGroups", err)
	}
	if seen == nil {
		t.Fatal("no outbound request was made")
	}
	query := seen.URL.Query()
	if got := query.Get("tl"); got != "uk&q=foo#" {
		t.Fatalf("tl = %q, want the whole typed language as one value", got)
	}
	if got := query["q"]; len(got) != 1 || got[0] != "real text" {
		t.Fatalf("q = %v, want only the user's text", got)
	}
}
