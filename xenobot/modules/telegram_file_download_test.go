//go:build testtools

package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// withBackupDownloadServer points the shared Telegram file download at server with the given
// client and puts both back when the test ends.
func withBackupDownloadServer(t *testing.T, baseURL string, client *http.Client) {
	t.Helper()
	oldBaseURL, oldClient := backupDownloadBaseURL, backupDownloadHTTPClient
	backupDownloadBaseURL = baseURL + "/file/bot"
	backupDownloadHTTPClient = client
	t.Cleanup(func() {
		backupDownloadBaseURL = oldBaseURL
		backupDownloadHTTPClient = oldClient
	})
}

// TestDownloadTelegramFileRefusesRedirect pins MAL-08: the download behind /import,
// /importfbans and /setgpic follows no redirect, even through a client that would, so the bot
// token in the URL is never sent on, and the redirect is a failed download.
func TestDownloadTelegramFileRefusesRedirect(t *testing.T) {
	var redirected atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			redirected.Add(1)
			_, _ = w.Write([]byte(`{"version":"1.0.0"}`))
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	t.Cleanup(server.Close)
	withBackupDownloadServer(t, server.URL, server.Client())

	client := newModuleBotClient()
	client.responses["getFile"] = json.RawMessage(`{"file_id":"f","file_path":"docs/a.json"}`)
	bot := newModuleTestBot(client)

	data, err := downloadTelegramFile(bot, "f")
	if err == nil || data != nil {
		t.Fatalf("downloadTelegramFile() = %q, %v; want a failed download", data, err)
	}
	if got := redirected.Load(); got != 0 {
		t.Fatalf("redirect target was requested %d times, want never", got)
	}
}

// TestDownloadTelegramFileErrorHidesURL pins MAL-08: a transport error is rebuilt from its
// cause, so the URL with the bot token is not in the error the callers log.
func TestDownloadTelegramFileErrorHidesURL(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	baseURL := server.URL
	server.Close() // every request now fails to connect
	withBackupDownloadServer(t, baseURL, &http.Client{})

	client := newModuleBotClient()
	client.responses["getFile"] = json.RawMessage(`{"file_id":"f","file_path":"docs/a.json"}`)
	bot := newModuleTestBot(client)

	_, err := downloadTelegramFile(bot, "f")
	if err == nil {
		t.Fatal("downloadTelegramFile() error = nil, want a transport error")
	}
	for _, leak := range []string{bot.Token, "/file/bot", "docs/a.json"} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("error %q carries %q", err.Error(), leak)
		}
	}
}
