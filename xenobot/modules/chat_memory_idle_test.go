//go:build testtools

package modules

import (
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestChatMemoryStaleNotesStayExpired: notes past the 180-day expiry stay expired when the writer keeps
// nothing (review WR-01): the writer reads them as none, and its unchanged path must not touch them back
// to life.
func TestChatMemoryStaleNotesStayExpired(t *testing.T) {
	env := newChatMemoryEnv(t)
	alice := env.member("Alice")
	old := time.Now().Add(-181 * 24 * time.Hour)
	if err := db.DB.Create(&models.ChatMemberMemory{ChatID: env.chatID, UserID: alice.Id, Notes: "Old secret note", UpdatedAt: old}).Error; err != nil {
		t.Fatalf("seed a stale row: %v", err)
	}
	env.provider.script(chatAnswerText("Noted."), chatAnswerText(`{"notes":[]}`))
	env.deliver(env.mention(alice, chatMemoryTalk))
	calls := env.provider.calls()
	if len(calls) != 2 {
		t.Fatalf("provider calls = %d, want the reply and the writer", len(calls))
	}
	if strings.Contains(calls[1].User, "Old secret note") {
		t.Error("the writer was shown expired notes")
	}
	if got := chatMemoryNotes(t, env.chatID, alice.Id); len(got) != 0 {
		t.Fatalf("expired notes came back after the writer: %q", got)
	}
	var row models.ChatMemberMemory
	if err := db.DB.Where("chat_id = ? AND user_id = ?", env.chatID, alice.Id).Take(&row).Error; err == nil && row.UpdatedAt.After(old.Add(time.Hour)) {
		t.Errorf("the writer moved an expired row's updated_at to %v", row.UpdatedAt)
	}
}
