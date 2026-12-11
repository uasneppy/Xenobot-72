//go:build testtools

package modules

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
)

func newChatRecallEnv(t *testing.T) *chatEnv {
	t.Helper()
	env := newChatEnv(t)
	chatLogTurnOn(t, env)
	if err := chatconv.SetRecallEnabled(context.Background(), env.chatID, true, 1); err != nil {
		t.Fatalf("SetRecallEnabled: %v", err)
	}
	chatSwap(t, &chatEmbedChatBudget, chatEmbedChatBudget)
	chatSwap(t, &chatEmbedGlobalBudget, chatEmbedGlobalBudget)
	chatSwap(t, &chatRecallConvFresh, chatRecallConvFresh)
	chatSwap(t, &chatRecallInsert, chatRecallInsert)
	t.Cleanup(func() { _ = recall.DeleteChat(context.Background(), env.chatID) })
	return env
}

func chatRecallStubEmbed(t *testing.T, calls *int, texts *[]string, fn func(call int, text string) ([]float32, error)) {
	t.Helper()
	chatSwap(t, &chatEmbedText, func(ctx context.Context, text string) ([]float32, error) {
		*calls++
		if texts != nil {
			*texts = append(*texts, text)
		}
		if fn != nil {
			return fn(*calls, text)
		}
		vec := make([]float32, recall.Dim)
		vec[0] = 1
		return vec, nil
	})
}

func chatRecallStored(t *testing.T, env *chatEnv) []recall.Chunk {
	t.Helper()
	got, err := recall.Candidates(context.Background(), env.chatID, 10)
	if err != nil {
		t.Fatalf("Candidates: %v", err)
	}
	return got
}

func chatRecallSeed(t *testing.T, env *chatEnv, id, threadID, userID int64, name, text string) {
	t.Helper()
	chatSummarySeed(t, env, id, threadID, userID, name, text, 0)
}

func TestChatRecallFormation(t *testing.T) {
	env := newChatRecallEnv(t)
	var offers []chatEmbedTask
	chatSwap(t, &chatEmbedOffer, func(task chatEmbedTask) bool {
		offers = append(offers, task)
		return true
	})
	chatSwap(t, &chatRecallChunkRunes, int64(400))
	settings := chatconv.Settings{Enabled: true, LogEnabled: true, RecallEnabled: true}

	// Below the fill target nothing is offered.
	chatRecallSeed(t, env, 10, 3, 7, "Alice", "short one")
	chatRecallSeed(t, env, 11, 3, 8, "Bob", "short two")
	chatRecallAfterLog(nil, env.chatID, 3, settings, env.rc)
	if len(offers) != 0 {
		t.Fatalf("below target offered %d stacks", len(offers))
	}

	// Another topic's entries never enter the stack, even when they would fill it.
	chatRecallSeed(t, env, 12, 9, 7, "Alice", strings.Repeat("x", 300))
	chatRecallAfterLog(nil, env.chatID, 3, settings, env.rc)
	if len(offers) != 0 {
		t.Fatalf("other topic filled the stack: %d offers", len(offers))
	}

	// Crossing the target offers one stack, oldest first.
	chatRecallSeed(t, env, 13, 3, 7, "Alice", strings.Repeat("y", 380))
	chatRecallAfterLog(nil, env.chatID, 3, settings, env.rc)
	if len(offers) != 1 {
		t.Fatalf("offers = %d, want 1", len(offers))
	}
	text := chatRecallChunkText(offers[0].entries)
	if !strings.HasPrefix(text, "Alice: short one") || !strings.Contains(text, "Bob: short two") ||
		offers[0].entries[0].MessageID != 10 || offers[0].entries[len(offers[0].entries)-1].MessageID != 13 {
		t.Fatalf("formed stack text = %q (ids %v)", text, offers[0].entries)
	}

	// With the switch off in the handed settings, nothing is offered.
	offers = nil
	chatRecallSeed(t, env, 14, 3, 7, "Alice", strings.Repeat("z", 420))
	chatRecallAfterLog(nil, env.chatID, 3, chatconv.Settings{Enabled: true, LogEnabled: true}, env.rc)
	if len(offers) != 0 {
		t.Fatalf("switch off offered %d stacks", len(offers))
	}

	// A media-only entry rides as its tag. The captured offers were never stored, so the
	// re-derivation stacks every entry again at the shrunken target; the last stack is the
	// photo entry alone.
	offers = nil
	chatSwap(t, &chatRecallChunkRunes, int64(5))
	if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{MessageID: 15, Thread: 3, UserID: 7, Name: "Alice", Media: "[photo]", At: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	chatRecallAfterLog(nil, env.chatID, 3, settings, env.rc)
	if len(offers) == 0 {
		t.Fatal("media-only entry offered nothing")
	}
	last := offers[len(offers)-1]
	if chatRecallChunkText(last.entries) != "Alice: [photo]" {
		t.Fatalf("media-only last stack = %q (%+v)", chatRecallChunkText(last.entries), offers)
	}
}

func TestChatRecallFormationContinuesAfterStore(t *testing.T) {
	env := newChatRecallEnv(t)
	calls := 0
	chatRecallStubEmbed(t, &calls, nil, nil)
	var offers []chatEmbedTask
	chatSwap(t, &chatEmbedOffer, func(task chatEmbedTask) bool {
		offers = append(offers, task)
		return true
	})
	chatSwap(t, &chatRecallChunkRunes, int64(10))
	settings := chatconv.Settings{Enabled: true, LogEnabled: true, RecallEnabled: true}

	chatRecallSeed(t, env, 20, 0, 7, "Alice", "first chunk line")
	chatRecallAfterLog(nil, env.chatID, 0, settings, env.rc)
	if len(offers) != 1 {
		t.Fatalf("offers = %d, want 1", len(offers))
	}
	chatEmbedProcessTask(offers[0])
	if got := chatRecallStored(t, env); len(got) != 1 || got[0].FirstMsgID != 20 {
		t.Fatalf("stored = %+v", got)
	}

	// The next trigger continues after the stored chunk: no repeated lines.
	offers = nil
	chatRecallSeed(t, env, 21, 0, 8, "Bob", "second chunk line")
	chatRecallAfterLog(nil, env.chatID, 0, settings, env.rc)
	if len(offers) != 1 || chatRecallChunkText(offers[0].entries) != "Bob: second chunk line" {
		t.Fatalf("continuation offers = %+v", offers)
	}
}

func recallTask(chatID int64, entries ...chatLogEntry) chatEmbedTask {
	return chatEmbedTask{chatID: chatID, threadID: entries[0].Thread, entries: entries}
}

func TestChatRecallStoreLane(t *testing.T) {
	env := newChatRecallEnv(t)
	calls := 0
	var texts []string
	chatRecallStubEmbed(t, &calls, &texts, nil)
	at := time.Now().Unix()
	entries := []chatLogEntry{
		{MessageID: 10, Thread: 3, UserID: 7, Name: "Alice", Text: "meet at six", At: at},
		{MessageID: 11, Thread: 3, UserID: 8, Name: "Bob", Text: "bring snacks", At: at},
		{MessageID: 12, Thread: 3, UserID: 7, Name: "Alice", Text: "and drinks", At: at},
	}
	chatEmbedProcessTask(recallTask(env.chatID, entries...))
	got := chatRecallStored(t, env)
	if len(got) != 1 {
		t.Fatalf("stored = %+v, want 1 chunk", got)
	}
	c := got[0]
	if c.ThreadID != 3 || c.FirstMsgID != 10 || c.LastMsgID != 12 ||
		len(c.MsgIDs) != 3 || c.MsgIDs[2] != 12 || len(c.UserIDs) != 2 || c.UserIDs[0] != 7 || c.UserIDs[1] != 8 ||
		len(c.Embedding) != recall.Dim || c.Embedding[0] != 1 {
		t.Fatalf("stored chunk = %+v", c)
	}
	if c.Text != "Alice: meet at six\nBob: bring snacks\nAlice: and drinks" {
		t.Fatalf("stored text = %q", c.Text)
	}
	if len(texts) != 1 || texts[0] != c.Text {
		t.Fatalf("embedded texts = %q", texts)
	}

	// The same range again inserts nothing (the range key dedupes two triggers).
	chatEmbedProcessTask(recallTask(env.chatID, entries...))
	if got := chatRecallStored(t, env); len(got) != 1 {
		t.Fatalf("duplicate range stored %d chunks, want 1", len(got))
	}
}

func TestChatRecallStoreLaneBudgetAndError(t *testing.T) {
	env := newChatRecallEnv(t)
	at := time.Now().Unix()
	mk := func(id int64) []chatLogEntry {
		return []chatLogEntry{{MessageID: id, Thread: 0, UserID: 7, Name: "Alice", Text: "line", At: at}}
	}
	chatSwap(t, &chatEmbedChatBudget, int64(1))
	calls := 0
	chatRecallStubEmbed(t, &calls, nil, nil)
	chatEmbedProcessTask(recallTask(env.chatID, mk(10)...))
	chatEmbedProcessTask(recallTask(env.chatID, mk(11)...))
	if got := chatRecallStored(t, env); len(got) != 1 {
		t.Fatalf("over-budget store kept %d chunks, want 1 (calls %d)", len(got), calls)
	}
	if calls != 1 {
		t.Fatalf("embed calls = %d, want 1 (the capped job never calls)", calls)
	}

	// A provider error stores nothing.
	env2 := newChatRecallEnv(t)
	chatSwap(t, &chatEmbedText, func(ctx context.Context, text string) ([]float32, error) {
		return nil, errors.New("provider down")
	})
	chatEmbedProcessTask(recallTask(env2.chatID, mk(20)...))
	if got := chatRecallStored(t, env2); len(got) != 0 {
		t.Fatalf("failed embed stored %+v", got)
	}
	if chatBreaker(chatconv.ProviderAnthropic).isPaused(env2.chatID, time.Now()) {
		t.Fatal("an embed failure paused the conversation breaker")
	}
}

func recallRaceEntries(at int64) []chatLogEntry {
	return []chatLogEntry{
		{MessageID: 10, Thread: 0, UserID: 7, Name: "Alice", Text: "alice line", At: at},
		{MessageID: 11, Thread: 0, UserID: 8, Name: "Bob", Text: "bob line", At: at},
		{MessageID: 12, Thread: 0, UserID: 7, Name: "Alice", Text: "alice again", At: at},
	}
}

func TestChatRecallMarkersRace(t *testing.T) {
	old := time.Now().Unix() - 1000

	t.Run("forget before the call drops the member's lines", func(t *testing.T) {
		env := newChatRecallEnv(t)
		calls := 0
		chatRecallStubEmbed(t, &calls, nil, nil)
		chatMarkForgotten(context.Background(), env.chatID, 7, 0)
		chatEmbedProcessTask(recallTask(env.chatID, recallRaceEntries(old)...))
		got := chatRecallStored(t, env)
		if len(got) != 1 || got[0].Text != "Bob: bob line" || len(got[0].UserIDs) != 1 || got[0].UserIDs[0] != 8 {
			t.Fatalf("stored = %+v, want only Bob's line", got)
		}
	})

	t.Run("aiforget before the call drops the line", func(t *testing.T) {
		env := newChatRecallEnv(t)
		calls := 0
		chatRecallStubEmbed(t, &calls, nil, nil)
		if err := chatMarkAIForgotten(context.Background(), env.rc, env.chatID, 11); err != nil {
			t.Fatal(err)
		}
		chatEmbedProcessTask(recallTask(env.chatID, recallRaceEntries(old)...))
		got := chatRecallStored(t, env)
		if len(got) != 1 || strings.Contains(got[0].Text, "bob line") || len(got[0].MsgIDs) != 2 {
			t.Fatalf("stored = %+v, want Alice's lines only", got)
		}
	})

	t.Run("a marker landing during the embed drops the line and re-embeds", func(t *testing.T) {
		env := newChatRecallEnv(t)
		calls := 0
		var texts []string
		chatRecallStubEmbed(t, &calls, &texts, func(call int, text string) ([]float32, error) {
			if call == 1 {
				chatMarkForgotten(context.Background(), env.chatID, 7, 0)
			}
			vec := make([]float32, recall.Dim)
			vec[0] = 1
			return vec, nil
		})
		chatEmbedProcessTask(recallTask(env.chatID, recallRaceEntries(old)...))
		if calls != 2 {
			t.Fatalf("embed calls = %d, want 2 (re-embed after the drop)", calls)
		}
		got := chatRecallStored(t, env)
		if len(got) != 1 || got[0].Text != "Bob: bob line" || texts[1] != "Bob: bob line" {
			t.Fatalf("stored = %+v texts %q, want only Bob's line embedded last", got, texts)
		}
	})

	t.Run("a marker landing after the insert deletes the row", func(t *testing.T) {
		env := newChatRecallEnv(t)
		calls := 0
		chatRecallStubEmbed(t, &calls, nil, nil)
		realInsert := recall.Insert
		chatSwap(t, &chatRecallInsert, func(ctx context.Context, chatID int64, c recall.Chunk) (int64, bool, error) {
			id, inserted, err := realInsert(ctx, chatID, c)
			chatMarkForgotten(context.Background(), chatID, 7, 0)
			return id, inserted, err
		})
		chatEmbedProcessTask(recallTask(env.chatID, recallRaceEntries(old)...))
		if got := chatRecallStored(t, env); len(got) != 0 {
			t.Fatalf("chunk written across a forget survived: %+v", got)
		}
	})

	t.Run("an unreadable marker stores nothing", func(t *testing.T) {
		env := newChatRecallEnv(t)
		calls := 0
		chatRecallStubEmbed(t, &calls, nil, nil)
		_ = env.rc.Close()
		chatEmbedProcessTask(recallTask(env.chatID, recallRaceEntries(old)...))
		if got := chatRecallStored(t, env); len(got) != 0 {
			t.Fatalf("stored %+v with unreadable markers", got)
		}
		if calls != 0 {
			t.Fatalf("embed calls = %d, want 0 (markers are read first)", calls)
		}
	})
}

func TestChatEmbedKnowledgeChunk(t *testing.T) {
	env := newChatRecallEnv(t)
	ctx := context.Background()
	docID, chunkIDs, result, err := knowledgebase.Add(ctx, env.chatID, "Guide", []byte("the bunker opens at six"), 9)
	if err != nil || result != knowledgebase.Added || len(chunkIDs) != 1 {
		t.Fatalf("Add = %d %v %v %v", docID, chunkIDs, result, err)
	}
	_ = docID
	calls := 0
	chatRecallStubEmbed(t, &calls, nil, nil)
	chatEmbedProcessTask(chatEmbedTask{chatID: env.chatID, kbChunkID: chunkIDs[0], kbText: "the bunker opens at six"})
	got, err := knowledgebase.Candidates(ctx, env.chatID)
	if err != nil || len(got) != 1 || len(got[0].Embedding) != recall.Dim {
		t.Fatalf("Candidates = %+v, %v, want the embedded chunk", got, err)
	}

	// At the budget cap the next chunk stays unembedded.
	chatSwap(t, &chatEmbedChatBudget, int64(0))
	_, moreIDs, _, err := knowledgebase.Add(ctx, env.chatID, "Second", []byte("more text"), 9)
	if err != nil || len(moreIDs) != 1 {
		t.Fatalf("second Add = %v, %v", moreIDs, err)
	}
	chatEmbedProcessTask(chatEmbedTask{chatID: env.chatID, kbChunkID: moreIDs[0], kbText: "more text"})
	got, err = knowledgebase.Candidates(ctx, env.chatID)
	if err != nil || len(got) != 1 {
		t.Fatalf("capped chunk embedded anyway: %+v, %v", got, err)
	}
}

func TestLeaveRecallMarkerAndChunks(t *testing.T) {
	ctx := context.Background()

	t.Run("recall on: marker written, chunks deleted, log and summary stay", func(t *testing.T) {
		env := newChatRecallEnv(t)
		alice, bob := env.member("Alice"), env.member("Bob")
		t.Cleanup(func() { _ = topicsummary.DeleteChat(ctx, env.chatID) })
		for _, c := range []recall.Chunk{
			{FirstMsgID: 10, LastMsgID: 10, MsgIDs: []int64{10}, UserIDs: []int64{alice.Id}, Text: "Alice: hi"},
			{FirstMsgID: 11, LastMsgID: 11, MsgIDs: []int64{11}, UserIDs: []int64{bob.Id}, Text: "Bob: keep"},
		} {
			if _, _, err := recall.Insert(ctx, env.chatID, c); err != nil {
				t.Fatal(err)
			}
		}
		chatSummarySeed(t, env, 10, 0, alice.Id, "Alice", "hi", 100)
		if _, err := topicsummary.ReplaceIf(ctx, env.chatID, 0, topicsummary.Summary{}, "Keep this summary.", 10); err != nil {
			t.Fatal(err)
		}

		chatForgetMemberAt(ctx, env.chatID, alice.Id, 0)

		at, err := chatForgottenAt(ctx, env.rc, env.chatID, alice.Id)
		if err != nil || at == 0 {
			t.Fatalf("forget marker at = %d, %v, want written", at, err)
		}
		if got := chatRecallStored(t, env); len(got) != 1 || got[0].UserIDs[0] != bob.Id {
			t.Fatalf("chunks after leave = %+v, want only Bob's", got)
		}
		if _, has, err := chatLogEntryAt(ctx, env.rc, env.chatID, 10); err != nil || !has {
			t.Errorf("a seen leave removed the log entry (has=%v err=%v)", has, err)
		}
		if s, _ := topicsummary.Get(ctx, env.chatID, 0); s.Text != "Keep this summary." {
			t.Errorf("a seen leave cleared the summary: %+v", s)
		}
	})

	t.Run("recall off: no marker written for recall's sake, chunks still deleted", func(t *testing.T) {
		env := newChatEnv(t)
		chatLogTurnOn(t, env)
		t.Cleanup(func() { _ = recall.DeleteChat(ctx, env.chatID) })
		alice := env.member("Alice")
		if _, _, err := recall.Insert(ctx, env.chatID, recall.Chunk{FirstMsgID: 10, LastMsgID: 10,
			MsgIDs: []int64{10}, UserIDs: []int64{alice.Id}, Text: "Alice: hi"}); err != nil {
			t.Fatal(err)
		}
		chatForgetMemberAt(ctx, env.chatID, alice.Id, 0)
		at, err := chatForgottenAt(ctx, env.rc, env.chatID, alice.Id)
		if err != nil || at != 0 {
			t.Fatalf("forget marker at = %d, %v, want none", at, err)
		}
		if got, _ := recall.Candidates(ctx, env.chatID, 10); len(got) != 0 {
			t.Fatalf("chunks after leave = %+v, want none", got)
		}
	})
}

func TestAIForgetRecallChunks(t *testing.T) {
	ctx := context.Background()
	seedChunk := func(t *testing.T, env *chatEnv, firstID int64, msgIDs []int64, userID int64) {
		t.Helper()
		if _, _, err := recall.Insert(ctx, env.chatID, recall.Chunk{
			FirstMsgID: firstID, LastMsgID: msgIDs[len(msgIDs)-1], MsgIDs: msgIDs,
			UserIDs: []int64{userID}, Text: "seeded chunk",
		}); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("chunks holding the message are deleted, others stay", func(t *testing.T) {
		env := newChatEnv(t)
		t.Cleanup(func() { _ = recall.DeleteChat(ctx, env.chatID) })
		alice := env.member("Alice")
		target := env.message(alice, "secret draft")
		target.MessageId = 501
		if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{MessageID: 501, UserID: alice.Id, Name: "Alice", Text: "secret draft", At: 1700000501}); err != nil {
			t.Fatal(err)
		}
		seedChunk(t, env, 500, []int64{500, 501}, alice.Id)
		seedChunk(t, env, 502, []int64{502}, alice.Id)
		env.deliver(env.commandMessage(alice, "/aiforget", target))
		if got := env.sends(); len(got) != 1 || got[0] != chatCanned(t, "chat_aiforget_done") {
			t.Fatalf("/aiforget answered %q, want chat_aiforget_done", got)
		}
		got, err := recall.Candidates(ctx, env.chatID, 10)
		if err != nil || len(got) != 1 || got[0].FirstMsgID != 502 {
			t.Fatalf("chunks after /aiforget = %+v, %v, want only the 502 chunk", got, err)
		}
	})

	t.Run("a failed chunk delete answers failed", func(t *testing.T) {
		env := newChatEnv(t)
		t.Cleanup(func() { _ = recall.DeleteChat(ctx, env.chatID) })
		alice := env.member("Alice")
		target := env.message(alice, "secret draft")
		target.MessageId = 501
		if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{MessageID: 501, UserID: alice.Id, Name: "Alice", Text: "secret draft", At: 1700000501}); err != nil {
			t.Fatal(err)
		}
		seedChunk(t, env, 500, []int64{500, 501}, alice.Id)
		chatSwap(t, &chatRecallDeleteByMessage, func(context.Context, int64, int64) (int64, error) {
			return 0, errors.New("db down")
		})
		env.deliver(env.commandMessage(alice, "/aiforget", target))
		if got := env.sends(); len(got) != 1 || got[0] != chatCanned(t, "chat_aiforget_failed") {
			t.Fatalf("/aiforget with failing chunk delete answered %q, want chat_aiforget_failed", got)
		}
	})
}

func TestApplyChatRecallDeletes(t *testing.T) {
	ctx := context.Background()

	t.Run("log off deletes chunks but keeps knowledge, conversations off deletes both", func(t *testing.T) {
		env := newChatEnv(t)
		chatLogTurnOn(t, env)
		t.Cleanup(func() {
			_ = recall.DeleteChat(ctx, env.chatID)
			_ = knowledgebase.DeleteChat(ctx, env.chatID)
		})
		insertRecallChunk(t, env.chatID, 10, []int64{10}, "chunk text", nil)
		if _, _, _, err := knowledgebase.Add(ctx, env.chatID, "Guide", []byte("doc text"), 1); err != nil {
			t.Fatal(err)
		}
		if r := applyChatLog(ctx, env.chatID, false, 1); r.Outcome != chatApplied {
			t.Fatalf("applyChatLog off = %+v", r)
		}
		if got, _ := recall.Candidates(ctx, env.chatID, 10); len(got) != 0 {
			t.Fatalf("chunks after log off = %+v", got)
		}
		if docs, _ := knowledgebase.List(ctx, env.chatID); len(docs) != 1 {
			t.Fatalf("knowledge after log off = %+v, want kept", docs)
		}
		insertRecallChunk(t, env.chatID, 20, []int64{20}, "chunk text two", nil)
		if r := applyChatEnabled(ctx, env.chatID, false, 1); r.Outcome != chatApplied {
			t.Fatalf("applyChatEnabled off = %+v", r)
		}
		if got, _ := recall.Candidates(ctx, env.chatID, 10); len(got) != 0 {
			t.Fatalf("chunks after conversations off = %+v", got)
		}
		if docs, _ := knowledgebase.List(ctx, env.chatID); len(docs) != 0 {
			t.Fatalf("knowledge after conversations off = %+v, want deleted", docs)
		}
	})

	t.Run("a failed chunk delete is a failed save", func(t *testing.T) {
		env := newChatEnv(t)
		chatLogTurnOn(t, env)
		chatSwap(t, &chatRecallDeleteChat, func(context.Context, int64) error {
			return errors.New("db down")
		})
		if r := applyChatLog(ctx, env.chatID, false, 1); r.Outcome != chatSaveFailed {
			t.Fatalf("applyChatLog with failing delete = %+v, want save failed", r)
		}
	})
}

func TestRecallSweepDeletesExpired(t *testing.T) {
	ctx := context.Background()
	env := newChatRecallEnv(t)
	otherChat := uniqueModuleChatID()
	chatConvCleanup(t, otherChat)
	t.Cleanup(func() { _ = recall.DeleteChat(ctx, otherChat) })

	backdate := func(id int64, days int) {
		t.Helper()
		if err := db.DB.Model(&models.ChatRecallChunk{}).Where("id = ?", id).
			Update("created_at", time.Now().AddDate(0, 0, -days)).Error; err != nil {
			t.Fatal(err)
		}
	}
	oldID, _, err := recall.Insert(ctx, env.chatID, recall.Chunk{FirstMsgID: 10, LastMsgID: 10, MsgIDs: []int64{10}, UserIDs: []int64{7}, Text: "old chunk"})
	if err != nil {
		t.Fatal(err)
	}
	backdate(oldID, 91)
	freshID, _, err := recall.Insert(ctx, env.chatID, recall.Chunk{FirstMsgID: 11, LastMsgID: 11, MsgIDs: []int64{11}, UserIDs: []int64{7}, Text: "fresh chunk"})
	if err != nil {
		t.Fatal(err)
	}
	otherOldID, _, err := recall.Insert(ctx, otherChat, recall.Chunk{FirstMsgID: 10, LastMsgID: 10, MsgIDs: []int64{10}, UserIDs: []int64{7}, Text: "other old chunk"})
	if err != nil {
		t.Fatal(err)
	}
	backdate(otherOldID, 200)
	_ = freshID

	// While draining, the sweep does nothing.
	chatDraining.Store(true)
	runRecallSweepCycle(ctx)
	chatDraining.Store(false)
	if got := chatRecallStored(t, env); len(got) != 2 {
		t.Fatalf("sweep while draining left %d chunks, want 2", len(got))
	}

	runRecallSweepCycle(ctx)
	got := chatRecallStored(t, env)
	if len(got) != 1 || got[0].Text != "fresh chunk" {
		t.Fatalf("after sweep = %+v, want only the fresh chunk", got)
	}
	if other, _ := recall.Candidates(ctx, otherChat, 10); len(other) != 0 {
		t.Fatalf("other chat after sweep = %+v, want swept too (fleet-wide)", other)
	}
}

func TestShutdownEndsChatEmbed(t *testing.T) {
	env := newChatRecallEnv(t)
	chatSwap(t, &chatStopWait, 2*time.Second)
	at := time.Now().Unix()
	entries := []chatLogEntry{{MessageID: 10, Thread: 0, UserID: 7, Name: "Alice", Text: "hang during shutdown", At: at}}

	started := make(chan struct{})
	chatSwap(t, &chatEmbedText, func(ctx context.Context, text string) ([]float32, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	restoreChatPool(t)
	if !chatEmbedEnqueue(recallTask(env.chatID, entries...)) {
		t.Fatal("embed job was not queued")
	}
	<-started
	if !StopChat() {
		t.Fatal("StopChat timed out")
	}
	if got := chatRecallStored(t, env); len(got) != 0 {
		t.Fatalf("cut-off embed job stored %+v", got)
	}
	shed := chatEmbedShedCount.Load()
	if chatEmbedEnqueue(recallTask(env.chatID, entries...)) {
		t.Error("embed job queued while draining")
	}
	if chatEmbedShedCount.Load() != shed+1 {
		t.Error("late embed offer not counted as shed")
	}
}

func TestApplyChatRecall(t *testing.T) {
	ctx := context.Background()
	env := newChatEnv(t)
	t.Cleanup(func() { _ = recall.DeleteChat(ctx, env.chatID) })

	r := applyChatRecall(ctx, env.chatID, true, 1)
	if r.Outcome != chatApplied || r.Settings == nil || !r.Settings.RecallEnabled {
		t.Fatalf("apply on = %+v", r)
	}
	insertRecallChunk(t, env.chatID, 10, []int64{10}, "chunk text", nil)
	r = applyChatRecall(ctx, env.chatID, false, 1)
	if r.Outcome != chatApplied || r.Settings == nil || r.Settings.RecallEnabled {
		t.Fatalf("apply off = %+v", r)
	}
	if got, _ := recall.Candidates(ctx, env.chatID, 10); len(got) != 0 {
		t.Fatalf("off left chunks behind: %+v", got)
	}

	insertRecallChunk(t, env.chatID, 20, []int64{20}, "chunk text two", nil)
	chatSwap(t, &chatRecallDeleteChat, func(context.Context, int64) error {
		return errors.New("db down")
	})
	if r := applyChatRecall(ctx, env.chatID, false, 1); r.Outcome != chatSaveFailed {
		t.Fatalf("apply off with failing delete = %+v, want save failed", r)
	}
}

func TestApplyChatCaptions(t *testing.T) {
	ctx := context.Background()
	env := newChatEnv(t)

	r := applyChatCaptions(ctx, env.chatID, true, 1)
	if r.Outcome != chatApplied || r.Settings == nil || !r.Settings.CaptionsEnabled {
		t.Fatalf("apply on = %+v", r)
	}
	r = applyChatCaptions(ctx, env.chatID, false, 1)
	if r.Outcome != chatApplied || r.Settings == nil || r.Settings.CaptionsEnabled {
		t.Fatalf("apply off = %+v", r)
	}
}
