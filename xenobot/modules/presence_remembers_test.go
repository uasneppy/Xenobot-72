//go:build testtools

package modules

import (
	"context"
	"errors"
	"testing"
)

func TestApplyPresenceRemembers(t *testing.T) {
	ctx := context.Background()

	t.Run("each switch is stored and read back", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)

		res := applyPresenceLoreEnabled(ctx, chatID, true, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || !res.Settings.LoreEnabled || res.Settings.FollowupsEnabled {
			t.Fatalf("lore on: %+v", res)
		}
		res = applyPresenceFollowupsEnabled(ctx, chatID, true, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || !res.Settings.FollowupsEnabled || !res.Settings.LoreEnabled {
			t.Fatalf("follow-ups on (lore must stay on): %+v", res)
		}
		res = applyPresenceLoreEnabled(ctx, chatID, false, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || res.Settings.LoreEnabled || !res.Settings.FollowupsEnabled {
			t.Fatalf("lore off: %+v", res)
		}
		res = applyPresenceFollowupsEnabled(ctx, chatID, false, 9)
		if res.Outcome != presenceApplied || res.Settings == nil || res.Settings.FollowupsEnabled || res.Settings.LoreEnabled {
			t.Fatalf("follow-ups off: %+v", res)
		}
	})

	t.Run("a failed write is presenceSaveFailed and reports the error", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		settingsPresenceCleanup(t, chatID)
		boom := errors.New("write failed")
		chatSwap(t, &presenceWrites.LoreEnabled, func(context.Context, int64, bool, int64) error { return boom })
		chatSwap(t, &presenceWrites.FollowupsEnabled, func(context.Context, int64, bool, int64) error { return boom })

		if res := applyPresenceLoreEnabled(ctx, chatID, true, 9); res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) || res.Settings != nil {
			t.Errorf("lore: %+v", res)
		}
		if res := applyPresenceFollowupsEnabled(ctx, chatID, true, 9); res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) || res.Settings != nil {
			t.Errorf("follow-ups: %+v", res)
		}
	})
}
