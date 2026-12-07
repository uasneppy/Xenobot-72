//go:build testtools

package modules

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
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

func TestChatLoreSmallGroupFallback(t *testing.T) {
	ctx := context.Background()

	t.Run("brand-new group initializes :lore:last and stays closed before 24h", func(t *testing.T) {
		env := newChatEnv(t)
		settingsPresenceCleanup(t, env.chatID)
		chatLogTurnOn(t, env)
		if err := presence.SetLoreEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		offers := chatLoreRecordOffers(t)

		now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
		chatSwap(t, &chatLoreNow, func() time.Time { return now })
		chatSwap(t, &chimeNow, func() time.Time { return now })

		alice := env.member("Alice")
		env.deliver(env.message(alice, "first small-group message"))
		wantLast := strconv.FormatInt(now.Unix(), 10)
		if got, err := env.rc.Get(ctx, presenceLoreLastRunKey(env.chatID)).Result(); err != nil || got != wantLast {
			t.Fatalf(":lore:last = %q (err=%v), want %q", got, err, wantLast)
		}

		now = now.Add(23*time.Hour + 59*time.Minute)
		env.mr.FastForward(23*time.Hour + 59*time.Minute)
		for i := 0; i < 29; i++ {
			env.deliver(env.message(alice, "still within 24h"))
		}
		if len(*offers) != 0 {
			t.Fatalf("offers within 23h59m = %d, want 0", len(*offers))
		}
		if got, _ := env.rc.Get(ctx, presenceLoreCountKey(env.chatID)).Result(); got != "30" {
			t.Fatalf(":lore:n = %q, want 30", got)
		}
		if got, _ := env.rc.Get(ctx, presenceLoreLastRunKey(env.chatID)).Result(); got != wantLast {
			t.Fatalf(":lore:last shifted early = %q, want %q", got, wantLast)
		}
	})

	t.Run("24h + 30 messages triggers, and subsequent cycle waits another 24h + 30", func(t *testing.T) {
		mr, rc := withChatRedis(t)
		chatID := uniqueModuleChatID()
		t0 := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
		now := t0
		chatSwap(t, &chatLoreNow, func() time.Time { return now })
		chatSwap(t, &chimeNow, func() time.Time { return now })

		if chatLoreGate(ctx, rc, chatID) {
			t.Fatal("message 1 triggered")
		}
		for i := 2; i <= 28; i++ {
			if chatLoreGate(ctx, rc, chatID) {
				t.Fatalf("message %d triggered before 24h", i)
			}
		}

		now = now.Add(24 * time.Hour)
		mr.FastForward(24 * time.Hour)
		if chatLoreGate(ctx, rc, chatID) {
			t.Fatal("message 29 triggered below small threshold 30")
		}
		if !chatLoreGate(ctx, rc, chatID) {
			t.Fatal("message 30 after 24h did not trigger")
		}
		if got, _ := rc.Get(ctx, presenceLoreCountKey(chatID)).Result(); got != "0" {
			t.Errorf(":lore:n after trigger = %q, want 0", got)
		}
		if !mr.Exists(presenceLoreCooldownKey(chatID)) {
			t.Error(":lore:cd not set after trigger")
		}
		t1 := now
		if got, _ := rc.Get(ctx, presenceLoreLastRunKey(chatID)).Result(); got != strconv.FormatInt(t1.Unix(), 10) {
			t.Errorf(":lore:last after trigger = %q, want %d", got, t1.Unix())
		}

		// After the 6h cooldown ends, 30 messages still wait until 24h after t1.
		now = now.Add(chatLoreCooldown)
		mr.FastForward(chatLoreCooldown)
		for i := 1; i <= 30; i++ {
			if chatLoreGate(ctx, rc, chatID) {
				t.Fatalf("cycle 2 message %d triggered at 6h instead of waiting 24h", i)
			}
		}
		now = t1.Add(24 * time.Hour)
		mr.FastForward(24*time.Hour - chatLoreCooldown)
		if !chatLoreGate(ctx, rc, chatID) {
			t.Fatal("cycle 2 did not trigger at 24h with >= 30 messages")
		}
		if got, _ := rc.Get(ctx, presenceLoreLastRunKey(chatID)).Result(); got != strconv.FormatInt(now.Unix(), 10) {
			t.Errorf(":lore:last after cycle 2 = %q, want %d", got, now.Unix())
		}
	})

	t.Run("busy group >= 150 within < 24h still triggers immediately and updates :lore:last", func(t *testing.T) {
		_, rc := withChatRedis(t)
		chatID := uniqueModuleChatID()
		t0 := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
		now := t0
		chatSwap(t, &chatLoreNow, func() time.Time { return now })
		chatSwap(t, &chimeNow, func() time.Time { return now })

		if chatLoreGate(ctx, rc, chatID) {
			t.Fatal("message 1 triggered")
		}
		now = t0.Add(1 * time.Hour)
		for i := 2; i < int(chatLoreThreshold); i++ {
			if chatLoreGate(ctx, rc, chatID) {
				t.Fatalf("message %d triggered before threshold %d", i, chatLoreThreshold)
			}
		}
		if !chatLoreGate(ctx, rc, chatID) {
			t.Fatal("message 150 did not trigger busy group")
		}
		if got, _ := rc.Get(ctx, presenceLoreLastRunKey(chatID)).Result(); got != strconv.FormatInt(now.Unix(), 10) {
			t.Errorf(":lore:last after busy trigger = %q, want %d", got, now.Unix())
		}
	})

	t.Run("cooldown and 3/day cap block 24h+30 without losing accumulated n", func(t *testing.T) {
		mr, rc := withChatRedis(t)
		chatID := uniqueModuleChatID()
		t0 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
		now := t0.Add(24 * time.Hour)
		chatSwap(t, &chatLoreNow, func() time.Time { return now })
		chatSwap(t, &chimeNow, func() time.Time { return now })

		_ = mr.Set(presenceLoreCountKey(chatID), "29")
		_ = mr.Set(presenceLoreLastRunKey(chatID), strconv.FormatInt(t0.Unix(), 10))
		if err := rc.Set(ctx, presenceLoreCooldownKey(chatID), "1", chatLoreCooldown).Err(); err != nil {
			t.Fatal(err)
		}

		if chatLoreGate(ctx, rc, chatID) {
			t.Fatal("cooldown did not block 24h+30")
		}
		if got, _ := rc.Get(ctx, presenceLoreCountKey(chatID)).Result(); got != "30" {
			t.Fatalf(":lore:n during cooldown block = %q, want 30", got)
		}
		if got, _ := rc.Get(ctx, presenceLoreLastRunKey(chatID)).Result(); got != strconv.FormatInt(t0.Unix(), 10) {
			t.Fatalf(":lore:last changed during cooldown block = %q, want %d", got, t0.Unix())
		}

		mr.FastForward(chatLoreCooldown)
		if !chatLoreGate(ctx, rc, chatID) {
			t.Fatal("first message after cooldown did not trigger with accumulated n")
		}

		// Day cap: reset n=29, clear cooldown, cap today at 3, keep last at t0 (24h+ old).
		mr.Del(presenceLoreCooldownKey(chatID))
		_ = mr.Set(presenceLoreCountKey(chatID), "29")
		_ = mr.Set(presenceLoreLastRunKey(chatID), strconv.FormatInt(t0.Unix(), 10))
		_ = mr.Set(presenceLoreDayKey(chatID, chimeDayOf(ctx, chatID)), strconv.FormatInt(chatLoreDayCap, 10))

		if chatLoreGate(ctx, rc, chatID) {
			t.Fatal("day cap did not block 24h+30")
		}
		if got, _ := rc.Get(ctx, presenceLoreCountKey(chatID)).Result(); got != "30" {
			t.Fatalf(":lore:n during day-cap block = %q, want 30", got)
		}
		if got, _ := rc.Get(ctx, presenceLoreLastRunKey(chatID)).Result(); got != strconv.FormatInt(t0.Unix(), 10) {
			t.Fatalf(":lore:last changed during day-cap block = %q, want %d", got, t0.Unix())
		}

		now = now.Add(24 * time.Hour)
		mr.FastForward(24 * time.Hour)
		if !chatLoreGate(ctx, rc, chatID) {
			t.Fatal("first message on new day did not trigger with accumulated n")
		}
	})

	t.Run("chatLoreClear, applyChatLog(false), and applyChatEnabled(false) wipe :lore:n, :lore:cd, and :lore:last", func(t *testing.T) {
		mr, _ := withChatRedis(t)
		chatID := uniqueModuleChatID()
		otherChat := uniqueModuleChatID()
		chatConvCleanup(t, chatID)
		t.Cleanup(func() { _ = grouplore.DeleteChat(ctx, chatID) })

		seed := func() {
			_ = mr.Set(presenceLoreCountKey(chatID), "17")
			_ = mr.Set(presenceLoreCooldownKey(chatID), "1")
			_ = mr.Set(presenceLoreLastRunKey(chatID), "1700000000")
			_ = mr.Set(presenceLoreDayKey(chatID, "20261203"), "2")
			_ = mr.Set(presenceLoreCountKey(otherChat), "5")
			_ = mr.Set(presenceLoreCooldownKey(otherChat), "1")
			_ = mr.Set(presenceLoreLastRunKey(otherChat), "1700000000")
		}
		assertWiped := func(action string) {
			t.Helper()
			for _, key := range []string{
				presenceLoreCountKey(chatID),
				presenceLoreCooldownKey(chatID),
				presenceLoreLastRunKey(chatID),
			} {
				if mr.Exists(key) {
					t.Errorf("%s left key %s behind", action, key)
				}
			}
			if !mr.Exists(presenceLoreDayKey(chatID, "20261203")) {
				t.Errorf("%s deleted daily cap key", action)
			}
			for _, key := range []string{
				presenceLoreCountKey(otherChat),
				presenceLoreCooldownKey(otherChat),
				presenceLoreLastRunKey(otherChat),
			} {
				if !mr.Exists(key) {
					t.Errorf("%s deleted other chat key %s", action, key)
				}
			}
		}

		seed()
		if err := chatLoreClear(ctx, chatID); err != nil {
			t.Fatalf("chatLoreClear: %v", err)
		}
		assertWiped("chatLoreClear")

		seed()
		if r := applyChatLog(ctx, chatID, false, 1); r.Outcome != chatApplied {
			t.Fatalf("applyChatLog(false): %+v", r)
		}
		assertWiped("applyChatLog(false)")

		seed()
		if r := applyChatEnabled(ctx, chatID, false, 1); r.Outcome != chatApplied {
			t.Fatalf("applyChatEnabled(false): %+v", r)
		}
		assertWiped("applyChatEnabled(false)")
	})
}
