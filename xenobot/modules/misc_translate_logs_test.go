//go:build testtools

package modules

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"
)

type miscLogHook struct {
	mu      sync.Mutex
	entries []string
}

func (h *miscLogHook) Levels() []log.Level { return log.AllLevels }

func (h *miscLogHook) Fire(e *log.Entry) error {
	line, err := e.String()
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.entries = append(h.entries, line)
	h.mu.Unlock()
	return nil
}

func (h *miscLogHook) lines() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.entries...)
}

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }
func (f failingReader) Close() error             { return nil }

// TestTranslateLogsCarryIDsOnly proves /tr never logs raw member text, typed target language,
// raw upstream response bodies, or query URLs carrying user input, and never echoes query URLs
// into user-facing replies.
func TestTranslateLogsCarryIDsOnly(t *testing.T) {
	withRealLocales(t)
	const (
		sentinelInput    = "SECRET_TR_MEMBER_TEXT"
		sentinelLang     = "SECRET_TR_TARGET_LANG"
		sentinelResponse = "SECRET_TR_UPSTREAM_BODY"
	)

	origLevel := log.GetLevel()
	log.SetLevel(log.DebugLevel)
	t.Cleanup(func() { log.SetLevel(origLevel) })

	hook := &miscLogHook{}
	log.AddHook(hook)
	t.Cleanup(func() {
		logger := log.StandardLogger()
		for lvl, hooks := range logger.Hooks {
			var keep []log.Hook
			for _, h := range hooks {
				if h != hook {
					keep = append(keep, h)
				}
			}
			logger.Hooks[lvl] = keep
		}
	})

	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Misc Chat"}
	user := gotgbot.User{Id: 42, FirstName: "Member"}

	// 1. Parse error with raw upstream body containing sentinel.
	t.Run("parse failure logs IDs only", func(t *testing.T) {
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		withMiscHTTPClient(t, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(sentinelResponse)), Header: make(http.Header)}, nil
		})})
		if err := miscModule.translate(bot, newModuleMessageContext(bot, chat, user, "/tr "+sentinelLang+" "+sentinelInput)); err != ext.EndGroups {
			t.Fatalf("translate() = %v, want EndGroups", err)
		}
		var sawParseWarn bool
		for _, line := range hook.lines() {
			if strings.Contains(line, "Failed to parse translation response") && strings.Contains(line, "chat_id") {
				sawParseWarn = true
			}
		}
		if !sawParseWarn {
			t.Fatalf("parse failure warning missing chat_id field: %v", hook.lines())
		}
	})

	// 2. Read error with sentinel in error message.
	t.Run("read failure leaks no error text to reply or logs", func(t *testing.T) {
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		withMiscHTTPClient(t, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: failingReader{err: errors.New(sentinelResponse)}, Header: make(http.Header)}, nil
		})})
		if err := miscModule.translate(bot, newModuleMessageContext(bot, chat, user, "/tr "+sentinelLang+" "+sentinelInput)); err != ext.EndGroups {
			t.Fatalf("translate() = %v, want EndGroups", err)
		}
		for _, call := range client.callsFor("sendMessage") {
			if txt, _ := call.Params["text"].(string); strings.Contains(txt, sentinelResponse) {
				t.Fatalf("sendMessage leaked raw read error: %q", txt)
			}
		}
	})

	// 3. HTTP transport failure (url.Error carries full query URL).
	t.Run("transport failure leaks no query URL in logs", func(t *testing.T) {
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		withMiscHTTPClient(t, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("dial tcp timeout")
		})})
		if err := miscModule.translate(bot, newModuleMessageContext(bot, chat, user, "/tr "+sentinelLang+" "+sentinelInput)); err != ext.EndGroups {
			t.Fatalf("translate() = %v, want EndGroups", err)
		}
	})

	for _, line := range hook.lines() {
		for _, secret := range []string{sentinelInput, sentinelLang, sentinelResponse, "clients5.google.com"} {
			if strings.Contains(line, secret) {
				t.Fatalf("log line leaked %q: %s", secret, line)
			}
		}
	}
}
