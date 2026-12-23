//go:build testtools

package modules

import (
	"context"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
)

// forgetSummary stores a topic's summary that has read the log up to lastID.
func forgetSummary(t *testing.T, chatID, threadID, lastID int64) {
	t.Helper()
	t.Cleanup(func() { _ = topicsummary.DeleteChat(context.Background(), chatID) })
	if _, err := topicsummary.ReplaceIf(context.Background(), chatID, threadID, topicsummary.Summary{}, "What was said.", lastID); err != nil {
		t.Fatalf("ReplaceIf: %v", err)
	}
}

func forgetSummaryKept(t *testing.T, chatID, threadID int64) bool {
	t.Helper()
	got, err := topicsummary.Get(context.Background(), chatID, threadID)
	if err != nil {
		t.Fatalf("topicsummary.Get: %v", err)
	}
	return got.Text != ""
}

// TestForgetModeratedMessages: what the bot deleted on purpose leaves the Message log, the transcripts,
// recall and the summaries that had read it, with a tombstone per message, and nothing else goes.
func TestForgetModeratedMessages(t *testing.T) {
	ctx := context.Background()
	vec := make(models.Vector, recall.Dim)
	vec[0] = 1

	t.Run("a range across topics", func(t *testing.T) {
		env := newChatRecallEnv(t)
		alice := env.member("Alice")
		for id := int64(700); id <= 706; id++ {
			thread := int64(0)
			if id == 703 {
				thread = 5
			}
			chatRecallSeed(t, env, id, thread, alice.Id, "Alice", "a line")
		}
		for _, thread := range []int64{0, 5} {
			if err := chatRecordExchangeThread(env.rc, env.chatID, thread,
				chatHistoryEntry{Name: "Alice", Text: "asked", MessageID: 698 + thread, Joined: []int64{690 + thread}},
				chatHistoryEntry{Text: "answered", MessageID: 800 + thread}); err != nil {
				t.Fatalf("chatRecordExchangeThread: %v", err)
			}
		}
		forgetSummary(t, env.chatID, 0, 704)
		forgetSummary(t, env.chatID, 5, 600) // never read what goes
		forgetSummary(t, env.chatID, 9, 704) // another topic
		insertRecallChunk(t, env.chatID, 690, []int64{690, 699}, "older talk", vec)
		insertRecallChunk(t, env.chatID, 700, []int64{700, 702}, "held", vec)
		insertRecallChunk(t, env.chatID, 698, []int64{698, 706}, "spans but holds none", vec)

		chatForgetModerated(env.chatID, 705, 701, 702, 703, 704, 702, 0, -4)

		chatLogWantIDs(t, chatLogIDs(t, env.rc, env.chatID), 700, 706)
		for id := int64(701); id <= 705; id++ {
			if !env.mr.Exists(chatAIForgetKey(env.chatID, id)) {
				t.Errorf("no tombstone for %d", id)
			}
		}
		if got := chatReadHistoryThread(ctx, env.rc, env.chatID, 5); len(got) != 1 {
			t.Errorf("topic 5 transcript = %+v, want the bot's line alone", got)
		}
		if got := chatReadHistoryThread(ctx, env.rc, env.chatID, 0); len(got) != 2 {
			t.Errorf("General transcript = %+v, want it whole", got)
		}
		if forgetSummaryKept(t, env.chatID, 0) || !forgetSummaryKept(t, env.chatID, 5) || !forgetSummaryKept(t, env.chatID, 9) {
			t.Error("want the summary that had read the messages deleted and the others kept")
		}
		if got := chatRecallStoredFirstIDs(t, env); len(got) != 2 || got[0] != 690 || got[1] != 698 {
			t.Errorf("chunks = %v, want 690 and 698", got)
		}
	})

	t.Run("never logged", func(t *testing.T) {
		env := newChatRecallEnv(t)
		alice := env.member("Alice")
		chatRecallSeed(t, env, 700, 0, alice.Id, "Alice", "a line")
		chatRecallSeed(t, env, 702, 0, alice.Id, "Alice", "a line")
		forgetSummary(t, env.chatID, 0, 702)
		chatForgetModerated(env.chatID, 701) // a command or a notice between them
		chatLogWantIDs(t, chatLogIDs(t, env.rc, env.chatID), 700, 702)
		if !forgetSummaryKept(t, env.chatID, 0) {
			t.Error("a message that was never logged cost the topic its summary")
		}
	})

	t.Run("older than the log", func(t *testing.T) {
		env := newChatRecallEnv(t)
		alice := env.member("Alice")
		chatRecallSeed(t, env, 900, 0, alice.Id, "Alice", "a line")
		forgetSummary(t, env.chatID, 0, 900)
		forgetSummary(t, env.chatID, 5, 750)
		forgetSummary(t, env.chatID, 9, 650)
		insertRecallChunk(t, env.chatID, 700, []int64{700}, "held", vec)
		chatForgetModerated(env.chatID, 700)
		if forgetSummaryKept(t, env.chatID, 0) || forgetSummaryKept(t, env.chatID, 5) || !forgetSummaryKept(t, env.chatID, 9) {
			t.Error("want every summary that may have read it deleted, and only those")
		}
		if got := chatRecallStoredFirstIDs(t, env); len(got) != 0 {
			t.Errorf("chunks = %v, want none", got)
		}
	})

	t.Run("the log off", func(t *testing.T) {
		env := newChatEnv(t)
		if err := chatRecordExchangeThread(env.rc, env.chatID, 0,
			chatHistoryEntry{Name: "Alice", Text: "asked", MessageID: 700}, chatHistoryEntry{Text: "answered", MessageID: 701}); err != nil {
			t.Fatalf("chatRecordExchangeThread: %v", err)
		}
		chatForgetModerated(env.chatID, 700)
		if got := chatReadHistoryThread(ctx, env.rc, env.chatID, 0); len(got) != 1 {
			t.Errorf("transcript = %+v, want the bot's line alone", got)
		}
		if err := chatconv.SetEnabled(ctx, env.chatID, false, 1); err != nil {
			t.Fatalf("SetEnabled: %v", err)
		}
		chatForgetModerated(env.chatID, 702)
		if env.mr.Exists(chatAIForgetKey(env.chatID, 702)) {
			t.Error("a group whose AI keeps nothing got a tombstone")
		}
	})
}
