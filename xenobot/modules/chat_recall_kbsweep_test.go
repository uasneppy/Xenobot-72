//go:build testtools

package modules

import (
	"context"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
)

func TestKnowledgeEmbedSweepOffersShedChunksAgain(t *testing.T) {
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
