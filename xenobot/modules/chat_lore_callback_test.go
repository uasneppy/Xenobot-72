//go:build testtools

package modules

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

const chatLoreItem = "Fridays are quiz night"

// chatLoreStore puts one lore item in the chat and removes it afterwards.
func chatLoreStore(t *testing.T, chatID int64) {
	t.Helper()
	ctx := context.Background()
	t.Cleanup(func() { _ = grouplore.DeleteChat(ctx, chatID) })
	if _, err := grouplore.ReplaceIf(ctx, chatID, grouplore.Lore{}, []string{chatLoreItem}, 1); err != nil {
		t.Fatalf("grouplore.ReplaceIf: %v", err)
	}
}

// chatLoreCountReads swaps the lore reader for a counting wrapper of the real one.
func chatLoreCountReads(t *testing.T) *atomic.Int64 {
	t.Helper()
	var reads atomic.Int64
	real := chatLoreRead
	chatSwap(t, &chatLoreRead, func(ctx context.Context, chatID int64) (grouplore.Lore, error) {
		reads.Add(1)
		return real(ctx, chatID)
	})
	return &reads
}

func TestChatBuildRequestLore(t *testing.T) {
	ctx := context.Background()
	build := func(env *chatEnv) chatRequest {
		t.Helper()
		job := chatJob{
			chatID: env.chatID, chatTitle: "Lab", userID: 7, messageID: 99,
			turn: chatprompt.Turn{Name: "Ann", Text: "hello bot"}, provider: chatconv.ProviderAnthropic,
			memoryNotes: []string{"Ann likes tea"},
		}
		job.lore = chatLoreFor(ctx, env.chatID)
		return chatBuildRequest(ctx, job, "xeno_bot", nil, nil, chatDownloadedMedia{})
	}
	newEnv := func(t *testing.T) *chatEnv {
		t.Helper()
		env := newChatEnv(t)
		settingsPresenceCleanup(t, env.chatID)
		chatLogTurnOn(t, env)
		return env
	}

	t.Run("off is byte-identical", func(t *testing.T) {
		env := newEnv(t)
		base := build(env)
		chatLoreStore(t, env.chatID)
		reads := chatLoreCountReads(t)
		got := build(env)
		if got.User != base.User || got.Static != base.Static || got.Dynamic != base.Dynamic {
			t.Errorf("lore stored but off changed the request:\n%s", got.User)
		}
		if reads.Load() != 0 {
			t.Errorf("lore reads with the switch off = %d, want 0", reads.Load())
		}
	})

	t.Run("on", func(t *testing.T) {
		env := newEnv(t)
		base := build(env)
		chatLoreStore(t, env.chatID)
		if err := presence.SetLoreEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		got := build(env)
		if !strings.HasPrefix(got.User, chatprompt.LoreSection([]string{chatLoreItem})) {
			t.Errorf("the user text must start with the lore section:\n%s", got.User)
		}
		if !strings.Contains(got.User, "- "+chatLoreItem) {
			t.Errorf("the user text is missing the lore item:\n%s", got.User)
		}
		notes := strings.Index(got.User, "Ann likes tea")
		lore := strings.Index(got.User, chatLoreItem)
		if notes < 0 || lore < 0 || lore > notes {
			t.Errorf("lore at %d must come before the member notes at %d:\n%s", lore, notes, got.User)
		}
		if strings.Contains(got.Static, chatLoreItem) || strings.Contains(got.Dynamic, chatLoreItem) {
			t.Error("lore reached the static or the dynamic text, which are the cached system parts")
		}
		if got.Static != base.Static || got.Dynamic != base.Dynamic {
			t.Error("lore must change the user text only")
		}
	})

	t.Run("empty", func(t *testing.T) {
		env := newEnv(t)
		base := build(env)
		if err := presence.SetLoreEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		if got := build(env); got.User != base.User {
			t.Errorf("lore on with no row changed the request:\n%s", got.User)
		}
	})

	t.Run("a real reply carries it", func(t *testing.T) {
		env := newEnv(t)
		chatLoreStore(t, env.chatID)
		if err := presence.SetLoreEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		env.deliver(env.mention(env.member("Alice"), "what is on tonight?"))
		calls := env.provider.calls()
		if len(calls) != 1 || !strings.HasPrefix(calls[0].User, chatprompt.LoreSection([]string{chatLoreItem})) {
			t.Fatalf("the provider's request must start with the lore section, calls = %d", len(calls))
		}
	})

	t.Run("read fails", func(t *testing.T) {
		env := newEnv(t)
		chatLoreStore(t, env.chatID)
		if err := presence.SetLoreEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		chatSwap(t, &chatLoreRead, func(context.Context, int64) (grouplore.Lore, error) {
			return grouplore.Lore{}, errors.New("boom")
		})
		if got := chatLoreFor(ctx, env.chatID); got != nil {
			t.Errorf("chatLoreFor after a failed read = %q, want nil", got)
		}
		alice := env.member("Alice")
		env.deliver(env.mention(alice, "what is tempe?"))
		if sends := env.sends(); len(sends) != 1 || sends[0] != chatFakeDefaultReply {
			t.Fatalf("sends = %q, want the provider's reply once", sends)
		}
		if user := env.provider.calls()[0].User; strings.Contains(user, chatLoreItem) {
			t.Errorf("a failed read still put lore in the request:\n%s", user)
		}
	})

	t.Run("staff group", func(t *testing.T) {
		env := newEnv(t)
		chatLoreStore(t, env.chatID)
		if err := presence.SetLoreEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{} })
		reads := chatLoreCountReads(t)
		if got := chatLoreFor(ctx, env.chatID); got != nil || reads.Load() != 0 {
			t.Errorf("a Staff Group got lore %q with %d reads, want none", got, reads.Load())
		}
	})

	t.Run("log off", func(t *testing.T) {
		env := newEnv(t)
		chatLoreStore(t, env.chatID)
		if err := presence.SetLoreEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		if err := chatconv.SetLogEnabled(ctx, env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		reads := chatLoreCountReads(t)
		if got := chatLoreFor(ctx, env.chatID); got != nil || reads.Load() != 0 {
			t.Errorf("a chat with the log off got lore %q with %d reads, want none", got, reads.Load())
		}
	})
}

func TestChimeRequestLore(t *testing.T) {
	ctx := context.Background()
	newEnv := func(t *testing.T) *chimeEnv {
		t.Helper()
		env := newChimeEnv(t, presence.ChimeModeSometimes)
		settingsPresenceCleanup(t, env.chatID)
		return env
	}
	build := func(env *chimeEnv) chatRequest {
		t.Helper()
		msg := env.message(env.member("Alice"), chimeEligibleText)
		job := env.job(msg, chatprompt.ChimeMessage, presence.ChimeModeSometimes)
		return chatChimeRequest(ctx, job, nil, nil)
	}

	t.Run("off is byte-identical", func(t *testing.T) {
		env := newEnv(t)
		base := build(env)
		chatLoreStore(t, env.chatID)
		got := build(env)
		if got.User != base.User || got.Static != base.Static || got.Dynamic != base.Dynamic {
			t.Errorf("lore stored but off changed the chime request:\n%s", got.User)
		}
	})

	t.Run("on", func(t *testing.T) {
		env := newEnv(t)
		base := build(env)
		chatLoreStore(t, env.chatID)
		if err := presence.SetLoreEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		got := build(env)
		if !strings.HasPrefix(got.User, chatprompt.LoreSection([]string{chatLoreItem})) {
			t.Errorf("the chime user text must start with the lore section:\n%s", got.User)
		}
		if strings.Contains(got.Static, chatLoreItem) || strings.Contains(got.Dynamic, chatLoreItem) {
			t.Error("lore reached the chime request's static or dynamic text")
		}
		if got.Static != base.Static || got.Dynamic != base.Dynamic {
			t.Error("lore must change the chime user text only")
		}
		if !strings.HasSuffix(got.User, base.User) {
			t.Errorf("the chime user text must be the lore section followed by the unchanged text:\n%s", got.User)
		}
	})

	t.Run("empty", func(t *testing.T) {
		env := newEnv(t)
		base := build(env)
		if err := presence.SetLoreEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		if got := build(env); got.User != base.User {
			t.Errorf("lore on with no row changed the chime request:\n%s", got.User)
		}
	})
}
