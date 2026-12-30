//go:build testtools

package modules

import (
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
)

// A message moderation is removing never goes to the provider with its picture, and neither does one taken
// back while its reaction job waited.
func TestChatReactLeavesRemovedMessages(t *testing.T) {
	env := newChatReactEnv(t)
	alice := env.member("Alice")
	photo := func(m *gotgbot.Message) { m.Photo = []gotgbot.PhotoSize{{FileId: "p1", Width: 90, Height: 90}} }
	env.mu.Lock()
	env.files["files/p1"] = raidAITestJPEG("react-removed")
	env.mu.Unlock()

	var queued []chatReactJob
	chatSwap(t, &chatReactProcess, func(job chatReactJob) { queued = append(queued, job) })

	removed := env.message(alice, "look")
	photo(removed)
	extCtx := ext.NewContext(env.bot, &gotgbot.Update{UpdateId: 1, Message: removed}, map[string]any{})
	markUpdateModerated(extCtx)
	chatReactWatch(env.bot, extCtx)
	chatJobs.wait()
	if len(queued) != 0 {
		t.Fatalf("a message being removed queued %d jobs", len(queued))
	}

	waiting := env.message(alice, "look again")
	photo(waiting)
	env.deliver(waiting)
	if len(queued) != 1 {
		t.Fatalf("queued = %d, want 1", len(queued))
	}
	chatMarkModerated(env.chatID, waiting.MessageId)
	env.provider.script(chatAnswerText(`{"emoji":"🔥"}`))
	chatReactProcessJob(queued[0])
	if calls, downloads := len(env.provider.calls()), env.downloads(); calls != 0 || downloads != 0 {
		t.Fatalf("a taken back message reached the provider: %d calls, %d downloads", calls, downloads)
	}
}
