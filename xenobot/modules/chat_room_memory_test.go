//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// roomTalk is an ambient message of a member: at least chatMemoryRoomMinRunes, no address to the bot.
const roomTalk = "I have been keeping bees on my balcony for six years now"

// newRoomMemoryEnv is the memories environment with the owner's Conversations, Message log and Memories
// switches on and the admins' room-memory switch on, no Staff Group and no lockdown, the ambient cooldowns
// and budgets restored afterwards. Every row it writes is deleted at the end.
func newRoomMemoryEnv(t *testing.T) *chatEnv {
	t.Helper()
	env := newChatMemoryEnv(t)
	chatLogTurnOn(t, env)
	presenceCleanup(t, env.chatID)
	t.Cleanup(func() { _ = followup.DeleteChat(context.Background(), env.chatID) })
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })
	chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, nil })
	chatSwap(t, &chatMemoryRoomChatCooldown, chatMemoryRoomChatCooldown)
	chatSwap(t, &chatMemoryRoomUserCooldown, chatMemoryRoomUserCooldown)
	chatSwap(t, &chatMemoryRoomUserHourlyBudget, chatMemoryRoomUserHourlyBudget)
	chatSwap(t, &chatMemoryRoomChatHourlyBudget, chatMemoryRoomChatHourlyBudget)
	chatSwap(t, &chatMemoryRoomGlobalHourlyBudget, chatMemoryRoomGlobalHourlyBudget)
	if err := presence.SetRoomMemoryEnabled(context.Background(), env.chatID, true, 1); err != nil {
		t.Fatalf("SetRoomMemoryEnabled: %v", err)
	}
	return env
}

func roomNotes(t *testing.T, env *chatEnv, user *gotgbot.User) string {
	t.Helper()
	return strings.Join(chatMemoryNotes(t, env.chatID, user.Id), "|")
}

// TestRoomMemoryGates (MEM-03, T-46-11): an ambient message reaches the writer only when every gate is open;
// each closed gate makes no provider call and stores nothing, and the open case stores the notes with a request
// that names no reply, no name and no ID.
func TestRoomMemoryGates(t *testing.T) {
	type tc struct {
		name  string
		setup func(t *testing.T, env *chatEnv, user *gotgbot.User)
		build func(env *chatEnv, user *gotgbot.User) *gotgbot.Message
	}
	plain := func(env *chatEnv, user *gotgbot.User) *gotgbot.Message { return env.message(user, roomTalk) }
	cases := []tc{
		{"room switch off", func(t *testing.T, env *chatEnv, _ *gotgbot.User) {
			if err := presence.SetRoomMemoryEnabled(context.Background(), env.chatID, false, 1); err != nil {
				t.Fatal(err)
			}
		}, plain},
		{"memories off", func(t *testing.T, env *chatEnv, _ *gotgbot.User) {
			if err := chatconv.SetMemoriesEnabled(context.Background(), env.chatID, false, 1); err != nil {
				t.Fatal(err)
			}
		}, plain},
		{"message log off", func(t *testing.T, env *chatEnv, _ *gotgbot.User) {
			if err := chatconv.SetLogEnabled(context.Background(), env.chatID, false, 1); err != nil {
				t.Fatal(err)
			}
		}, plain},
		{"conversations off", func(t *testing.T, env *chatEnv, _ *gotgbot.User) {
			if err := chatconv.SetEnabled(context.Background(), env.chatID, false, 1); err != nil {
				t.Fatal(err)
			}
		}, plain},
		{"staff group", func(t *testing.T, env *chatEnv, _ *gotgbot.User) {
			chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: env.chatID} })
		}, plain},
		{"lockdown", func(t *testing.T, _ *chatEnv, _ *gotgbot.User) {
			chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return &models.ChatLockdown{}, nil })
		}, plain},
		{"paused breaker", func(t *testing.T, _ *chatEnv, _ *gotgbot.User) {
			chatBreaker(chatconv.ProviderAnthropic).pauseProvider(raidNow(), time.Hour)
		}, plain},
		{"audience", func(t *testing.T, env *chatEnv, user *gotgbot.User) {
			env.fake.setStatus(user.Id, "member")
			if err := chatconv.SetAudience(context.Background(), env.chatID, chatconv.AudienceAdminsOnly, 1); err != nil {
				t.Fatal(err)
			}
		}, plain},
		{"too short", nil, func(env *chatEnv, user *gotgbot.User) *gotgbot.Message {
			return env.message(user, "I keep bees on my balcony")
		}},
		{"forward", nil, func(env *chatEnv, user *gotgbot.User) *gotgbot.Message {
			msg := env.message(user, roomTalk)
			msg.ForwardOrigin = gotgbot.MessageOriginUser{Date: 1, SenderUser: *user}
			return msg
		}},
		{"command", nil, func(env *chatEnv, user *gotgbot.User) *gotgbot.Message {
			return env.message(user, "/whatever "+roomTalk)
		}},
		{"bot sender", nil, func(env *chatEnv, user *gotgbot.User) *gotgbot.Message {
			user.IsBot = true
			return env.message(user, roomTalk)
		}},
		{"sent as the group", nil, func(env *chatEnv, user *gotgbot.User) *gotgbot.Message {
			msg := env.message(user, roomTalk)
			msg.SenderChat = &gotgbot.Chat{Id: env.chatID, Type: "supergroup"}
			return msg
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newRoomMemoryEnv(t)
			alice := env.member("Alice")
			if c.setup != nil {
				c.setup(t, env, alice)
			}
			env.provider.script(chatAnswerText(`{"notes":["Keeps bees"]}`))
			env.deliver(c.build(env, alice))
			if got := len(env.provider.calls()); got != 0 {
				t.Fatalf("provider calls = %d, want none behind a closed gate", got)
			}
			if got := roomNotes(t, env, alice); got != "" {
				t.Errorf("notes = %q behind a closed gate", got)
			}
			if env.mr.Exists(chatMemoryRoomUserCooldownKey(env.chatID, alice.Id)) {
				t.Error("a closed gate spent the member's ambient cooldown")
			}
		})
	}

	t.Run("every gate open", func(t *testing.T) {
		env := newRoomMemoryEnv(t)
		alice := env.member("Alice")
		env.provider.script(chatAnswerText(`{"notes":["Keeps bees on a balcony"]}`))
		env.deliver(env.message(alice, roomTalk))
		calls := env.provider.calls()
		if len(calls) != 1 {
			t.Fatalf("provider calls = %d, want the one writer call", len(calls))
		}
		writer := calls[0]
		if writer.Static != chatprompt.MemoryStatic() || writer.MaxTokens != chatprompt.MemoryMaxTokens {
			t.Errorf("the writer's request is not the code-owned one: max_tokens=%d", writer.MaxTokens)
		}
		for _, want := range []string{roomTalk, "Ambient room message (the bot did not reply).", "(none)"} {
			if !strings.Contains(writer.User, want) {
				t.Errorf("the writer's user text lacks %q:\n%s", want, writer.User)
			}
		}
		for _, forbidden := range []string{"Alice", "The bot's reply", "Facility 7", fmt.Sprint(alice.Id), fmt.Sprint(env.chatID)} {
			if strings.Contains(writer.User+writer.Dynamic+writer.Static, forbidden) {
				t.Errorf("the writer's request names %q", forbidden)
			}
		}
		if got := roomNotes(t, env, alice); got != "Keeps bees on a balcony" {
			t.Fatalf("notes = %q", got)
		}
		if sends := env.sends(); len(sends) != 0 {
			t.Errorf("an ambient capture posted %q", sends)
		}
		for _, key := range []string{chatMemoryRoomChatCooldownKey(env.chatID), chatMemoryRoomUserCooldownKey(env.chatID, alice.Id)} {
			if !env.mr.Exists(key) {
				t.Errorf("cooldown %s not held after a capture", key)
			}
		}
		if env.mr.Exists(chatMemoryCooldownKey(env.chatID, alice.Id)) {
			t.Error("an ambient capture took the addressed writer's cooldown")
		}
	})
}

// TestRoomMemoryCooldownsAndBudgets (MEM-03, T-46-13): one capture per group per 3 minutes and per member per
// 30, claimed before the queue; its hourly budget family is its own, so a spent ambient budget never touches the
// addressed writer.
func TestRoomMemoryCooldownsAndBudgets(t *testing.T) {
	t.Run("cooldowns", func(t *testing.T) {
		env := newRoomMemoryEnv(t)
		chatSwap(t, &chatMemoryRoomUserHourlyBudget, 100)
		chatSwap(t, &chatMemoryRoomChatHourlyBudget, 100)
		alice, bob := env.member("Alice"), env.member("Bob")
		answer := chatAnswerText(`{"notes":["Keeps bees"]}`)
		env.provider.script(answer, answer, answer, answer)

		env.deliver(env.message(alice, roomTalk))
		env.deliver(env.message(bob, roomTalk))
		if got := len(env.provider.calls()); got != 1 {
			t.Fatalf("provider calls = %d, want 1: the group's cooldown runs", got)
		}
		if roomNotes(t, env, bob) != "" {
			t.Error("a second member was captured inside the group's cooldown")
		}
		env.mr.FastForward(chatMemoryRoomChatCooldown + time.Second)
		env.deliver(env.message(alice, roomTalk+" and more"))
		if got := len(env.provider.calls()); got != 1 {
			t.Fatalf("provider calls = %d, want 1: the member's own cooldown runs", got)
		}
		env.deliver(env.message(bob, roomTalk))
		if got := len(env.provider.calls()); got != 2 {
			t.Fatalf("provider calls = %d, want 2: another member after the group's cooldown", got)
		}
		env.mr.FastForward(chatMemoryRoomUserCooldown + time.Second)
		env.deliver(env.message(alice, roomTalk+" and more"))
		if got := len(env.provider.calls()); got != 3 {
			t.Fatalf("provider calls = %d, want 3: the member after their own cooldown", got)
		}
	})

	t.Run("budget family is its own", func(t *testing.T) {
		env := newRoomMemoryEnv(t)
		alice := env.member("Alice")
		env.provider.script(chatAnswerText(`{"notes":["Keeps bees"]}`))
		env.deliver(env.message(alice, roomTalk))
		stamp := raidAIHourStamp(raidNow())
		room := fmt.Sprintf("%smem:rm:b:u:%d:%d:%s", chatKeyPrefix, env.chatID, alice.Id, stamp)
		addressed := fmt.Sprintf("%smem:b:u:%d:%d:%s", chatKeyPrefix, env.chatID, alice.Id, stamp)
		if !env.mr.Exists(room) {
			t.Errorf("the ambient capture spent no unit of its own family (%s)", room)
		}
		if env.mr.Exists(addressed) {
			t.Error("the ambient capture spent a unit of the addressed writer's family")
		}
	})

	t.Run("spent ambient budget stops only the ambient writer", func(t *testing.T) {
		env := newRoomMemoryEnv(t)
		chatSwap(t, &chatMemoryRoomUserHourlyBudget, 0)
		alice, bob := env.member("Alice"), env.member("Bob")
		capped := chatMemoryCappedCount.Load()
		env.deliver(env.message(alice, roomTalk))
		if got := len(env.provider.calls()); got != 0 {
			t.Fatalf("provider calls = %d, want none with the ambient budget spent", got)
		}
		if chatMemoryCappedCount.Load() != capped+1 {
			t.Error("the capped counter did not move")
		}
		// An addressed message of another member still reaches the addressed writer.
		env.provider.script(chatAnswerText("Noted."), chatAnswerText(`{"notes":["Plays chess every evening"]}`))
		env.deliver(env.mention(bob, "I play chess every evening with my brother"))
		if got := roomNotes(t, env, bob); got != "Plays chess every evening" {
			t.Errorf("the addressed writer was starved: notes = %q", got)
		}
	})

	t.Run("a shed capture gives its cooldowns back", func(t *testing.T) {
		env := newRoomMemoryEnv(t)
		alice := env.member("Alice")
		restoreChatPool(t)
		chatDraining.Store(true)
		before := chatMemoryShedCount.Load()
		env.deliver(env.message(alice, roomTalk))
		if chatMemoryShedCount.Load() != before {
			t.Error("a draining process counted a shed job for a message it never queued")
		}
		for _, key := range []string{chatMemoryRoomChatCooldownKey(env.chatID), chatMemoryRoomUserCooldownKey(env.chatID, alice.Id)} {
			if env.mr.Exists(key) {
				t.Errorf("cooldown %s held for a capture that was never queued", key)
			}
		}
		if chatMemoryOfferRoom(env.rc, chatMemoryTask{chatID: env.chatID, userID: alice.Id, provider: chatconv.ProviderAnthropic}) {
			t.Error("a draining process queued an ambient capture")
		}
		for _, key := range []string{chatMemoryRoomChatCooldownKey(env.chatID), chatMemoryRoomUserCooldownKey(env.chatID, alice.Id)} {
			if env.mr.Exists(key) {
				t.Errorf("cooldown %s held after a shed offer", key)
			}
		}
	})
}

// TestRoomMemoryCaptureAndFollowups (MEM-03): with the admins' Follow-ups switch on too, an ambient message may
// store a dated plan of the member's own, under the same rules as an addressed one.
func TestRoomMemoryCaptureAndFollowups(t *testing.T) {
	env := newRoomMemoryEnv(t)
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	mreqSwap(t, &chatTimezoneLookup, func(context.Context, int64) (string, error) { return "Europe/Kyiv", nil })
	chatSwap(t, &chatMemoryNow, func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, loc) })
	if err := presence.SetFollowupsEnabled(context.Background(), env.chatID, true, 1); err != nil {
		t.Fatal(err)
	}
	alice := env.member("Alice")
	env.provider.script(chatAnswerText(`{"notes":["Studies law"],"followups":[{"what":"has a law exam","date":"2026-12-04"}]}`))
	msg := env.message(alice, "I study law at the university and my exam is on Friday")
	env.deliver(msg)

	calls := env.provider.calls()
	if len(calls) != 1 || calls[0].Static != chatprompt.MemoryStaticWithFollowups() || calls[0].MaxTokens != chatprompt.MemoryFollowupMaxTokens {
		t.Fatalf("the ambient writer did not use the follow-up instruction (%d calls)", len(calls))
	}
	if got := roomNotes(t, env, alice); got != "Studies law" {
		t.Fatalf("notes = %q", got)
	}
	rows := chatFollowupRows(t, env.chatID)
	if len(rows) != 1 || rows[0].UserID != alice.Id || rows[0].MessageID != msg.MessageId || rows[0].What != "has a law exam" || rows[0].EventOn != "2026-12-04" {
		t.Fatalf("follow-up rows = %+v", rows)
	}
}

// TestRoomMemoryPIIScrubAndForgetRace (MEM-03, T-46-12): links, handles, emails, long numbers and blocked
// wording are never kept; a forget, a switch turned off or the owner's log turned off while the provider thinks
// writes nothing, and a forget landing between the last check and the write is undone.
func TestRoomMemoryPIIScrubAndForgetRace(t *testing.T) {
	t.Run("scrub", func(t *testing.T) {
		env := newRoomMemoryEnv(t)
		alice := env.member("Alice")
		env.provider.script(chatAnswerText(`{"notes":["Keeps bees","Blog at www.bees.example","Chat at T.ME/beeclub","Mail bob@bees.example","Phone 5551234567","Page https://bees.example/x"]}`))
		env.deliver(env.message(alice, roomTalk))
		if got := roomNotes(t, env, alice); got != "Keeps bees" {
			t.Errorf("notes = %q, want only the clean one", got)
		}
	})

	t.Run("forgotten while the provider thinks", func(t *testing.T) {
		env := newRoomMemoryEnv(t)
		alice := env.member("Alice")
		env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
			chatMarkForgotten(ctx, env.chatID, alice.Id, time.Now().Unix()+60)
			return chatAnswer{Text: `{"notes":["Keeps bees"]}`}, nil
		})
		env.deliver(env.message(alice, roomTalk))
		if got := roomNotes(t, env, alice); got != "" {
			t.Errorf("a forgotten member got notes: %q", got)
		}
	})

	t.Run("forgotten between the last check and the write", func(t *testing.T) {
		env := newRoomMemoryEnv(t)
		alice := env.member("Alice")
		var calls atomic.Int32
		real := chatMemorySettingsFresh
		chatSwap(t, &chatMemorySettingsFresh, func(ctx context.Context, chatID int64) (chatconv.Settings, error) {
			// The first read is the admission check, the second the write check: the forget lands after the
			// forgotten check that precedes it and before the write.
			if calls.Add(1) == 2 {
				chatMarkForgotten(ctx, env.chatID, alice.Id, time.Now().Unix()+60)
			}
			return real(ctx, chatID)
		})
		env.provider.script(chatAnswerText(`{"notes":["Keeps bees"]}`))
		env.deliver(env.message(alice, roomTalk))
		if calls.Load() < 2 {
			t.Fatalf("the owner's switches were read %d times, want the admission and the write check", calls.Load())
		}
		if got := roomNotes(t, env, alice); got != "" {
			t.Errorf("notes written across a forget survived: %q", got)
		}
	})

	t.Run("room switch turned off while the provider thinks", func(t *testing.T) {
		env := newRoomMemoryEnv(t)
		alice := env.member("Alice")
		env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
			if err := presence.SetRoomMemoryEnabled(ctx, env.chatID, false, 1); err != nil {
				t.Error(err)
			}
			return chatAnswer{Text: `{"notes":["Keeps bees"]}`}, nil
		})
		env.deliver(env.message(alice, roomTalk))
		if got := roomNotes(t, env, alice); got != "" {
			t.Errorf("notes written after the admins turned room memory off: %q", got)
		}
	})

	t.Run("owner's message log turned off while the provider thinks", func(t *testing.T) {
		env := newRoomMemoryEnv(t)
		alice := env.member("Alice")
		env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
			if err := chatconv.SetLogEnabled(ctx, env.chatID, false, 1); err != nil {
				t.Error(err)
			}
			return chatAnswer{Text: `{"notes":["Keeps bees"]}`}, nil
		})
		env.deliver(env.message(alice, roomTalk))
		if got := roomNotes(t, env, alice); got != "" {
			t.Errorf("notes written after the owner turned the message log off: %q", got)
		}
	})
}

// TestShutdownEndsRoomMemory (MEM-03, T-46-16): an ambient capture inside a hung provider call is ended by
// StopChat's cancel, writes nothing, and a later ambient message queues nothing.
func TestShutdownEndsRoomMemory(t *testing.T) {
	env := newRoomMemoryEnv(t)
	chatSwap(t, &chatStopWait, 2*time.Second)
	alice, bob := env.member("Alice"), env.member("Bob")
	started := make(chan struct{})
	env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
		close(started)
		<-ctx.Done()
		return chatAnswer{}, ctx.Err()
	})
	restoreChatPool(t)
	env.nextUpdate++
	if err := env.dispatcher.ProcessUpdate(env.bot, &gotgbot.Update{UpdateId: env.nextUpdate, Message: env.message(alice, roomTalk)}, nil); err != nil {
		t.Fatalf("ProcessUpdate: %v", err)
	}
	<-started
	if !StopChat() {
		t.Fatal("StopChat timed out")
	}
	if got := roomNotes(t, env, alice); got != "" {
		t.Errorf("a cut-off ambient capture stored %q", got)
	}
	calls := len(env.provider.calls())
	env.mr.FastForward(chatMemoryRoomChatCooldown + time.Second)
	env.deliver(env.message(bob, roomTalk))
	if len(env.provider.calls()) != calls {
		t.Error("an ambient message queued a capture while the pool drains")
	}
}
