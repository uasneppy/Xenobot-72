//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// settingsSpeakingOwner sets the owner's Conversations and Message log switches of the env's group and a
// configured provider, the two facts the page's gates read.
func settingsSpeakingOwner(t *testing.T, env *settingsListEnv, conversations, log bool) {
	t.Helper()
	chatConvCleanup(t, env.chat.Id)
	withChatProviders(t, true, true, false)
	ctx := context.Background()
	if err := chatconv.SetEnabled(ctx, env.chat.Id, conversations, 1); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if err := chatconv.SetLogEnabled(ctx, env.chat.Id, log, 1); err != nil {
		t.Fatalf("SetLogEnabled: %v", err)
	}
}

func settingsSpeakingMenu(t *testing.T, conversations, log bool) (*settingsListEnv, *settingsBlacklistMenu) {
	t.Helper()
	env, m := newSettingsPersonalityEnv(t)
	settingsSpeakingOwner(t, env, conversations, log)
	m.press("a", settingsActPresenceSpeaking)
	return env, m
}

func settingsSpeakingAlert(t *testing.T, env *settingsListEnv, m *settingsBlacklistMenu, want string, kv ...string) {
	t.Helper()
	answers := env.answerCount()
	m.press(kv...)
	if got := env.answerCount() - answers; got != 1 {
		t.Errorf("%v made %d answers, want 1", kv, got)
	}
	if text, alert := env.lastAnswer(); !alert || !strings.Contains(text, staffMarker(want)) {
		t.Errorf("%v answered %q (alert %v), want the alert %s", kv, text, alert, want)
	}
}

// TestSettingsSpeaking: the Personality page's new row opens the page, which draws the stored dial, tone,
// voice matching and both typed values (escaped); each cycle button sends the absolute next value; a press
// of the stored value writes nothing.
func TestSettingsSpeaking(t *testing.T) {
	t.Run("the Personality row opens the page and opening writes nothing", func(t *testing.T) {
		env, m := newSettingsPersonalityEnv(t)
		m.press("a", settingsActPresencePersonality)
		text, keyboard := m.last()
		if !containsMarker(text, "settings_pf_intro") {
			t.Fatalf("not the Personality page:\n%s", text)
		}
		if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{1, 1, 1, 2, 2, 1, 1, 2}) {
			t.Errorf("Personality row widths = %v, want [1 1 1 2 2 1 1 2]: the Speaking up and Remembers rows before the navigation row", widths)
		}
		button, ok := m.markedButton("settings_btn_pf_speaking")
		if !ok {
			t.Fatal("the Personality page has no Speaking up row")
		}
		m.tap(button)
		text, keyboard = m.last()
		for _, key := range []string{"settings_ps_intro", "settings_ps_chime_line", "settings_ps_media_line", "settings_ps_tone_line", "settings_ps_voice_line", "settings_ps_topics_line", "settings_ps_card_line", "settings_ps_hint"} {
			if !containsMarker(text, key) {
				t.Errorf("the page lacks %s:\n%s", key, text)
			}
		}
		if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{1, 1, 1, 1, 2, 2, 1, 2}) {
			t.Errorf("row widths = %v, want [1 1 1 1 2 2 1 2]", widths)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("opening the page created %d presence rows", got)
		}
		back, ok := settingsButtonByMarker(keyboard, "settings_btn_back")
		if !ok || settingsButtonFields(t, back)["a"] != settingsActPresencePersonality {
			t.Errorf("Back must return to the Personality page: %v", back)
		}
	})

	t.Run("it draws the stored values, escaped", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		ctx := context.Background()
		for _, err := range []error{
			presence.SetChimeMode(ctx, env.chat.Id, presence.ChimeModeOften, 1),
			presence.SetTone(ctx, env.chat.Id, presence.ToneFormal, 1),
			presence.SetVoiceMatch(ctx, env.chat.Id, true, 1),
			presence.SetChimeTopics(ctx, env.chat.Id, "cats & dogs, deploys", 1),
			presence.SetCharacterCard(ctx, env.chat.Id, "We are <b>friendly</b> & short.", 1),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		m.press("a", settingsActPresenceSpeaking)
		text, _ := m.last()
		for _, want := range []string{"settings_ps_chime_often", "settings_ps_tone_formal", "cats &amp; dogs, deploys", "We are &lt;b&gt;friendly&lt;/b&gt; &amp; short."} {
			if !strings.Contains(text, want) && !containsMarker(text, want) {
				t.Errorf("the page does not show %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "<b>friendly</b>") {
			t.Errorf("the card reached the page unescaped:\n%s", text)
		}
		if containsMarker(text, "settings_ps_inactive_note") {
			t.Errorf("the inactive note shows with conversations and the log on:\n%s", text)
		}
	})

	t.Run("the dial cycles Off, Rare, Sometimes, Often, Off with absolute targets", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		want := []int{presence.ChimeModeRare, presence.ChimeModeSometimes, presence.ChimeModeOften, presence.ChimeModeOff}
		for _, mode := range want {
			button, ok := m.markedButton("settings_btn_ps_chime")
			if !ok {
				t.Fatal("no dial button")
			}
			m.tap(button)
			if got := settingsPresenceStored(t, env.chat.Id).ChimeMode; got != mode {
				t.Fatalf("after the press the dial = %d, want %d", got, mode)
			}
		}
		// A stale press of the same button writes the same value again.
		stale, _ := m.markedButton("settings_btn_ps_chime")
		m.tap(stale)
		m.tap(stale)
		if got := settingsPresenceStored(t, env.chat.Id).ChimeMode; got != presence.ChimeModeRare {
			t.Errorf("a stale button must set its own absolute target, dial = %d", got)
		}
	})

	t.Run("tone cycles and works with conversations off", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, false, false)
		for _, tone := range []int{presence.ToneWarm, presence.TonePlayful, presence.ToneFormal, presence.ToneDeadpan} {
			button, ok := m.markedButton("settings_btn_ps_tone")
			if !ok {
				t.Fatal("no tone button")
			}
			m.tap(button)
			if got := settingsPresenceStored(t, env.chat.Id).Tone; got != tone {
				t.Fatalf("tone = %d, want %d", got, tone)
			}
		}
		if text, _ := m.last(); !containsMarker(text, "settings_ps_inactive_note") {
			t.Errorf("with conversations off the page must say tone and the card are inactive:\n%s", text)
		}
	})

	t.Run("voice matching toggles with an absolute target", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		button, ok := m.markedButton("settings_btn_ps_voice")
		if !ok {
			t.Fatal("no voice matching button")
		}
		m.tap(button)
		if !settingsPresenceStored(t, env.chat.Id).VoiceMatch {
			t.Fatal("voice matching was not turned on")
		}
		m.tap(button) // stale: still targets On
		if !settingsPresenceStored(t, env.chat.Id).VoiceMatch {
			t.Error("a stale press turned voice matching off")
		}
		button, _ = m.markedButton("settings_btn_ps_voice")
		m.tap(button)
		if settingsPresenceStored(t, env.chat.Id).VoiceMatch {
			t.Error("voice matching was not turned off")
		}
	})

	t.Run("a press of the stored value writes nothing", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		if err := presence.SetChimeMode(context.Background(), env.chat.Id, presence.ChimeModeRare, 1); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetTone(context.Background(), env.chat.Id, presence.ToneWarm, 1); err != nil {
			t.Fatal(err)
		}
		var writes atomic.Int32
		mreqSwap(t, &presenceWrites.ChimeMode, func(context.Context, int64, int, int64) error { writes.Add(1); return nil })
		mreqSwap(t, &presenceWrites.Tone, func(context.Context, int64, int, int64) error { writes.Add(1); return nil })
		mreqSwap(t, &presenceWrites.VoiceMatch, func(context.Context, int64, bool, int64) error { writes.Add(1); return nil })
		m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlChime, "v", "1")
		m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlTone, "v", "1")
		m.press("a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlVoice, "v", "0")
		if got := writes.Load(); got != 0 {
			t.Errorf("presses of the stored values made %d writes", got)
		}
	})

	t.Run("a failed write redraws the stored state with the save-failed notice", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		mreqSwap(t, &presenceWrites.Tone, func(context.Context, int64, int, int64) error { return errors.New("db down") })
		m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlTone, "v", "2")
		if text, _ := m.last(); !containsMarker(text, "common_settings_save_failed") {
			t.Errorf("a failed save drew:\n%s", text)
		}
		if got := settingsPresenceStored(t, env.chat.Id).Tone; got != presence.ToneDeadpan {
			t.Errorf("a failed write changed the stored tone to %d", got)
		}
	})
}

// TestSettingsSpeakingGates: turning the dial or voice matching on is refused with the right alert while the
// owner's Conversations or Message log is off and writes nothing; Off always works; tone and the card are
// written whatever the owner has on.
func TestSettingsSpeakingGates(t *testing.T) {
	for _, tc := range []struct {
		name          string
		conv, log     bool
		wantAlert     string
		wantInactive  bool
		enableAllowed bool
	}{
		{"both off", false, false, "settings_ps_need_owner", true, false},
		{"conversations off, log on", false, true, "settings_ps_need_owner", true, false},
		{"conversations on, log off", true, false, "settings_ps_need_log", true, false},
		{"both on", true, true, "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, m := settingsSpeakingMenu(t, tc.conv, tc.log)
			text, _ := m.last()
			if got := containsMarker(text, "settings_ps_inactive_note"); got != tc.wantInactive {
				t.Errorf("inactive note shown = %v, want %v", got, tc.wantInactive)
			}
			dial := []string{"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlChime, "v", "2"}
			media := []string{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlChimeMedia, "v", "1"}
			voice := []string{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlVoice, "v", "1"}
			if tc.enableAllowed {
				m.press(dial...)
				m.press(media...)
				m.press(voice...)
				if got := settingsPresenceStored(t, env.chat.Id); got.ChimeMode != presence.ChimeModeSometimes || !got.ChimeMedia || !got.VoiceMatch {
					t.Errorf("with both on the presses wrote %+v", got)
				}
				return
			}
			settingsSpeakingAlert(t, env, m, tc.wantAlert, dial...)
			settingsSpeakingAlert(t, env, m, tc.wantAlert, media...)
			settingsSpeakingAlert(t, env, m, tc.wantAlert, voice...)
			if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
				t.Errorf("refused enables created %d presence rows", got)
			}
			// Off always works, so an admin can always switch a stored value off.
			if err := presence.SetChimeMode(context.Background(), env.chat.Id, presence.ChimeModeOften, 1); err != nil {
				t.Fatal(err)
			}
			if err := presence.SetChimeMedia(context.Background(), env.chat.Id, true, 1); err != nil {
				t.Fatal(err)
			}
			if err := presence.SetVoiceMatch(context.Background(), env.chat.Id, true, 1); err != nil {
				t.Fatal(err)
			}
			m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlChime, "v", "0")
			m.press("a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlChimeMedia, "v", "0")
			m.press("a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlVoice, "v", "0")
			if got := settingsPresenceStored(t, env.chat.Id); got.ChimeMode != presence.ChimeModeOff || got.ChimeMedia || got.VoiceMatch {
				t.Errorf("Off was refused: %+v", got)
			}
			// Tone and the card are stored whatever the owner has on.
			m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlTone, "v", "3")
			if got := settingsPresenceStored(t, env.chat.Id).Tone; got != presence.ToneFormal {
				t.Errorf("tone was refused: %d", got)
			}
		})
	}

	t.Run("a conversation setting that cannot be read fails closed", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		mreqSwap(t, &settingsPresenceChatRead, func(context.Context, int64) (chatconv.Settings, error) {
			return chatconv.Settings{}, errors.New("chatconv down")
		})
		m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlChime, "v", "1")
		if text, _ := m.last(); !containsMarker(text, "settings_cannot_open") {
			t.Errorf("an unreadable owner setting drew:\n%s", text)
		}
		if got := settingsPresenceStored(t, env.chat.Id).ChimeMode; got != presence.ChimeModeOff {
			t.Errorf("the dial was written (%d) although the owner switches could not be read", got)
		}
	})

	t.Run("a server with no provider refuses like an owner switch that is off", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		withChatProviders(t, false, false, false)
		settingsSpeakingAlert(t, env, m, "settings_ps_need_owner", "a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlChime, "v", "1")
	})
}

func settingsSpeakingTyped(env *settingsListEnv, m *settingsBlacklistMenu, text string) []string {
	env.t.Helper()
	return settingsPersonalityTyped(env, m, text)
}

// TestSettingsSpeakingTyped: the topics and the card are typed replies run by the door: a refusal keeps the
// wait, a good value is stored and sends the Speaking page (never the Personality page), Clear empties one
// value and nothing else, Cancel returns to the Speaking page.
func TestSettingsSpeakingTyped(t *testing.T) {
	t.Run("topics", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		if err := presence.SetReactTopics(context.Background(), env.chat.Id, "memes", 1); err != nil {
			t.Fatal(err)
		}
		m.press("a", settingsActPresencePersonalityEdit, "t", settingsPresencePartChimeTopics)
		if text, _ := m.last(); !containsMarker(text, "settings_ps_wait_topics") {
			t.Fatalf("Set topics drew:\n%s", text)
		}
		if !env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Fatal("Set topics wrote no wait")
		}
		for _, tc := range []struct{ text, want string }{
			{"a, b, c, d, e, f, g, h, i, j, k", "settings_pf_refuse_topics_many"},
			{strings.Repeat("x", presence.MaxTopicRunes+1), "settings_pf_refuse_topics_long"},
			{"fine, <b>bold</b>", "settings_pf_refuse_topics_invalid"},
			{" , ;", "settings_pf_refuse_blank"},
		} {
			replies := settingsSpeakingTyped(env, m, tc.text)
			if len(replies) != 1 || !strings.Contains(replies[0], staffMarker(tc.want)) {
				t.Errorf("%q answered %v, want %s", tc.text, replies, tc.want)
			}
			if !env.redis.Exists(settingsInputKey(m.user.Id)) {
				t.Fatalf("%q ended the wait", tc.text)
			}
		}
		replies := settingsSpeakingTyped(env, m, "Cats, football\nfootball;  board   games")
		joined := strings.Join(replies, "\n")
		if !strings.Contains(joined, staffMarker("settings_pf_saved_topics")) || !strings.Contains(joined, staffMarker("settings_ps_intro")) || strings.Contains(joined, staffMarker("settings_pf_intro")) {
			t.Fatalf("a good list answered %v, want the Speaking page with the saved notice", replies)
		}
		got := settingsPresenceStored(t, env.chat.Id)
		if !slices.Equal(got.ChimeTopicList(), []string{"Cats", "football", "board games"}) {
			t.Errorf("stored chime topics = %q", got.ChimeTopicList())
		}
		if !slices.Equal(got.TopicList(), []string{"memes"}) {
			t.Errorf("saving chime topics changed the reaction topics: %q", got.TopicList())
		}
		if env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Error("the wait is still there after a save")
		}
	})

	t.Run("card", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		m.press("a", settingsActPresencePersonalityEdit, "t", settingsPresencePartCard)
		if text, _ := m.last(); !containsMarker(text, "settings_ps_wait_card") {
			t.Fatalf("Set card drew:\n%s", text)
		}
		for _, tc := range []struct{ text, want string }{
			{"   ", "settings_edit_refuse_need_text"},
			{"\u200b\u200b", "settings_pf_refuse_blank"},
			{strings.Repeat("я", presence.MaxCardRunes+1), "settings_ps_refuse_card_long"},
		} {
			replies := settingsSpeakingTyped(env, m, tc.text)
			if len(replies) != 1 || !strings.Contains(replies[0], staffMarker(tc.want)) {
				t.Errorf("%q answered %v, want %s", tc.text, replies, tc.want)
			}
			if !env.redis.Exists(settingsInputKey(m.user.Id)) {
				t.Fatalf("%q ended the wait", tc.text)
			}
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Fatalf("refusals wrote %d presence rows", got)
		}
		replies := settingsSpeakingTyped(env, m, "We are a football club.\nKeep it friendly & short.")
		joined := strings.Join(replies, "\n")
		if !strings.Contains(joined, staffMarker("settings_ps_saved_card")) || !strings.Contains(joined, staffMarker("settings_ps_intro")) {
			t.Fatalf("a good card answered %v", replies)
		}
		if got := settingsPresenceStored(t, env.chat.Id).CharacterCard; got != "We are a football club. Keep it friendly & short." {
			t.Errorf("stored card = %q (the repository collapses white space)", got)
		}
		if env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Error("the wait is still there after a save")
		}
	})

	t.Run("a card of exactly 400 runes is accepted", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		m.press("a", settingsActPresencePersonalityEdit, "t", settingsPresencePartCard)
		replies := settingsSpeakingTyped(env, m, strings.Repeat("я", presence.MaxCardRunes))
		if !strings.Contains(strings.Join(replies, "\n"), staffMarker("settings_ps_saved_card")) {
			t.Fatalf("a 400-rune card answered %v", replies)
		}
		if got := utf8.RuneCountInString(settingsPresenceStored(t, env.chat.Id).CharacterCard); got != presence.MaxCardRunes {
			t.Errorf("stored %d runes", got)
		}
	})

	t.Run("Clear empties one value and nothing else, and an empty one writes nothing", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		ctx := context.Background()
		for _, err := range []error{
			presence.SetReactTopics(ctx, env.chat.Id, "memes", 1),
			presence.SetBotNames(ctx, env.chat.Id, "Spike", 1),
			presence.SetChimeTopics(ctx, env.chat.Id, "cats", 1),
			presence.SetCharacterCard(ctx, env.chat.Id, "be kind", 1),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		m.press("a", settingsActPresencePersonalityClear, "t", settingsPresencePartChimeTopics)
		got := settingsPresenceStored(t, env.chat.Id)
		if len(got.ChimeTopicList()) != 0 || got.CharacterCard != "be kind" || !slices.Equal(got.TopicList(), []string{"memes"}) || !slices.Equal(got.BotNameList(), []string{"Spike"}) {
			t.Fatalf("after clearing the chime topics: %+v", got)
		}
		if text, _ := m.last(); !containsMarker(text, "settings_pf_cleared_topics") || !containsMarker(text, "settings_ps_intro") {
			t.Errorf("the clear drew:\n%s", text)
		}
		m.press("a", settingsActPresencePersonalityClear, "t", settingsPresencePartChimeTopics)
		if text, _ := m.last(); containsMarker(text, "settings_pf_cleared_topics") {
			t.Errorf("clearing an empty list showed a notice:\n%s", text)
		}
		m.press("a", settingsActPresencePersonalityClear, "t", settingsPresencePartCard)
		got = settingsPresenceStored(t, env.chat.Id)
		if got.CharacterCard != "" || !slices.Equal(got.TopicList(), []string{"memes"}) {
			t.Fatalf("after clearing the card: %+v", got)
		}
		if text, _ := m.last(); !containsMarker(text, "settings_ps_cleared_card") {
			t.Errorf("the card clear drew:\n%s", text)
		}
	})

	t.Run("Cancel ends the wait and returns to the Speaking page", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		m.press("a", settingsActPresencePersonalityEdit, "t", settingsPresencePartCard)
		if !env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Fatal("no wait before Cancel")
		}
		m.press("a", settingsActPresencePersonalityCancel, "t", settingsPresencePartCard)
		if env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Error("Cancel left the wait")
		}
		text, _ := m.last()
		if !containsMarker(text, "settings_ps_intro") || containsMarker(text, "settings_pf_intro") {
			t.Errorf("Cancel did not redraw the Speaking page:\n%s", text)
		}
	})

	t.Run("a wait made before the chat became a Staff Group stores nothing and ends", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		m.press("a", settingsActPresencePersonalityEdit, "t", settingsPresencePartCard)
		mreqSwap(t, &settingsPresenceStaffLookup, func(int64) (*models.StaffGroup, error) {
			return &models.StaffGroup{ChatID: env.chat.Id}, nil
		})
		replies := settingsSpeakingTyped(env, m, "be kind")
		if len(replies) != 1 || !strings.Contains(replies[0], staffMarker("common_callback_invalid_request")) {
			t.Errorf("a Staff Group answered %v", replies)
		}
		if env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Error("the wait survived a Staff Group")
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("a Staff Group wrote %d presence rows", got)
		}
	})

	t.Run("a failed save keeps the wait", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		m.press("a", settingsActPresencePersonalityEdit, "t", settingsPresencePartCard)
		mreqSwap(t, &presenceWrites.CharacterCard, func(context.Context, int64, string, int64) error { return errors.New("db down") })
		replies := settingsSpeakingTyped(env, m, "be kind")
		if len(replies) != 1 || !strings.Contains(replies[0], staffMarker("common_settings_save_failed")) {
			t.Errorf("a failed save answered %v", replies)
		}
		if !env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Error("a failed save must keep the wait")
		}
	})
}

// TestSettingsSpeakingForged: forged and extra-key presses, a group menu's press and an unknown part are all
// refused in step 1 with no getChatMember call.
func TestSettingsSpeakingForged(t *testing.T) {
	env, m := settingsSpeakingMenu(t, true, true)
	lookups := func() int { return len(env.fake.callsFor("getChatMember")) }
	wantInvalid := func(name string, press func()) {
		t.Helper()
		before := lookups()
		press()
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
			t.Errorf("%s answered %q (alert %v), want the invalid-request alert", name, answer, alert)
		}
		if got := lookups(); got != before {
			t.Errorf("%s made %d getChatMember calls, want 0", name, got-before)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("%s wrote %d presence rows", name, got)
		}
	}
	for _, control := range []string{settingsPresenceControlChime, settingsPresenceControlTone} {
		for _, v := range []string{"4", "-1", "01", "", "x", "2 ", "10"} {
			wantInvalid(fmt.Sprintf("%s v=%q", control, v), func() {
				m.press("a", settingsActSet, "p", settingsPagePresence, "t", control, "v", v)
			})
		}
		wantInvalid(control+" with tg", func() {
			m.press("a", settingsActToggle, "p", settingsPagePresence, "t", control, "v", "1")
		})
	}
	for _, v := range []string{"2", "-1", "", "x", "01"} {
		wantInvalid("voice v="+v, func() {
			m.press("a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlVoice, "v", v)
		})
		wantInvalid("cm v="+v, func() {
			m.press("a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlChimeMedia, "v", v)
		})
	}
	wantInvalid("voice with st", func() {
		m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlVoice, "v", "1")
	})
	wantInvalid("cm with st", func() {
		m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlChimeMedia, "v", "1")
	})
	for _, code := range []string{settingsActPresencePersonalityEdit, settingsActPresencePersonalityClear, settingsActPresencePersonalityCancel} {
		wantInvalid(code+" with an unknown part", func() { m.press("a", code, "t", "z") })
		wantInvalid(code+" with no part", func() { m.press("a", code) })
		wantInvalid(code+" with an extra key", func() { m.press("a", code, "t", settingsPresencePartCard, "x", "1") })
	}
	wantInvalid("the open action with an extra key", func() { m.press("a", settingsActPresenceSpeaking, "x", "1") })

	// A group menu's press (u in place of c): the page actions are refused in step 1 with no lookup; a control
	// has no owner field of its own to check there (its Validate sees only v), so its press is refused by the
	// page right after the pipeline's live admin check, as the Personality controls are, and writes nothing.
	groupMsg := env.openMenu(m.user)
	for name, kv := range map[string][]string{
		"open":  {"a", settingsActPresenceSpeaking},
		"edit":  {"a", settingsActPresencePersonalityEdit, "t", settingsPresencePartCard},
		"clear": {"a", settingsActPresencePersonalityClear, "t", settingsPresencePartChimeTopics},
	} {
		wantInvalid("a group menu's "+name, func() { env.press(m.user, groupMsg, env.groupFields(m.user, kv...)) })
	}
	for name, kv := range map[string][]string{
		"dial":  {"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlChime, "v", "2"},
		"media": {"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlChimeMedia, "v", "1"},
		"tone":  {"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlTone, "v", "2"},
		"voice": {"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlVoice, "v", "1"},
	} {
		env.press(m.user, groupMsg, env.groupFields(m.user, kv...))
		if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
			t.Errorf("a group menu's %s answered %q (alert %v), want the invalid-request alert", name, answer, alert)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("a group menu's %s wrote %d presence rows", name, got)
		}
	}
}

// TestSettingsAuthoritySpeaking: an administrator without can_change_info opens the page but every write is
// the settings_no_change_info alert with nothing written; the typed wait of a demoted admin stores nothing.
func TestSettingsAuthoritySpeaking(t *testing.T) {
	env, _ := newSettingsPersonalityEnv(t)
	settingsSpeakingOwner(t, env, true, true)
	listEditAdmin(env.settingsEnv, env.chat, env.admin, false)
	m := settingsListOpenMenuPage(env, env.chat, env.admin, settingsPagePresence)
	m.press("a", settingsActPresencePersonality)
	m.press("a", settingsActPresenceSpeaking)
	if text, _ := m.last(); !containsMarker(text, "settings_ps_intro") {
		t.Fatalf("an administrator without can_change_info could not open the page:\n%s", text)
	}
	for _, kv := range [][]string{
		{"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlChime, "v", "2"},
		{"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlTone, "v", "2"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlVoice, "v", "1"},
		{"a", settingsActPresencePersonalityEdit, "t", settingsPresencePartCard},
		{"a", settingsActPresencePersonalityEdit, "t", settingsPresencePartChimeTopics},
		{"a", settingsActPresencePersonalityClear, "t", settingsPresencePartCard},
	} {
		settingsSpeakingAlert(t, env, m, "settings_no_change_info", kv...)
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("refused presses wrote %d presence rows", got)
	}
	if env.redis.Exists(settingsInputKey(env.admin.Id)) {
		t.Error("a refused Set wrote a wait")
	}
	// Cancel needs only the admin check.
	m.press("a", settingsActPresencePersonalityCancel, "t", settingsPresencePartCard)
	if text, _ := m.last(); containsMarker(text, "settings_no_change_info") {
		t.Errorf("Cancel was refused without can_change_info:\n%s", text)
	}

	// A wait made with the right ends when the right is lost before the typed message.
	listEditAdmin(env.settingsEnv, env.chat, env.admin, true)
	m.press("a", settingsActPresencePersonalityEdit, "t", settingsPresencePartCard)
	if !env.redis.Exists(settingsInputKey(env.admin.Id)) {
		t.Fatal("Set with the right wrote no wait")
	}
	listEditAdmin(env.settingsEnv, env.chat, env.admin, false)
	replies := settingsSpeakingTyped(env, m, "be kind")
	if len(replies) != 1 || !strings.Contains(replies[0], staffMarker("settings_no_change_info")) {
		t.Errorf("a demoted typist answered %v", replies)
	}
	if got := settingsPresenceStored(t, env.chat.Id).CharacterCard; got != "" {
		t.Errorf("a demoted typist stored %q", got)
	}
}

// TestSettingsDriftSpeaking: the page draws what the repository stores, and a page write is what the
// message path's cached read returns next, with no cache reset.
func TestSettingsDriftSpeaking(t *testing.T) {
	env, m := settingsSpeakingMenu(t, true, true)
	ctx := context.Background()
	if err := presence.SetChimeMode(ctx, env.chat.Id, presence.ChimeModeOften, 1); err != nil {
		t.Fatal(err)
	}
	m.press("a", settingsActPresenceSpeaking)
	if text, _ := m.last(); !containsMarker(text, "settings_ps_chime_often") {
		t.Fatalf("a dial stored through the repository is not drawn:\n%s", text)
	}
	// Prime the watcher's cached read, then change the dial from the page.
	if got, err := presenceSettingsGet(ctx, env.chat.Id); err != nil || got.ChimeMode != presence.ChimeModeOften {
		t.Fatalf("cached read = %+v, %v", got, err)
	}
	button, _ := m.markedButton("settings_btn_ps_chime")
	m.tap(button) // Often steps on to Off
	if got, err := presenceSettingsGet(ctx, env.chat.Id); err != nil || got.ChimeMode != presence.ChimeModeOff {
		t.Errorf("after the page write the message path reads %+v, %v: the cache key was not dropped", got, err)
	}
	m.press("a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlTone, "v", "2")
	m.press("a", settingsActPresencePersonalityEdit, "t", settingsPresencePartCard)
	settingsSpeakingTyped(env, m, "be kind")
	if got, err := presenceSettingsGet(ctx, env.chat.Id); err != nil || got.Tone != presence.TonePlayful || got.CharacterCard != "be kind" {
		t.Errorf("the message path reads %+v, %v after the tone and the card were set on the page", got, err)
	}
	// Opening every screen of the page on another chat writes nothing.
	other, otherMenu := newSettingsPersonalityEnv(t)
	otherMenu.press("a", settingsActPresenceSpeaking)
	if got := settingsPresenceRows(t, other.chat.Id); got != 0 {
		t.Errorf("opening the page created %d presence rows", got)
	}
}

// TestSettingsSpeakingStaffGroup: a Staff Group gets the generic invalid-request alert on every press and an
// unreadable Staff Group row is the cannot-open edit, with nothing written.
func TestSettingsSpeakingStaffGroup(t *testing.T) {
	env, m := settingsSpeakingMenu(t, true, true)
	presses := [][]string{
		{"a", settingsActPresenceSpeaking},
		{"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlChime, "v", "1"},
		{"a", settingsActSet, "p", settingsPagePresence, "t", settingsPresenceControlTone, "v", "1"},
		{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlVoice, "v", "1"},
		{"a", settingsActPresencePersonalityEdit, "t", settingsPresencePartCard},
		{"a", settingsActPresencePersonalityClear, "t", settingsPresencePartChimeTopics},
	}
	mreqSwap(t, &settingsPresenceStaffLookup, func(int64) (*models.StaffGroup, error) {
		return &models.StaffGroup{ChatID: env.chat.Id}, nil
	})
	for _, kv := range presses {
		settingsSpeakingAlert(t, env, m, "common_callback_invalid_request", kv...)
	}
	mreqSwap(t, &settingsPresenceStaffLookup, func(int64) (*models.StaffGroup, error) { return nil, errors.New("db down") })
	m.press(presses[1]...)
	if text, _ := m.last(); !containsMarker(text, "settings_cannot_open") {
		t.Errorf("an unreadable Staff Group row drew:\n%s", text)
	}
	if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
		t.Errorf("a Staff Group wrote %d presence rows", got)
	}
	if env.redis.Exists(settingsInputKey(m.user.Id)) {
		t.Error("a Staff Group press wrote a wait")
	}
}

func settingsSpeakingWorstScreens(tr *i18n.Translator, v settingsView) map[string]settingsScreen {
	topics := make([]string, presence.MaxReactTopics)
	for i := range topics {
		topics[i] = strings.Repeat("Ж", presence.MaxTopicRunes-2) + fmt.Sprintf("&%d", i%10)
	}
	card := strings.Repeat("Я&<", presence.MaxCardRunes/3)
	screens := map[string]settingsScreen{
		"prompt topics": renderSettingsPresenceSpeakingPrompt(v, settingsPresencePartChimeTopics, time.Now(), true),
		"prompt card":   renderSettingsPresenceSpeakingPrompt(v, settingsPresencePartCard, time.Now(), true),
		"empty":         renderSettingsPresenceSpeaking(v, presence.Settings{}, false, false, ""),
		"full, warn notice": renderSettingsPresenceSpeaking(v, presence.Settings{
			ChimeMode: presence.ChimeModeOften, Tone: presence.ToneFormal, VoiceMatch: true,
			ChimeTopics: strings.Join(topics, "\n"), CharacterCard: card,
		}, true, true, settingsNoticeWarn(settingsText(tr, "common_settings_save_failed"))),
	}
	for mode := range 4 {
		screens[fmt.Sprintf("dial %d", mode)] = renderSettingsPresenceSpeaking(v, presence.Settings{
			ChimeMode: mode, Tone: (mode + 1) % 4, VoiceMatch: mode%2 == 0,
		}, mode%2 == 0, mode < 2, "")
	}
	screens["personality with the new row"] = renderSettingsPresencePersonality(v, presence.Settings{
		ReactTopics: strings.Join(topics, "\n"),
	}, true, "")
	return screens
}

// TestSettingsSpeakingCallbackBytes: every button of the page, the prompts and the Personality page's new
// row is at most 64 bytes at a 14-character chat ID and a 10-digit user ID, in every state.
func TestSettingsSpeakingCallbackBytes(t *testing.T) {
	tr := i18n.MustNewTranslator("en")
	for viewName, v := range settingsBlacklistWorstViews(tr) {
		for name, screen := range settingsSpeakingWorstScreens(tr, v) {
			if screen.Omitted != 0 {
				t.Errorf("%s %s omitted %d buttons", viewName, name, screen.Omitted)
			}
			for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
				if n := len(button.CallbackData); n < 1 || n > 64 {
					t.Errorf("%s %s: %q carries %d bytes", viewName, name, button.Text, n)
				}
			}
		}
	}
}

// TestSettingsSpeakingPageFitsEveryLocale holds every screen inside 3800 UTF-16 units with at most 8 rows,
// two-column cells at most 20 code points and full-width buttons at most 40, in all 8 languages, for every
// dial and tone state and the fullest values.
func TestSettingsSpeakingPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	for _, code := range memberReqScreenLanguages {
		tr := i18n.MustNewTranslator(code)
		for viewName, v := range settingsBlacklistWorstViews(tr) {
			v.GroupTitle = strings.Repeat("Ж", 64)
			for name, screen := range settingsSpeakingWorstScreens(tr, v) {
				if units := panelUTF16Len(screen.Text); units == 0 || units > 3800 {
					t.Errorf("%s %s %s is %d UTF-16 units", code, viewName, name, units)
				}
				if rows := len(screen.Keyboard.InlineKeyboard); rows > 8 {
					t.Errorf("%s %s %s has %d rows, want at most 8", code, viewName, name, rows)
				}
				for _, row := range screen.Keyboard.InlineKeyboard {
					for _, button := range row {
						limit := 40
						if len(row) > 1 {
							limit = 20
						}
						if n := utf8.RuneCountInString(button.Text); n > limit {
							t.Errorf("%s %s %s: %q is %d code points in a row of %d, ceiling %d", code, viewName, name, button.Text, n, len(row), limit)
						}
					}
				}
			}
		}
	}
}

// TestPhase37Codes: the page's one new action code belongs to page pr and no other page or core action,
// the three controls are registered, the two new typed parts are served by the existing typed-reply table,
// and the page and Main row counts are unchanged.
func TestPhase37Codes(t *testing.T) {
	if len(settingsPages) != 31 {
		t.Errorf("registered pages = %d, want 31 (Phase 37 adds no page)", len(settingsPages))
	}
	if settingsMainOwnerRows != 17 {
		t.Errorf("settingsMainOwnerRows = %d, want 17", settingsMainOwnerRows)
	}
	if settingsActPresenceSpeaking != "ps" {
		t.Errorf("the open action = %q, want ps", settingsActPresenceSpeaking)
	}
	entry, ok := settingsActions[settingsActPresenceSpeaking]
	if !ok || entry.pageKey != settingsPagePresence {
		t.Errorf("code %q maps to %+v (registered %v), want page %q", settingsActPresenceSpeaking, entry, ok, settingsPagePresence)
	}
	if slices.Contains(settingsCoreActions, settingsActPresenceSpeaking) {
		t.Errorf("code %q collides with a core action", settingsActPresenceSpeaking)
	}
	for key, page := range settingsPages {
		if key == settingsPagePresence {
			continue
		}
		if _, dup := page.Actions[settingsActPresenceSpeaking]; dup {
			t.Errorf("code %q collides with page %q", settingsActPresenceSpeaking, key)
		}
	}
	pr, _ := settingsPageByKey(settingsPagePresence)
	for _, control := range []string{settingsPresenceControlChime, settingsPresenceControlChimeMedia, settingsPresenceControlTone, settingsPresenceControlVoice} {
		def, ok := pr.Controls[control]
		if !ok {
			t.Errorf("control %q is not registered on page %q", control, settingsPagePresence)
			continue
		}
		if def.Right != settingsRightChangeInfo {
			t.Errorf("control %q right = %v, want settingsRightChangeInfo", control, def.Right)
		}
	}
	for _, part := range []string{settingsPresencePartChimeTopics, settingsPresencePartCard} {
		if !settingsInputValidPart(settingsPagePresence, part) {
			t.Errorf("part %q of page %q is not a valid typed part", part, settingsPagePresence)
		}
		page, ok := settingsTypedLookup(settingsPagePresence, part)
		if !ok || page.CancelCode != settingsActPresencePersonalityCancel || page.Right != settingsRightChangeInfo || page.WaitEndedKey != "settings_ps_wait_ended" {
			t.Errorf("typed part %q = %+v (%v)", part, page, ok)
		}
	}
	for _, other := range []string{settingsPresencePartTopics, settingsPresencePartNames} {
		if page, ok := settingsTypedLookup(settingsPagePresence, other); !ok || page.WaitEndedKey != "settings_pf_wait_ended" {
			t.Errorf("the Personality part %q changed: %+v (%v)", other, page, ok)
		}
	}
	for _, bad := range []string{"z", "", "kk", "D"} {
		if settingsPresenceValidPart(bad) {
			t.Errorf("settingsPresenceValidPart(%q) = true", bad)
		}
	}
}

// TestSettingsSpeakingDialOffFromTheDrawnButton: the dial is one cycle button, so "Off always works" holds
// only if the button the page draws leads to Off whenever the owner's switches are closed: with chime-ins
// stored Rare or Sometimes and a switch off, the drawn press must write Off and never be refused as an
// enabling step (the review found it drew Sometimes and Often, both refused).
func TestSettingsSpeakingDialOffFromTheDrawnButton(t *testing.T) {
	for _, tc := range []struct {
		name      string
		conv, log bool
		stored    int
	}{
		{"log off, Rare", true, false, presence.ChimeModeRare},
		{"log off, Sometimes", true, false, presence.ChimeModeSometimes},
		{"conversations off, Rare", false, true, presence.ChimeModeRare},
		{"conversations off, Sometimes", false, true, presence.ChimeModeSometimes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, m := settingsSpeakingMenu(t, tc.conv, tc.log)
			if err := presence.SetChimeMode(context.Background(), env.chat.Id, tc.stored, 1); err != nil {
				t.Fatal(err)
			}
			m.press("a", settingsActPresenceSpeaking)
			_, keyboard := m.last()
			var dial *gotgbot.InlineKeyboardButton
			for _, button := range settingsAllButtons(keyboard) {
				if settingsButtonFields(t, button)["t"] == settingsPresenceControlChime {
					dial = &button
				}
			}
			if dial == nil {
				t.Fatal("the page draws no dial button")
			}
			if got := settingsButtonFields(t, *dial)["v"]; got != "0" {
				t.Fatalf("with a switch off and the dial stored at %d the drawn button targets %s, want 0 (Off)", tc.stored, got)
			}
			m.tap(*dial)
			if got := settingsPresenceStored(t, env.chat.Id).ChimeMode; got != presence.ChimeModeOff {
				t.Errorf("the drawn button left the dial at %d, want Off", got)
			}
		})
	}

	t.Run("with both switches on the button still steps up the dial", func(t *testing.T) {
		env, m := settingsSpeakingMenu(t, true, true)
		if err := presence.SetChimeMode(context.Background(), env.chat.Id, presence.ChimeModeRare, 1); err != nil {
			t.Fatal(err)
		}
		m.press("a", settingsActPresenceSpeaking)
		_, keyboard := m.last()
		for _, button := range settingsAllButtons(keyboard) {
			if f := settingsButtonFields(t, button); f["t"] == settingsPresenceControlChime && f["v"] != "2" {
				t.Errorf("both switches on: the dial button targets %s, want 2 (Sometimes)", f["v"])
			}
		}
	})
}
