//go:build testtools

package modules

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// A provider answer that refuses one image (400, 413, 422) says nothing about the provider's health:
// an account that sends broken files must not switch the group's image checks off. A rejected key or
// an empty balance still does, whatever its status.
func TestRaidAIImageRefusedRequestIsNoBreakerFailure(t *testing.T) {
	cases := []struct {
		name, errType, message string
		status                 int
		paused                 bool
	}{
		{"400 bad image", "invalid_request_error", "image could not be processed", http.StatusBadRequest, false},
		{"413 too large", "request_too_large", "request exceeds the maximum size", http.StatusRequestEntityTooLarge, false},
		{"422 unprocessable", "invalid_request_error", "unprocessable image", http.StatusUnprocessableEntity, false},
		{"400 empty balance", "invalid_request_error", "your credit balance is too low", http.StatusBadRequest, true},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newRaidAIImageEnv(t)
			env.answerWith(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(raidAIClaudeError(c.errType, c.message)))
			})
			member := env.newMembers(1, time.Hour)[0]
			for j := range raidAIImageFailures + 1 {
				env.sendMedia(member, gotgbot.Message{Photo: photoNamed(fmt.Sprintf("broken%d-%d", i, j))})
				env.settleAI()
			}

			want := raidAIImageFailures + 1
			if c.paused {
				want = 1
			}
			if got := env.claudeRequests(); got != want {
				t.Errorf("provider requests = %d, want %d", got, want)
			}
			if got := raidAIImagePaused(env.chat.Id); got != c.paused {
				t.Errorf("image checks paused = %t, want %t", got, c.paused)
			}
		})
	}
}
