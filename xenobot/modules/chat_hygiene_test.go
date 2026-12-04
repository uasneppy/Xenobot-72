//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
)

func attachHygieneLogHook(t *testing.T) (*[]string, *chatMemoryLogHook) {
	t.Helper()
	var lines []string
	hook := &chatMemoryLogHook{lines: &lines}
	logrus.AddHook(hook)
	prev := logrus.GetLevel()
	logrus.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() {
		logrus.SetLevel(prev)
		hook.off.Store(true)
	})
	return &lines, hook
}

func assertNoLogSubstrings(t *testing.T, lines []string, forbidden ...string) {
	t.Helper()
	for _, line := range lines {
		for _, sub := range forbidden {
			if strings.Contains(line, sub) {
				t.Errorf("log leaked %q: %s", sub, line)
			}
		}
	}
}

func TestChatMemoryHygieneWriteAndRead(t *testing.T) {
	t.Run("accept filter drops plain and obfuscated violations while preserving clean siblings", func(t *testing.T) {
		in := []string{
			"Has two cats",
			"Says хуйня all day",
			"Uses p1zda slang",
			"Spaced f u c k note",
			"Homoglyph хyй token",
			"Lives in Scunthorpe",
			"Works as a therapist",
		}
		got := chatMemoryAcceptNotes(in)
		want := "Has two cats|Lives in Scunthorpe|Works as a therapist"
		if strings.Join(got, "|") != want {
			t.Errorf("chatMemoryAcceptNotes = %q, want %q", got, want)
		}
	})

	t.Run("read filter, writer CAS scrub, followup refusal, zero breaker impact, and zero-PII logs", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		alice := env.member("Alice")
		dirtyNote := "Legacy dirty p1zda note"
		cleanNote := "Has two cats"
		dirtyFollowup := "exam with хуйня"
		chatMemorySeed(t, env.chatID, alice.Id, cleanNote, dirtyNote)

		// Read-time filter hides legacy dirty note while keeping clean sibling.
		if got := chatMemoryNotesFor(context.Background(), env.chatID, alice.Id); strings.Join(got, "|") != cleanNote {
			t.Fatalf("chatMemoryNotesFor = %q, want %q", got, cleanNote)
		}

		lines, hook := attachHygieneLogHook(t)
		failedBefore := chatMemoryFailedCount.Load()
		refusedBefore := chatFollowupRefusedCount.Load()

		env.provider.script(
			chatAnswerText("Good morning."),
			chatAnswerText(`{"notes":["Has two cats","Enjoys hiking"],"followups":[{"what":"`+dirtyFollowup+`","date":"2026-12-04"},{"what":"has a job interview","date":"2026-12-04"}]}`),
		)
		env.deliver(env.mention(alice, chatMemoryTalk))
		hook.off.Store(true)

		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want reply and writer", len(calls))
		}
		replyReq, writerReq := calls[0], calls[1]
		if !strings.Contains(replyReq.User, cleanNote) || strings.Contains(replyReq.User, "p1zda") {
			t.Errorf("reply prompt leaked dirty note or missed clean note:\n%s", replyReq.User)
		}
		if !strings.Contains(writerReq.User, cleanNote) || strings.Contains(writerReq.User, "p1zda") {
			t.Errorf("writer prompt leaked dirty note or missed clean note:\n%s", writerReq.User)
		}
		// CAS ReplaceIf matched raw DB row and replaced it with clean notes.
		if got := chatMemoryNotes(t, env.chatID, alice.Id); strings.Join(got, "|") != "Has two cats|Enjoys hiking" {
			t.Errorf("stored notes after CAS scrub = %q", got)
		}
		// Follow-up extraction dropped dirty item while storing clean sibling.
		rows := chatFollowupRows(t, env.chatID)
		if len(rows) != 1 || rows[0].What != "has a job interview" {
			t.Errorf("stored follow-ups = %+v, want only clean interview", rows)
		}
		if chatFollowupRefusedCount.Load() <= refusedBefore {
			t.Error("expected chatFollowupRefusedCount to increment for dirty follow-up")
		}
		if chatMemoryFailedCount.Load() != failedBefore {
			t.Errorf("chatMemoryFailedCount changed: %d -> %d", failedBefore, chatMemoryFailedCount.Load())
		}
		if chatLoreFailures(chatconv.ProviderAnthropic, env.chatID) != 0 || chatBreaker(chatconv.ProviderAnthropic).isPaused(env.chatID, raidNow()) {
			t.Error("hygiene drop polluted provider breaker")
		}
		assertNoLogSubstrings(t, *lines, "p1zda", "хуйня", dirtyNote, dirtyFollowup, cleanNote)
	})

	t.Run("writer CAS deletes dirty-only legacy row when output is empty", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member("Alice")
		chatMemorySeed(t, env.chatID, alice.Id, "Only dirty p1zda note")
		env.provider.script(
			chatAnswerText("Noted."),
			chatAnswerText(`{"notes":[]}`),
		)
		env.deliver(env.mention(alice, chatMemoryTalk))
		if got := chatMemoryNotes(t, env.chatID, alice.Id); len(got) != 0 {
			t.Errorf("dirty-only row survived writer CAS scrub: %q", got)
		}
	})
}

func TestChatLoreHygieneWriteAndRead(t *testing.T) {
	t.Run("accept filter drops plain and obfuscated violations while preserving clean siblings", func(t *testing.T) {
		in := []string{
			"Fridays are quiz night",
			"Everyone says хуйня",
			"Club motto has p1zda",
			"Therapist jokes are banned",
		}
		got := chatLoreAcceptItems(in, nil)
		want := "Fridays are quiz night|Therapist jokes are banned"
		if strings.Join(got, "|") != want {
			t.Errorf("chatLoreAcceptItems = %q, want %q", got, want)
		}
	})

	t.Run("read filter, writer CAS scrub, zero breaker impact, and zero-PII logs", func(t *testing.T) {
		ctx := context.Background()
		env := newChatLoreEnv(t)
		chatLoreThreeLines(t, env)
		dirtyLore := "Legacy lore with p1zda"
		cleanLore := "Fridays are quiz night"
		if _, err := grouplore.ReplaceIf(ctx, env.chatID, grouplore.Lore{}, []string{cleanLore, dirtyLore}, 5); err != nil {
			t.Fatal(err)
		}

		// Read-time filter omits dirty item.
		if got := chatLoreFor(ctx, env.chatID); strings.Join(got, "|") != cleanLore {
			t.Fatalf("chatLoreFor = %q, want %q", got, cleanLore)
		}

		lines, hook := attachHygieneLogHook(t)
		failedBefore := chatLoreFailedCount.Load()

		env.provider.script(chatAnswerText(`{"lore":["Fridays are quiz night","Coffee machine is haunted"]}`))
		chatLoreProcess(chatLoreTask{chatID: env.chatID, provider: chatconv.ProviderAnthropic})
		hook.off.Store(true)

		calls := env.provider.calls()
		if len(calls) != 1 {
			t.Fatalf("provider calls = %d, want 1", len(calls))
		}
		if !strings.Contains(calls[0].User, cleanLore) || strings.Contains(calls[0].User, "p1zda") {
			t.Errorf("LoreUser leaked dirty lore or missed clean lore:\n%s", calls[0].User)
		}
		stored := chatLoreStored(t, env.chatID)
		if strings.Join(stored.Items, "|") != "Fridays are quiz night|Coffee machine is haunted" {
			t.Errorf("stored lore after CAS = %q", stored.Items)
		}
		if chatLoreFailedCount.Load() != failedBefore {
			t.Errorf("chatLoreFailedCount changed: %d -> %d", failedBefore, chatLoreFailedCount.Load())
		}
		if chatLoreFailures(chatconv.ProviderAnthropic, env.chatID) != 0 || chatBreaker(chatconv.ProviderAnthropic).isPaused(env.chatID, raidNow()) {
			t.Error("lore hygiene polluted breaker")
		}
		assertNoLogSubstrings(t, *lines, "p1zda", dirtyLore, cleanLore)
	})
}

func TestFollowupWorkerHygieneDrops(t *testing.T) {
	for _, tc := range []struct {
		name string
		what string
	}{
		{name: "direct profanity", what: "check хуйня status"},
		{name: "obfuscated p1zda", what: "visit p1zda club"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newFollowupEnv(t)
			alice := env.member("Alice")
			result, err := followup.Add(context.Background(), followup.Entry{
				ChatID: env.chatID, UserID: alice.Id, MessageID: 888, ThreadID: followupTestThread,
				What: tc.what, EventOn: "2026-11-30", DueAt: env.clock().Add(-time.Hour),
			})
			if err != nil || result != followup.Added {
				t.Fatalf("followup.Add = %v, %v", result, err)
			}
			env.fake.setStatus(alice.Id, "member")

			lines, hook := attachHygieneLogHook(t)
			droppedBefore := followupDroppedCount.Load()

			if claimed := env.cycle(); claimed != 1 {
				t.Fatalf("claimed = %d, want 1", claimed)
			}
			hook.off.Store(true)

			env.wantGone("dirty legacy follow-up row")
			env.wantNoSend("dirty legacy follow-up")
			if got := len(env.client.callsFor("getChatMember")); got != 0 {
				t.Errorf("getChatMember calls = %d, want 0", got)
			}
			if got := len(env.provider.calls()); got != 0 {
				t.Errorf("provider calls = %d, want 0", got)
			}
			if env.gapKeyExists() {
				t.Error("gap key was taken for dropped follow-up")
			}
			if followupDroppedCount.Load() != droppedBefore+1 {
				t.Errorf("followupDroppedCount = %d, want %d", followupDroppedCount.Load(), droppedBefore+1)
			}
			assertNoLogSubstrings(t, *lines, tc.what, "хуйня", "p1zda")
		})
	}
}
