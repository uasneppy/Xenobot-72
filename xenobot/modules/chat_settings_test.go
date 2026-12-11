//go:build testtools

package modules

import (
	"context"
	"errors"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
)

// withChatRedis points the conversation feature at a fresh miniredis for one test.
func withChatRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	previous := chatRedisClient
	chatRedisClient = func() *redis.Client { return client }
	t.Cleanup(func() { chatRedisClient = previous })
	return mr, client
}

func chatConvCleanup(t *testing.T, chatID int64) {
	t.Helper()
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatConversation{})
		cache.DeleteCache(chatconv.CacheKey(chatID))
	})
}

func TestApplyChatSettings(t *testing.T) {
	ctx := context.Background()

	t.Run("on, provider, audience and off write and read back", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		chatConvCleanup(t, chatID)
		mr, _ := withChatRedis(t)

		if r := applyChatEnabled(ctx, chatID, true, 5); r.Outcome != chatApplied || r.Settings == nil || !r.Settings.Enabled {
			t.Fatalf("on: %+v", r)
		}
		if r := applyChatProvider(ctx, chatID, chatconv.ProviderGoogle, 5); r.Outcome != chatApplied || r.Settings.Provider != chatconv.ProviderGoogle || !r.Settings.Enabled {
			t.Fatalf("provider: %+v", r)
		}
		if r := applyChatAudience(ctx, chatID, chatconv.AudienceAdminsApproved, 5); r.Outcome != chatApplied || r.Settings.Audience != chatconv.AudienceAdminsApproved {
			t.Fatalf("audience: %+v", r)
		}

		_ = mr.Set(chatHistoryKey(chatID), "transcript")
		_ = mr.Set(chatMineKey(chatID), "ids")
		other := chatID - 1
		_ = mr.Set(chatHistoryKey(other), "another chat")

		r := applyChatEnabled(ctx, chatID, false, 5)
		if r.Outcome != chatApplied || r.Settings.Enabled || r.Settings.Provider != chatconv.ProviderGoogle {
			t.Fatalf("off: %+v", r)
		}
		if mr.Exists(chatHistoryKey(chatID)) || mr.Exists(chatMineKey(chatID)) {
			t.Error("off left the transcript or the ID set behind")
		}
		if !mr.Exists(chatHistoryKey(other)) {
			t.Error("off deleted another chat's transcript")
		}
		if got, _ := chatconv.Get(ctx, chatID); got.Enabled {
			t.Error("the cached setting still reads on")
		}
	})

	t.Run("an invalid value writes nothing", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		chatConvCleanup(t, chatID)
		if r := applyChatProvider(ctx, chatID, "openai", 5); r.Outcome != chatInvalidValue {
			t.Errorf("provider: %+v", r)
		}
		if r := applyChatAudience(ctx, chatID, 7, 5); r.Outcome != chatInvalidValue {
			t.Errorf("audience: %+v", r)
		}
		var n int64
		db.DB.Model(&models.ChatConversation{}).Where("chat_id = ?", chatID).Count(&n)
		if n != 0 {
			t.Fatal("an invalid value wrote a row")
		}
	})

	t.Run("a failed write keeps the transcript and reports the failure", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		chatConvCleanup(t, chatID)
		mr, _ := withChatRedis(t)
		_ = mr.Set(chatHistoryKey(chatID), "transcript")
		previous := chatConvWrites.Enabled
		chatConvWrites.Enabled = func(context.Context, int64, bool, int64) error { return errors.New("db down") }
		t.Cleanup(func() { chatConvWrites.Enabled = previous })

		if r := applyChatEnabled(ctx, chatID, false, 5); r.Outcome != chatSaveFailed || r.Err == nil {
			t.Fatalf("result %+v", r)
		}
		if !mr.Exists(chatHistoryKey(chatID)) {
			t.Error("a failed write wiped the transcript")
		}
	})

	t.Run("without Redis an off write still lands", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		chatConvCleanup(t, chatID)
		previous := chatRedisClient
		chatRedisClient = func() *redis.Client { return nil }
		t.Cleanup(func() { chatRedisClient = previous })
		if r := applyChatEnabled(ctx, chatID, false, 5); r.Outcome != chatApplied || r.Settings == nil || r.Settings.Enabled {
			t.Fatalf("result %+v", r)
		}
	})

	t.Run("off deletes topic summaries and a failed delete is a failed save", func(t *testing.T) {
		chatID, otherChat := uniqueModuleChatID(), uniqueModuleChatID()
		chatConvCleanup(t, chatID)
		withChatRedis(t)
		t.Cleanup(func() {
			_ = topicsummary.DeleteChat(ctx, chatID)
			_ = topicsummary.DeleteChat(ctx, otherChat)
		})
		for _, id := range []int64{chatID, otherChat} {
			if _, err := topicsummary.ReplaceIf(ctx, id, 2, topicsummary.Summary{}, "Topic chat summary.", 1); err != nil {
				t.Fatalf("seed summary: %v", err)
			}
		}
		chatSwap(t, &chatSummariesDeleteChat, func(context.Context, int64) error { return errors.New("db down") })
		if r := applyChatEnabled(ctx, chatID, false, 5); r.Outcome != chatSaveFailed || r.Err == nil {
			t.Fatalf("off with failing summary delete = %+v, want failed save", r)
		}
		chatSwap(t, &chatSummariesDeleteChat, topicsummary.DeleteChat)
		if r := applyChatEnabled(ctx, chatID, false, 5); r.Outcome != chatApplied || r.Settings == nil || r.Settings.Enabled {
			t.Fatalf("off: %+v", r)
		}
		if got, err := topicsummary.Get(ctx, chatID, 2); err != nil || got.Text != "" {
			t.Errorf("off left summaries: %+v (%v)", got, err)
		}
		if got, err := topicsummary.Get(ctx, otherChat, 2); err != nil || got.Text == "" {
			t.Errorf("off deleted another group's summaries: %+v (%v)", got, err)
		}
	})
}

func TestApplyChatLog(t *testing.T) {
	ctx := context.Background()

	t.Run("on writes and keeps the log, off writes and deletes it", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		chatConvCleanup(t, chatID)
		mr, _ := withChatRedis(t)
		_ = mr.Set(chatLogKey(chatID), "ring")
		_ = mr.Set(chatLogKey(chatID-1), "another chat")

		if r := applyChatLog(ctx, chatID, true, 5); r.Outcome != chatApplied || r.Settings == nil || !r.Settings.LogEnabled {
			t.Fatalf("on: %+v", r)
		}
		if !mr.Exists(chatLogKey(chatID)) {
			t.Error("on deleted the log")
		}
		r := applyChatLog(ctx, chatID, false, 5)
		if r.Outcome != chatApplied || r.Settings == nil || r.Settings.LogEnabled {
			t.Fatalf("off: %+v", r)
		}
		if mr.Exists(chatLogKey(chatID)) {
			t.Error("off left the log behind")
		}
		if !mr.Exists(chatLogKey(chatID - 1)) {
			t.Error("off deleted another chat's log")
		}
		if got, _ := chatconv.Get(ctx, chatID); got.LogEnabled {
			t.Error("the cached setting still reads on")
		}
	})

	t.Run("a failed write keeps the log and reports the failure", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		chatConvCleanup(t, chatID)
		mr, _ := withChatRedis(t)
		_ = mr.Set(chatLogKey(chatID), "ring")
		previous := chatConvWrites.LogEnabled
		chatConvWrites.LogEnabled = func(context.Context, int64, bool, int64) error { return errors.New("db down") }
		t.Cleanup(func() { chatConvWrites.LogEnabled = previous })

		if r := applyChatLog(ctx, chatID, false, 5); r.Outcome != chatSaveFailed || r.Err == nil {
			t.Fatalf("result %+v", r)
		}
		if !mr.Exists(chatLogKey(chatID)) {
			t.Error("a failed write deleted the log")
		}
	})

	// Phase 38: the group lore is built from the Message log, so Off deletes it with the ring. This makes Off
	// able to fail after its write (new behaviour): a lore that could not be deleted is a failed save, so the
	// owner is told and presses Off again. On deletes nothing.
	t.Run("off deletes the lore and a failed lore delete is a failed save", func(t *testing.T) {
		chatID, otherChat := uniqueModuleChatID(), uniqueModuleChatID()
		chatConvCleanup(t, chatID)
		withChatRedis(t)
		t.Cleanup(func() {
			_ = grouplore.DeleteChat(ctx, chatID)
			_ = grouplore.DeleteChat(ctx, otherChat)
		})
		seed := func(id int64) {
			t.Helper()
			if _, err := grouplore.ReplaceIf(ctx, id, grouplore.Lore{}, []string{"Fridays are quiz night"}, 1); err != nil {
				t.Fatalf("seed lore: %v", err)
			}
		}
		seed(chatID)
		seed(otherChat)

		if r := applyChatLog(ctx, chatID, true, 5); r.Outcome != chatApplied {
			t.Fatalf("on: %+v", r)
		}
		if got, err := grouplore.Get(ctx, chatID); err != nil || len(got.Items) != 1 {
			t.Fatalf("on touched the lore: %+v (%v)", got, err)
		}

		chatSwap(t, &chatLoreDeleteChat, func(context.Context, int64) error { return errors.New("db down") })
		if r := applyChatLog(ctx, chatID, false, 5); r.Outcome != chatSaveFailed || r.Err == nil {
			t.Fatalf("off with a failing lore delete = %+v, want a failed save", r)
		}
		chatSwap(t, &chatLoreDeleteChat, grouplore.DeleteChat)
		if r := applyChatLog(ctx, chatID, false, 5); r.Outcome != chatApplied || r.Settings == nil || r.Settings.LogEnabled {
			t.Fatalf("off: %+v", r)
		}
		if got, err := grouplore.Get(ctx, chatID); err != nil || len(got.Items) != 0 {
			t.Errorf("off left lore: %+v (%v)", got, err)
		}
		if got, err := grouplore.Get(ctx, otherChat); err != nil || len(got.Items) != 1 {
			t.Errorf("off deleted another group's lore: %+v (%v)", got, err)
		}
	})

	t.Run("off deletes the topic summaries and a failed summary delete is a failed save", func(t *testing.T) {
		chatID, otherChat := uniqueModuleChatID(), uniqueModuleChatID()
		chatConvCleanup(t, chatID)
		withChatRedis(t)
		t.Cleanup(func() {
			_ = topicsummary.DeleteChat(ctx, chatID)
			_ = topicsummary.DeleteChat(ctx, otherChat)
		})
		for _, id := range []int64{chatID, otherChat} {
			if _, err := topicsummary.ReplaceIf(ctx, id, 4, topicsummary.Summary{}, "Members planned an outing.", 3); err != nil {
				t.Fatalf("seed summary: %v", err)
			}
		}
		if r := applyChatLog(ctx, chatID, true, 5); r.Outcome != chatApplied {
			t.Fatalf("on: %+v", r)
		}
		if got, err := topicsummary.Get(ctx, chatID, 4); err != nil || got.Text == "" {
			t.Fatalf("on touched summaries: %+v (%v)", got, err)
		}

		chatSwap(t, &chatSummariesDeleteChat, func(context.Context, int64) error { return errors.New("db down") })
		if r := applyChatLog(ctx, chatID, false, 5); r.Outcome != chatSaveFailed || r.Err == nil {
			t.Fatalf("off with failing summary delete = %+v, want failed save", r)
		}
		chatSwap(t, &chatSummariesDeleteChat, topicsummary.DeleteChat)
		if r := applyChatLog(ctx, chatID, false, 5); r.Outcome != chatApplied || r.Settings == nil || r.Settings.LogEnabled {
			t.Fatalf("off: %+v", r)
		}
		if got, err := topicsummary.Get(ctx, chatID, 4); err != nil || got.Text != "" {
			t.Errorf("off left summaries: %+v (%v)", got, err)
		}
		if got, err := topicsummary.Get(ctx, otherChat, 4); err != nil || got.Text == "" {
			t.Errorf("off deleted another group's summaries: %+v (%v)", got, err)
		}
	})
}

func TestApplyChatTrustLevel(t *testing.T) {
	ctx := context.Background()
	chatID := uniqueModuleChatID()
	chatConvCleanup(t, chatID)

	for _, level := range []int{chatconv.TrustOwnerOnly, chatconv.TrustAdminsOwner, chatconv.TrustOwnerOnly} {
		if r := applyChatTrustLevel(ctx, chatID, level, 5); r.Outcome != chatApplied || r.Settings == nil || r.Settings.TrustLevel != level {
			t.Fatalf("trust level %d: %+v", level, r)
		}
	}
	// A value outside the stored ones writes nothing; the stored one stays.
	for _, level := range []int{-1, 2} {
		if r := applyChatTrustLevel(ctx, chatID, level, 5); r.Outcome != chatInvalidValue {
			t.Errorf("an invalid trust level %d: %+v", level, r)
		}
	}
	if got, _ := chatconv.GetFresh(ctx, chatID); got.TrustLevel != chatconv.TrustOwnerOnly || got.Audience != chatconv.AudienceEveryone {
		t.Errorf("the stored setting = %+v, want owner-only trust and an everyone audience", got)
	}
	previous := chatConvWrites.TrustLevel
	chatConvWrites.TrustLevel = func(context.Context, int64, int, int64) error { return errors.New("db down") }
	t.Cleanup(func() { chatConvWrites.TrustLevel = previous })
	if r := applyChatTrustLevel(ctx, chatID, chatconv.TrustAdminsOwner, 5); r.Outcome != chatSaveFailed || r.Err == nil {
		t.Fatalf("a failed write: %+v", r)
	}
}

func TestApplyChatJudgeTo(t *testing.T) {
	ctx := context.Background()
	chatID := uniqueModuleChatID()
	chatConvCleanup(t, chatID)

	for _, to := range []int{chatconv.JudgeToStaff, chatconv.JudgeToPrivate, chatconv.JudgeToGroup} {
		if r := applyChatJudgeTo(ctx, chatID, to, 5); r.Outcome != chatApplied || r.Settings == nil || r.Settings.JudgeTo != to {
			t.Fatalf("judge destination %d: %+v", to, r)
		}
	}
	// A value outside the stored ones writes nothing; the stored one stays.
	if r := applyChatJudgeTo(ctx, chatID, chatconv.JudgeToPrivate, 5); r.Outcome != chatApplied {
		t.Fatalf("private: %+v", r)
	}
	if r := applyChatJudgeTo(ctx, chatID, 3, 5); r.Outcome != chatInvalidValue {
		t.Errorf("an invalid destination: %+v", r)
	}
	if got, _ := chatconv.GetFresh(ctx, chatID); got.JudgeTo != chatconv.JudgeToPrivate {
		t.Errorf("an invalid value changed the stored destination: %+v", got)
	}
	// A failed write reports the failure.
	previous := chatConvWrites.JudgeTo
	chatConvWrites.JudgeTo = func(context.Context, int64, int, int64) error { return errors.New("db down") }
	t.Cleanup(func() { chatConvWrites.JudgeTo = previous })
	if r := applyChatJudgeTo(ctx, chatID, chatconv.JudgeToStaff, 5); r.Outcome != chatSaveFailed || r.Err == nil {
		t.Fatalf("a failed write: %+v", r)
	}
}

func TestChatWipeMemoryTopics(t *testing.T) {
	t.Run("wipes General, tracked topics, :ht, and :mine while sparing other chats", func(t *testing.T) {
		mr, client := withChatRedis(t)
		chatID := uniqueModuleChatID()
		otherChat := chatID - 1

		if err := chatRecordExchangeThread(client, chatID, 0,
			chatHistoryEntry{Name: "Alice", Text: "general q", MessageID: 10},
			chatHistoryEntry{Text: "general a", MessageID: 11}); err != nil {
			t.Fatal(err)
		}
		if err := chatRecordExchangeThread(client, chatID, 10,
			chatHistoryEntry{Name: "Bob", Text: "topic 10 q", MessageID: 12},
			chatHistoryEntry{Text: "topic 10 a", MessageID: 13}); err != nil {
			t.Fatal(err)
		}
		if err := chatRecordExchangeThread(client, chatID, 20,
			chatHistoryEntry{Name: "Carol", Text: "topic 20 q", MessageID: 14},
			chatHistoryEntry{Text: "topic 20 a", MessageID: 15}); err != nil {
			t.Fatal(err)
		}
		if err := chatRecordExchangeThread(client, otherChat, 0,
			chatHistoryEntry{Name: "Dan", Text: "other general", MessageID: 20},
			chatHistoryEntry{Text: "other general a", MessageID: 21}); err != nil {
			t.Fatal(err)
		}
		if err := chatRecordExchangeThread(client, otherChat, 10,
			chatHistoryEntry{Name: "Eve", Text: "other topic 10", MessageID: 22},
			chatHistoryEntry{Text: "other topic 10 a", MessageID: 23}); err != nil {
			t.Fatal(err)
		}

		for _, key := range []string{
			chatHistoryKey(chatID),
			chatHistoryThreadKey(chatID, 10),
			chatHistoryThreadKey(chatID, 20),
			chatHistoryThreadsKey(chatID),
			chatMineKey(chatID),
		} {
			if !mr.Exists(key) {
				t.Fatalf("expected key %s to exist before wipe", key)
			}
		}

		chatWipeMemory(chatID)

		for _, key := range []string{
			chatHistoryKey(chatID),
			chatHistoryThreadKey(chatID, 10),
			chatHistoryThreadKey(chatID, 20),
			chatHistoryThreadsKey(chatID),
			chatMineKey(chatID),
		} {
			if mr.Exists(key) {
				t.Errorf("key %s survived chatWipeMemory", key)
			}
		}
		for _, key := range []string{
			chatHistoryKey(otherChat),
			chatHistoryThreadKey(otherChat, 10),
			chatHistoryThreadsKey(otherChat),
			chatMineKey(otherChat),
		} {
			if !mr.Exists(key) {
				t.Errorf("other chat key %s was deleted by chatWipeMemory", key)
			}
		}
	})

	t.Run("empty :ht fallback still deletes :h, :mine, and :ht", func(t *testing.T) {
		mr, _ := withChatRedis(t)
		chatID := uniqueModuleChatID()
		_ = mr.Set(chatHistoryKey(chatID), "legacy-general")
		_ = mr.Set(chatMineKey(chatID), "legacy-mine")
		_, _ = mr.SAdd(chatHistoryThreadsKey(chatID), "not-an-int")

		chatWipeMemory(chatID)

		if mr.Exists(chatHistoryKey(chatID)) || mr.Exists(chatMineKey(chatID)) || mr.Exists(chatHistoryThreadsKey(chatID)) {
			t.Error("fallback wipe left :h, :mine, or :ht behind")
		}
	})

	t.Run("nil client is a no-op", func(t *testing.T) {
		previous := chatRedisClient
		chatRedisClient = func() *redis.Client { return nil }
		t.Cleanup(func() { chatRedisClient = previous })
		chatWipeMemory(uniqueModuleChatID())
	})
}
