//go:build testtools

package modules

import (
	"context"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestKnowledgeEmbedSweepOffersShedChunksAgain(t *testing.T) {
	defer raidPosts.wait()
	env := newChatRecallEnv(t)
	withChatProviders(t, true, true, true)
	t.Cleanup(func() { _ = knowledgebase.DeleteChat(context.Background(), env.chatID) })
	_, chunkIDs, _, err := knowledgebase.Add(context.Background(), env.chatID, "Bunker", []byte("the bunker is the voice room"), 1)
	if err != nil || len(chunkIDs) != 1 {
		t.Fatalf("Add = %v, %v", chunkIDs, err)
	}
	t.Cleanup(func() { chatEmbedKBInflight.Delete(chunkIDs[0]) })

	var offers []chatEmbedTask
	accept := false
	chatSwap(t, &chatEmbedOffer, func(task chatEmbedTask) bool {
		offers = append(offers, task)
		return accept
	})

	// The queue shed the first offer: the sweep offers the chunk again on the next tick.
	if chatEmbedOfferKB(env.chatID, chunkIDs[0], "the bunker is the voice room") {
		t.Fatal("a refused offer reported success")
	}
	accept = true
	runKnowledgeEmbedSweepCycle(context.Background())
	if len(offers) != 2 || offers[1].kbChunkID != chunkIDs[0] || offers[1].chatID != env.chatID {
		t.Fatalf("offers after the sweep = %+v, want the shed chunk offered again", offers)
	}

	// Queued once, it is not offered a second time while it waits.
	runKnowledgeEmbedSweepCycle(context.Background())
	if len(offers) != 2 {
		t.Fatalf("a queued chunk was offered again: %d offers", len(offers))
	}
}

func TestKnowledgeEmbedSweepSkipsChatsWithRecallOff(t *testing.T) {
	env := newChatRecallEnv(t)
	withChatProviders(t, true, true, true)
	t.Cleanup(func() { _ = knowledgebase.DeleteChat(context.Background(), env.chatID) })
	_, chunkIDs, _, err := knowledgebase.Add(context.Background(), env.chatID, "Bunker", []byte("text"), 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { chatEmbedKBInflight.Delete(chunkIDs[0]) })
	if err := chatconv.SetRecallEnabled(context.Background(), env.chatID, false, 1); err != nil {
		t.Fatal(err)
	}
	offered := 0
	chatSwap(t, &chatEmbedOffer, func(chatEmbedTask) bool { offered++; return true })
	runKnowledgeEmbedSweepCycle(context.Background())
	if offered != 0 {
		t.Fatalf("the sweep offered %d chunks of a chat with recall off", offered)
	}
}

func TestKnowledgeEmbedSweepHonoursTheServerSwitch(t *testing.T) {
	env := newChatRecallEnv(t)
	withChatProviders(t, true, true, true)
	t.Cleanup(func() { _ = knowledgebase.DeleteChat(context.Background(), env.chatID) })
	_, chunkIDs, _, err := knowledgebase.Add(context.Background(), env.chatID, "Bunker", []byte("text"), 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { chatEmbedKBInflight.Delete(chunkIDs[0]) })
	offered := 0
	chatSwap(t, &chatEmbedOffer, func(chatEmbedTask) bool { offered++; return true })
	prev := config.AppConfig.EnableChat
	config.AppConfig.EnableChat = false
	t.Cleanup(func() { config.AppConfig.EnableChat = prev })
	runKnowledgeEmbedSweepCycle(context.Background())
	if offered != 0 {
		t.Fatalf("the sweep offered %d chunks with ENABLE_CHAT off", offered)
	}
}

func TestKnowledgeEmbedSweepWalksPastIneligibleChunks(t *testing.T) {
	live := newChatRecallEnv(t)
	dead := newChatRecallEnv(t)
	withChatProviders(t, true, true, true)
	if err := chatconv.SetRecallEnabled(context.Background(), dead.chatID, false, 1); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{live.chatID, dead.chatID} {
		id := id
		t.Cleanup(func() { _ = knowledgebase.DeleteChat(context.Background(), id) })
	}
	// The dead chat's chunks come first by ID and fill the scan page; the live chat's chunk is behind them.
	chatSwap(t, &chatEmbedKBSweepScan, 2)
	for i := 0; i < 2; i++ {
		if _, ids, _, err := knowledgebase.Add(context.Background(), dead.chatID, "dead", []byte("x"), 1); err != nil {
			t.Fatal(err)
		} else {
			t.Cleanup(func() { chatEmbedKBInflight.Delete(ids[0]) })
		}
	}
	_, liveIDs, _, err := knowledgebase.Add(context.Background(), live.chatID, "live", []byte("y"), 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { chatEmbedKBInflight.Delete(liveIDs[0]) })
	chatEmbedKBCursorMu.Lock()
	chatEmbedKBCursor = 0
	chatEmbedKBCursorMu.Unlock()

	var offered []int64
	chatSwap(t, &chatEmbedOffer, func(task chatEmbedTask) bool { offered = append(offered, task.kbChunkID); return true })
	for tick := 0; tick < 6 && len(offered) == 0; tick++ {
		runKnowledgeEmbedSweepCycle(context.Background())
	}
	if len(offered) != 1 || offered[0] != liveIDs[0] {
		t.Fatalf("offered %v, want the live chat's chunk %d reached past the ineligible page", offered, liveIDs[0])
	}
}

// TestKnowledgeBlankChunkCostsNothing (review B21): a blank chunk row (one stored before blank documents and
// windows were refused) can never be embedded, so the worker drops it before the budget and the provider, and
// the sweep stops offering it.
func TestKnowledgeBlankChunkCostsNothing(t *testing.T) {
	env := newChatRecallEnv(t)
	withChatProviders(t, true, true, true)
	ctx := context.Background()
	t.Cleanup(func() { _ = knowledgebase.DeleteChat(ctx, env.chatID) })
	docID, chunkIDs, _, err := knowledgebase.Add(ctx, env.chatID, "Bunker", []byte("the bunker is the voice room"), 1)
	if err != nil || len(chunkIDs) != 1 {
		t.Fatalf("Add = %v, %v", chunkIDs, err)
	}
	blank := models.ChatKBChunk{ChatID: env.chatID, DocID: docID, Seq: 1, Text: " \n\t  "}
	if err := db.DB.Create(&blank).Error; err != nil {
		t.Fatalf("seeding the blank chunk: %v", err)
	}
	t.Cleanup(func() {
		chatEmbedKBInflight.Delete(chunkIDs[0])
		chatEmbedKBInflight.Delete(blank.ID)
	})

	// One unit of budget: the blank chunk must leave it for the real one.
	chatSwap(t, &chatEmbedChatBudget, int64(1))
	calls := 0
	chatRecallStubEmbed(t, &calls, nil, nil)
	chatEmbedProcessTask(chatEmbedTask{chatID: env.chatID, kbChunkID: blank.ID, kbText: blank.Text})
	if calls != 0 {
		t.Fatalf("a blank chunk reached the provider %d times", calls)
	}
	chatEmbedProcessTask(chatEmbedTask{chatID: env.chatID, kbChunkID: chunkIDs[0], kbText: "the bunker is the voice room"})
	got, err := knowledgebase.Candidates(ctx, env.chatID)
	if err != nil || len(got) != 1 || got[0].ID != chunkIDs[0] || calls != 1 {
		t.Fatalf("Candidates = %+v, %v after %d calls; want the real chunk embedded on the one budget unit", got, err, calls)
	}

	// The sweep offers what still waits, but never the blank row.
	_, moreIDs, _, err := knowledgebase.Add(ctx, env.chatID, "Second", []byte("more text"), 1)
	if err != nil || len(moreIDs) != 1 {
		t.Fatalf("second Add = %v, %v", moreIDs, err)
	}
	t.Cleanup(func() { chatEmbedKBInflight.Delete(moreIDs[0]) })
	chatEmbedKBCursorMu.Lock()
	chatEmbedKBCursor = 0
	chatEmbedKBCursorMu.Unlock()
	var offered []int64
	chatSwap(t, &chatEmbedOffer, func(task chatEmbedTask) bool {
		if task.chatID == env.chatID {
			offered = append(offered, task.kbChunkID)
		}
		return true
	})
	for tick := 0; tick < 6 && len(offered) == 0; tick++ {
		runKnowledgeEmbedSweepCycle(ctx)
	}
	if len(offered) != 1 || offered[0] != moreIDs[0] {
		t.Fatalf("the sweep offered %v, want only the waiting chunk %d (blank row %d left out)", offered, moreIDs[0], blank.ID)
	}
}
