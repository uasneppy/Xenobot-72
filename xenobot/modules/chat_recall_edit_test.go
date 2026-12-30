//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
)

// recallEditEnv is a group with recall on and one stored chunk of three logged lines (IDs 10, 11 and 12, the
// middle one Bob's).
type recallEditEnv struct {
	*chatEnv
	bob    *gotgbot.User
	embeds int
}

const recallEditStored = "Alice: alice line\nBob: bob line\nAlice: alice again"

func newRecallEditEnv(t *testing.T) *recallEditEnv {
	t.Helper()
	env := &recallEditEnv{chatEnv: newChatRecallEnv(t)}
	env.bob = env.member("Bob")
	chatRecallStubEmbed(t, &env.embeds, nil, nil)
	at := time.Now().Unix() - 100
	chatRecallSeed(t, env.chatEnv, 10, 0, 7, "Alice", "alice line")
	chatRecallSeed(t, env.chatEnv, 11, 0, env.bob.Id, "Bob", "bob line")
	chatRecallSeed(t, env.chatEnv, 12, 0, 7, "Alice", "alice again")
	entries := recallRaceEntries(at)
	entries[1].UserID = env.bob.Id
	vec := make([]float32, recall.Dim)
	vec[1] = 1
	if _, _, err := recall.Insert(context.Background(), env.chatID, chatRecallChunkOf(0, entries, vec)); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	return env
}

func (e *recallEditEnv) edit(id int64, text string) {
	e.t.Helper()
	msg := e.message(e.bob, text)
	msg.MessageId, msg.EditDate = id, time.Now().Unix()
	e.deliverEdit(msg)
}

func (e *recallEditEnv) leaveLog(id string) {
	e.t.Helper()
	if err := e.rc.ZRemRangeByScore(context.Background(), chatLogKey(e.chatID), id, id).Err(); err != nil {
		e.t.Fatal(err)
	}
}

func (e *recallEditEnv) wantChunk(text string) {
	e.t.Helper()
	got := chatRecallStored(e.t, e.chatEnv)
	if text == "" {
		if len(got) != 0 {
			e.t.Fatalf("chunks = %+v, want none", got)
		}
		return
	}
	if len(got) != 1 || got[0].Text != text {
		e.t.Fatalf("chunks = %+v, want one with %q", got, text)
	}
	if len(got[0].Embedding) != recall.Dim || got[0].Embedding[1] != 1 {
		e.t.Fatalf("the embedding was not kept")
	}
}

func TestChatRecallEdit(t *testing.T) {
	const rewritten = "Alice: alice line\nBob: bob corrected\nAlice: alice again"

	t.Run("an edit rewrites the stored chunk", func(t *testing.T) {
		env := newRecallEditEnv(t)
		env.edit(11, "bob corrected")
		env.wantChunk(rewritten)
		if env.embeds != 0 {
			t.Fatalf("embed calls = %d, want none", env.embeds)
		}
	})

	t.Run("an edit of a message that left the log deletes the chunk", func(t *testing.T) {
		env := newRecallEditEnv(t)
		env.leaveLog("11")
		env.edit(11, "bob corrected")
		env.wantChunk("")
	})

	t.Run("another line of the chunk gone from the log deletes it", func(t *testing.T) {
		env := newRecallEditEnv(t)
		env.leaveLog("10")
		env.edit(11, "bob corrected")
		env.wantChunk("")
	})

	t.Run("a text that no longer fits deletes the chunk", func(t *testing.T) {
		env := newRecallEditEnv(t)
		for _, id := range []int64{10, 12} {
			chatRecallSeed(t, env.chatEnv, id, 0, 7, "Alice", strings.Repeat("word ", 79))
		}
		env.edit(11, strings.Repeat("long ", 80))
		env.wantChunk("")
	})

	t.Run("an edit that leaves the text alone does nothing", func(t *testing.T) {
		env := newRecallEditEnv(t)
		env.leaveLog("10")
		env.edit(11, "bob line")
		env.wantChunk(recallEditStored)
		env.leaveLog("11")
		env.edit(11, "bob line")
		env.wantChunk(recallEditStored)
	})

	t.Run("an edit while the chunk is being stored does not keep the old text", func(t *testing.T) {
		env := newRecallEditEnv(t)
		if err := recall.DeleteChat(context.Background(), env.chatID); err != nil {
			t.Fatal(err)
		}
		entries, err := chatLogSince(context.Background(), env.rc, env.chatID, 0)
		if err != nil || len(entries) != 3 {
			t.Fatalf("log = %+v, %v", entries, err)
		}
		chatRecallStubEmbed(t, &env.embeds, nil, func(int, string) ([]float32, error) {
			changed := entries[1]
			changed.Text = "bob corrected"
			if _, err := chatLogEdit(env.rc, env.chatID, changed); err != nil {
				t.Error(err)
			}
			vec := make([]float32, recall.Dim)
			vec[1] = 1
			return vec, nil
		})
		chatEmbedProcessTask(recallTask(env.chatID, entries...))
		env.wantChunk(rewritten)
	})
}

func TestChatRecallStoreSwitchedOff(t *testing.T) {
	off := map[string]func(context.Context, int64) error{
		"recall":        func(ctx context.Context, chat int64) error { return chatconv.SetRecallEnabled(ctx, chat, false, 1) },
		"message log":   func(ctx context.Context, chat int64) error { return chatconv.SetLogEnabled(ctx, chat, false, 1) },
		"conversations": func(ctx context.Context, chat int64) error { return chatconv.SetEnabled(ctx, chat, false, 1) },
	}
	for name, switchOff := range off {
		t.Run(name+" off during the call", func(t *testing.T) {
			env := newChatRecallEnv(t)
			calls := 0
			chatRecallStubEmbed(t, &calls, nil, func(int, string) ([]float32, error) {
				if err := switchOff(context.Background(), env.chatID); err != nil {
					t.Error(err)
				}
				return make([]float32, recall.Dim), nil
			})
			inserts := 0
			chatSwap(t, &chatRecallInsert, func(ctx context.Context, chatID int64, c recall.Chunk) (int64, bool, error) {
				inserts++
				return recall.Insert(ctx, chatID, c)
			})
			chatEmbedProcessTask(recallTask(env.chatID, recallRaceEntries(time.Now().Unix()-100)...))
			if got := chatRecallStored(t, env); len(got) != 0 || inserts != 0 || calls != 1 {
				t.Fatalf("stored %d, inserts %d, calls %d; want nothing stored after one call", len(got), inserts, calls)
			}
		})
		t.Run(name+" off during the insert", func(t *testing.T) {
			env := newChatRecallEnv(t)
			calls := 0
			chatRecallStubEmbed(t, &calls, nil, nil)
			chatSwap(t, &chatRecallInsert, func(ctx context.Context, chatID int64, c recall.Chunk) (int64, bool, error) {
				id, inserted, err := recall.Insert(ctx, chatID, c)
				if offErr := switchOff(ctx, chatID); offErr != nil {
					t.Error(offErr)
				}
				return id, inserted, err
			})
			chatEmbedProcessTask(recallTask(env.chatID, recallRaceEntries(time.Now().Unix()-100)...))
			if got := chatRecallStored(t, env); len(got) != 0 {
				t.Fatalf("a chunk written across a switch-off stayed: %+v", got)
			}
		})
	}
}
