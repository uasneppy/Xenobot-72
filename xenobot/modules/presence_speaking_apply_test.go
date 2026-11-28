//go:build testtools

package modules

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

func TestApplyPresenceSpeaking(t *testing.T) {
	ctx := context.Background()

	t.Run("each function stores its value and returns the stored row", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		presenceCleanup(t, chatID)

		if res := applyPresenceChimeMode(ctx, chatID, presence.ChimeModeSometimes, 9); res.Outcome != presenceApplied || res.Settings == nil || res.Settings.ChimeMode != presence.ChimeModeSometimes {
			t.Fatalf("chime mode: %+v", res)
		}
		if res := applyPresenceTone(ctx, chatID, presence.ToneWarm, 9); res.Outcome != presenceApplied || res.Settings == nil || res.Settings.Tone != presence.ToneWarm {
			t.Fatalf("tone: %+v", res)
		}
		if res := applyPresenceVoiceMatch(ctx, chatID, true, 9); res.Outcome != presenceApplied || res.Settings == nil || !res.Settings.VoiceMatch {
			t.Fatalf("voice match: %+v", res)
		}
		if res := applyPresenceChimeTopics(ctx, chatID, "football, cooking", 9); res.Outcome != presenceApplied || res.Settings == nil || strings.Join(res.Settings.ChimeTopicList(), "|") != "football|cooking" {
			t.Fatalf("chime topics: %+v", res)
		}
		res := applyPresenceCharacterCard(ctx, chatID, "We love football.\nNo politics.", 9)
		if res.Outcome != presenceApplied || res.Settings == nil || res.Settings.CharacterCard != "We love football. No politics." {
			t.Fatalf("character card: %+v", res)
		}
		// The earlier values survive the later writes.
		if res.Settings.ChimeMode != presence.ChimeModeSometimes || res.Settings.Tone != presence.ToneWarm || !res.Settings.VoiceMatch {
			t.Errorf("a later write lost an earlier value: %+v", res.Settings)
		}
		// Clearing writes the zero values.
		if res := applyPresenceChimeMode(ctx, chatID, presence.ChimeModeOff, 9); res.Settings == nil || res.Settings.ChimeMode != presence.ChimeModeOff {
			t.Fatalf("chime mode off: %+v", res)
		}
		if res := applyPresenceVoiceMatch(ctx, chatID, false, 9); res.Settings == nil || res.Settings.VoiceMatch {
			t.Fatalf("voice match off: %+v", res)
		}
	})

	t.Run("an invalid value writes nothing and reports it", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		presenceCleanup(t, chatID)
		writes := 0
		chatSwap(t, &presenceWrites.ChimeMode, func(context.Context, int64, int, int64) error { writes++; return nil })
		chatSwap(t, &presenceWrites.Tone, func(context.Context, int64, int, int64) error { writes++; return nil })
		chatSwap(t, &presenceWrites.ChimeTopics, func(context.Context, int64, string, int64) error { writes++; return nil })
		chatSwap(t, &presenceWrites.CharacterCard, func(context.Context, int64, string, int64) error { writes++; return nil })

		cases := map[string]presenceApplyResult{
			"mode 4":        applyPresenceChimeMode(ctx, chatID, 4, 1),
			"tone -1":       applyPresenceTone(ctx, chatID, -1, 1),
			"markup topics": applyPresenceChimeTopics(ctx, chatID, "<b>x</b>", 1),
			"too many":      applyPresenceChimeTopics(ctx, chatID, "a1,a2,a3,a4,a5,a6,a7,a8,a9,a10,a11", 1),
			"long card":     applyPresenceCharacterCard(ctx, chatID, strings.Repeat("x", presence.MaxCardRunes+1), 1),
		}
		for name, res := range cases {
			if res.Outcome != presenceInvalidValue {
				t.Errorf("%s: outcome %d, want invalid", name, res.Outcome)
			}
		}
		if !errors.Is(cases["markup topics"].Err, presence.ErrListInvalid) || !errors.Is(cases["too many"].Err, presence.ErrListTooMany) || !errors.Is(cases["long card"].Err, presence.ErrListTooLong) {
			t.Errorf("the refusal's reason is not returned: %v / %v / %v", cases["markup topics"].Err, cases["too many"].Err, cases["long card"].Err)
		}
		if writes != 0 {
			t.Errorf("%d writes reached the repository for invalid values", writes)
		}
	})

	t.Run("a failing write is a save failure and keeps the stored row", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		presenceCleanup(t, chatID)
		boom := errors.New("boom")
		chatSwap(t, &presenceWrites.ChimeMode, func(context.Context, int64, int, int64) error { return boom })
		chatSwap(t, &presenceWrites.Tone, func(context.Context, int64, int, int64) error { return boom })
		chatSwap(t, &presenceWrites.VoiceMatch, func(context.Context, int64, bool, int64) error { return boom })
		chatSwap(t, &presenceWrites.ChimeTopics, func(context.Context, int64, string, int64) error { return boom })
		chatSwap(t, &presenceWrites.CharacterCard, func(context.Context, int64, string, int64) error { return boom })

		for name, res := range map[string]presenceApplyResult{
			"chime mode": applyPresenceChimeMode(ctx, chatID, presence.ChimeModeRare, 1),
			"tone":       applyPresenceTone(ctx, chatID, presence.ToneFormal, 1),
			"voice":      applyPresenceVoiceMatch(ctx, chatID, true, 1),
			"topics":     applyPresenceChimeTopics(ctx, chatID, "cats", 1),
			"card":       applyPresenceCharacterCard(ctx, chatID, "hello", 1),
		} {
			if res.Outcome != presenceSaveFailed || !errors.Is(res.Err, boom) || res.Settings != nil {
				t.Errorf("%s: %+v, want a save failure with no row", name, res)
			}
		}
	})
}
