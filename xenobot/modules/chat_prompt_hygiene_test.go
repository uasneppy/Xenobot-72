//go:build testtools

package modules

import (
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

func TestPromptHygieneZeroFalsePositives(t *testing.T) {
	c := chatprompt.Chat{
		Title:         "Facility 7",
		Language:      "Ukrainian",
		Date:          "2026-12-04",
		BotUsername:   "xeno_bot",
		Tone:          1,
		Card:          "Keep replies brisk and helpful.",
		ReplyLanguage: "Ukrainian (Українська)",
	}

	// Verify static byte-stability and budget/structural invariants.
	staticChecks := []struct {
		name string
		fn   func() string
		maxB int
	}{
		{name: "ReactionStatic", fn: chatprompt.ReactionStatic, maxB: 3000},
		{name: "ReferendumStatic", fn: chatprompt.ReferendumStatic, maxB: 3000},
		{name: "InspectStatic", fn: chatprompt.InspectStatic, maxB: 3000},
		{name: "TieBreakerStatic", fn: chatprompt.TieBreakerStatic},
		{name: "MemoryStatic", fn: chatprompt.MemoryStatic},
		{name: "MemoryStaticWithFollowups", fn: chatprompt.MemoryStaticWithFollowups},
		{name: "LoreStatic", fn: chatprompt.LoreStatic},
		{name: "TranslateStatic", fn: chatprompt.TranslateStatic},
	}
	for _, tc := range staticChecks {
		first := tc.fn()
		second := tc.fn()
		if first == "" || first != second {
			t.Fatalf("%s must be non-empty and byte-identical across consecutive calls", tc.name)
		}
		if tc.maxB > 0 && len(first) >= tc.maxB {
			t.Errorf("%s length = %d bytes, want < %d", tc.name, len(first), tc.maxB)
		}
		t.Logf("%s: %d bytes", tc.name, len(first))
	}

	if got := strings.Count(chatprompt.LoreStatic(), "{"); got != 2 {
		t.Errorf("LoreStatic opening brace count = %d, want 2", got)
	}
	if strings.Contains(chatprompt.MemoryStatic(), "followups") {
		t.Error("MemoryStatic must not mention followups")
	}

	// Verify every compact guardrail constant, prompt lane, section helper, and brief kind passes lexguard.
	samples := []struct {
		name string
		text string
	}{
		{name: "CompactLexiconRule", text: chatprompt.CompactLexiconRule},
		{name: "CompactNeutralReportRule", text: chatprompt.CompactNeutralReportRule},
		{name: "CompactNoFabricationRule", text: chatprompt.CompactNoFabricationRule},
		{name: "CompactNonImitationLine", text: chatprompt.CompactNonImitationLine},
		{name: "ReactionStatic", text: chatprompt.ReactionStatic()},
		{name: "ReactionDynamic", text: chatprompt.ReactionDynamic("Facility 7", "Ukrainian", []string{"🔥", "👀"}, []string{"tempe", "cats"})},
		{name: "ReferendumStatic", text: chatprompt.ReferendumStatic()},
		{name: "InspectStatic", text: chatprompt.InspectStatic()},
		{name: "TieBreakerStatic", text: chatprompt.TieBreakerStatic()},
		{name: "MemoryStatic", text: chatprompt.MemoryStatic()},
		{name: "MemoryStaticWithFollowups", text: chatprompt.MemoryStaticWithFollowups()},
		{name: "LoreStatic", text: chatprompt.LoreStatic()},
		{name: "TranslateStatic", text: chatprompt.TranslateStatic()},
		{name: "CardBlock", text: chatprompt.CardBlock("Friendly facility banter.")},
		{name: "ToneLine(1)", text: chatprompt.ToneLine(1)},
		{name: "ToneLine(2)", text: chatprompt.ToneLine(2)},
		{name: "ToneLine(3)", text: chatprompt.ToneLine(3)},
		{name: "StyleLine", text: chatprompt.StyleLine(chatprompt.StyleStats{Entries: 80, MedianRunes: 35, LowerShare: 0.8, PunctShare: 0.2, EmojiShare: 0.25})},
		{name: "ReplyStyleLine(short)", text: chatprompt.ReplyStyleLine(chatprompt.StyleStats{Entries: 80, MedianRunes: 15})},
		{name: "ReplyStyleLine(long)", text: chatprompt.ReplyStyleLine(chatprompt.StyleStats{Entries: 80, MedianRunes: 120})},
		{name: "ChimeDynamic(message)", text: chatprompt.ChimeDynamic(c, chatprompt.ChimeMessage)},
		{name: "ChimeDynamic(question)", text: chatprompt.ChimeDynamic(c, chatprompt.ChimeQuestion)},
		{name: "ChimeUser", text: chatprompt.ChimeUser([]chatprompt.Turn{{Name: "Olena", Text: "Hello"}}, nil, chatprompt.Turn{Name: "Taras", Text: "How are rations?"}, chatprompt.ChimeMessage, 0)},
		{name: "ChimeUserWithMedia", text: chatprompt.ChimeUserWithMedia("Facility 7", "Ukrainian", "Taras", "look at this cat", "photo", true, []string{"cats"}, []string{"Olena: Hello"})},
		{name: "ChimeUserWithMediaNoMedia", text: chatprompt.ChimeUserWithMediaNoMedia("Facility 7", "Ukrainian", "Taras", "look at this cat", "photo", false, nil, nil)},
		{name: "ChimeMediaDropNote", text: chatprompt.ChimeMediaDropNote([]string{"laugh", "hype"})},
		{name: "FollowupDynamic", text: chatprompt.FollowupDynamic(c)},
		{name: "FollowupUser", text: chatprompt.FollowupUser("has a driving test", "2026-12-04", "2026-12-05")},
		{name: "RitualUser(morning)", text: chatprompt.RitualUser(chatprompt.RitualMorning)},
		{name: "RitualUser(night)", text: chatprompt.RitualUser(chatprompt.RitualNight)},
		{name: "RitualUserWithContext", text: chatprompt.RitualUserWithContext(chatprompt.RitualMorning, "Facility 7", "Ukrainian", "Monday", []string{"Fridays are quiz night"}, []string{"tea", "board games"})},
		{name: "DigestSystem", text: chatprompt.DigestSystem("Xenobot-72")},
		{name: "DigestUser", text: chatprompt.DigestUser("Facility 7", "Ukrainian", []chatprompt.DigestDay{{Lines: []string{"Olena: Morning check"}}}, []string{"Fridays are quiz night"})},
		{name: "User", text: chatprompt.User([]chatprompt.Turn{{Name: "Olena", Text: "Good morning"}, {Name: "Taras", Text: "Hi", To: "Olena", LeftOut: 2, RepliedTo: true}}, nil, chatprompt.Turn{Name: "Olena", Text: "Status?"})},
		{name: "UserWithMemory", text: chatprompt.UserWithMemory([]string{"Likes green tea"}, "USER")},
		{name: "UserWithLore", text: chatprompt.UserWithLore([]string{"Fridays are quiz night"}, "USER")},
		{name: "chatBriefShort", text: chatBriefInstruction(chatBriefShort)},
		{name: "chatBriefLong", text: chatBriefInstruction(chatBriefLong)},
		{name: "chatBriefJudge", text: chatBriefInstruction(chatBriefJudge)},
		{name: "Dynamic(TrustTrusted)", text: chatprompt.Dynamic(func() chatprompt.Chat { tc := c; tc.SpeakerTrust = chatprompt.TrustTrusted; return tc }())},
		{name: "Dynamic(TrustUntrusted)", text: chatprompt.Dynamic(func() chatprompt.Chat { tc := c; tc.SpeakerTrust = chatprompt.TrustUntrusted; return tc }())},
		{name: "ActiveFloorNote", text: chatprompt.ActiveFloorNote},
	}

	for _, tc := range samples {
		if tc.text == "" {
			t.Errorf("%s rendered empty string", tc.name)
			continue
		}
		if res := lexguard.Check(tc.text); res.Blocked {
			t.Errorf("%s tripped lexguard: cat=%s tier=%s", tc.name, res.Category, res.Tier)
		}
		if strings.HasPrefix(tc.name, "chatBrief") || strings.HasPrefix(tc.name, "Compact") {
			t.Logf("%s: %d bytes", tc.name, len(tc.text))
		}
	}
}
