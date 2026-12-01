//go:build testtools

package modules

import (
	"context"
	"testing"
)

// TestMemberReqAIBreachVoidsAMatchingBaseline holds MRD-02: a breach on names equal to the
// member's stored baseline voids that baseline, keeping its expiry, so once the 30 day marker
// expires the watcher does not read the spam names as accepted; a baseline of other names is
// left alone, and no baseline is ever deleted.
func TestMemberReqAIBreachVoidsAMatchingBaseline(t *testing.T) {
	env := newMemberReqEnv(t)
	ctx := context.Background()
	client := memberReqRedisClient()
	if client == nil {
		t.Fatal("the member requirements env has no Redis client")
	}
	chatID := env.chat.Id
	same, other := uniqueLinkOwnerID(), uniqueLinkOwnerID()
	t.Cleanup(func() {
		client.Del(ctx, memberReqAIBaselineKey(chatID, same), memberReqAIMarkerKey(chatID, same),
			memberReqAIBaselineKey(chatID, other), memberReqAIMarkerKey(chatID, other))
	})

	memberReqAIRecordPass(ctx, chatID, same, "spamhash")
	memberReqAIRecordPass(ctx, chatID, other, "oldnames")

	memberReqAIRecord(ctx, chatID, same, "spamhash", memberReqBreach)
	memberReqAIRecord(ctx, chatID, other, "spamhash", memberReqBreach)

	if got := client.Get(ctx, memberReqAIBaselineKey(chatID, same)).Val(); got != memberReqAIBaselineVoid {
		t.Errorf("baseline equal to the breaching names = %q, want %q", got, memberReqAIBaselineVoid)
	}
	if ttl := client.TTL(ctx, memberReqAIBaselineKey(chatID, same)).Val(); ttl <= 0 {
		t.Errorf("voided baseline TTL = %v, want its expiry kept", ttl)
	}
	if got := client.Get(ctx, memberReqAIBaselineKey(chatID, other)).Val(); got != "oldnames" {
		t.Errorf("baseline of other names = %q, want it left alone", got)
	}
	for _, user := range []int64{same, other} {
		if client.Exists(ctx, memberReqAIMarkerKey(chatID, user)).Val() != 1 {
			t.Errorf("breach of user %d set no marker", user)
		}
	}
}
