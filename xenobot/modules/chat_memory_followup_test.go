//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

const chatFollowupTalk = "I have a law exam on Friday and I study law at the university"

// newChatFollowupEnv is the memories environment with the group's follow-ups switch on, the zone fixed to
// Europe/Kyiv and the writer's clock fixed at 2026-12-01 12:00 there (a Tuesday). Every row it writes is
// deleted at the end.
func newChatFollowupEnv(t *testing.T, followupsOn bool) (*chatEnv, *time.Location) {
	t.Helper()
	env := newChatMemoryEnv(t)
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	mreqSwap(t, &chatTimezoneLookup, func(context.Context, int64) (string, error) { return "Europe/Kyiv", nil })
	chatSwap(t, &chatMemoryNow, func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, loc) })
	chatSwap(t, &chatFollowupAdd, chatFollowupAdd)
	if err := presence.SetFollowupsEnabled(context.Background(), env.chatID, followupsOn, 1); err != nil {
		t.Fatalf("SetFollowupsEnabled: %v", err)
	}
	t.Cleanup(func() {
		_ = followup.DeleteChat(context.Background(), env.chatID)
		db.DB.Where("chat_id = ?", env.chatID).Delete(&models.ChatPresence{})
		cache.DeleteCache(presence.CacheKey(env.chatID))
	})
	return env, loc
}

func chatFollowupRows(t *testing.T, chatID int64) []models.ChatFollowup {
	t.Helper()
	var rows []models.ChatFollowup
	if err := db.DB.Where("chat_id = ?", chatID).Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("read follow-ups: %v", err)
	}
	return rows
}

// chatFollowupAnswer is a writer answer with one follow-up.
func chatFollowupAnswer(what, date string) string {
	return `{"notes":["Studies law"],"followups":[{"what":"` + what + `","date":"` + date + `"}]}`
}

// TestChatMemoryFollowupExtraction: with the owner's Memories and the admins' Follow-ups on, the notes
// writer may also store a dated plan of the member's own; Go bounds the date and the text, caps the count,
// and with follow-ups off the writer's request is the one it always was.
func TestChatMemoryFollowupExtraction(t *testing.T) {
	t.Run("request", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		alice := env.member("Alice")
		env.provider.script(chatAnswerText("Noted."), chatAnswerText(`{"notes":["Studies law"]}`))
		env.deliver(env.mention(alice, chatFollowupTalk))
		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want the reply and the writer", len(calls))
		}
		writer := calls[1]
		if writer.Static != chatprompt.MemoryStaticWithFollowups() {
			t.Error("the writer's static text lacks the follow-up instruction")
		}
		if writer.Dynamic != "Today's date: 2026-12-01 (Tuesday)." {
			t.Errorf("dynamic = %q", writer.Dynamic)
		}
		if writer.MaxTokens != chatprompt.MemoryFollowupMaxTokens {
			t.Errorf("max_tokens = %d", writer.MaxTokens)
		}
	})

	t.Run("off is byte-identical", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, false)
		alice := env.member("Alice")
		env.provider.script(chatAnswerText("Noted."), chatAnswerText(`{"notes":["Studies law"]}`))
		env.deliver(env.mention(alice, chatFollowupTalk))
		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d", len(calls))
		}
		writer := calls[1]
		if writer.Static != chatprompt.MemoryStatic() || writer.Dynamic != "Today's date: 2026-12-01." ||
			writer.MaxTokens != chatprompt.MemoryMaxTokens {
			t.Errorf("the request changed with follow-ups off: dynamic=%q max_tokens=%d", writer.Dynamic, writer.MaxTokens)
		}
	})

	t.Run("stored", func(t *testing.T) {
		env, loc := newChatFollowupEnv(t, true)
		alice := env.member("Alice")
		env.provider.script(chatAnswerText("Noted."), chatAnswerText(chatFollowupAnswer("has an exam", "2026-12-04")))
		msg := env.mention(alice, chatFollowupTalk)
		env.deliver(msg)
		if got := chatMemoryNotes(t, env.chatID, alice.Id); strings.Join(got, "|") != "Studies law" {
			t.Fatalf("notes = %q", got)
		}
		rows := chatFollowupRows(t, env.chatID)
		if len(rows) != 1 {
			t.Fatalf("follow-up rows = %d, want 1", len(rows))
		}
		row := rows[0]
		wantDue := time.Date(2026, 12, 5, 10, 0, 0, 0, loc).UTC()
		if row.UserID != alice.Id || row.MessageID != msg.MessageId || row.ThreadID != msg.MessageThreadId ||
			row.What != "has an exam" || row.EventOn != "2026-12-04" || !row.DueAt.UTC().Equal(wantDue) {
			t.Errorf("row = %+v, want due %v", row, wantDue)
		}
		if chatFollowupStoredCount.Load() == 0 {
			t.Error("the stored counter did not move")
		}
	})

	t.Run("refused by Go", func(t *testing.T) {
		for name, c := range map[string]struct{ what, date string }{
			"past date":    {"has an exam", "2026-11-30"},
			"too far":      {"has an exam", "2027-01-31"},
			"link in what": {"visit https://x.y", "2026-12-04"},
		} {
			t.Run(name, func(t *testing.T) {
				env, _ := newChatFollowupEnv(t, true)
				alice := env.member("Alice")
				before := chatFollowupRefusedCount.Load()
				env.provider.script(chatAnswerText("Noted."), chatAnswerText(chatFollowupAnswer(c.what, c.date)))
				env.deliver(env.mention(alice, chatFollowupTalk))
				if got := chatMemoryNotes(t, env.chatID, alice.Id); strings.Join(got, "|") != "Studies law" {
					t.Errorf("the notes were not stored: %q", got)
				}
				if rows := chatFollowupRows(t, env.chatID); len(rows) != 0 {
					t.Errorf("a refused follow-up was stored: %+v", rows)
				}
				if chatFollowupRefusedCount.Load() == before {
					t.Error("the refused counter did not move")
				}
			})
		}
	})

	t.Run("the last day of the horizon is accepted", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		alice := env.member("Alice")
		env.provider.script(chatAnswerText("Noted."), chatAnswerText(chatFollowupAnswer("has a trip", "2027-01-30")))
		env.deliver(env.mention(alice, chatFollowupTalk))
		if rows := chatFollowupRows(t, env.chatID); len(rows) != 1 {
			t.Errorf("follow-up rows = %d, want 1", len(rows))
		}
	})

	t.Run("memories off", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		if err := chatconv.SetMemoriesEnabled(context.Background(), env.chatID, false, 1); err != nil {
			t.Fatalf("SetMemoriesEnabled: %v", err)
		}
		alice := env.member("Alice")
		env.provider.script(chatAnswerText("Noted."))
		env.deliver(env.mention(alice, chatFollowupTalk))
		calls := env.provider.calls()
		if len(calls) != 1 {
			t.Fatalf("provider calls = %d, want only the reply", len(calls))
		}
		for _, call := range calls {
			if call.Static == chatprompt.MemoryStaticWithFollowups() {
				t.Error("the follow-up instruction was sent with Memories off")
			}
		}
		if rows := chatFollowupRows(t, env.chatID); len(rows) != 0 {
			t.Errorf("rows with Memories off: %+v", rows)
		}
	})

	t.Run("caps", func(t *testing.T) {
		env, loc := newChatFollowupEnv(t, true)
		alice := env.member("Alice")
		for i, day := range []string{"2026-12-02", "2026-12-03", "2026-12-05"} {
			res, err := followup.Add(context.Background(), followup.Entry{
				ChatID: env.chatID, UserID: alice.Id, MessageID: int64(10 + i), What: "has a thing", EventOn: day,
				DueAt: time.Date(2026, 12, 6, 10, 0, 0, 0, loc),
			})
			if err != nil || res != followup.Added {
				t.Fatalf("seed follow-up %d: %v %v", i, res, err)
			}
		}
		before := chatFollowupRefusedCount.Load()
		env.provider.script(chatAnswerText("Noted."), chatAnswerText(chatFollowupAnswer("has an exam", "2026-12-04")))
		env.deliver(env.mention(alice, chatFollowupTalk))
		if rows := chatFollowupRows(t, env.chatID); len(rows) != 3 {
			t.Errorf("follow-up rows = %d, want the 3 seeded", len(rows))
		}
		if chatFollowupRefusedCount.Load() == before {
			t.Error("the capped follow-up was not counted")
		}
		if got := chatMemoryNotes(t, env.chatID, alice.Id); strings.Join(got, "|") != "Studies law" {
			t.Errorf("notes = %q", got)
		}
	})

	t.Run("a malformed extended answer stores nothing", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		alice := env.member("Alice")
		three := `{"notes":["Studies law"],"followups":[` +
			`{"what":"a","date":"2026-12-02"},{"what":"b","date":"2026-12-03"},{"what":"c","date":"2026-12-04"}]}`
		env.provider.script(chatAnswerText("Noted."), chatAnswerText(three))
		env.deliver(env.mention(alice, chatFollowupTalk))
		if got := chatMemoryNotes(t, env.chatID, alice.Id); len(got) != 0 {
			t.Errorf("notes stored from a malformed answer: %q", got)
		}
		if rows := chatFollowupRows(t, env.chatID); len(rows) != 0 {
			t.Errorf("rows stored from a malformed answer: %+v", rows)
		}
	})

	t.Run("unchanged touches", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		alice := env.member("Alice")
		chatMemorySeed(t, env.chatID, alice.Id, "Studies law")
		old := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)
		if err := db.DB.Model(&models.ChatMemberMemory{}).Where("chat_id = ? AND user_id = ?", env.chatID, alice.Id).
			Update("updated_at", old).Error; err != nil {
			t.Fatalf("age the notes: %v", err)
		}
		env.provider.script(chatAnswerText("Noted."), chatAnswerText(`{"notes":["Studies law"]}`))
		env.deliver(env.mention(alice, chatFollowupTalk))
		var row models.ChatMemberMemory
		if err := db.DB.Where("chat_id = ? AND user_id = ?", env.chatID, alice.Id).First(&row).Error; err != nil {
			t.Fatalf("read notes: %v", err)
		}
		if !row.UpdatedAt.After(old.Add(time.Hour)) {
			t.Errorf("updated_at = %v, want it moved by Touch", row.UpdatedAt)
		}
		if got, _ := membermem.Get(context.Background(), env.chatID, alice.Id); strings.Join(got, "|") != "Studies law" {
			t.Errorf("notes = %q", got)
		}
	})
}
