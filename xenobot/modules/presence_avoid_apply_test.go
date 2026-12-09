//go:build testtools

package modules

import (
	"context"
	"errors"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

func TestApplyPresenceAvoidPhrases(t *testing.T) {
	ctx := context.Background()
	chatID := uniqueModuleChatID()
	presenceCleanup(t, chatID)

	res := applyPresenceAvoidPhrases(ctx, chatID, []presence.AvoidPhrase{{Action: presence.AvoidCut, Phrase: "as an ai"}}, 9)
	if res.Outcome != presenceApplied || res.Settings == nil || len(res.Settings.AvoidPhraseList()) != 1 {
		t.Fatalf("store: %+v", res)
	}

	writes := 0
	chatSwap(t, &presenceWrites.AvoidPhrases, func(context.Context, int64, []presence.AvoidPhrase, int64) error { writes++; return nil })
	bad := applyPresenceAvoidPhrases(ctx, chatID, []presence.AvoidPhrase{{Action: presence.AvoidCut, Phrase: "x"}}, 9)
	if bad.Outcome != presenceInvalidValue || !errors.Is(bad.Err, presence.ErrInvalidValue) || writes != 0 {
		t.Errorf("invalid: %+v, writes %d", bad, writes)
	}
}
