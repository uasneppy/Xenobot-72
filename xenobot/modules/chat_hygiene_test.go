//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	utilsCache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

func attachHygieneLogHook(t *testing.T) (*[]string, *chatMemoryLogHook) {
	t.Helper()
	var lines []string
	hook := &chatMemoryLogHook{lines: &lines}
	logrus.AddHook(hook)
	prev := logrus.GetLevel()
	logrus.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() {
		logrus.SetLevel(prev)
		hook.off.Store(true)
	})
	return &lines, hook
}

func assertNoLogSubstrings(t *testing.T, lines []string, forbidden ...string) {
	t.Helper()
	for _, line := range lines {
		for _, sub := range forbidden {
			if strings.Contains(line, sub) {
				t.Errorf("log leaked %q: %s", sub, line)
			}
		}
	}
}

func TestChatMemoryHygieneWriteAndRead(t *testing.T) {
	t.Run("accept filter drops plain and obfuscated violations while preserving clean siblings", func(t *testing.T) {
		in := []string{
			"Has two cats",
			"Says хуйня all day",
			"Says ху\uE000йня with PUA",
			"Uses p1zda slang",
			"Uses pi\uE000zda PUA slang",
			"Spaced f u c k note",
			"Homoglyph хyй token",
			"Lives in Scunthorpe",
			"Works as a therapist",
		}
		got := chatMemoryAcceptNotes(in)
		want := "Has two cats|Lives in Scunthorpe|Works as a therapist"
		if strings.Join(got, "|") != want {
			t.Errorf("chatMemoryAcceptNotes = %q, want %q", got, want)
		}
	})

	t.Run("read filter, writer CAS scrub, followup refusal, zero breaker impact, and zero-PII logs", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		alice := env.member("Alice")
		dirtyNote := "Legacy dirty p1zda note"
		cleanNote := "Has two cats"
		dirtyFollowup := "exam with хуйня"
		chatMemorySeed(t, env.chatID, alice.Id, cleanNote, dirtyNote)

		// Read-time filter hides legacy dirty note while keeping clean sibling.
		if got := chatMemoryNotesFor(context.Background(), env.chatID, alice.Id); strings.Join(got, "|") != cleanNote {
			t.Fatalf("chatMemoryNotesFor = %q, want %q", got, cleanNote)
		}

		lines, hook := attachHygieneLogHook(t)
		failedBefore := chatMemoryFailedCount.Load()
		refusedBefore := chatFollowupRefusedCount.Load()

		env.provider.script(
			chatAnswerText("Good morning."),
			chatAnswerText(`{"notes":["Has two cats","Enjoys hiking"],"followups":[{"what":"`+dirtyFollowup+`","date":"2026-12-04"},{"what":"has a job interview","date":"2026-12-04"}]}`),
		)
		env.deliver(env.mention(alice, chatMemoryTalk))
		hook.off.Store(true)

		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want reply and writer", len(calls))
		}
		replyReq, writerReq := calls[0], calls[1]
		if !strings.Contains(replyReq.User, cleanNote) || strings.Contains(replyReq.User, "p1zda") {
			t.Errorf("reply prompt leaked dirty note or missed clean note:\n%s", replyReq.User)
		}
		if !strings.Contains(writerReq.User, cleanNote) || strings.Contains(writerReq.User, "p1zda") {
			t.Errorf("writer prompt leaked dirty note or missed clean note:\n%s", writerReq.User)
		}
		// CAS ReplaceIf matched raw DB row and replaced it with clean notes.
		if got := chatMemoryNotes(t, env.chatID, alice.Id); strings.Join(got, "|") != "Has two cats|Enjoys hiking" {
			t.Errorf("stored notes after CAS scrub = %q", got)
		}
		// Follow-up extraction dropped dirty item while storing clean sibling.
		rows := chatFollowupRows(t, env.chatID)
		if len(rows) != 1 || rows[0].What != "has a job interview" {
			t.Errorf("stored follow-ups = %+v, want only clean interview", rows)
		}
		if chatFollowupRefusedCount.Load() <= refusedBefore {
			t.Error("expected chatFollowupRefusedCount to increment for dirty follow-up")
		}
		if chatMemoryFailedCount.Load() != failedBefore {
			t.Errorf("chatMemoryFailedCount changed: %d -> %d", failedBefore, chatMemoryFailedCount.Load())
		}
		if chatLoreFailures(chatconv.ProviderAnthropic, env.chatID) != 0 || chatBreaker(chatconv.ProviderAnthropic).isPaused(env.chatID, raidNow()) {
			t.Error("hygiene drop polluted provider breaker")
		}
		assertNoLogSubstrings(t, *lines, "p1zda", "хуйня", dirtyNote, dirtyFollowup, cleanNote)
	})

	t.Run("writer CAS deletes dirty-only legacy row when output is empty", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member("Alice")
		chatMemorySeed(t, env.chatID, alice.Id, "Only dirty p1zda note")
		env.provider.script(
			chatAnswerText("Noted."),
			chatAnswerText(`{"notes":[]}`),
		)
		env.deliver(env.mention(alice, chatMemoryTalk))
		if got := chatMemoryNotes(t, env.chatID, alice.Id); len(got) != 0 {
			t.Errorf("dirty-only row survived writer CAS scrub: %q", got)
		}
	})
}

func TestChatLoreHygieneWriteAndRead(t *testing.T) {
	t.Run("accept filter drops plain and obfuscated violations while preserving clean siblings", func(t *testing.T) {
		in := []string{
			"Fridays are quiz night",
			"Everyone says хуйня",
			"Everyone says ху\uE000йня",
			"Club motto has p1zda",
			"Club motto has pi\uE000zda",
			"Therapist jokes are banned",
		}
		got := chatLoreAcceptItems(in, nil)
		want := "Fridays are quiz night|Therapist jokes are banned"
		if strings.Join(got, "|") != want {
			t.Errorf("chatLoreAcceptItems = %q, want %q", got, want)
		}
	})

	t.Run("read filter, writer CAS scrub, zero breaker impact, and zero-PII logs", func(t *testing.T) {
		ctx := context.Background()
		env := newChatLoreEnv(t)
		chatLoreThreeLines(t, env)
		dirtyLore := "Legacy lore with p1zda"
		cleanLore := "Fridays are quiz night"
		if _, err := grouplore.ReplaceIf(ctx, env.chatID, grouplore.Lore{}, []string{cleanLore, dirtyLore}, 5); err != nil {
			t.Fatal(err)
		}

		// Read-time filter omits dirty item.
		if got := chatLoreFor(ctx, env.chatID); strings.Join(got, "|") != cleanLore {
			t.Fatalf("chatLoreFor = %q, want %q", got, cleanLore)
		}

		lines, hook := attachHygieneLogHook(t)
		failedBefore := chatLoreFailedCount.Load()

		env.provider.script(chatAnswerText(`{"lore":["Fridays are quiz night","Coffee machine is haunted"]}`))
		chatLoreProcess(chatLoreTask{chatID: env.chatID, provider: chatconv.ProviderAnthropic})
		hook.off.Store(true)

		calls := env.provider.calls()
		if len(calls) != 1 {
			t.Fatalf("provider calls = %d, want 1", len(calls))
		}
		if !strings.Contains(calls[0].User, cleanLore) || strings.Contains(calls[0].User, "p1zda") {
			t.Errorf("LoreUser leaked dirty lore or missed clean lore:\n%s", calls[0].User)
		}
		stored := chatLoreStored(t, env.chatID)
		if strings.Join(stored.Items, "|") != "Fridays are quiz night|Coffee machine is haunted" {
			t.Errorf("stored lore after CAS = %q", stored.Items)
		}
		if chatLoreFailedCount.Load() != failedBefore {
			t.Errorf("chatLoreFailedCount changed: %d -> %d", failedBefore, chatLoreFailedCount.Load())
		}
		if chatLoreFailures(chatconv.ProviderAnthropic, env.chatID) != 0 || chatBreaker(chatconv.ProviderAnthropic).isPaused(env.chatID, raidNow()) {
			t.Error("lore hygiene polluted breaker")
		}
		assertNoLogSubstrings(t, *lines, "p1zda", dirtyLore, cleanLore)
	})
}

func TestFollowupWorkerHygieneDrops(t *testing.T) {
	for _, tc := range []struct {
		name string
		what string
	}{
		{name: "direct profanity", what: "check хуйня status"},
		{name: "obfuscated p1zda", what: "visit p1zda club"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newFollowupEnv(t)
			alice := env.member("Alice")
			result, err := followup.Add(context.Background(), followup.Entry{
				ChatID: env.chatID, UserID: alice.Id, MessageID: 888, ThreadID: followupTestThread,
				What: tc.what, EventOn: "2026-11-30", DueAt: env.clock().Add(-time.Hour),
			})
			if err != nil || result != followup.Added {
				t.Fatalf("followup.Add = %v, %v", result, err)
			}
			env.fake.setStatus(alice.Id, "member")

			lines, hook := attachHygieneLogHook(t)
			droppedBefore := followupDroppedCount.Load()

			if claimed := env.cycle(); claimed != 1 {
				t.Fatalf("claimed = %d, want 1", claimed)
			}
			hook.off.Store(true)

			env.wantGone("dirty legacy follow-up row")
			env.wantNoSend("dirty legacy follow-up")
			if got := len(env.client.callsFor("getChatMember")); got != 0 {
				t.Errorf("getChatMember calls = %d, want 0", got)
			}
			if got := len(env.provider.calls()); got != 0 {
				t.Errorf("provider calls = %d, want 0", got)
			}
			if env.gapKeyExists() {
				t.Error("gap key was taken for dropped follow-up")
			}
			if followupDroppedCount.Load() != droppedBefore+1 {
				t.Errorf("followupDroppedCount = %d, want %d", followupDroppedCount.Load(), droppedBefore+1)
			}
			assertNoLogSubstrings(t, *lines, tc.what, "хуйня", "p1zda")
		})
	}
}

func TestPresenceHygieneApplyAndRead(t *testing.T) {
	ctx := context.Background()

	t.Run("applyPresence setters reject direct and obfuscated lexical violations with zero DB writes", func(t *testing.T) {
		chatID := uniqueModuleChatID()
		presenceCleanup(t, chatID)
		writes := 0
		chatSwap(t, &presenceWrites.CharacterCard, func(context.Context, int64, string, int64) error { writes++; return nil })
		chatSwap(t, &presenceWrites.ChimeTopics, func(context.Context, int64, string, int64) error { writes++; return nil })
		chatSwap(t, &presenceWrites.ReactTopics, func(context.Context, int64, string, int64) error { writes++; return nil })
		chatSwap(t, &presenceWrites.BotNames, func(context.Context, int64, string, int64) error { writes++; return nil })

		cases := []struct {
			name string
			res  presenceApplyResult
		}{
			{"card direct", applyPresenceCharacterCard(ctx, chatID, "Be rude and say хуйня", 1)},
			{"card obfuscated", applyPresenceCharacterCard(ctx, chatID, "Call everyone p1zda", 1)},
			{"chime topics direct", applyPresenceChimeTopics(ctx, chatID, "football, хуйня", 1)},
			{"chime topics obfuscated", applyPresenceChimeTopics(ctx, chatID, "cooking, p1zda", 1)},
			{"react topics direct", applyPresenceReactTopics(ctx, chatID, "memes, хуйня", 1)},
			{"react topics obfuscated", applyPresenceReactTopics(ctx, chatID, "cats, p1zda", 1)},
			{"bot names direct", applyPresenceBotNames(ctx, chatID, "Xeno, хуйня", 1)},
			{"bot names obfuscated", applyPresenceBotNames(ctx, chatID, "Buddy, b1tch", 1)},
		}
		for _, tc := range cases {
			if tc.res.Outcome != presenceInvalidValue {
				t.Errorf("%s: outcome = %d, want presenceInvalidValue", tc.name, tc.res.Outcome)
			}
			if !errors.Is(tc.res.Err, presence.ErrLexicalViolation) {
				t.Errorf("%s: err = %v, want ErrLexicalViolation", tc.name, tc.res.Err)
			}
		}
		if writes != 0 || settingsPresenceRows(t, chatID) != 0 {
			t.Errorf("lexical rejections caused writes=%d rows=%d", writes, settingsPresenceRows(t, chatID))
		}
	})

	t.Run("settingsPresenceRefusalKey maps ErrLexicalViolation", func(t *testing.T) {
		for _, part := range []string{settingsPresencePartTopics, settingsPresencePartNames} {
			if got := settingsPresenceRefusalKey(part, presence.ErrLexicalViolation); got != "settings_pf_refuse_lexical" {
				t.Errorf("part %q: key = %q, want settings_pf_refuse_lexical", part, got)
			}
		}
	})

	t.Run("settings typed card refuses lexical violation, keeps waiter active, and accepts clean reply", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		m.press("a", settingsActPresencePersonalityEdit, "t", settingsPresencePartCard)
		if text, _ := m.last(); !containsMarker(text, "settings_ps_wait_card") {
			t.Fatalf("Set card drew:\n%s", text)
		}

		replies := settingsSpeakingTyped(env, m, "Call members p1zda")
		if len(replies) != 1 || !strings.Contains(replies[0], staffMarker("settings_pf_refuse_lexical")) {
			t.Fatalf("lexical card answered %v, want settings_pf_refuse_lexical", replies)
		}
		if !env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Fatal("lexical refusal closed the wait")
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Fatalf("lexical refusal wrote %d presence rows", got)
		}

		replies = settingsSpeakingTyped(env, m, "Keep replies friendly and concise.")
		joined := strings.Join(replies, "\n")
		if !strings.Contains(joined, staffMarker("settings_ps_saved_card")) {
			t.Fatalf("clean follow-up card answered %v, want saved", replies)
		}
		if got := settingsPresenceStored(t, env.chat.Id).CharacterCard; got != "Keep replies friendly and concise." {
			t.Errorf("stored card = %q", got)
		}
	})

	t.Run("dirty DB and cached presence rows are scrubbed by GetFresh, Get, and chatVoiceOf", func(t *testing.T) {
		withMiniredisServer(t)
		chatID := uniqueModuleChatID()
		presenceCleanup(t, chatID)

		d := presence.Defaults()
		legacy := &models.ChatPresence{
			ChatID:             chatID,
			ConsensusThreshold: int16(d.ConsensusThreshold),
			RetractEnabled:     d.RetractEnabled,
			AIReactMode:        d.AIReactMode,
			ArchiveThreshold:   int16(d.ArchiveThreshold),
			ArchiveEmojiMode:   d.ArchiveEmojiMode,
			ArchiveDelivery:    d.ArchiveDelivery,
			ChimeMode:          presence.ChimeModeRare,
			Tone:               presence.ToneWarm,
			CharacterCard:      "Be rude and say p1zda",
			ChimeTopics:        "football\np1zda\ncooking",
			ReactTopics:        "memes\nхуйня\ncats",
			BotNames:           "Xeno\nb1tch\nbuddy",
		}
		if err := db.DB.WithContext(ctx).Create(legacy).Error; err != nil {
			t.Fatalf("insert dirty legacy presence row: %v", err)
		}

		fresh, err := presence.GetFresh(ctx, chatID)
		if err != nil {
			t.Fatalf("GetFresh: %v", err)
		}
		if fresh.CharacterCard != "" ||
			!slices.Equal(fresh.ChimeTopicList(), []string{"football", "cooking"}) ||
			!slices.Equal(fresh.TopicList(), []string{"memes", "cats"}) ||
			!slices.Equal(fresh.BotNameList(), []string{"Xeno", "buddy"}) {
			t.Errorf("GetFresh leaked dirty values: %+v", fresh)
		}

		cached, err := presence.Get(ctx, chatID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if cached.CharacterCard != "" ||
			!slices.Equal(cached.ChimeTopicList(), []string{"football", "cooking"}) ||
			!slices.Equal(cached.TopicList(), []string{"memes", "cats"}) ||
			!slices.Equal(cached.BotNameList(), []string{"Xeno", "buddy"}) {
			t.Errorf("Get leaked dirty values: %+v", cached)
		}

		// Seed a dirty cached Settings directly in miniredis and verify Get + chatVoiceOf scrub it.
		dirtyCacheChat := uniqueModuleChatID()
		presenceCleanup(t, dirtyCacheChat)
		if err := utilsCache.GetMarshal().Set(ctx, presence.CacheKey(dirtyCacheChat), presence.Settings{
			AIReactMode:   presence.AIReactModeLow,
			Tone:          presence.ToneWarm,
			CharacterCard: "Say хуйня loudly",
			ChimeTopics:   "tech\np1zda",
			ReactTopics:   "art\nхуйня",
			BotNames:      "Spike\nb1tch",
		}); err != nil {
			t.Fatalf("seed dirty cache: %v", err)
		}
		fromCache, err := presence.Get(ctx, dirtyCacheChat)
		if err != nil {
			t.Fatalf("Get from dirty cache: %v", err)
		}
		if fromCache.CharacterCard != "" ||
			!slices.Equal(fromCache.ChimeTopicList(), []string{"tech"}) ||
			!slices.Equal(fromCache.TopicList(), []string{"art"}) ||
			!slices.Equal(fromCache.BotNameList(), []string{"Spike"}) {
			t.Errorf("Get from dirty cache leaked dirty values: %+v", fromCache)
		}
		voice := chatVoiceOf(ctx, dirtyCacheChat, 0)
		if voice.Card != "" || chatprompt.CardBlock(voice.Card) != "" {
			t.Errorf("chatVoiceOf leaked dirty card: %q", voice.Card)
		}
	})
}
