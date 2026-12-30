//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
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
	t.Cleanup(func() {
		chatEmbedRecallInflight.Range(func(key, _ any) bool {
			if topic, ok := key.(chatRecallTopic); ok && topic.chatID == env.chatID {
				chatEmbedRecallInflight.Delete(key)
			}
			return true
		})
	})
	return env
}

// chatRecallRelease clears a topic's in-flight flag, as the embed worker does when the topic's task ends. A test
// that captures an offer without running it through the worker releases the topic itself.
func chatRecallRelease(chatID, threadID int64) {
	chatEmbedRecallInflight.Delete(chatRecallTopic{chatID: chatID, threadID: threadID})
}

func chatRecallInFlight(chatID, threadID int64) bool {
	_, busy := chatEmbedRecallInflight.Load(chatRecallTopic{chatID: chatID, threadID: threadID})
	return busy
}

// chatRecallTaskFirstIDs lists the first message ID of every stack a recall task carries, in order.
func chatRecallTaskFirstIDs(task chatEmbedTask) []int64 {
	ids := []int64{task.entries[0].MessageID}
	for _, stack := range task.rest {
		ids = append(ids, stack[0].MessageID)
	}
	return ids
}

func chatRecallStoredFirstIDs(t *testing.T, env *chatEnv) []int64 {
	t.Helper()
	var ids []int64
	for _, c := range chatRecallStored(t, env) {
		ids = append(ids, c.FirstMsgID)
	}
	slices.Sort(ids)
	return ids
}

func chatRecallStubEmbed(t *testing.T, calls *int, texts *[]string, fn func(call int, text string) ([]float32, error)) {
	t.Helper()
	chatSwap(t, &chatEmbedText, func(ctx context.Context, _ int64, text string) ([]float32, error) {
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
	defer raidPosts.wait()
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
	// The captured offer never reaches the embed worker, which is what releases the topic.
	chatRecallRelease(env.chatID, 3)

	// With the switch off in the handed settings, nothing is offered.
	offers = nil
	chatRecallSeed(t, env, 14, 3, 7, "Alice", strings.Repeat("z", 420))
	chatRecallAfterLog(nil, env.chatID, 3, chatconv.Settings{Enabled: true, LogEnabled: true}, env.rc)
	if len(offers) != 0 {
		t.Fatalf("switch off offered %d stacks", len(offers))
	}

	// A media-only entry rides as its tag. The captured offers were never stored, so the
	// re-derivation stacks every entry again at the shrunken target, all in one task; the
	// last stack is the photo entry alone.
	offers = nil
	chatSwap(t, &chatRecallChunkRunes, int64(5))
	if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{MessageID: 15, Thread: 3, UserID: 7, Name: "Alice", Media: "[photo]", At: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	chatRecallAfterLog(nil, env.chatID, 3, settings, env.rc)
	if len(offers) != 1 || len(offers[0].rest) == 0 {
		t.Fatalf("media-only entry offers = %+v, want one task carrying every stack", offers)
	}
	last := offers[0].rest[len(offers[0].rest)-1]
	if chatRecallChunkText(last) != "Alice: [photo]" {
		t.Fatalf("media-only last stack = %q (%+v)", chatRecallChunkText(last), offers)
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
	chatRecallRelease(env.chatID, 0)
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

// TestChatRecallLeavesOutExpiredLines: lines of the log older than the retention are never embedded. A chunk of them
// would be swept a minute later and paid for again at the topic's next message.
func TestChatRecallLeavesOutExpiredLines(t *testing.T) {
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
	expired := showsUpNow().AddDate(0, 0, -chatRecallRetentionDays-1).Unix()
	for id := int64(1); id <= chatRecallTaskStacks+1; id++ {
		chatSummarySeed(t, env, id, 0, 7, "Alice", "a line of last season", expired)
	}
	chatRecallSeed(t, env, 50, 0, 7, "Alice", "a line of today")
	chatRecallAfterLog(nil, env.chatID, 0, settings, env.rc)
	if len(offers) != 1 || len(offers[0].rest) != 0 || chatRecallChunkText(offers[0].entries) != "Alice: a line of today" {
		t.Fatalf("offers = %+v, want today's line alone", offers)
	}
	chatEmbedProcessTask(offers[0])
	chatRecallRelease(env.chatID, 0)
	runRecallSweepCycle(context.Background())
	chatRecallAfterLog(nil, env.chatID, 0, settings, env.rc)
	if len(offers) != 1 || calls != 1 || !slices.Equal(chatRecallStoredFirstIDs(t, env), []int64{50}) {
		t.Fatalf("after the sweep: %d offers, %d calls, stored %v", len(offers), calls, chatRecallStoredFirstIDs(t, env))
	}
}

// TestChatRecallOneTaskPerTopic (review B15): a topic's filled stacks ride one task, oldest first and at most
// chatRecallTaskStacks of them, and while that task is queued or running a new message queues nothing for the
// topic. A refused offer and the embed worker both release the topic.
func TestChatRecallOneTaskPerTopic(t *testing.T) {
	defer raidPosts.wait()
	env := newChatRecallEnv(t)
	var offers []chatEmbedTask
	accept := true
	chatSwap(t, &chatEmbedOffer, func(task chatEmbedTask) bool {
		offers = append(offers, task)
		return accept
	})
	chatSwap(t, &chatRecallChunkRunes, int64(10))
	settings := chatconv.Settings{Enabled: true, LogEnabled: true, RecallEnabled: true}

	chatRecallSeed(t, env, 20, 0, 7, "Alice", "first chunk line")
	chatRecallSeed(t, env, 21, 0, 8, "Bob", "second chunk line")
	chatRecallSeed(t, env, 22, 0, 7, "Alice", "third chunk line")
	chatRecallAfterLog(nil, env.chatID, 0, settings, env.rc)
	if len(offers) != 1 || !slices.Equal(chatRecallTaskFirstIDs(offers[0]), []int64{20, 21, 22}) {
		t.Fatalf("offers = %+v, want one task carrying stacks 20, 21, 22 in order", offers)
	}
	if !chatRecallInFlight(env.chatID, 0) {
		t.Fatal("the offered topic is not marked in flight")
	}

	// While the task is in flight, later messages of the topic queue nothing.
	chatRecallSeed(t, env, 23, 0, 8, "Bob", "fourth chunk line")
	chatRecallAfterLog(nil, env.chatID, 0, settings, env.rc)
	chatRecallAfterLog(nil, env.chatID, 0, settings, env.rc)
	if len(offers) != 1 {
		t.Fatalf("offers while the topic is in flight = %d, want still 1", len(offers))
	}

	// Another topic of the same chat is not held back.
	chatRecallSeed(t, env, 24, 5, 7, "Alice", "other topic line")
	chatRecallAfterLog(nil, env.chatID, 5, settings, env.rc)
	if len(offers) != 2 || offers[1].threadID != 5 || !slices.Equal(chatRecallTaskFirstIDs(offers[1]), []int64{24}) {
		t.Fatalf("other topic offers = %+v, want its own task", offers)
	}

	// Once the topic is released, the stacks nobody stored are formed again from the log.
	chatRecallRelease(env.chatID, 0)
	offers = nil
	chatRecallAfterLog(nil, env.chatID, 0, settings, env.rc)
	if len(offers) != 1 || !slices.Equal(chatRecallTaskFirstIDs(offers[0]), []int64{20, 21, 22, 23}) {
		t.Fatalf("offers after the release = %+v, want one task carrying stacks 20 to 23", offers)
	}

	// A refused offer (queue full, draining) leaves the topic free for the next message.
	accept = false
	offers = nil
	chatRecallSeed(t, env, 30, 9, 7, "Alice", "refused topic line")
	chatRecallAfterLog(nil, env.chatID, 9, settings, env.rc)
	if len(offers) != 1 || chatRecallInFlight(env.chatID, 9) {
		t.Fatalf("refused offer: offers %d, in flight %v, want 1 and false", len(offers), chatRecallInFlight(env.chatID, 9))
	}
	accept = true
	chatRecallAfterLog(nil, env.chatID, 9, settings, env.rc)
	if len(offers) != 2 {
		t.Fatalf("offers after a refused one = %d, want 2", len(offers))
	}

	// A backlog longer than the cap is cut to its oldest stacks.
	offers = nil
	for id := int64(40); id < 40+chatRecallTaskStacks+3; id++ {
		chatRecallSeed(t, env, id, 11, 7, "Alice", "backlog chunk line")
	}
	chatRecallAfterLog(nil, env.chatID, 11, settings, env.rc)
	if len(offers) != 1 || len(offers[0].rest) != chatRecallTaskStacks-1 || offers[0].entries[0].MessageID != 40 ||
		offers[0].rest[chatRecallTaskStacks-2][0].MessageID != 40+chatRecallTaskStacks-1 {
		t.Fatalf("backlog offers = %+v, want one task of the %d oldest stacks", offers, chatRecallTaskStacks)
	}
}

// TestChatRecallTopicTaskThroughTheWorker (review B15): the real queue and worker store a topic's stacks in order
// from one task and release the topic when the task ends, so the next message continues after the stored chunks.
func TestChatRecallTopicTaskThroughTheWorker(t *testing.T) {
	defer raidPosts.wait()
	env := newChatRecallEnv(t)
	calls := 0
	chatRecallStubEmbed(t, &calls, nil, nil)
	chatSwap(t, &chatRecallChunkRunes, int64(10))
	settings := chatconv.Settings{Enabled: true, LogEnabled: true, RecallEnabled: true}

	chatRecallSeed(t, env, 20, 0, 7, "Alice", "first chunk line")
	chatRecallSeed(t, env, 21, 0, 8, "Bob", "second chunk line")
	chatRecallAfterLog(nil, env.chatID, 0, settings, env.rc)
	chatJobs.wait()
	if got := chatRecallStoredFirstIDs(t, env); !slices.Equal(got, []int64{20, 21}) {
		t.Fatalf("stored first IDs = %v, want 20 and 21", got)
	}
	if chatRecallInFlight(env.chatID, 0) {
		t.Fatal("the worker left the topic marked in flight")
	}

	chatRecallSeed(t, env, 22, 0, 7, "Alice", "third chunk line")
	chatRecallAfterLog(nil, env.chatID, 0, settings, env.rc)
	chatJobs.wait()
	if got := chatRecallStoredFirstIDs(t, env); !slices.Equal(got, []int64{20, 21, 22}) {
		t.Fatalf("stored first IDs after the next message = %v, want 20, 21, 22", got)
	}
	if calls != 3 {
		t.Fatalf("embed calls = %d, want 3 (one per stored chunk)", calls)
	}
}

// TestChatRecallStoresStacksInOrder (review B15): a stack the topic already holds costs no budget unit and no
// provider call, and a task stops at the first stack it could not store, so a later stack is never stored past a
// failed one and the failed stack is formed again on the next message.
func TestChatRecallStoresStacksInOrder(t *testing.T) {
	at := time.Now().Unix()
	mk := func(id int64) []chatLogEntry {
		return []chatLogEntry{{MessageID: id, Thread: 0, UserID: 7, Name: "Alice", Text: "line", At: at}}
	}

	t.Run("a stored stack costs nothing", func(t *testing.T) {
		env := newChatRecallEnv(t)
		chatSwap(t, &chatEmbedChatBudget, int64(2))
		calls := 0
		chatRecallStubEmbed(t, &calls, nil, nil)
		chatEmbedProcessTask(recallTask(env.chatID, mk(10)...))
		chatEmbedProcessTask(recallTask(env.chatID, mk(10)...))
		if calls != 1 {
			t.Fatalf("embed calls after the same stack twice = %d, want 1", calls)
		}
		// The second unit of the budget is still there for the next stack.
		chatEmbedProcessTask(recallTask(env.chatID, mk(11)...))
		if got := chatRecallStoredFirstIDs(t, env); !slices.Equal(got, []int64{10, 11}) || calls != 2 {
			t.Fatalf("stored first IDs = %v with %d calls, want 10 and 11 with 2", got, calls)
		}
	})

	t.Run("a stale stack stops its task before any call", func(t *testing.T) {
		env := newChatRecallEnv(t)
		calls := 0
		chatRecallStubEmbed(t, &calls, nil, nil)
		insertRecallChunk(t, env.chatID, 50, []int64{50, 51, 52}, "stored chunk text", recallVec(1, 0))
		// The first stack reaches back into the stored chunk, so the stacks behind it are left to the next
		// message, which forms them again from what is stored by then.
		stale := recallTask(env.chatID, mk(51)...)
		stale.rest = [][]chatLogEntry{mk(53)}
		chatEmbedProcessTask(stale)
		if got := chatRecallStoredFirstIDs(t, env); !slices.Equal(got, []int64{50}) || calls != 0 {
			t.Fatalf("after a stale task: stored %v with %d calls, want only 50 and no call", got, calls)
		}
	})

	t.Run("a failed stack stops the task and is formed again", func(t *testing.T) {
		env := newChatRecallEnv(t)
		var offers []chatEmbedTask
		chatSwap(t, &chatEmbedOffer, func(task chatEmbedTask) bool {
			offers = append(offers, task)
			return true
		})
		chatSwap(t, &chatRecallChunkRunes, int64(10))
		settings := chatconv.Settings{Enabled: true, LogEnabled: true, RecallEnabled: true}
		calls := 0
		fail := true
		chatRecallStubEmbed(t, &calls, nil, func(call int, text string) ([]float32, error) {
			if fail && strings.Contains(text, "second") {
				return nil, errors.New("provider down")
			}
			vec := make([]float32, recall.Dim)
			vec[0] = 1
			return vec, nil
		})

		chatRecallSeed(t, env, 20, 0, 7, "Alice", "first chunk line")
		chatRecallSeed(t, env, 21, 0, 8, "Bob", "second chunk line")
		chatRecallSeed(t, env, 22, 0, 7, "Alice", "third chunk line")
		chatRecallAfterLog(nil, env.chatID, 0, settings, env.rc)
		if len(offers) != 1 || !slices.Equal(chatRecallTaskFirstIDs(offers[0]), []int64{20, 21, 22}) {
			t.Fatalf("offers = %+v, want one task carrying stacks 20, 21, 22", offers)
		}
		chatEmbedProcessTask(offers[0])
		chatRecallRelease(env.chatID, 0)
		if got := chatRecallStoredFirstIDs(t, env); !slices.Equal(got, []int64{20}) {
			t.Fatalf("stored first IDs after the failure = %v, want only 20 (22 must wait for 21)", got)
		}
		if calls != 2 {
			t.Fatalf("embed calls = %d, want 2 (the stack after the failed one is never tried)", calls)
		}

		// The next message forms the failed stack again, first.
		fail = false
		offers = nil
		chatRecallAfterLog(nil, env.chatID, 0, settings, env.rc)
		if len(offers) != 1 || !slices.Equal(chatRecallTaskFirstIDs(offers[0]), []int64{21, 22}) {
			t.Fatalf("offers after the failure = %+v, want one task carrying stacks 21, 22", offers)
		}
		chatEmbedProcessTask(offers[0])
		if got := chatRecallStoredFirstIDs(t, env); !slices.Equal(got, []int64{20, 21, 22}) {
			t.Fatalf("stored first IDs after the retry = %v, want 20, 21, 22", got)
		}
	})

	t.Run("a stack with every line forgotten does not hold back the next", func(t *testing.T) {
		env := newChatRecallEnv(t)
		calls := 0
		chatRecallStubEmbed(t, &calls, nil, nil)
		if err := chatMarkAIForgotten(context.Background(), env.rc, env.chatID, 40); err != nil {
			t.Fatal(err)
		}
		task := recallTask(env.chatID, mk(40)...)
		task.rest = [][]chatLogEntry{mk(41)}
		chatEmbedProcessTask(task)
		if got := chatRecallStoredFirstIDs(t, env); !slices.Equal(got, []int64{41}) || calls != 1 {
			t.Fatalf("stored first IDs = %v with %d calls, want only 41 with 1", got, calls)
		}
	})
}

func TestChatRecallStoreLane(t *testing.T) {
	env := newChatRecallEnv(t)
	calls := 0
	var texts []string
	chatRecallStubEmbed(t, &calls, &texts, nil)
	at := time.Now().Add(-72 * time.Hour).Unix()
	entries := []chatLogEntry{
		{MessageID: 10, Thread: 3, UserID: 7, Name: "Alice", Text: "meet at six", At: at - 60},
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
	if c.CreatedAt.Unix() != at {
		t.Errorf("the chunk is dated %v, want the day of its last message", c.CreatedAt)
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
	chatSwap(t, &chatEmbedText, func(ctx context.Context, _ int64, text string) ([]float32, error) {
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
	defer raidPosts.wait()
	ctx := context.Background()

	t.Run("recall on: marker written, chunks deleted, log and summary stay", func(t *testing.T) {
		defer raidPosts.wait()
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

	// With recall, memories and Remind off, only the Message log decides whether a leave is marked.
	for name, logOn := range map[string]bool{
		"recall and log off: no marker, chunks still deleted": false,
		"only the log on: marked, chunks still deleted":       true,
	} {
		t.Run(name, func(t *testing.T) {
			defer raidPosts.wait()
			env := newChatEnv(t)
			if logOn {
				chatLogTurnOn(t, env)
			}
			t.Cleanup(func() { _ = recall.DeleteChat(ctx, env.chatID) })
			alice := env.member("Alice")
			if _, _, err := recall.Insert(ctx, env.chatID, recall.Chunk{FirstMsgID: 10, LastMsgID: 10,
				MsgIDs: []int64{10}, UserIDs: []int64{alice.Id}, Text: "Alice: hi"}); err != nil {
				t.Fatal(err)
			}
			chatForgetMemberAt(ctx, env.chatID, alice.Id, 0)
			at, err := chatForgottenAt(ctx, env.rc, env.chatID, alice.Id)
			if err != nil || (at != 0) != logOn {
				t.Fatalf("forget marker at = %d, %v, want written = %v", at, err, logOn)
			}
			if got, _ := recall.Candidates(ctx, env.chatID, 10); len(got) != 0 {
				t.Fatalf("chunks after leave = %+v, want none", got)
			}
		})
	}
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
	chatSwap(t, &chatEmbedText, func(ctx context.Context, _ int64, text string) ([]float32, error) {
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
