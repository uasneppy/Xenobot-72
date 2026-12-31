package modules

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/disabling"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reactions"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// featuresKeysOf is the locale keys of lines, in order.
func featuresKeysOf(lines []featuresLine) []string {
	keys := make([]string, 0, len(lines))
	for _, line := range lines {
		keys = append(keys, line.key)
	}
	return keys
}

// featuresAIState is a state with the owner's Conversations and Message log on and a provider this server runs.
func featuresAIState(mutate func(*featuresState)) featuresState {
	state := featuresState{providerOK: true}
	state.conv.Enabled = true
	state.conv.LogEnabled = true
	if mutate != nil {
		mutate(&state)
	}
	return state
}

// TestFeaturesLines holds the pure judgement of the card: only what is on, in catalog order, nothing for an AI
// feature without the owner's switch, nothing for a disabled command's line, and no archive line without a target.
func TestFeaturesLines(t *testing.T) {
	cases := []struct {
		name  string
		state featuresState
		want  []string
	}{
		{"everything off", featuresState{}, nil},
		{"conversations only", featuresAIState(func(s *featuresState) { s.conv.LogEnabled = false }), []string{"features_line_chat"}},
		{"conversations with no provider here", featuresAIState(func(s *featuresState) { s.providerOK = false }), nil},
		{"log needs its own switch", featuresAIState(func(s *featuresState) { s.conv.LogEnabled = false; s.pres.WeeklyDigest = true }), []string{"features_line_chat"}},
		{"log features", featuresAIState(func(s *featuresState) { s.pres.WeeklyDigest = true; s.pres.ReactTranslate = true }), []string{"features_line_chat", "features_line_briefs", "features_line_translate", "features_line_digest"}},
		{"daily memory", featuresAIState(func(s *featuresState) { s.conv.MemoriesEnabled, s.conv.DaysEnabled = true, true }), []string{"features_line_chat", "features_line_briefs", "features_line_memories", "features_line_days"}},
		{"daily memory needs every switch", featuresAIState(func(s *featuresState) { s.conv.DaysEnabled = true }), []string{"features_line_chat", "features_line_briefs"}},
		{"referendum on", featuresAIState(func(s *featuresState) { s.conv.LogEnabled = false; s.pres.ReferendumEnabled = true }), []string{"features_line_chat", "features_line_referendum"}},
		{"referendum disabled in the group", featuresAIState(func(s *featuresState) {
			s.conv.LogEnabled = false
			s.pres.ReferendumEnabled = true
			s.disabled = map[string]bool{"referendum": true}
		}), []string{"features_line_chat"}},
		{"ask disabled hides the talk line", featuresAIState(func(s *featuresState) { s.conv.LogEnabled = false; s.disabled = map[string]bool{"ask": true} }), nil},
		{"referendum without conversations", featuresState{providerOK: true, pres: presence.Settings{ReferendumEnabled: true}}, nil},
		{"holidays", featuresAIState(func(s *featuresState) { s.pres.HolidaysEnabled, s.pres.HolidayCountry = true, "ua" }), []string{"features_line_chat", "features_line_briefs", "features_line_holidays"}},
		{"holidays without a country", featuresAIState(func(s *featuresState) { s.pres.HolidaysEnabled = true }), []string{"features_line_chat", "features_line_briefs"}},
		{"birthdays", featuresState{pres: presence.Settings{BirthdaysEnabled: true}}, []string{"features_line_birthdays"}},
		{"birthdays disabled in the group", featuresState{pres: presence.Settings{BirthdaysEnabled: true}, disabled: map[string]bool{"birthday": true}}, nil},
		{"milestones and welcome-backs", featuresState{pres: presence.Settings{MilestonesEnabled: true, WelcomeBackEnabled: true}}, []string{"features_line_milestones", "features_line_welcomeback"}},
		{"archive without a target", featuresState{pres: presence.Settings{ArchiveEnabled: true, ReactHighlight: true}}, nil},
		{"archive with a target", featuresState{pres: presence.Settings{ArchiveEnabled: true, ArchiveChatID: -1001}}, []string{"features_line_archive"}},
		{"highlight needs the archive", featuresState{pres: presence.Settings{ArchiveEnabled: true, ArchiveChatID: -1001, ReactHighlight: true}}, []string{"features_line_archive", "features_line_highlight"}},
		{"static reactions", featuresState{staticReactions: 3}, []string{"features_line_reactions"}},
		{"greetings", featuresState{welcome: true, goodbye: true}, []string{"features_line_welcome", "features_line_goodbye"}},
		{"social switches in catalog order", featuresState{pres: presence.Settings{CatStickerEnabled: true, ConsensusEnabled: true, ReactRemind: true}}, []string{"features_line_consensus", "features_line_cat", "features_line_remind"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := featuresKeysOf(featuresLines(c.state))
			if !slices.Equal(got, c.want) {
				t.Fatalf("lines = %v, want %v", got, c.want)
			}
		})
	}

	t.Run("reactions carry the count", func(t *testing.T) {
		lines := featuresLines(featuresState{staticReactions: 3})
		if len(lines) != 1 || lines[0].params["n"] != 3 {
			t.Fatalf("lines = %+v, want one line with n = 3", lines)
		}
	})

	t.Run("every entry on comes out once, in catalog order", func(t *testing.T) {
		all := featuresAIState(func(s *featuresState) {
			s.conv.MemoriesEnabled = true
			s.conv.DaysEnabled = true
			s.staticReactions = 4
			s.welcome, s.goodbye = true, true
			s.pres = presence.Settings{
				VocativeEnabled: true, ActiveFloor: true, PMBriefReact: true, ChimeMode: presence.ChimeModeOften,
				AIReactMode: presence.AIReactModeLow, LoreEnabled: true, ReferendumEnabled: true, InspectEnabled: true,
				ReactTranslate: true, MediaBanter: true, RitualMorning: true, WeeklyDigest: true, ConsensusEnabled: true,
				CatStickerEnabled: true, ArchiveEnabled: true, ArchiveChatID: -1001, ReactHighlight: true, ReactRemind: true,
				BirthdaysEnabled: true, MilestonesEnabled: true, WelcomeBackEnabled: true,
				HolidaysEnabled: true, HolidayCountry: "ua",
			}
		})
		var want []string
		for _, entry := range featuresCatalog {
			want = append(want, entry.key)
		}
		if got := featuresKeysOf(featuresLines(all)); !slices.Equal(got, want) {
			t.Fatalf("lines = %v, want every catalog key %v", got, want)
		}
	})
}

// featuresResetPresence deletes the group's presence row and drops its cache key, so one subtest's switches never
// reach the next.
func featuresResetPresence(chatID int64) {
	db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatPresence{})
	cache.DeleteCache(presence.CacheKey(chatID))
}

// featuresCard is the card text for the keys, the way the group's language (Ukrainian by default) renders it.
func featuresCard(t *testing.T, chatID int64, keys ...string) string {
	t.Helper()
	parts := []string{chatCannedTextWith(chatID, "features_title", nil), ""}
	for _, key := range keys {
		line := chatCannedTextWith(chatID, key, nil)
		if line == "" {
			t.Fatalf("no text for %s", key)
		}
		parts = append(parts, "• "+line)
	}
	parts = append(parts, "", chatCannedTextWith(chatID, "features_hint", nil))
	return strings.Join(parts, "\n")
}

// TestFeaturesCommand drives /features through the real dispatcher on one environment: the card lists only what is
// on, never an archive ID, a Staff Group and a private chat get neutral answers with nothing read, the cooldown is
// 15 s per group and fails open without Redis, a failed read is features_unavailable and a disabled /features ends
// at the check.
func TestFeaturesCommand(t *testing.T) {
	env := newChatEnv(t)
	LoadPresence(env.dispatcher)
	presenceCleanup(t, env.chatID)
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })
	chatSwap(t, &featuresCooldown, time.Duration(0))
	ctx := context.Background()
	asker := env.member("Alice")

	reads := map[string]int{}
	convSeam, rulesSeam, disabledSeam, presSeam := featuresConvLookup, featuresReactionRules, featuresDisabled, presenceSettingsGet
	chatSwap(t, &featuresConvLookup, func(c context.Context, id int64) (chatconv.Settings, error) {
		reads["conv"]++
		return convSeam(c, id)
	})
	chatSwap(t, &featuresReactionRules, func(c context.Context, id int64) ([]reactions.Rule, error) {
		reads["rules"]++
		return rulesSeam(c, id)
	})
	chatSwap(t, &featuresGreetings, func(c context.Context, id int64) (*models.GreetingSettings, error) {
		reads["greetings"]++
		return &models.GreetingSettings{
			WelcomeSettings: &models.WelcomeSettings{ShouldWelcome: true},
			GoodbyeSettings: &models.GoodbyeSettings{ShouldGoodbye: true},
		}, nil
	})
	chatSwap(t, &featuresDisabled, func(c context.Context, id int64) []string {
		reads["disabled"]++
		return disabledSeam(c, id)
	})
	chatSwap(t, &presenceSettingsGet, func(c context.Context, id int64) (presence.Settings, error) {
		reads["presence"]++
		return presSeam(c, id)
	})

	ask := func() { env.deliver(env.commandMessage(asker, "/features", nil)) }
	sentCount := func() int { return len(env.sendsTo(env.chatID)) }
	lastText := func() string {
		sent := env.sendsTo(env.chatID)
		if len(sent) == 0 {
			t.Fatalf("nothing was sent")
		}
		return sent[len(sent)-1]
	}
	resetReads := func() {
		for k := range reads {
			delete(reads, k)
		}
	}

	if err := chatconv.SetEnabled(ctx, env.chatID, false, 1); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if err := presence.SetConsensusEnabled(ctx, env.chatID, true, 1); err != nil {
		t.Fatalf("SetConsensusEnabled: %v", err)
	}
	if err := presence.SetBirthdaysEnabled(ctx, env.chatID, true, 1); err != nil {
		t.Fatalf("SetBirthdaysEnabled: %v", err)
	}

	t.Run("the card lists what is on and nothing else", func(t *testing.T) {
		ask()
		if sentCount() != 1 {
			t.Fatalf("sends = %v, want one", env.sendsTo(env.chatID))
		}
		want := featuresCard(t, env.chatID, "features_line_consensus", "features_line_birthdays", "features_line_welcome", "features_line_goodbye")
		if got := lastText(); got != want {
			t.Fatalf("card:\n%s\nwant:\n%s", got, want)
		}
		call := env.client.callsFor("sendMessage")[len(env.client.callsFor("sendMessage"))-1]
		if reply := chatReplyTo(t, call.Params); reply.MessageId == 0 {
			t.Fatalf("the card is not a reply to the command: %+v", call.Params)
		}
		if call.Params["parse_mode"] != "HTML" {
			t.Fatalf("parse_mode = %v, want HTML", call.Params["parse_mode"])
		}
	})

	t.Run("a linked archive never shows its IDs", func(t *testing.T) {
		if err := presence.SetArchiveTarget(ctx, env.chatID, -1004455667788, 98765, 1); err != nil {
			t.Fatalf("SetArchiveTarget: %v", err)
		}
		before := sentCount()
		ask()
		if sentCount() != before+1 {
			t.Fatalf("no card was sent")
		}
		got := lastText()
		archive := chatCannedTextWith(env.chatID, "features_line_archive", nil)
		if !strings.Contains(got, archive) {
			t.Fatalf("the archive line is missing:\n%s", got)
		}
		for _, secret := range []string{"4455667788", "98765"} {
			if strings.Contains(got, secret) {
				t.Fatalf("the card shows the archive's ID %s:\n%s", secret, got)
			}
		}
	})

	t.Run("a Staff Group gets the neutral answer with nothing read", func(t *testing.T) {
		chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: env.chatID} })
		resetReads()
		before := sentCount()
		ask()
		if sentCount() != before+1 || lastText() != chatCanned(t, "features_none") {
			t.Fatalf("answer = %q, want features_none", lastText())
		}
		if len(reads) != 0 {
			t.Fatalf("a Staff Group read state: %v", reads)
		}
	})

	t.Run("a private chat is told to ask in a group", func(t *testing.T) {
		msg := env.commandMessage(asker, "/features", nil)
		msg.Chat = gotgbot.Chat{Id: asker.Id, Type: "private"}
		resetReads()
		env.deliver(msg)
		sent := env.sendsTo(asker.Id)
		if len(sent) != 1 || strings.TrimSpace(sent[0]) == "" {
			t.Fatalf("private sends = %v, want one answer", sent)
		}
		if len(reads) != 0 {
			t.Fatalf("a private chat read state: %v", reads)
		}
		if strings.Contains(sent[0], "4455667788") {
			t.Fatalf("a private answer names the archive: %s", sent[0])
		}
	})

	t.Run("nothing on is features_none", func(t *testing.T) {
		featuresResetPresence(env.chatID)
		chatSwap(t, &featuresGreetings, func(context.Context, int64) (*models.GreetingSettings, error) {
			return &models.GreetingSettings{
				WelcomeSettings: &models.WelcomeSettings{ShouldWelcome: false},
				GoodbyeSettings: &models.GoodbyeSettings{ShouldGoodbye: false},
			}, nil
		})
		before := sentCount()
		ask()
		if sentCount() != before+1 || lastText() != chatCanned(t, "features_none") {
			t.Fatalf("answer = %q, want features_none", lastText())
		}
	})

	t.Run("a failed read is features_unavailable", func(t *testing.T) {
		chatSwap(t, &presenceSettingsGet, func(context.Context, int64) (presence.Settings, error) {
			return presence.Settings{}, errors.New("sentinel database fault")
		})
		before := sentCount()
		ask()
		if sentCount() != before+1 {
			t.Fatalf("no answer to a failed read")
		}
		got := lastText()
		if got != chatCanned(t, "features_unavailable") || strings.Contains(got, "sentinel") {
			t.Fatalf("answer = %q, want features_unavailable", got)
		}
	})

	t.Run("a birthday command the group disabled drops its line", func(t *testing.T) {
		featuresResetPresence(env.chatID)
		if err := presence.SetBirthdaysEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		if err := disabling.DisableCMD(env.chatID, "birthday"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = disabling.EnableCMD(env.chatID, "birthday") })
		ask()
		if got := lastText(); strings.Contains(got, chatCannedTextWith(env.chatID, "features_line_birthdays", nil)) {
			t.Fatalf("a disabled /birthday is still advertised:\n%s", got)
		}
	})

	t.Run("a second /features inside the cooldown sends nothing", func(t *testing.T) {
		chatSwap(t, &featuresCooldown, 15*time.Second)
		before := sentCount()
		ask()
		if sentCount() != before+1 {
			t.Fatalf("the first /features was not answered")
		}
		ask()
		if sentCount() != before+1 {
			t.Fatalf("a second /features inside the cooldown was answered")
		}
		env.mr.FastForward(15*time.Second + time.Second)
		ask()
		if sentCount() != before+2 {
			t.Fatalf("/features after the cooldown was not answered")
		}
	})

	t.Run("without Redis the cooldown fails open", func(t *testing.T) {
		chatSwap(t, &featuresCooldown, 15*time.Second)
		chatSwap(t, &chatRedisClient, func() *redis.Client { return nil })
		before := sentCount()
		ask()
		ask()
		if sentCount() != before+2 {
			t.Fatalf("without Redis /features answered %d of 2", sentCount()-before)
		}
	})

	t.Run("a disabled /features ends at the check", func(t *testing.T) {
		if err := disabling.DisableCMD(env.chatID, "features"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = disabling.EnableCMD(env.chatID, "features") })
		resetReads()
		before := sentCount()
		ask()
		if sentCount() != before {
			t.Fatalf("a disabled /features answered: %q", lastText())
		}
		if len(reads) != 0 {
			t.Fatalf("a disabled /features read state: %v", reads)
		}
	})
}

// TestFeaturesCardFitsEveryLocale renders the fullest card, every catalog entry on with the reactions count at 100,
// in each of the 8 languages: at most 3800 UTF-16 units and no unfilled placeholder.
func TestFeaturesCardFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	var lines []featuresLine
	for _, entry := range featuresCatalog {
		line := featuresLine{key: entry.key}
		if entry.key == "features_line_reactions" {
			line.params = i18n.TranslationParams{"n": 100}
		}
		lines = append(lines, line)
	}
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		t.Run(code, func(t *testing.T) {
			text := featuresCardText(i18n.MustNewTranslator(code), lines)
			if text == "" {
				t.Fatalf("no card in %s", code)
			}
			if units := chatUTF16Len(text); units > 3800 {
				t.Fatalf("%s card has %d UTF-16 units, limit 3800", code, units)
			}
			if strings.ContainsAny(text, "{}") {
				t.Fatalf("%s card has an unfilled placeholder:\n%s", code, text)
			}
			if got := strings.Count(text, "• "); got != len(lines) {
				t.Fatalf("%s card has %d lines, want %d", code, got, len(lines))
			}
		})
	}
}
