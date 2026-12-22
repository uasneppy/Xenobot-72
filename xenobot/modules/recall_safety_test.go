//go:build testtools

package modules

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func recallNoSentinelLines(t *testing.T, hookLines []string, sentinels []string) {
	t.Helper()
	for _, line := range hookLines {
		for _, s := range sentinels {
			if strings.Contains(line, s) {
				t.Errorf("log line carries sentinel %q: %s", s, line)
			}
		}
	}
}

func TestRecallLogsCarryIDsOnly(t *testing.T) {
	hook := mreqLogCapture(t)

	const (
		sentinelMsg    = "SENTINEL-RC-MSG"
		sentinelName   = "SentinelBob"
		sentinelChunk  = "SENTINEL-RC-CHUNK"
		sentinelDoc    = "SENTINEL-RC-DOC"
		sentinelTitle  = "SENTINEL-RC-TITLE"
		sentinelFile   = "SENTINEL-RC-FILE"
		sentinelDesc   = "SENTINEL-RC-DESC"
		sentinelErr    = "SENTINEL-RC-ERR"
		sentinelKeyVal = "chat-test-google-value"
	)
	sentinels := []string{sentinelMsg, sentinelName, sentinelChunk, sentinelDoc, sentinelTitle, sentinelFile, sentinelDesc, sentinelErr, sentinelKeyVal}

	t.Run("embed lane failures", func(t *testing.T) {
		env := newChatRecallEnv(t)
		at := time.Now().Unix()
		entries := []chatLogEntry{
			{MessageID: 10, UserID: 7, Name: sentinelName, Text: sentinelMsg + " " + sentinelChunk, At: at},
		}
		task := recallTask(env.chatID, entries...)

		mark := len(mreqLogLines(hook))
		chatSwap(t, &chatEmbedText, func(ctx context.Context, _ int64, text string) ([]float32, error) {
			return nil, errors.New(sentinelErr + " " + sentinelKeyVal)
		})
		chatEmbedProcessTask(task)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "embedding call failed")

		mark = len(mreqLogLines(hook))
		calls := 0
		chatRecallStubEmbed(t, &calls, nil, nil)
		chatSwap(t, &chatRecallInsert, func(ctx context.Context, chatID int64, c recall.Chunk) (int64, bool, error) {
			return 0, false, errors.New(sentinelErr + " insert " + sentinelChunk)
		})
		chatEmbedProcessTask(task)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "recall chunk could not be stored")

		mark = len(mreqLogLines(hook))
		env.mr.SetError(sentinelErr + " redis")
		chatEmbedProcessTask(task)
		env.mr.SetError("")
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "recall markers could not be read")

		// Query path: an embed error carrying a sentinel never reaches a log line.
		chatSwap(t, &chatEmbedOffer, func(chatEmbedTask) bool { return true })
		mark = len(mreqLogLines(hook))
		chatSwap(t, &chatEmbedText, func(ctx context.Context, _ int64, text string) ([]float32, error) {
			return nil, errors.New(sentinelErr + " " + sentinelChunk)
		})
		alice := env.member("Alice")
		env.deliver(env.mention(alice, "what happened "+sentinelMsg+"?"))
		recallNoSentinelLines(t, mreqLogLines(hook)[mark:], sentinels)
	})

	t.Run("caption lane failures", func(t *testing.T) {
		env := newChatCaptionEnv(t)
		chatCaptionStubDownload(t)
		chatCaptionSeed(t, env, 50, "[photo]")
		task := chatCaptionTaskFor(env, 50)

		mark := len(mreqLogLines(hook))
		env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
			return chatAnswer{}, errors.New(sentinelErr + " " + sentinelDesc)
		})
		chatCaptionProcessTask(task)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "picture description failed")

		mark = len(mreqLogLines(hook))
		env.provider.script(chatAnswerText(`{"caption": "` + sentinelDesc + ` one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty one"}`))
		chatCaptionProcessTask(task)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "failed validation")

		mark = len(mreqLogLines(hook))
		chatSwap(t, &chatCaptionDownload, func(ctx context.Context, b *gotgbot.Bot, chatID, userID int64, provider string, refs []chatMediaRef) chatDownloadedMedia {
			return chatDownloadedMedia{}
		})
		env.provider.script(chatAnswerText(`{"caption": "a cat"}`))
		chatCaptionProcessTask(task)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "could not be downloaded")
	})

	t.Run("deletion failures", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member(sentinelName)
		chatSwap(t, &chatRecallDeleteByUser, func(context.Context, int64, int64) (int64, error) {
			return 0, errors.New(sentinelErr + " " + sentinelChunk)
		})
		mark := len(mreqLogLines(hook))
		forgetMsg := env.message(alice, "/forgetme")
		forgetMsg.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: int64(len("/forgetme"))}}
		env.deliver(forgetMsg)
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chatID, "could not delete everything")

		env2 := newChatEnv(t)
		alice2 := env2.member(sentinelName)
		target := env2.message(alice2, sentinelMsg)
		target.MessageId = 701
		chatSwap(t, &chatRecallDeleteByMessage, func(context.Context, int64, int64) (int64, error) {
			return 0, errors.New(sentinelErr + " " + sentinelChunk)
		})
		mark = len(mreqLogLines(hook))
		env2.deliver(env2.commandMessage(alice2, "/aiforget", target))
		remembersWantLine(t, mreqLogLines(hook)[mark:], env2.chatID, "recall chunk delete failed")
	})

	t.Run("knowledge page download failure", func(t *testing.T) {
		env := newSettingsKnowledgeEnv(t, true)
		admin := settingsKnowledgeAdmin(t, env)
		t.Cleanup(func() { settingsLorebookClearWait(t, env, admin.Id) })
		chatSwap(t, &settingsKnowledgeDownload, func(ctx context.Context, b *gotgbot.Bot, fileID string, maxBytes int64) ([]byte, string, error) {
			return nil, "getFile failed", errors.New(sentinelErr + " " + sentinelFile)
		})
		m := settingsKnowledgeOpen(t, env, admin)
		addBtn, ok := m.markedButton("settings_btn_kb_add")
		if !ok {
			t.Fatal("Add button missing")
		}
		m.tap(addBtn)
		mark := len(mreqLogLines(hook))
		sendPrivateMessage(env.settingsEnv, admin, gotgbot.Message{
			Document: &gotgbot.Document{FileId: "f1", FileName: sentinelFile + ".txt", FileSize: 10},
		})
		remembersWantLine(t, mreqLogLines(hook)[mark:], env.chat.Id, "knowledge document download failed")
		recallNoSentinelLines(t, mreqLogLines(hook)[mark:], sentinels)
	})

	t.Run("sweep failure", func(t *testing.T) {
		env := newChatRecallEnv(t)
		_ = env
		failing := remembersFailTable(t, "delete", "chat_recall_chunks")
		mark := len(mreqLogLines(hook))
		failing.Store(true)
		runRecallSweepCycle(context.Background())
		failing.Store(false)
		found := false
		for _, line := range mreqLogLines(hook)[mark:] {
			if strings.Contains(line, "expired recall sweep failed") {
				found = true
			}
		}
		if !found {
			t.Fatalf("sweep failure line missing from: %v", mreqLogLines(hook)[mark:])
		}
	})

	recallNoSentinelLines(t, mreqLogLines(hook), sentinels)
}

func TestRecallRequestIsMinimal(t *testing.T) {
	env := newChatRecallEnv(t)
	ctx := context.Background()
	alice, bob := env.member("Alice"), env.member("Bob")
	alice.Username, bob.Username = "alice_handle_rc", "bob_handle_rc"

	// Stored chunks and documents carry sentinel texts that must reach the provider only
	// as framed user text — never with IDs, usernames, titles or file names attached.
	calls := 0
	chatRecallStubEmbed(t, &calls, nil, nil)
	insertRecallChunk(t, env.chatID, 10, []int64{10, 11}, "Alice: the bunker gate code is 4419", recallVec(1, 0))
	_, kbChunkIDs, _, err := knowledgebase.Add(ctx, env.chatID, "SENTINEL-RC-TITLE", []byte("the gate code is 4419 on the north door"), 1)
	if err != nil || len(kbChunkIDs) != 1 {
		t.Fatalf("seed doc = %v, %v", kbChunkIDs, err)
	}
	if err := knowledgebase.SetChunkEmbedding(ctx, env.chatID, kbChunkIDs[0], recallVec(1, 0)); err != nil {
		t.Fatal(err)
	}

	builds := []struct {
		name string
		job  chatJob
	}{
		{"manual job", chatJob{
			chatID: env.chatID, chatTitle: "Lab", userID: alice.Id, messageID: 99, threadID: 7,
			turn:     chatprompt.Turn{Name: "Alice", Text: "what is the bunker gate code?"},
			provider: chatconv.ProviderAnthropic,
		}},
	}
	for _, tc := range builds {
		job := tc.job
		chatFillRecallForJob(ctx, env.rc, &job, nil, nil)
		if len(job.recallChunks) == 0 || len(job.kbChunks) == 0 {
			t.Fatalf("%s: recall %v kb %v, want both filled", tc.name, job.recallChunks, job.kbChunks)
		}
		req := chatBuildRequest(ctx, job, "xeno_bot", nil, nil, chatDownloadedMedia{})
		forbidden := []string{
			strconv.FormatInt(alice.Id, 10), strconv.FormatInt(bob.Id, 10), strconv.FormatInt(env.chatID, 10),
			"alice_handle_rc", "bob_handle_rc", "SENTINEL-RC-TITLE", "991001",
		}
		for name, field := range map[string]string{"Static": req.Static, "Dynamic": req.Dynamic, "Background": req.Background, "User": req.User} {
			for _, bad := range forbidden {
				if strings.Contains(field, bad) {
					t.Errorf("%s: %s carries %q:\n%s", tc.name, name, bad, field)
				}
			}
		}
		if strings.Contains(req.Static, "bunker gate code") || strings.Contains(req.Background, "4419") {
			t.Errorf("%s: chunk text leaked outside User:\n%s | %s", tc.name, req.Static, req.Background)
		}
	}
}
