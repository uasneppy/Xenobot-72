//go:build testtools

package modules

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// settingsSwWidths is the button count of every row of a keyboard.
func settingsSwWidths(keyboard [][]gotgbot.InlineKeyboardButton) []int {
	widths := make([]int, len(keyboard))
	for i, row := range keyboard {
		widths[i] = len(row)
	}
	return widths
}

// settingsSwOpenPrivate opens the Switches page of the env's chat in the private menu of a live
// owner and returns the owner, the message ID, the page text and its keyboard.
func settingsSwOpenPrivate(t *testing.T, env *settingsEnv) (gotgbot.User, int64, string, [][]gotgbot.InlineKeyboardButton) {
	t.Helper()
	owner := env.newOwner(env.chat)
	env.sendPrivate(owner, fmt.Sprintf("/start settings_%d", env.chat.Id))
	sentMain := settingsPrivateOnlySent(t, env, owner)
	button, ok := settingsPageButton(t, staffKeyboardOf(sentMain.Params["reply_markup"]), settingsPageSwitches)
	if !ok {
		t.Fatal("the private Main has no Switches button")
	}
	env.pressRaw(settingsPrivateChat(owner), owner, sentMain.MessageID, button.CallbackData)
	text, keyboard := env.lastEdit(owner.Id, sentMain.MessageID)
	return owner, sentMain.MessageID, text, keyboard
}

// settingsSwNoNetwork points the AI provider endpoint at a server that fails the test when it is
// reached, so a page that read the provider would be caught.
func settingsSwNoNetwork(t *testing.T) {
	t.Helper()
	withAISpamJevServer(t, func(http.ResponseWriter, *http.Request) {
		t.Error("the Switches page made a request to the AI provider")
	})
}

// settingsSwUsedMethods returns the Bot API methods the fake has been asked for so far.
func settingsSwUsedMethods(env *settingsEnv) []string {
	env.fake.mu.Lock()
	defer env.fake.mu.Unlock()
	var methods []string
	for _, call := range env.fake.calls {
		if !slices.Contains(methods, call.Method) {
			methods = append(methods, call.Method)
		}
	}
	return methods
}

func TestSettingsSwitchesAIStatus(t *testing.T) {
	configure := []struct {
		name      string
		available bool
		setup     func(*testing.T)
	}{
		{"configured", true, withAISpamConfigured},
		{"provider value empty", false, func(t *testing.T) { withAISpamNotConfigured(t, aispamProviderValueEmpty) }},
		{"global switch off", false, func(t *testing.T) { withAISpamNotConfigured(t, aispamSwitchOff) }},
	}
	for _, private := range []bool{false, true} {
		menu := map[bool]string{false: "group menu", true: "private menu"}[private]
		for _, c := range configure {
			for _, stored := range []bool{false, true} {
				name := fmt.Sprintf("%s: %s, stored %v", menu, c.name, stored)
				t.Run(name, func(t *testing.T) {
					c.setup(t)
					settingsSwNoNetwork(t)
					env := newSettingsSwitchesEnv(t)
					if stored {
						if err := aispam.SetAISpamEnabled(env.chat.Id, true); err != nil {
							t.Fatalf("seed: %v", err)
						}
					}
					var text string
					var keyboard [][]gotgbot.InlineKeyboardButton
					if private {
						_, _, text, keyboard = settingsSwOpenPrivate(t, env)
					} else {
						_, text, keyboard = settingsSwOpenPage(t, env)
					}

					sentence := "settings_sw_ai_off"
					if stored {
						sentence = "aispam_status_enabled"
					}
					if !strings.Contains(text, staffMarker(sentence)) {
						t.Errorf("page %q does not contain the state sentence %s", text, sentence)
					}
					hasNotice := strings.Contains(text, staffMarker("aispam_data_notice"))
					unavailable := "🚫 " + staffMarker("settings_sw_ai_unavailable")
					hasUnavailable := strings.Contains(text, unavailable)
					if hasNotice != c.available || hasUnavailable == c.available {
						t.Errorf("data notice %v and unavailable line %v with the filter available = %v, want exactly one of them, the notice when available",
							hasNotice, hasUnavailable, c.available)
					}
					for _, cause := range []string{"aispam_status_key_missing", "aispam_status_globally_disabled", "aispam_no_key", "aispam_globally_disabled"} {
						if strings.Contains(text, staffMarker(cause)) {
							t.Errorf("page %q names a cause (%s)", text, cause)
						}
					}

					row, ok := settingsButtonByMarker(keyboard, "settings_btn_sw_aipage")
					if !ok || settingsButtonFields(t, row)["p"] != settingsPageAISpam {
						t.Errorf("no row to the AI spam page: %+v", keyboard)
					}
					if got := settingsSwWidths(keyboard); !slices.Equal(got, []int{1, 5, 1, 1, 2}) {
						t.Errorf("keyboard widths = %v, want [1 5 1 1 2]", got)
					}
					// The read made no request beyond what the press pipeline asks of Telegram.
					for _, method := range settingsSwUsedMethods(env) {
						if !slices.Contains([]string{"sendMessage", "editMessageText", "answerCallbackQuery", "getChatMember", "getChat", "getChatAdministrators"}, method) {
							t.Errorf("opening the page called the Bot API method %s", method)
						}
					}
				})
			}
		}
	}
}

// settingsSwStates are the stored combinations of the two switches and the three modes, with the
// filter available or not.
func settingsSwStates() []settingsSwState {
	var states []settingsSwState
	for _, available := range []bool{true, false} {
		for bits := range 4 {
			for _, mode := range []aispam.Mode{aispam.ModeOff, aispam.ModePractice, aispam.ModeOn} {
				states = append(states, settingsSwState{
					Reports: bits&1 != 0, AI: mode, Approve: bits&2 != 0, AIAvailable: available,
					Pictures: mode != aispam.ModeOff, // the longest page such a state can draw
				})
			}
		}
	}
	return states
}

func TestSettingsSwitchesCallbackBytes(t *testing.T) {
	newSettingsEnv(t) // installs the marker locale the translator reads
	tr := i18n.MustNewTranslator("en")
	for _, variant := range settingsWarnsViews(tr, "G") {
		t.Run(variant.name, func(t *testing.T) {
			largest := 0
			for _, state := range settingsSwStates() {
				name := fmt.Sprintf("%+v", state)
				screen := renderSettingsSwitches(variant.view, state, "")
				if screen.Omitted != 0 {
					t.Errorf("%s omitted %d buttons for overflow, want none", name, screen.Omitted)
				}
				wantWidths := []int{1, 5, 1, 1, 2}
				if got := settingsSwWidths(screen.Keyboard.InlineKeyboard); !slices.Equal(got, wantWidths) {
					t.Errorf("%s keyboard widths = %v, want %v", name, got, wantWidths)
				}
				for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
					n := len(button.CallbackData)
					if n < 1 || n > 64 {
						t.Errorf("%s button %q has %d bytes of callback data, want 1..64", name, button.Text, n)
					}
					largest = max(largest, n)
				}
			}
			want := 45
			if !variant.view.Private {
				want = 41
			}
			if largest != want {
				t.Errorf("the largest button is %d bytes, want %d", largest, want)
			}
		})
	}
}

func TestSettingsSwitchesPageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	titles := map[string]string{
		"ampersands": strings.Repeat("&", 64),
		"astral":     strings.Repeat("😀", 64),
		"multibyte":  strings.Repeat("Ж", 64),
	}
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		t.Run(code, func(t *testing.T) {
			tr := i18n.MustNewTranslator(code)
			notices := []string{
				"",
				settingsNoticeWarn(settingsText(tr, "connections_is_user_connected_bot_not_admin")),
				settingsNoticeWarn(settingsText(tr, "common_settings_save_failed")),
				settingsNoticeWarn(settingsText(tr, "settings_no_change_info")),
			}
			for titleName, title := range titles {
				for _, variant := range settingsWarnsViews(tr, title) {
					for _, state := range settingsSwStates() {
						for _, notice := range notices {
							label := fmt.Sprintf("%s %s %s %+v", code, titleName, variant.name, state)
							screen := renderSettingsSwitches(variant.view, state, notice)
							if units := panelUTF16Len(screen.Text); units > 3800 || units == 0 {
								t.Errorf("%s is %d UTF-16 units, want 1..3800", label, units)
							}
							if screen.Omitted != 0 {
								t.Errorf("%s omitted %d buttons", label, screen.Omitted)
							}
							for _, placeholder := range []string{"{state}", "{n}", "%!", "%s"} {
								if strings.Contains(screen.Text, placeholder) {
									t.Errorf("%s page keeps the unfilled %s", label, placeholder)
								}
							}
							hasNotice := strings.Contains(screen.Text, strings.TrimSpace(settingsText(tr, "aispam_data_notice"))[:20])
							if hasNotice != state.AIAvailable {
								t.Errorf("%s data notice shown = %v, want %v", label, hasNotice, state.AIAvailable)
							}
							for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
								if strings.TrimSpace(button.Text) == "" {
									t.Errorf("%s has a button with an empty label", label)
								}
								if decoded, ok := decodeCallbackData(button.CallbackData, settingsCallbackNamespace); ok &&
									decoded.Fields["a"] == settingsActToggle && utf8.RuneCountInString(button.Text) > 40 {
									t.Errorf("%s toggle %q is %d code points, want at most 40", label, button.Text, utf8.RuneCountInString(button.Text))
								}
							}
						}
					}
				}
			}
		})
	}
}
