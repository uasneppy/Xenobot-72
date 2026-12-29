//go:build testtools

package modules

import (
	"slices"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// withKnownGroups makes every group one the bot has known for long, except the ones named.
func withKnownGroups(t *testing.T, newOnes ...int64) {
	t.Helper()
	previous := aiGroupIsNew
	aiGroupIsNew = func(chatID int64) bool { return slices.Contains(newOnes, chatID) }
	t.Cleanup(func() { aiGroupIsNew = previous })
}

func sharedBudgetRedis(t *testing.T) *redis.Client {
	t.Helper()
	server := withMiniredisServer(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// P07-2: no set of an outsider's groups may use up the checks of every other group.
func TestRaidAIBudgetsSurviveOutsidersGroups(t *testing.T) {
	lanes := map[string]func(*redis.Client, int64, int64) bool{
		"image": raidAIReserveBudget, "text": raidAIReserveTextBudget,
	}
	perGroup := map[string]int64{"image": 20, "text": 10}
	for name, reserve := range lanes {
		t.Run(name+": one account over many groups", func(t *testing.T) {
			client := sharedBudgetRedis(t)
			withKnownGroups(t)
			taken := int64(0)
			for chat := int64(-1); chat >= -25; chat-- {
				for range perGroup[name] {
					if reserve(client, chat, 7) {
						taken++
					}
				}
			}
			most := aiAccountFactor*perGroup[name] + 25*raidAIAccountFloor
			if taken > most {
				t.Fatalf("one account took %d checks over 25 groups, want at most %d", taken, most)
			}
			// It did not buy silence: its spam is still judged in a group it had not touched.
			if !reserve(client, -900, 7) {
				t.Error("an account that burned its budget elsewhere is not judged in a fresh group")
			}
		})
		t.Run(name+": many accounts in new groups", func(t *testing.T) {
			client := sharedBudgetRedis(t)
			var outsiders []int64
			for chat := int64(-1); chat >= -20; chat-- {
				outsiders = append(outsiders, chat)
			}
			withKnownGroups(t, outsiders...)
			for _, chat := range outsiders {
				for user := int64(1); user <= 100; user++ {
					reserve(client, chat, 1000*-chat+user)
				}
			}
			for user := int64(1); user <= 20; user++ {
				if !reserve(client, -900, user) {
					t.Fatalf("check %d of a group the bot has long known was refused", user)
				}
			}
		})
	}
}

func TestAIGroupIsNewReadsTheGroupsAge(t *testing.T) {
	newLockdownEnv(t)
	chatID := uniqueModuleChatID()
	lockdownCleanup(t, chatID)
	if !aiGroupIsNew(chatID) {
		t.Error("an unknown group must count as new")
	}
	if err := chats.EnsureChatInDb(chatID, "Age"); err != nil {
		t.Fatal(err)
	}
	if !aiGroupIsNew(chatID) {
		t.Error("a group added now must count as new")
	}
	if err := db.DB.Model(&models.Chat{}).Where("chat_id = ?", chatID).
		Update("created_at", time.Now().Add(-8*24*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	cache.DeleteCache(cache.CacheKey("chat", chatID))
	if aiGroupIsNew(chatID) {
		t.Error("a group known for eight days still counts as new")
	}
}

// P09-1: ten groups of a stranger, the same seven accounts in each, must not end everybody's hour.
func TestChatBudgetSurvivesOutsidersGroups(t *testing.T) {
	spend := func(client *redis.Client, users func(chat int64) int64) {
		for chat := int64(-1); chat >= -10; chat-- {
			for user := users(chat); user < users(chat)+7; user++ {
				for range chatUserHourlyBudget {
					chatReserve(client, chat, user)
				}
			}
		}
	}
	t.Run("the same accounts", func(t *testing.T) {
		client := sharedBudgetRedis(t)
		withKnownGroups(t)
		spend(client, func(int64) int64 { return 1 })
		if got := chatReserve(client, -900, 50); got != chatBudgetReserved {
			t.Fatalf("a member of another group got %v, want a reply", got)
		}
		if got := chatReserve(client, -900, 1); got != chatBudgetCapped {
			t.Errorf("an account over its budget of all groups got %v, want capped", got)
		}
		if chatActiveFloorBudgetOpen(client, -900, 1) {
			t.Error("the active floor offers a turn to an account that has none left")
		}
	})
	t.Run("different accounts in new groups", func(t *testing.T) {
		client := sharedBudgetRedis(t)
		withKnownGroups(t, -1, -2, -3, -4, -5, -6, -7, -8, -9, -10)
		spend(client, func(chat int64) int64 { return -chat * 100 })
		for user := int64(1); user <= 20; user++ {
			if got := chatReserve(client, -900, user); got != chatBudgetReserved {
				t.Fatalf("reply %d of a long-known group = %v, want reserved", user, got)
			}
		}
	})
	t.Run("a service account many people share", func(t *testing.T) {
		client := sharedBudgetRedis(t)
		withKnownGroups(t)
		spend(client, func(int64) int64 { return lockdownGroupAnonymousBot })
		if got := chatReserve(client, -900, lockdownGroupAnonymousBot); got != chatBudgetReserved {
			t.Errorf("anonymous admins of another group got %v, want a reply", got)
		}
	})
}

func TestChatAllowedGroups(t *testing.T) {
	newChatEnv(t)
	listed, other := uniqueModuleChatID(), uniqueModuleChatID()
	for _, chatID := range []int64{listed, other} {
		if err := chats.EnsureChatInDb(chatID, "Allowed"); err != nil {
			t.Fatal(err)
		}
		lockdownCleanup(t, chatID)
		if got := applyChatEnabled(t.Context(), chatID, true, 1); got.Outcome != chatApplied {
			t.Fatal(got.Err)
		}
		if err := chatconv.SetDays(t.Context(), chatID, true, chatconv.ProviderAnthropic, 1); err != nil {
			t.Fatal(err)
		}
	}
	on := func(chatID int64) bool {
		cached, err := chatConvGet(t.Context(), chatID)
		fresh, freshErr := chatConvGetFresh(t.Context(), chatID)
		if err != nil || freshErr != nil || cached.Enabled != fresh.Enabled {
			t.Fatalf("reads differ: %v %v, errors %v %v", cached.Enabled, fresh.Enabled, err, freshErr)
		}
		if fresh.DaysEnabled != fresh.Enabled {
			t.Errorf("chat %d: daily memory on = %v, conversations on = %v", chatID, fresh.DaysEnabled, fresh.Enabled)
		}
		return fresh.Enabled
	}
	if !on(listed) || !on(other) {
		t.Fatal("with no list every group may run conversations")
	}
	chatSwap(t, &config.AppConfig.ChatAllowedGroups, []int64{listed})
	if !on(listed) || on(other) {
		t.Errorf("listed on = %v, other on = %v; want true and false", on(listed), on(other))
	}
}
