//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
)

// moderationPendingMarkHandler stands in for the member requirements' watcher handing every message of the chat
// to an enforcement job in a group with Delete messages on: the removal is possible, not decided.
type moderationPendingMarkHandler struct{ chatID int64 }

func (h moderationPendingMarkHandler) CheckUpdate(_ *gotgbot.Bot, ctx *ext.Context) bool {
	return ctx.EffectiveMessage != nil && ctx.EffectiveMessage.Chat.Id == h.chatID
}

func (h moderationPendingMarkHandler) HandleUpdate(_ *gotgbot.Bot, ctx *ext.Context) error {
	markUpdateModerationPending(ctx)
	return ext.ContinueGroups
}

func (h moderationPendingMarkHandler) Name() string { return "moderation-pending-mark" }

// TestChatLogSkipsModeratedMessages (review B14): a message a moderation watcher of an earlier group is removing
// in the update's own run (a blacklist hit, a lock, an antiflood burst) never enters the Message log, so nothing
// is offered to recall for it, and a moderated edit does not rewrite the stored line. A message the member
// requirements only handed to a job is still logged: most such jobs delete nothing.
func TestChatLogSkipsModeratedMessages(t *testing.T) {
	pending := &ext.Context{}
	markUpdateModerationPending(pending)
	if !updateModerated(pending) || updateRemovedByModeration(pending) {
		t.Fatalf("a pending mark reads moderated=%v removed=%v, want true and false", updateModerated(pending), updateRemovedByModeration(pending))
	}
	markUpdateModerated(pending)
	if !updateRemovedByModeration(pending) {
		t.Fatal("a watcher's mark after a pending one does not read as removed")
	}
	decided := &ext.Context{}
	markUpdateModerated(decided)
	markUpdateModerationPending(decided)
	if !updateRemovedByModeration(decided) {
		t.Fatal("a pending mark reopened a decided removal")
	}
	if updateRemovedByModeration(&ext.Context{}) || updateRemovedByModeration(nil) {
		t.Fatal("an unmarked update reads as removed")
	}

	env := newChatRecallEnv(t)
	// Every message of this test carries the requirements' pending mark, as in a group with Delete messages on.
	env.dispatcher.AddHandlerToGroup(moderationPendingMarkHandler{chatID: env.chatID}, -2)
	var offers []chatEmbedTask
	chatSwap(t, &chatEmbedOffer, func(task chatEmbedTask) bool {
		offers = append(offers, task)
		return true
	})
	chatSwap(t, &chatRecallChunkRunes, int64(5))
	alice := env.member("Alice")

	// Control: with only the pending mark the watcher logs the message and offers its filled stack.
	kept := env.message(alice, "a perfectly fine line")
	env.deliver(kept)
	if got := env.logged(); len(got) != 1 || got[0].MessageID != kept.MessageId {
		t.Fatalf("control: logged %+v, want the one message", got)
	}
	if len(offers) == 0 {
		t.Fatal("control: the filled stack was not offered to recall")
	}
	// The captured offer never reaches the embed worker, so the topic is released here; the next check then holds
	// because the watcher skipped the message, not because the topic was still in flight.
	chatRecallRelease(env.chatID, 0)

	env.dispatcher.AddHandlerToGroup(moderatedMarkHandler{chatID: env.chatID}, 7)
	offers = nil
	removed := env.message(alice, "a line the blacklist is deleting right now")
	env.deliver(removed)
	if got := env.logged(); len(got) != 1 || got[0].MessageID != kept.MessageId {
		t.Fatalf("a message moderation removed was logged: %+v", got)
	}
	if len(offers) != 0 {
		t.Fatalf("a message moderation removed was offered to recall: %+v", offers)
	}

	edited := *kept
	edited.Text = "edited into something the blacklist deletes"
	env.deliverEdit(&edited)
	if got := env.logged(); len(got) != 1 || got[0].Text != "a perfectly fine line" || got[0].Edited {
		t.Fatalf("a moderated edit rewrote the stored line: %+v", got)
	}
}

// TestLateModerationRemovalClearsLogAndRecall (review B14): the two removals that land after the update (a member
// requirement job, an AI spam verdict) take the message out of the Message log and delete the recall chunk that
// carries it, and leave a tombstone so an embed run that already holds the line stores the chunk without it.
func TestLateModerationRemovalClearsLogAndRecall(t *testing.T) {
	ctx := context.Background()
	vec := make(models.Vector, recall.Dim)
	vec[0] = 1

	t.Run("member requirements", func(t *testing.T) {
		env := newChatRecallEnv(t)
		alice := env.member("Alice")
		chatRecallSeed(t, env, 700, 0, alice.Id, "Alice", "an ordinary line")
		chatRecallSeed(t, env, 701, 0, alice.Id, "Alice", "the line the requirements remove")
		chatRecallSeed(t, env, 702, 0, alice.Id, "Alice", "another ordinary line")
		queued, err := chatLogSince(ctx, env.rc, env.chatID, 700)
		if err != nil || len(queued) != 3 {
			t.Fatalf("seeded log = %+v, %v", queued, err)
		}
		insertRecallChunk(t, env.chatID, 690, []int64{690, 691}, "Alice: older talk", vec)
		insertRecallChunk(t, env.chatID, 700, []int64{700, 701}, "Alice: an ordinary line\nAlice: the line the requirements remove", vec)

		memberReqDeleteMessage(ctx, env.bot, memberReqCase{
			Chat: gotgbot.Chat{Id: env.chatID, Type: "supergroup"}, User: *alice, Source: memberReqFromMessage,
			MessageID: 701, MessageDate: 1, Settings: &models.ChatRequirements{DeleteMessages: true},
		})

		chatLogWantIDs(t, chatLogIDs(t, env.rc, env.chatID), 700, 702)
		if forgotten, err := chatSummaryAIForgotten(ctx, env.rc, env.chatID, 701); err != nil || !forgotten {
			t.Fatalf("tombstone of the removed message = %v, %v; want it written", forgotten, err)
		}
		stored := chatRecallStored(t, env)
		if len(stored) != 1 || stored[0].FirstMsgID != 690 {
			t.Fatalf("recall chunks after the removal = %+v, want only the chunk without the message", stored)
		}

		// An embed task queued before the removal still holds the line: the tombstone drops it.
		calls := 0
		var texts []string
		chatRecallStubEmbed(t, &calls, &texts, nil)
		chatEmbedProcessTask(recallTask(env.chatID, queued...))
		if len(texts) == 0 || strings.Contains(strings.Join(texts, "\n"), "requirements remove") {
			t.Fatalf("texts sent for embedding = %q, want the queued stack without the removed line", texts)
		}
		for _, chunk := range chatRecallStored(t, env) {
			if strings.Contains(chunk.Text, "requirements remove") {
				t.Fatalf("a chunk stored after the removal carries the removed line: %+v", chunk)
			}
		}
	})

	t.Run("ai spam verdict", func(t *testing.T) {
		withModerationGoldenLocales(t)
		e := newAISpamNoticeEnv(t)
		withChatProviders(t, true, true, true)
		chatConvCleanup(t, e.chat.Id)
		if err := chatconv.SetLogEnabled(ctx, e.chat.Id, true, 1); err != nil {
			t.Fatalf("SetLogEnabled: %v", err)
		}
		t.Cleanup(func() { _ = recall.DeleteChat(ctx, e.chat.Id) })
		client := chatRedisClient()
		if client == nil {
			t.Fatal("no Redis client in the AI spam environment")
		}
		id := e.nextID + 1
		for _, entry := range []chatLogEntry{
			{MessageID: id - 1, UserID: 7, Name: "Alice", Text: "an ordinary line", At: 1},
			{MessageID: id, UserID: noticeGoldenTarget.Id, Name: "Spammer", Text: "the line the verdict removes", At: 1},
		} {
			if err := chatLogRecord(client, e.chat.Id, entry); err != nil {
				t.Fatalf("chatLogRecord: %v", err)
			}
		}
		insertRecallChunk(t, e.chat.Id, id-1, []int64{id - 1, id}, "Alice: an ordinary line\nSpammer: the line the verdict removes", vec)

		if got := e.spam(t, noticeGoldenTarget, 0); got != id {
			t.Fatalf("the spam message got ID %d, want %d", got, id)
		}
		e.wantDeleted(t, id)

		chatLogWantIDs(t, chatLogIDs(t, client, e.chat.Id), id-1)
		if !e.redis.Exists(chatAIForgetKey(e.chat.Id, id)) {
			t.Error("an AI spam deletion left no tombstone for the summary and recall lanes")
		}
		if stored, err := recall.Candidates(ctx, e.chat.Id, 10); err != nil || len(stored) != 0 {
			t.Fatalf("recall chunks after the verdict = %+v, %v; want the chunk with the spam deleted", stored, err)
		}
	})
}
