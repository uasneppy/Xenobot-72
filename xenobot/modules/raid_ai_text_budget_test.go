//go:build testtools

package modules

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
)

// withRaidAITextBudgets sets the hourly text budgets for the test and restores them when it ends.
func withRaidAITextBudgets(t *testing.T, perAccount, perChat, total int64) {
	t.Helper()
	withKnownGroups(t)
	pa, pc, pt := raidAITextUserHourlyBudget, raidAITextChatHourlyBudget, raidAITextGlobalHourlyBudget
	raidAITextUserHourlyBudget, raidAITextChatHourlyBudget, raidAITextGlobalHourlyBudget = perAccount, perChat, total
	t.Cleanup(func() {
		raidAITextUserHourlyBudget, raidAITextChatHourlyBudget, raidAITextGlobalHourlyBudget = pa, pc, pt
	})
}

// keepLinkFrom has user send a text with a link that the TypeSafe fake judges keep, so no
// verdict counts toward a lockdown.
func (e *lockdownEnv) keepLinkFrom(chat gotgbot.Chat, user gotgbot.User) {
	e.t.Helper()
	e.dispatchMessage(chat, gotgbot.Message{From: &user, Text: fmt.Sprintf("my page https://example.org/p%d", e.updateID())})
}

// redisKeysWith lists the miniredis keys that contain part.
func redisKeysWith(env *lockdownEnv, part string) []string {
	var keys []string
	for _, key := range env.redis.Keys() {
		if strings.Contains(key, part) {
			keys = append(keys, key)
		}
	}
	return keys
}

// TestRaidAITextBudget holds LKR-08: raid-only TypeSafe text checks reserve hourly units, per
// account in a group, per group and for the fleet, before the provider is asked.
func TestRaidAITextBudget(t *testing.T) {
	t.Run("per-account cap", func(t *testing.T) {
		env := newRaidAIEnv(t)
		withRaidAITextBudgets(t, 2, 100, 1000)
		spammer, bystander := env.newMembers(2, 2*time.Hour)[0], env.newMembers(1, 2*time.Hour)[0]
		before := GetRaidAIStats()

		for range 4 {
			env.keepLinkFrom(env.chat, spammer)
		}
		env.settleAI()
		if got := env.aiRequests(); got != 2 {
			t.Fatalf("TypeSafe requests = %d, want 2: the account's own budget is 2", got)
		}
		if got := GetRaidAIStats().Capped - before.Capped; got != 2 {
			t.Errorf("Capped grew by %d, want 2", got)
		}

		env.keepLinkFrom(env.chat, bystander)
		env.settleAI()
		if got := env.aiRequests(); got != 3 {
			t.Errorf("TypeSafe requests = %d, want 3: another account keeps its budget", got)
		}
		stamp := raidAIHourStamp(raidNow())
		if got, err := env.redis.Get(raidKey(env.chat.Id, raidPartAITextBudget+":"+stamp)); err != nil || got != "3" {
			t.Errorf("chat text budget = %q (error %v), want 3: a capped account spends no shared unit", got, err)
		}
		if keys := redisKeysWith(env, ":"+raidPartAIBudget+":"); len(keys) != 0 {
			t.Errorf("image budget keys %v were written by text checks", keys)
		}
		env.wantNoActions()
	})

	t.Run("per-group cap never spends the fleet's", func(t *testing.T) {
		env := newRaidAIEnv(t)
		withRaidAITextBudgets(t, 100, 2, 1000)
		other := env.addChat()
		elsewhere := env.newJoiner("Elsewhere")
		seedJoinedIn(t, other.Id, elsewhere.Id, time.Hour)
		members := env.newMembers(3, 2*time.Hour)
		before := GetRaidAIStats()

		for _, member := range members {
			env.keepLinkFrom(env.chat, member)
		}
		env.settleAI()
		if got := env.aiRequests(); got != 2 {
			t.Fatalf("TypeSafe requests = %d, want 2: the third is over the group's budget", got)
		}
		if got := GetRaidAIStats().Capped - before.Capped; got != 1 {
			t.Errorf("Capped grew by %d, want 1", got)
		}
		stamp := raidAIHourStamp(raidNow())
		if got, err := env.redis.Get(raidAITextGlobalBudgetPrefix + stamp); err != nil || got != "2" {
			t.Errorf("fleet text budget = %q (error %v), want 2: a group over its budget spends no fleet unit", got, err)
		}

		env.keepLinkFrom(other, elsewhere)
		env.settleAI()
		if got := env.aiRequests(); got != 3 {
			t.Errorf("TypeSafe requests = %d, want 3: another group has its own budget", got)
		}
	})

	t.Run("global cap", func(t *testing.T) {
		env := newRaidAIEnv(t)
		withRaidAITextBudgets(t, 100, 100, 2)
		chats := []gotgbot.Chat{env.chat, env.addChat(), env.addChat()}
		before := GetRaidAIStats()
		for i, chat := range chats {
			member := env.newJoiner(fmt.Sprintf("Global%d", i))
			seedJoinedIn(t, chat.Id, member.Id, time.Hour)
			env.keepLinkFrom(chat, member)
		}
		env.settleAI()
		if got := env.aiRequests(); got != 2 {
			t.Fatalf("TypeSafe requests = %d, want 2: the fleet is out of text budget", got)
		}
		if got := GetRaidAIStats().Capped - before.Capped; got != 1 {
			t.Errorf("Capped grew by %d, want 1", got)
		}
	})

	t.Run("a Redis fault is shed, not a call", func(t *testing.T) {
		resetRaidAIStats()
		if raidAIReserveTextBudget(nil, -1001, 7) {
			t.Error("no Redis client reserved a unit")
		}
		broken := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
		t.Cleanup(func() {
			if err := broken.Close(); err != nil {
				t.Errorf("close the broken client: %v", err)
			}
		})
		if raidAIReserveTextBudget(broken, -1001, 7) {
			t.Error("a Redis error reserved a unit")
		}
		if stats := GetRaidAIStats(); stats.Shed != 2 || stats.Capped != 0 {
			t.Errorf("stats = %+v, want 2 shed and none capped", stats)
		}
	})

	t.Run("the /aispam path is not budgeted", func(t *testing.T) {
		env := newRaidAIEnv(t)
		withRaidAITextBudgets(t, 0, 0, 0)
		env.enableAI()
		member := env.newMembers(1, 2*time.Hour)[0]

		env.keepLinkFrom(env.chat, member)
		env.settleAI()
		if got := env.aiRequests(); got != 1 {
			t.Errorf("TypeSafe requests = %d, want 1: /aispam judges its own texts with no raid budget", got)
		}
		if keys := redisKeysWith(env, ":"+raidPartAITextBudget); len(keys) != 0 {
			t.Errorf("text budget keys %v were written for a text /aispam judged", keys)
		}
	})
}
