//go:build testtools

package modules

import (
	"context"
	"errors"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

func TestApplyPresenceAvoidPhrases(t *testing.T) {
	defer raidPosts.wait()
	ctx := context.Background()
	chatID := uniqueModuleChatID()
	presenceCleanup(t, chatID)
	add := func(phrase string) func([]presence.AvoidPhrase) ([]presence.AvoidPhrase, bool) {
		return func(cur []presence.AvoidPhrase) ([]presence.AvoidPhrase, bool) {
			return append(cur, presence.AvoidPhrase{Action: presence.AvoidCut, Phrase: phrase}), true
		}
	}
	stored := func() []presence.AvoidPhrase {
		t.Helper()
		s, err := presence.GetFresh(ctx, chatID)
		if err != nil {
			t.Fatalf("presence.GetFresh: %v", err)
		}
		return s.AvoidPhraseList()
	}

	list, written, err := applyPresenceAvoidPhrases(ctx, chatID, 9, add("as an ai"))
	if err != nil || !written || len(list) != 1 || list[0].Phrase != "as an ai" {
		t.Fatalf("store: %+v, %v, %v", list, written, err)
	}
	// The change is made on the stored list, so a second add keeps the first.
	list, written, err = applyPresenceAvoidPhrases(ctx, chatID, 9, add("delve into"))
	if err != nil || !written || len(list) != 2 || len(stored()) != 2 {
		t.Fatalf("second add: %+v, %v, %v, stored %+v", list, written, err, stored())
	}

	// A change that declines returns the stored list and writes nothing.
	list, written, err = applyPresenceAvoidPhrases(ctx, chatID, 9, func([]presence.AvoidPhrase) ([]presence.AvoidPhrase, bool) { return nil, false })
	if err != nil || written || len(list) != 2 {
		t.Errorf("declined: %+v, %v, %v", list, written, err)
	}

	// An entry that does not validate is the repository's error with nothing written.
	list, written, err = applyPresenceAvoidPhrases(ctx, chatID, 9, add("x"))
	if !errors.Is(err, presence.ErrInvalidValue) || written || list != nil || len(stored()) != 2 {
		t.Errorf("invalid: %+v, %v, %v, stored %+v", list, written, err, stored())
	}

	// A failed save is the error and no list.
	chatSwap(t, &presenceWrites.AvoidPhrases, func(context.Context, int64, int64, func([]presence.AvoidPhrase) ([]presence.AvoidPhrase, bool)) ([]presence.AvoidPhrase, bool, error) {
		return []presence.AvoidPhrase{{Action: presence.AvoidCut, Phrase: "not stored"}}, true, errors.New("db down")
	})
	list, written, err = applyPresenceAvoidPhrases(ctx, chatID, 9, add("one more"))
	if err == nil || written || list != nil {
		t.Errorf("failed save: %+v, %v, %v", list, written, err)
	}
}
