//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func TestRecallWordsAndMeaning(t *testing.T) {
	env := newChatRecallEnv(t)
	ctx := context.Background()
	query := recallVec(1, 0)

	insertRecallChunk(t, env.chatID, 10, []int64{10}, "Зоряна: дякую, добре", recallVec(1, 0))       // meaning 1.0
	insertRecallChunk(t, env.chatID, 20, []int64{20}, "Alice: the plan is on", recallVec(4, 3))      // 0.8
	insertRecallChunk(t, env.chatID, 30, []int64{30}, "Bob: maybe the plan", recallVec(1, 1))        // 0.707
	insertRecallChunk(t, env.chatID, 40, []int64{40}, "Carol: we met Квітославою", recallVec(0, 1))  // words only
	insertRecallChunk(t, env.chatID, 50, []int64{50}, "Dan: gate 067-123-45-67", nil)                // no embedding
	insertRecallChunk(t, env.chatID, 60, []int64{60}, "Квітослава: unrelated chatter", recallVec(0, 1))

	recallFor := func(words string, vec []float32, shown map[int64]bool) []string {
		return chatRecallForReply(ctx, env.chatID, words, vec, shown)
	}
	today := []string{"Зоряна: дякую, добре", "Alice: the plan is on", "Bob: maybe the plan"}
	for name, words := range map[string]string{"no words": "", "small talk": "Дякую, добре", "unknown words": "xylophone"} {
		if got := recallFor(words, query, nil); !slices.Equal(got, today) {
			t.Errorf("%s: %v, want today's %v", name, got, today)
		}
	}

	// A rare name in another case ending is pulled in: it takes the place of the weakest meaning
	// hit, and the chunk whose speaker label alone carries the name is not a match.
	got := recallFor("що там Квітослави?", query, nil)
	want := []string{"Зоряна: дякую, добре", "Alice: the plan is on", "Carol: we met Квітославою"}
	if !slices.Equal(got, want) {
		t.Errorf("rare name: %v, want %v", got, want)
	}

	// With no embedding word search answers alone, an unembedded chunk included.
	if got := recallFor("whose number is 067-123-45-67", nil, nil); !slices.Equal(got, []string{"Dan: gate 067-123-45-67"}) {
		t.Errorf("number with no embedding: %v", got)
	}
	if got := recallFor("Дякую, добре", nil, nil); len(got) != 0 {
		t.Errorf("small talk with no embedding: %v", got)
	}
	// A shown chunk is left out of the word ranking too.
	if got := recallFor("067", nil, map[int64]bool{50: true}); len(got) != 0 {
		t.Errorf("shown chunk: %v", got)
	}

	// A chunk both rankings name outranks one only the meaning names.
	got = recallFor("the plan for bob", query, nil)
	if !slices.Contains(got, "Bob: maybe the plan") || len(got) != 3 {
		t.Errorf("merged: %v", got)
	}
}

func TestKnowledgeWords(t *testing.T) {
	env := newChatRecallEnv(t)
	ctx := context.Background()
	add := func(title, text string) {
		t.Helper()
		if _, _, result, err := knowledgebase.Add(ctx, env.chatID, title, []byte(text), 9); err != nil || result != knowledgebase.Added {
			t.Fatalf("Add %q = %v %v", title, result, err)
		}
	}
	add("Gate", "The bunker opens with quokka-4419.")
	add("Menu", "Lunch is at noon.")

	// Neither chunk has an embedding yet, and there is no query vector: words alone answer.
	if got := chatKnowledgeForReply(ctx, env.chatID, "what was the quokka code", nil); len(got) != 1 || !strings.Contains(got[0], "quokka") {
		t.Fatalf("knowledge by words = %v", got)
	}
	if got := chatKnowledgeForReply(ctx, env.chatID, "thanks, good", nil); len(got) != 0 {
		t.Fatalf("small talk = %v", got)
	}
}

func TestRecallWordsFillJob(t *testing.T) {
	env := newChatRecallEnv(t)
	ctx := context.Background()
	calls := 0
	chatRecallStubEmbed(t, &calls, nil, func(int, string) ([]float32, error) { return nil, errors.New("embed down") })
	insertRecallChunk(t, env.chatID, 10, []int64{10}, "Alice: Квітослава brings the cake", recallVec(1, 0))
	insertRecallChunk(t, env.chatID, 20, []int64{20}, "Bob: the bot Xenobot slept", nil)

	fill := func(text string, hasText bool) []string {
		job := chatJob{
			chatID: env.chatID, chatTitle: "Lab", userID: 7, messageID: 99, hasText: hasText,
			turn: chatprompt.Turn{Name: "Ann", Text: text}, provider: chatconv.ProviderAnthropic,
		}
		chatFillRecallForJob(ctx, env.rc, &job, nil, nil)
		return job.recallChunks
	}
	if got := fill("where is Квітослава?", true); len(got) != 1 || !strings.Contains(got[0], "cake") {
		t.Fatalf("embed failed, words = %v", got)
	}
	// The bot's own name is no search word, and a media label is not the member's text.
	for _, got := range [][]string{fill("ask Xenobot then", true), fill("[photo] Квітослава", false)} {
		if len(got) != 0 {
			t.Errorf("unexpected recall %v", got)
		}
	}
}
