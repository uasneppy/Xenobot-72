//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// TestAIForgetStopsInFlightWriters: a job that read a member's message before /aiforget removed it never
// puts that message back. A reply in progress stores only the bot's own line and offers nothing to the
// notes writer, a notes writer that is already thinking writes nothing, the unanswered-question timer drops
// its question, and a question job neither asks the provider nor posts. Everything said after the forget is
// recorded as usual, because the tombstone names one message.
func TestAIForgetStopsInFlightWriters(t *testing.T) {
	ctx := context.Background()
	forgetNow := func(t *testing.T, chatID, messageID int64) {
		t.Helper()
		if failed, _ := aiForgetWipe(chatID, 0, messageID); failed {
			t.Error("aiForgetWipe reported a failure")
		}
	}

	t.Run("a reply in progress stores only the bot's line and offers nothing to the notes writer", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member("Alice")
		msg := env.mention(alice, chatMemoryTalk)
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
			// /aiforget lands while the provider is thinking about the reply.
			forgetNow(t, env.chatID, msg.MessageId)
			return chatAnswer{Text: "Noted. Acknowledged."}, nil
		})
		env.deliver(msg)

		if sends := env.sends(); len(sends) != 1 || sends[0] != "Noted. Acknowledged." {
			t.Fatalf("sends = %q, want the reply", sends)
		}
		if got := len(env.provider.calls()); got != 1 {
			t.Fatalf("provider calls = %d, want only the reply: the notes writer must not see a forgotten message", got)
		}
		if got := chatMemoryNotes(t, env.chatID, alice.Id); len(got) != 0 {
			t.Errorf("notes were written from a forgotten message: %q", got)
		}
		entries := chatReadHistoryEntries(ctx, env.rc, env.chatID)
		if len(entries) != 1 || entries[0].Role != "b" || entries[0].Text != "Noted. Acknowledged." {
			t.Fatalf("transcript = %+v, want only the bot's line", entries)
		}
		if !chatIsOwnMessage(env.rc, env.chatID, entries[0].MessageID) {
			t.Error("the reply's message ID was not remembered, so a reply to it would not be addressed to the bot")
		}

		// The tombstone names one message: the next exchange is recorded whole.
		env.mr.FastForward(time.Second)
		env.provider.script(chatAnswerText("Second answer."))
		next := env.mention(alice, "which lift is quick?")
		env.deliver(next)
		entries = chatReadHistoryEntries(ctx, env.rc, env.chatID)
		if len(entries) != 3 || entries[1].Role != "u" || entries[1].MessageID != next.MessageId ||
			!strings.Contains(entries[1].Text, "which lift is quick?") || entries[2].Text != "Second answer." {
			t.Fatalf("transcript after the forget = %+v, want the next exchange recorded whole", entries)
		}
		for _, entry := range entries {
			if entry.MessageID == msg.MessageId || strings.Contains(entry.Text, "two cats") {
				t.Errorf("the forgotten message is back in the transcript: %+v", entry)
			}
		}
	})

	t.Run("a notes writer that is already thinking writes nothing", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member("Alice")
		msg := env.mention(alice, chatMemoryTalk)
		env.provider.script(
			chatAnswerText("Noted. Acknowledged."),
			func(context.Context, chatRequest) (chatAnswer, error) {
				forgetNow(t, env.chatID, msg.MessageId)
				return chatAnswer{Text: `{"notes":["Has two cats","Enjoys hiking"]}`}, nil
			},
		)
		env.deliver(msg)

		if got := len(env.provider.calls()); got != 2 {
			t.Fatalf("provider calls = %d, want the reply and the writer", got)
		}
		if got := chatMemoryNotes(t, env.chatID, alice.Id); len(got) != 0 {
			t.Errorf("notes were written from a message forgotten while the writer was thinking: %q", got)
		}
		for _, entry := range chatReadHistoryEntries(ctx, env.rc, env.chatID) {
			if entry.MessageID == msg.MessageId {
				t.Errorf("the forgotten message is still in the transcript: %+v", entry)
			}
		}
	})

	t.Run("the question timer drops a question that was forgotten during the wait", func(t *testing.T) {
		env := newChimeQuestionEnv(t, 150*time.Millisecond)
		alice := env.member("Alice")
		msg := env.message(alice, "anyone know a good lift schedule?")
		env.watch(msg, nil)
		if got := chimeQuestionPending.Load(); got != 1 {
			t.Fatalf("pending timers = %d, want 1", got)
		}
		forgetNow(t, env.chatID, msg.MessageId)
		env.settle(t)
		if got := len(env.jobsSeen()); got != 0 {
			t.Fatalf("jobs = %d, want the forgotten question dropped", got)
		}
		if env.latchHeld() {
			t.Error("the latch must be released when the timer fires")
		}
		if env.mr.Exists(presenceChimeChatCooldownKey(env.chatID)) {
			t.Error("a dropped question must not take the chat cooldown")
		}
	})

	t.Run("the question timer drops a question whose author ran /forgetme during the wait", func(t *testing.T) {
		env := newChimeQuestionEnv(t, 150*time.Millisecond)
		alice := env.member("Alice")
		env.watch(env.message(alice, "does anyone know a good doctor for this?"), nil)
		if got := chimeQuestionPending.Load(); got != 1 {
			t.Fatalf("pending timers = %d, want 1", got)
		}
		env.deliver(env.commandMessage(alice, "/forgetme", nil))
		env.settle(t)
		if got := env.jobsSeen(); len(got) != 0 {
			t.Fatalf("jobs = %+v, want the question dropped", got)
		}
		if env.latchHeld() || env.mr.Exists(presenceChimeChatCooldownKey(env.chatID)) {
			t.Error("a dropped question holds the latch or the chat cooldown")
		}
	})

	t.Run("a question job neither posts nor asks the provider about a forgotten question", func(t *testing.T) {
		env := newChimeEnv(t, presence.ChimeModeSometimes)
		alice, bob := env.member("Alice"), env.member("Bob")
		msg := env.message(alice, "anyone know a good lift schedule?")
		for _, e := range []chatLogEntry{
			{MessageID: msg.MessageId, UserID: alice.Id, Name: "Alice", Text: msg.Text, At: time.Now().Unix() - 600},
			{MessageID: msg.MessageId + 5, UserID: bob.Id, Name: "Bob", Text: "no idea, sorry", At: time.Now().Unix() - 300},
		} {
			if err := chatLogRecord(env.rc, env.chatID, e); err != nil {
				t.Fatal(err)
			}
		}
		job := env.job(msg, chatprompt.ChimeQuestion, presence.ChimeModeSometimes)
		job.askedAt = time.Now().Add(-9 * time.Minute)
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
			// /aiforget lands while the provider is thinking about the question.
			forgetNow(t, env.chatID, msg.MessageId)
			return chatAnswer{Text: chimeSayGood}, nil
		})
		chatChimeProcessJob(job)
		if sends := env.sends(); len(sends) != 0 {
			t.Fatalf("the bot answered a forgotten question: %q", sends)
		}
		if entries := chatReadHistoryEntries(ctx, env.rc, env.chatID); len(entries) != 0 {
			t.Errorf("transcript = %+v, want nothing recorded", entries)
		}

		// A job that starts after the forget never reaches the provider.
		chatChimeProcessJob(job)
		if got := len(env.provider.calls()); got != 1 {
			t.Errorf("provider calls = %d, want 1: a forgotten question must not be sent again", got)
		}
		if sends := env.sends(); len(sends) != 0 {
			t.Errorf("the bot answered a forgotten question: %q", sends)
		}
	})

	t.Run("the recorder leaves out a tombstoned line in a topic and keeps the bot's", func(t *testing.T) {
		env := newChatEnv(t)
		if err := chatMarkAIForgotten(ctx, env.rc, env.chatID, 701); err != nil {
			t.Fatal(err)
		}
		if err := chatRecordExchangeThread(env.rc, env.chatID, 9,
			chatHistoryEntry{Name: "Alice", Text: "a line Alice regrets", MessageID: 701, At: 1700000701},
			chatHistoryEntry{Text: "Understood.", MessageID: 801, At: 1700000702},
		); err != nil {
			t.Fatal(err)
		}
		if err := chatRecordExchangeThread(env.rc, env.chatID, 9,
			chatHistoryEntry{Name: "Bob", Text: "kept line", MessageID: 702, At: 1700000703},
			chatHistoryEntry{Text: "Understood, Bob.", MessageID: 802, At: 1700000704},
		); err != nil {
			t.Fatal(err)
		}
		entries := chatReadHistoryEntriesThread(ctx, env.rc, env.chatID, 9)
		if len(entries) != 3 || entries[0].MessageID != 801 || entries[1].MessageID != 702 || entries[2].MessageID != 802 {
			t.Fatalf("topic transcript = %+v, want the bot's line, then Bob's exchange", entries)
		}
		if !chatIsOwnMessage(env.rc, env.chatID, 801) || !chatIsOwnMessage(env.rc, env.chatID, 802) {
			t.Error("a reply's message ID was not remembered")
		}
	})
}
