//go:build testtools

package modules

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// The sentinels of the safety sweeps: each stands for a value no log line and no provider request may carry.
const (
	showsUpSentinelText        = "Heron-logged-text-x7"
	showsUpSentinelTranslation = "Heron-translation-x7"
	showsUpSentinelRitual      = "Heron-ritual-line-x7"
	showsUpSentinelTitle       = "Heron-title-x7"
	showsUpSentinelName        = "Heron-name-x7"
	showsUpSentinelFileID      = "Heron-file-id-x7"
	showsUpSentinelUnique      = "Heron-unique-x7"
	showsUpSentinelError       = "Heron-error-x7"
)

// showsUpLogLines collects every log line at debug level until the test ends.
func showsUpLogLines(t *testing.T) *[]string {
	t.Helper()
	var lines []string
	hook := &chatMemoryLogHook{lines: &lines}
	logrus.AddHook(hook)
	prev := logrus.GetLevel()
	logrus.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() { logrus.SetLevel(prev); hook.off.Store(true) })
	return &lines
}

// showsUpWantLines fails when a line holds a sentinel, and when no line holds each of the fragments (the paths ran) or
// a line holding one of them lacks the chat ID.
func showsUpWantLines(t *testing.T, lines []string, fragments ...string) {
	t.Helper()
	forbidden := []string{showsUpSentinelText, showsUpSentinelTranslation, showsUpSentinelRitual, showsUpSentinelTitle,
		showsUpSentinelName, showsUpSentinelFileID, showsUpSentinelUnique, showsUpSentinelError}
	for _, line := range lines {
		for _, value := range forbidden {
			if strings.Contains(line, value) {
				t.Errorf("a log line carries %q: %s", value, line)
			}
		}
	}
	for _, fragment := range fragments {
		found := false
		for _, line := range lines {
			if strings.Contains(line, fragment) {
				found = true
				if !strings.Contains(line, "chat_id") {
					t.Errorf("the line %q lacks the chat ID: %s", fragment, line)
				}
			}
		}
		if !found {
			t.Errorf("no log line holds %q, so the failure path did not run", fragment)
		}
	}
}

// TestShowsUpLogsCarryIDsOnly: every failure path of the Shows Up features logs chat and user IDs, error classes and
// counts only (P39-24), never a logged text, a translation, a ritual line, a title, a name or a file ID.
func TestShowsUpLogsCarryIDsOnly(t *testing.T) {
	t.Run("translate", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		lines := showsUpLogLines(t)
		showsUpTranslateSeed(t, env, 701, "Bonjour "+showsUpSentinelText+" mes amis")
		showsUpTranslateSeed(t, env, 702, "Guten Abend "+showsUpSentinelText+" zusammen")
		env.provider.script(chatAnswerErr(errors.New("provider down "+showsUpSentinelError)), chatAnswerText(showsUpSentinelTranslation+" good evening"))
		member := &gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: showsUpSentinelName}
		showsUpTranslateReact(t, env, 701, member, nil, []string{showsUpCmdTranslate})
		env.mr.FastForward(showsUpTranslateCooldown)
		showsUpTranslateReact(t, env, 702, member, nil, []string{showsUpCmdTranslate})
		if got := len(env.callsFor("sendMessage")); got != 1 {
			t.Fatalf("translations sent = %d, want the second one", got)
		}
		showsUpWantLines(t, *lines, "the translation failed")
	})

	t.Run("remind and its delivery", func(t *testing.T) {
		env := newShowsUpWorkerEnv(t)
		lines := showsUpLogLines(t)
		db.DB.Model(&models.Chat{}).Where("chat_id = ?", env.chatID).Update("chat_name", showsUpSentinelTitle)
		cache.DeleteCache(cache.CacheKey("chat", env.chatID))
		member := &gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: showsUpSentinelName}
		// A getChat that fails stores nothing; a confirmation refused with a 403 drops the reminder.
		env.at(showsUpRemindDefaultNow(t), "Europe/Kyiv")
		env.remind.set(false, &gotgbot.TelegramError{Method: "getChat", Code: 500, Description: "Internal " + showsUpSentinelError}, nil)
		env.tap(member, 801)
		env.remind.set(false, nil, &gotgbot.TelegramError{Method: "sendMessage", Code: 403, Description: "Forbidden " + showsUpSentinelError})
		env.tap(member, 802)
		// A delivery whose member read fails waits, one whose forward is refused is dropped.
		env.at(showsUpWorkerDefaultNow(t), "Europe/Kyiv")
		env.seed(member.Id, 803)
		env.worker.set(&gotgbot.TelegramError{Method: "getChatMember", Code: 500, Description: "Internal " + showsUpSentinelError}, nil, nil)
		env.cycle()
		env.at(env.clock().Add(showsUpRemindBusyWait+time.Minute), "Europe/Kyiv")
		env.worker.set(nil, &gotgbot.TelegramError{Method: "forwardMessage", Code: 400, Description: "Bad Request " + showsUpSentinelError}, nil)
		env.cycle()
		showsUpWantLines(t, *lines, "the chat could not be read for a reminder", "the reminder confirmation was refused",
			"member unreadable", "the reminder forward failed")
	})

	t.Run("stickers and GIFs", func(t *testing.T) {
		env := newShowsUpBanterEnv(t)
		lines := showsUpLogLines(t)
		res, err := presence.AddMedia(context.Background(), env.chatID, presence.MediaItem{
			Kind: showsUpBanterSticker, FileID: showsUpSentinelFileID, FileUniqueID: showsUpSentinelUnique,
		})
		if err != nil || res != presence.MediaAdded {
			t.Fatalf("AddMedia = %v, %v", res, err)
		}
		member := &gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: showsUpSentinelName}
		env.banter.fail(&gotgbot.TelegramError{Method: "sendSticker", Code: 500, Description: "Internal " + showsUpSentinelError})
		env.deliver(env.replyWith(member, showsUpBanterSticker))
		env.mr.FastForward(showsUpBanterCooldown)
		env.banter.fail(&gotgbot.TelegramError{Method: "sendSticker", Code: 400, Description: "Bad Request: wrong file " + showsUpSentinelFileID})
		env.deliver(env.replyWith(member, showsUpBanterSticker))
		chatSwap(t, &showsUpBanterMedia, func(context.Context, int64) ([]models.ChatPresenceMedia, error) {
			return nil, errors.New("db down " + showsUpSentinelFileID)
		})
		env.mr.FastForward(showsUpBanterCooldown)
		env.deliver(env.replyWith(member, showsUpBanterSticker))
		showsUpWantLines(t, *lines, "the answer in kind could not be sent", "a sticker or GIF of the list was refused and deleted",
			"the sticker and GIF list could not be read")
	})

	t.Run("rituals", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		lines := showsUpLogLines(t)
		db.DB.Model(&models.Chat{}).Where("chat_id = ?", env.chatID).Update("chat_name", showsUpSentinelTitle)
		cache.DeleteCache(cache.CacheKey("chat", env.chatID))
		env.deliver(env.message(&gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: showsUpSentinelName}, showsUpSentinelText+" good morning all"))
		env.provider.script(chatAnswerErr(errors.New("provider down "+showsUpSentinelError)), chatAnswerText(showsUpSentinelRitual+" morning, facility"))
		env.cycle()
		env.client.mu.Lock()
		env.client.errors["sendMessage"] = &gotgbot.TelegramError{Method: "sendMessage", Code: 500, Description: "Internal " + showsUpSentinelError}
		env.client.mu.Unlock()
		env.at(env.clock().Add(time.Minute))
		env.cycle()
		showsUpWantLines(t, *lines, "ritual: provider error", "the ritual line could not be sent")
	})
}

// TestShowsUpRequestIsMinimal: the translate and ritual requests, read off the wire of the three real adapters, carry
// no user ID, username, chat ID, member name or key; a translation carries no title at all, a ritual only the group's
// title its dynamic block holds, and no member text.
func TestShowsUpRequestIsMinimal(t *testing.T) {
	standIn := &chatProviderStandIn{}
	server := httptest.NewServer(http.HandlerFunc(standIn.handler))
	t.Cleanup(server.Close)
	providers := func(t *testing.T) {
		chatSwap(t, &chatProviderOf, chatProviderFor)
		chatSwap(t, &chatAnthropicEndpoint, server.URL)
		chatSwap(t, &chatGeminiEndpoint, server.URL)
		chatSwap(t, &chatFeatherlessEndpoint, server.URL)
		chatSwap(t, &chatProviderHTTP, server.Client())
		withChatFeatherless(t, "showsup-test-featherless-value", "test-owner/test-model")
		cfg := config.AppConfig
		chatSwap(t, &cfg.ChatAnthropicModel, "test-model")
		chatSwap(t, &cfg.ChatGeminiModel, "test-model")
	}
	check := func(t *testing.T, body string, forbidden []string) {
		t.Helper()
		cfg := config.AppConfig
		for _, value := range append(forbidden, cfg.AnthropicAPIKey, cfg.GeminiAPIKey, cfg.FeatherlessAPIKey) {
			if value != "" && strings.Contains(body, value) {
				t.Fatalf("a provider body carries %q:\n%s", value, body)
			}
		}
	}

	t.Run("translate", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		providers(t)
		standIn.mu.Lock()
		standIn.bodies = nil
		standIn.mu.Unlock()
		showsUpTranslateSeed(t, env, 711, "Bonjour mes amis "+showsUpSentinelText)
		member := &gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: showsUpSentinelName, Username: "heron_member_x7"}
		showsUpTranslateReact(t, env, 711, member, nil, []string{showsUpCmdTranslate})
		standIn.mu.Lock()
		bodies := append([]string(nil), standIn.bodies...)
		standIn.mu.Unlock()
		if len(bodies) != 1 || !strings.Contains(bodies[0], showsUpSentinelText) {
			t.Fatalf("translate bodies = %d (or no logged text in it), want the one request with the logged text", len(bodies))
		}
		check(t, bodies[0], []string{strconv.FormatInt(member.Id, 10), member.Username, showsUpSentinelName,
			strconv.FormatInt(env.chatID, 10), "4242", "Author", "Facility 7"})
	})

	t.Run("rituals on all three providers", func(t *testing.T) {
		env := newShowsUpRitualEnv(t)
		providers(t)
		// Three calls of one group in one hour: more than the group's ritual budget of two.
		chatSwap(t, &chatRitualChatHourlyBudget, 10)
		member := &gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: showsUpSentinelName, Username: "heron_member_x7"}
		env.deliver(env.message(member, showsUpSentinelText+" good morning all"))
		standIn.mu.Lock()
		standIn.bodies = nil
		standIn.mu.Unlock()
		day := env.clock().In(chatClockOf(env.chatID)).Format("20060102")
		for _, provider := range []string{chatconv.ProviderAnthropic, chatconv.ProviderGoogle, chatconv.ProviderFeatherless} {
			if err := chatconv.SetProvider(context.Background(), env.chatID, provider, 1); err != nil {
				t.Fatalf("SetProvider %s: %v", provider, err)
			}
			if err := env.rc.Del(context.Background(), showsUpRitualClaimKey(env.chatID, chatprompt.RitualMorning, day),
				showsUpRitualLastKey(env.chatID)).Err(); err != nil {
				t.Fatal(err)
			}
			chatRitualProcess(chatRitualTask{bot: env.bot, chatID: env.chatID, kind: chatprompt.RitualMorning, day: day})
		}
		standIn.mu.Lock()
		bodies := append([]string(nil), standIn.bodies...)
		standIn.mu.Unlock()
		if len(bodies) != 3 {
			t.Fatalf("ritual bodies = %d, want one per provider", len(bodies))
		}
		for _, body := range bodies {
			if !strings.Contains(body, "Daily line") || !strings.Contains(body, "Facility 7") {
				t.Fatalf("a ritual body holds no ritual instruction or no group title, so the sweep proves nothing:\n%s", body)
			}
			check(t, body, []string{strconv.FormatInt(member.Id, 10), member.Username, showsUpSentinelName, showsUpSentinelText,
				strconv.FormatInt(env.chatID, 10)})
		}
	})
}

// TestShowsUpTextsFitEveryLocale: the longest message each Shows Up feature can send in a group or in private fits
// Telegram's 4096 UTF-16 units in all 8 languages: a cut translation under its header (1200 runes of two-unit
// characters), a reminder's confirmation and its delivery line with a 64-rune title, and the button label fits a
// keyboard button.
func TestShowsUpTextsFitEveryLocale(t *testing.T) {
	withRealLocales(t)
	wide := strings.Repeat("𝕏", chatprompt.TranslateMaxRunes)
	title := strings.Repeat("𝕋", showsUpTitleRunes)
	for _, code := range []string{"en", "es", "fr", "hi", "id", "pt", "ru", "uk"} {
		tr := i18n.MustNewTranslator(code)
		language, _ := tr.GetString("language_name")
		text := func(key string, params i18n.TranslationParams) string {
			t.Helper()
			value, err := tr.GetString(key, params)
			if err != nil || strings.TrimSpace(value) == "" {
				t.Fatalf("%s: %s = %q, %v", code, key, value, err)
			}
			return value
		}
		messages := map[string]string{
			"translation": showsUpTranslateReplyText(text("showsup_translate_header_cut", i18n.TranslationParams{"language": language}), wide),
			"confirmation": text("showsup_remind_confirm", i18n.TranslationParams{
				"group": title, "date": "2026-12-31", "time": "10:00", "zone": "UTC+14:00",
			}),
			"delivery line": text("showsup_remind_line", i18n.TranslationParams{"group": title}),
		}
		for name, message := range messages {
			if units := panelUTF16Len(message); units > 4096 {
				t.Errorf("%s: the %s is %d UTF-16 units, over Telegram's 4096", code, name, units)
			}
			if strings.Contains(message, "{") {
				t.Errorf("%s: the %s keeps an unfilled placeholder: %q", code, name, message)
			}
		}
		if label := text("showsup_remind_button", nil); len(label) > 64 {
			t.Errorf("%s: the jump button label is %d bytes", code, len(label))
		}
	}
}
