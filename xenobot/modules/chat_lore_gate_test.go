//go:build testtools

package modules

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// chatLoreKeys lists the lore keys miniredis holds.
func chatLoreKeys(env *chatEnv) []string {
	var found []string
	for _, key := range env.mr.Keys() {
		if strings.Contains(key, "lore") {
			found = append(found, key)
		}
	}
	return found
}

// chatLoreRecordOffers swaps the offer seam for a recorder.
func chatLoreRecordOffers(t *testing.T) *[]chatLoreTask {
	t.Helper()
	var mu sync.Mutex
	offers := &[]chatLoreTask{}
	chatSwap(t, &chatLoreOffer, func(task chatLoreTask) bool {
		mu.Lock()
		defer mu.Unlock()
		*offers = append(*offers, task)
		return true
	})
	return offers
}

func TestChatLoreGate(t *testing.T) {
	ctx := context.Background()

	t.Run("script counts, cools down and caps the day", func(t *testing.T) {
		mr, rc := withChatRedis(t)
		chatSwap(t, &chatLoreThreshold, int64(3))
		chatSwap(t, &chatLoreDayCap, int64(2))
		chatID := uniqueModuleChatID()
		for i := 1; i <= 2; i++ {
			if chatLoreGate(ctx, rc, chatID) {
				t.Fatalf("call %d ran before the threshold", i)
			}
		}
		if !chatLoreGate(ctx, rc, chatID) {
			t.Fatal("call 3 did not run at the threshold")
		}
		if got, _ := rc.Get(ctx, presenceLoreCountKey(chatID)).Result(); got != "0" {
			t.Errorf("counter after a run = %q, want 0", got)
		}
		for i := 4; i <= 8; i++ {
			if chatLoreGate(ctx, rc, chatID) {
				t.Fatalf("call %d ran inside the cooldown", i)
			}
		}
		mr.FastForward(chatLoreCooldown)
		if !chatLoreGate(ctx, rc, chatID) {
			t.Fatal("the counter refilled and the cooldown ended, but the gate stayed shut")
		}
		for i := 0; i < 5; i++ {
			chatLoreGate(ctx, rc, chatID)
		}
		mr.FastForward(chatLoreCooldown)
		for i := 0; i < 5; i++ {
			if chatLoreGate(ctx, rc, chatID) {
				t.Fatal("a third run on the same day passed a day cap of 2")
			}
		}
	})

	t.Run("two clients racing get exactly one run", func(t *testing.T) {
		mr, rc := withChatRedis(t)
		other := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = other.Close() })
		chatSwap(t, &chatLoreThreshold, int64(3))
		chatID := uniqueModuleChatID()
		if err := rc.Set(ctx, presenceLoreCountKey(chatID), 2, 0).Err(); err != nil {
			t.Fatal(err)
		}
		var runs atomic.Int64
		var wg sync.WaitGroup
		for _, client := range []*redis.Client{rc, other} {
			for i := 0; i < 20; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if chatLoreGate(ctx, client, chatID) {
						runs.Add(1)
					}
				}()
			}
		}
		wg.Wait()
		if runs.Load() != 1 {
			t.Fatalf("runs = %d, want exactly 1", runs.Load())
		}
	})

	t.Run("a nil client never runs", func(t *testing.T) {
		if chatLoreGate(ctx, nil, uniqueModuleChatID()) {
			t.Fatal("a nil client ran")
		}
	})

	newEnv := func(t *testing.T) (*chatEnv, *[]chatLoreTask) {
		t.Helper()
		env := newChatEnv(t)
		settingsPresenceCleanup(t, env.chatID)
		chatLogTurnOn(t, env)
		chatSwap(t, &chatLoreThreshold, int64(3))
		offers := chatLoreRecordOffers(t)
		return env, offers
	}
	loreOn := func(t *testing.T, env *chatEnv) {
		t.Helper()
		if err := presence.SetLoreEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("three logged messages offer one task; edits and slash texts count nothing", func(t *testing.T) {
		env, offers := newEnv(t)
		loreOn(t, env)
		alice := env.member("Alice")
		first := env.message(alice, "first line")
		env.deliver(first)
		edited := *first
		edited.Text = "first line, edited"
		env.deliverEdit(&edited)
		slash := env.message(alice, "/nosuchcommand please")
		slash.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: 14}}
		env.deliver(slash)
		env.deliver(env.message(alice, "second line"))
		if got, _ := env.rc.Get(ctx, presenceLoreCountKey(env.chatID)).Result(); got != "2" {
			t.Fatalf("counter after two messages, an edit and a slash text = %q, want 2", got)
		}
		if len(*offers) != 0 {
			t.Fatalf("offers before the threshold = %d, want 0", len(*offers))
		}
		env.deliver(env.message(alice, "third line"))
		if len(*offers) != 1 {
			t.Fatalf("offers = %d, want exactly 1", len(*offers))
		}
		if task := (*offers)[0]; task.chatID != env.chatID || task.provider != chatconv.ProviderAnthropic {
			t.Errorf("task = %+v, want this chat and the group's provider", task)
		}
		env.deliver(env.message(alice, "fourth line"))
		if len(*offers) != 1 {
			t.Errorf("offers after the cooldown started = %d, want still 1", len(*offers))
		}
	})

	t.Run("off makes no Redis call for lore", func(t *testing.T) {
		env, offers := newEnv(t)
		alice := env.member("Alice")
		for i := 0; i < 4; i++ {
			env.deliver(env.message(alice, "chatter"))
		}
		if keys := chatLoreKeys(env); len(keys) != 0 || len(*offers) != 0 {
			t.Fatalf("lore off left keys %v and %d offers, want none", keys, len(*offers))
		}
	})

	t.Run("Staff Group", func(t *testing.T) {
		env, offers := newEnv(t)
		loreOn(t, env)
		chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: env.chatID} })
		alice := env.member("Alice")
		for i := 0; i < 4; i++ {
			env.deliver(env.message(alice, "chatter"))
		}
		if keys := chatLoreKeys(env); len(keys) != 0 || len(*offers) != 0 {
			t.Fatalf("a Staff Group left keys %v and %d offers, want none", keys, len(*offers))
		}
	})

	t.Run("conversations off", func(t *testing.T) {
		env, offers := newEnv(t)
		loreOn(t, env)
		if err := chatconv.SetEnabled(ctx, env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		alice := env.member("Alice")
		for i := 0; i < 4; i++ {
			env.deliver(env.message(alice, "chatter"))
		}
		if keys := chatLoreKeys(env); len(keys) != 0 || len(*offers) != 0 {
			t.Fatalf("conversations off left keys %v and %d offers, want none", keys, len(*offers))
		}
	})

	t.Run("no redis", func(t *testing.T) {
		env, offers := newEnv(t)
		loreOn(t, env)
		chatSwap(t, &chatRedisClient, func() *redis.Client { return nil })
		alice := env.member("Alice")
		for i := 0; i < 4; i++ {
			env.deliver(env.message(alice, "chatter"))
		}
		if len(*offers) != 0 {
			t.Fatalf("offers without Redis = %d, want 0", len(*offers))
		}
	})
}
