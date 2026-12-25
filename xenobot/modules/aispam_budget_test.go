//go:build testtools

package modules

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// P10-2: neither messages nor edits may buy an unlimited number of paid checks.
func TestAISpamHourlyBudget(t *testing.T) {
	member, other := gotgbot.User{Id: 4242, FirstName: "Member"}, gotgbot.User{Id: 4243, FirstName: "Other"}

	t.Run("one member", func(t *testing.T) {
		e := newOnceAI(t, 0.01)
		chatSwap(t, &aispamUserHourlyBudget, 3)
		for id := range int64(6) {
			e.send(t, member, id+1, fmt.Sprintf("words number %d", id), false, nil)
		}
		e.wantRequests(t, 3)
		// Chatter does not close the way for the message that matters.
		e.send(t, member, 50, "come to https://scam.example now", false, func(m *gotgbot.Message) {
			m.Entities = []gotgbot.MessageEntity{{Type: "url", Offset: 8, Length: 20}}
		})
		e.wantRequests(t, 4)
		e.send(t, other, 60, "hello from somebody else", false, nil)
		e.wantRequests(t, 5)
	})

	t.Run("one group", func(t *testing.T) {
		e := newOnceAI(t, 0.01)
		withKnownGroups(t)
		chatSwap(t, &aispamChatHourlyBudget, 2)
		for id := range int64(5) {
			e.send(t, gotgbot.User{Id: 5000 + id, FirstName: "M"}, id+1, "hello there", false, nil)
		}
		e.wantRequests(t, 2)
	})

	t.Run("edits of one message", func(t *testing.T) {
		e := newOnceAI(t, 0.01)
		e.send(t, member, 1, "hello", false, nil)
		for i := range 40 {
			e.send(t, member, 1, fmt.Sprintf("hello %d", i), true, nil)
		}
		e.wantRequests(t, 1+aispamEditChecks)
		e.send(t, member, 1, "now https://scam.example", true, func(m *gotgbot.Message) {
			m.Entities = []gotgbot.MessageEntity{{Type: "url", Offset: 4, Length: 20}}
		})
		e.wantRequests(t, 2+aispamEditChecks)
	})

	t.Run("without Redis the filter goes on", func(t *testing.T) {
		if !aispamMayCheck(t.Context(), aispamTask{chatID: -1, userID: 1}) {
			t.Error("a check was refused because nothing could be counted")
		}
	})
}

// P10-2: one group's flood leaves places in the queue for the others.
func TestAISpamQueueShare(t *testing.T) {
	e := newOnceAI(t, 0.01)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	e.block.Store(&release)
	t.Cleanup(func() { unblock(); waitAISpamChecks() })

	task := func(chatID, id int64) aispamTask {
		return aispamTask{bot: e.bot, chat: gotgbot.Chat{Id: chatID}, chatID: chatID, messageID: id, userID: id, text: "hello there"}
	}
	flood, taken := e.chat.Id, 0
	for id := int64(1); id <= 2*aispamQueueCapacity; id++ {
		if aispamEnqueue(task(flood, id)) {
			taken++
		}
	}
	if most := aispamQueueCapacity/2 + 2*aispamWorkerCount; taken > most {
		t.Errorf("one group queued %d checks, want at most %d", taken, most)
	}
	for id := int64(1); id <= aispamQueueShare; id++ {
		if !aispamEnqueue(task(flood-1, id)) {
			t.Fatalf("check %d of another group was shed", id)
		}
	}
	unblock()
	waitAISpamChecks()
	deadline := time.Now().Add(5 * time.Second)
	for {
		aispamWaiting.mu.Lock()
		left := len(aispamWaiting.m)
		aispamWaiting.mu.Unlock()
		if left == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d groups still count as waiting", left)
		}
		time.Sleep(time.Millisecond)
	}
}

// P10-4: the operator's log gets a few copies a minute, and hears how many it did not get.
func TestAISpamMirrorIsCapped(t *testing.T) {
	const dump = int64(-100777)
	e := newOnceAI(t, 0.95)
	withAISpamTestConfig(t, "typesafe-test-key", true, dump)
	now := time.Unix(1_900_000_000, 0)
	raidSetClock(t, func() time.Time { return now })
	copies := func() (texts []string) {
		for _, call := range e.client.callsFor("sendMessage") {
			if fmt.Sprint(call.Params["chat_id"]) == fmt.Sprint(dump) {
				texts = append(texts, fmt.Sprint(call.Params["text"]))
			}
		}
		return texts
	}
	mirror := func(chatID int64, n int) {
		for range n {
			aispamMirrorDeletion(aispamTask{bot: e.bot, chatID: chatID, title: "T", text: "spam"}, &aispamVerdict{Category: "scam"})
		}
	}
	mirror(-1, 100)
	if got := len(copies()); got > aispamMirrorChatMax {
		t.Fatalf("%d copies of one group, want at most %d", got, aispamMirrorChatMax)
	}
	mirror(-2, 1)
	if got := copies(); !strings.Contains(got[len(got)-1], "95 more deletions") {
		t.Errorf("another group's copy does not tell what was left out: %q", got[len(got)-1])
	}
	for chat := int64(-3); chat > -30; chat-- {
		mirror(chat, 1)
	}
	if got := len(copies()); got > aispamMirrorMax {
		t.Errorf("%d copies in a minute, want at most %d", got, aispamMirrorMax)
	}
	before := len(copies())
	now = now.Add(time.Minute)
	mirror(-1, 1)
	if got := len(copies()); got != before+1 {
		t.Errorf("the next minute gave %d copies, want 1", got-before)
	}
}
