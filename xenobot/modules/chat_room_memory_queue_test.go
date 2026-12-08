//go:build testtools

package modules

import (
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
)

// TestRoomMemoryCannotFillTheWriterQueue (Phase 46 review WR-03): the cooldowns bound one group, so many groups
// on a replica could fill the single-worker writer queue with ambient captures and shed the addressed updates and
// chime-in offers. At most chatMemoryRoomQueueMax ambient captures wait at once; the rest are refused and give
// their cooldowns back, an addressed job still queues, and the count is given back as the worker dequeues.
func TestRoomMemoryCannotFillTheWriterQueue(t *testing.T) {
	env := newRoomMemoryEnv(t)
	started, release := make(chan chatMemoryTask, 64), make(chan struct{})
	chatSwap(t, &chatMemoryProcess, func(task chatMemoryTask) {
		started <- task
		<-release
	})
	released := false
	releaseAll := func() {
		if !released {
			released = true
			close(release)
		}
	}
	t.Cleanup(releaseAll)
	ambient := func() chatMemoryTask {
		return chatMemoryTask{chatID: uniqueModuleChatID(), userID: uniqueLinkOwnerID(), provider: chatconv.ProviderAnthropic}
	}

	// One capture is taken by the worker and blocks it: the queue behind it is empty.
	if !chatMemoryOfferRoom(env.rc, ambient()) {
		t.Fatal("the first ambient capture was refused")
	}
	<-started
	if got := chatMemoryRoomQueued.Load(); got != 0 {
		t.Fatalf("ambient captures counted as waiting = %d after the worker took one", got)
	}

	accepted := 0
	var refused []chatMemoryTask
	for range int(chatMemoryRoomQueueMax) + 3 {
		task := ambient()
		if chatMemoryOfferRoom(env.rc, task) {
			accepted++
		} else {
			refused = append(refused, task)
		}
	}
	if int64(accepted) != chatMemoryRoomQueueMax || len(refused) != 3 {
		t.Fatalf("accepted %d and refused %d ambient captures, want %d and 3", accepted, len(refused), chatMemoryRoomQueueMax)
	}
	for _, task := range refused {
		if env.mr.Exists(chatMemoryRoomChatCooldownKey(task.chatID)) || env.mr.Exists(chatMemoryRoomUserCooldownKey(task.chatID, task.userID)) {
			t.Error("a refused ambient capture kept its cooldowns")
		}
	}
	if int64(len(chatMemoryQueue)) > chatMemoryRoomQueueMax || len(chatMemoryQueue) >= cap(chatMemoryQueue) {
		t.Fatalf("the writer queue holds %d of %d", len(chatMemoryQueue), cap(chatMemoryQueue))
	}

	// The addressed writer and the chime-in's job still queue behind the ambient ones.
	if !chatMemoryEnqueue(chatMemoryTask{chatID: env.chatID, userID: uniqueLinkOwnerID(), provider: chatconv.ProviderAnthropic}) {
		t.Fatal("an addressed writer job was shed while only ambient captures waited")
	}

	// The count is given back as the worker dequeues, so ambient captures can queue again.
	releaseAll()
	chatJobs.wait()
	if got := chatMemoryRoomQueued.Load(); got != 0 {
		t.Errorf("ambient captures counted as waiting = %d after the queue drained", got)
	}
}
