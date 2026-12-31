//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/db/filteropts"
	"github.com/uasneppy/Xenobot-72/xenobot/db/greetings"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/raiddetection"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

const settingsProtMsgID = 9191

// protectionNames are the name keys of the eight lines, in the page's order.
var protectionNames = []string{
	"settings_page_captcha", "settings_page_antiflood", "settings_prot_repeat", "settings_prot_newcomers",
	"settings_prot_ai", "settings_prot_disguised", "settings_page_log", "settings_page_adminguard",
}

// protectionEnv is the settings env of a group whose owner works the private menu and whose bot holds
// every right, with the AI filter able to run.
type protectionEnv struct {
	*settingsEnv
	owner gotgbot.User
}

func newProtectionEnv(t *testing.T) *protectionEnv {
	t.Helper()
	withAISpamConfigured(t)
	withFastDeletionPacer(t)
	e := &protectionEnv{settingsEnv: newSettingsEnv(t)}
	e.owner = e.newOwner(e.chat)
	e.fake.setBotMember(e.chat.Id, lockdownBotAdminJSON(true, true, true))
	protectionCleanup(t, e.chat.Id)
	return e
}

// protectionCleanup removes, before and after the test, the rows the page reads that the settings env
// does not clean itself.
func protectionCleanup(t *testing.T, chatID int64) {
	t.Helper()
	clean := func() {
		for _, model := range protectionTables() {
			db.DB.Where("chat_id = ?", chatID).Delete(model)
		}
		for _, prefix := range []string{
			"captcha_settings", "antiflood", "newcomer_settings", "ai_spam_settings", "filter_options", "log_channel", "blacklist", "greetings", "locks_map",
		} {
			dbcache.DeleteCache(dbcache.CacheKey(prefix, chatID))
		}
		aispamRightBack(chatID)
	}
	clean()
	t.Cleanup(clean)
}

func protectionTables() []any {
	return []any{
		&models.CaptchaSettings{}, &models.AntifloodSettings{}, &models.ChatNewcomerSettings{}, &models.ChatNewcomer{},
		&models.AISpamSettings{}, &models.ChatFilterOptions{}, &models.LogChannel{}, &models.BlacklistSettings{},
		&models.GreetingSettings{}, &models.LockSettings{}, &models.ChatRaidDetection{},
	}
}

// press presses a button of the owner's private menu built from the pairs.
func (e *protectionEnv) press(kv ...string) { e.pressBy(e.owner, kv...) }

func (e *protectionEnv) pressBy(from gotgbot.User, kv ...string) {
	e.t.Helper()
	e.pressPrivate(from, settingsProtMsgID, e.privateFields(e.chat.Id, kv...))
}

// open draws the page in the owner's private menu and returns it.
func (e *protectionEnv) open() (string, [][]gotgbot.InlineKeyboardButton) {
	e.t.Helper()
	e.press("a", settingsActOpen, "p", settingsPageProtection)
	return e.page()
}

func (e *protectionEnv) page() (string, [][]gotgbot.InlineKeyboardButton) {
	e.t.Helper()
	return e.lastEdit(e.owner.Id, settingsProtMsgID)
}

// must stops the test at the first setup step that failed.
func (e *protectionEnv) must(errs ...error) {
	e.t.Helper()
	if err := errors.Join(errs...); err != nil {
		e.t.Fatal(err)
	}
}

// stored reads the group's protection back.
func (e *protectionEnv) stored() protectionState {
	e.t.Helper()
	s, err := readProtection(context.Background(), e.chat.Id)
	e.must(err)
	return s
}

// protectionYes are the fields of the Yes of a card that listed the whole set.
func protectionYes() []string {
	return []string{"a", settingsActProtSetYes, "e", settingsCardExpiry(time.Now()), "v", fmt.Sprint(1<<len(protectionSet) - 1)}
}

// tap presses, in the owner's private menu, the drawn button that carries the marker.
func (e *protectionEnv) tap(key string) (string, [][]gotgbot.InlineKeyboardButton) {
	e.t.Helper()
	_, keyboard := e.page()
	button, ok := settingsButtonByMarker(keyboard, key)
	if !ok {
		e.t.Fatalf("no button %s on %+v", key, keyboard)
	}
	e.pressRaw(settingsPrivateChat(e.owner), e.owner, settingsProtMsgID, button.CallbackData)
	return e.page()
}

func (e *protectionEnv) newcomerRules(change func(*newcomers.Settings)) error {
	_, err := newcomers.Set(context.Background(), e.chat.Id, 1, change)
	return err
}

// raidsOff turns every trigger of the automatic lockdown off, which is on by default.
func (e *protectionEnv) raidsOff() {
	e.t.Helper()
	e.must(raiddetection.SetJoinEnabled(e.chat.Id, false), raiddetection.SetFloodEnabled(e.chat.Id, false),
		raiddetection.SetAIEnabled(e.chat.Id, false))
}

// protectionOn returns the names of the lines a page draws with a check mark, and fails unless each
// name stands in exactly one line, in the page's order.
func protectionOn(t *testing.T, text string) []string {
	t.Helper()
	var order, on []string
	for _, line := range strings.Split(text, "\n") {
		for _, name := range protectionNames {
			if rest, ok := strings.CutPrefix(line, "✅ "); ok && strings.HasPrefix(rest, staffMarker(name)) {
				order, on = append(order, name), append(on, name)
			} else if rest, ok := strings.CutPrefix(line, "❌ "); ok && strings.HasPrefix(rest, staffMarker(name)) {
				order = append(order, name)
			}
		}
	}
	if !slices.Equal(order, protectionNames) {
		t.Fatalf("the page lists %v, want %v:\n%s", order, protectionNames, text)
	}
	return on
}

// protectionProblems returns the lines that name what does not work or could not be checked.
func protectionProblems(text string) (lines []string) {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "🚫 ") || strings.HasPrefix(line, settingsUnknownState+" ") {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestSettingsProtectionOpens(t *testing.T) {
	t.Run("first on Main, then the eight lines and their pages", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.sendPrivate(e.owner, fmt.Sprintf("/start settings_%d", e.chat.Id))
		sent := settingsPrivateOnlySent(t, e.settingsEnv, e.owner)
		main := staffKeyboardOf(sent.Params["reply_markup"])
		if len(main[0]) != 1 || settingsButtonFields(t, main[0][0])["p"] != settingsPageProtection {
			t.Fatalf("the first row of Main is %+v, want Protection alone", main[0])
		}
		lines := settingsMainLines(fmt.Sprint(sent.Params["text"]))
		want := staffMarker("settings_page_protection") + " " + staffMarker("settings_state_prot_on") + " 0 8"
		if !strings.HasSuffix(lines[0], want) {
			t.Errorf("the first line of Main = %q, want it to end with %q", lines[0], want)
		}

		e.pressRaw(settingsPrivateChat(e.owner), e.owner, settingsProtMsgID, main[0][0].CallbackData)
		text, keyboard := e.page()
		if on := protectionOn(t, text); len(on) != 0 {
			t.Errorf("on in a fresh group: %v", on)
		}
		if got := protectionProblems(text); got != nil {
			t.Errorf("problems in a group whose bot holds every right: %q", got)
		}
		var pages []string
		for _, row := range keyboard[1:5] {
			for _, button := range row {
				pages = append(pages, settingsButtonFields(t, button)["p"])
			}
		}
		if want := []string{
			settingsPageCaptcha, settingsPageAntiflood, settingsPageNewcomers, settingsPageNewcomers,
			settingsPageAISpam, settingsPageBlacklist, settingsPageLog, settingsPageAdminGuard,
		}; !slices.Equal(pages, want) {
			t.Errorf("the buttons open %v, want %v", pages, want)
		}
		if got := settingsNCWidths(keyboard); !slices.Equal(got, []int{1, 2, 2, 2, 2, 2}) {
			t.Errorf("rows = %v", got)
		}
		for i, name := range protectionNames {
			if !strings.Contains(settingsAllButtons(keyboard)[i+1].Text, staffMarker(name)) {
				t.Errorf("button %d = %q, want %s", i, settingsAllButtons(keyboard)[i+1].Text, name)
			}
		}
	})

	t.Run("a group menu shows the note alone and reads nothing", func(t *testing.T) {
		e := newProtectionEnv(t)
		reads := 0
		mreqSwap(t, &protectionRead, func(ctx context.Context, chatID int64) (protectionState, error) {
			reads++
			return readProtection(ctx, chatID)
		})
		msgID := e.openMenu(e.owner)
		text, main := e.lastEdit(e.chat.Id, msgID)
		if len(main[0]) != 1 || settingsButtonFields(t, main[0][0])["p"] != settingsPageProtection {
			t.Fatalf("the first row of the group's Main is %+v, want Protection alone", main[0])
		}
		if line := settingsMainLines(text)[0]; !strings.HasSuffix(line, staffMarker("settings_state_private_only")) {
			t.Errorf("the group's first line = %q, want In private", line)
		}
		e.pressRaw(e.chat, e.owner, msgID, main[0][0].CallbackData)
		text, _ = e.lastEdit(e.chat.Id, msgID)
		if !strings.Contains(text, staffMarker("settings_prot_group_note")) || strings.Contains(text, staffMarker("settings_prot_ai")) {
			t.Errorf("page = %q, want the group note alone", text)
		}
		if reads != 0 {
			t.Errorf("a group menu read the state %d times", reads)
		}
	})

	t.Run("a failed read", func(t *testing.T) {
		e := newProtectionEnv(t)
		mreqSwap(t, &protectionRead, func(context.Context, int64) (protectionState, error) {
			return protectionState{}, errors.New("the database is gone")
		})
		if text, _ := e.open(); !strings.Contains(text, staffMarker("settings_cannot_open")) {
			t.Errorf("page = %q, want the cannot-open note", text)
		}
		tr := i18n.MustNewTranslator("en")
		if state, ok := settingsProtMainState(e.bot, tr, &e.chat); ok {
			t.Errorf("Main reads %q, want the unknown mark", state)
		}
	})

	t.Run("opening writes nothing and costs one read of the bot", func(t *testing.T) {
		e := newProtectionEnv(t)
		botReads := func() int { return e.memberLookupsOf(e.chat.Id, staffTestBotID) }
		e.press("a", settingsActBack)
		if got := botReads(); got != 0 {
			t.Errorf("Main read the bot %d times, want none", got)
		}
		members, chats := len(e.fake.callsFor("getChatMember")), len(e.fake.callsFor("getChat"))
		e.open()
		if got := len(e.fake.callsFor("getChatMember")) - members; got != 2 || botReads() != 1 {
			t.Errorf("a draw made %d getChatMember calls, %d of the bot, want the presser's and one of the bot", got, botReads())
		}
		if got := len(e.fake.callsFor("getChat")) - chats; got != 1 {
			t.Errorf("a draw made %d getChat calls, want the press's own", got)
		}
		if got := e.answerCount(); got != 2 {
			t.Errorf("answers = %d, want one a press", got)
		}
		for _, model := range append(protectionTables(), &models.Chat{}) {
			var rows int64
			if err := db.DB.Model(model).Where("chat_id = ?", e.chat.Id).Count(&rows).Error; err != nil || rows != 0 {
				t.Errorf("%T rows = %d, %v", model, rows, err)
			}
		}
	})
}

// Each line reads what its feature reads: it is switched the way an admin switches it, and the feature's
// own read has to agree with the page.
func TestSettingsProtectionLinesMatchFeatures(t *testing.T) {
	bg := context.Background()
	type part struct {
		name    string
		set     func(e *protectionEnv, on bool) error
		feature func(e *protectionEnv) bool
	}
	rule := func(field func(*newcomers.Settings) *bool) func(*protectionEnv, bool) error {
		return func(e *protectionEnv, on bool) error {
			return e.newcomerRules(func(s *newcomers.Settings) { *field(s) = on })
		}
	}
	limits := func(e *protectionEnv) bool {
		s, err := newcomers.Get(bg, e.chat.Id)
		return err == nil && (s.NoLinks || s.NoForwards || s.NoMedia || s.NoMentions)
	}
	for _, c := range []part{
		{"settings_page_captcha", func(e *protectionEnv, on bool) error { return captcha.SetCaptchaEnabled(e.chat.Id, on) },
			func(e *protectionEnv) bool {
				s, err := captcha.GetCaptchaSettings(e.chat.Id)
				return err == nil && s.Enabled
			}},
		{"settings_page_antiflood", func(e *protectionEnv, on bool) error {
			return antiflood.SetFlood(e.chat.Id, map[bool]int{true: 7}[on])
		}, func(e *protectionEnv) bool { return antiflood.GetFlood(e.chat.Id).Limit > 0 }},
		{"settings_prot_repeat", func(e *protectionEnv, on bool) error {
			return e.newcomerRules(func(s *newcomers.Settings) {
				s.RepeatAction = map[bool]int{true: newcomers.RepeatDeleteMute, false: newcomers.RepeatOff}[on]
			})
		}, func(e *protectionEnv) bool {
			s, err := newcomers.Get(bg, e.chat.Id)
			return err == nil && s.RepeatAction != newcomers.RepeatOff
		}},
		{"settings_prot_newcomers", rule(func(s *newcomers.Settings) *bool { return &s.NoLinks }), limits},
		{"settings_prot_newcomers", rule(func(s *newcomers.Settings) *bool { return &s.NoForwards }), limits},
		{"settings_prot_newcomers", rule(func(s *newcomers.Settings) *bool { return &s.NoMedia }), limits},
		{"settings_prot_newcomers", rule(func(s *newcomers.Settings) *bool { return &s.NoMentions }), limits},
		{"settings_prot_ai", func(e *protectionEnv, on bool) error { return aispam.SetAISpamEnabled(e.chat.Id, on) },
			func(e *protectionEnv) bool { return aispamModeNow(bg, e.chat.Id) == aispam.ModeOn }},
		{"settings_prot_disguised", func(e *protectionEnv, on bool) error {
			return filteropts.SetCatchDisguised(bg, e.chat.Id, on, 1)
		}, func(e *protectionEnv) bool {
			o, err := filteropts.Get(bg, e.chat.Id)
			return err == nil && o.CatchDisguised
		}},
		{"settings_page_log", func(e *protectionEnv, on bool) error {
			if on {
				return logchannels.Set(e.chat.Id, "Group", uniqueModuleChatID())
			}
			return logchannels.Unset(e.chat.Id)
		}, func(e *protectionEnv) bool { return logchannels.Get(e.chat.Id) != nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newProtectionEnv(t)
			tr := i18n.MustNewTranslator("en")
			for _, on := range []bool{true, false} {
				e.must(c.set(e, on))
				if got := c.feature(e); got != on {
					t.Fatalf("the feature reads %v after it was set %v", got, on)
				}
				want := []string(nil)
				if on {
					want = []string{c.name}
				}
				state, ok := settingsProtMainState(e.bot, tr, &e.chat)
				if wantState := fmt.Sprintf("%s %d 8", staffMarker("settings_state_prot_on"), len(want)); !ok || state != wantState {
					t.Errorf("set %v: Main reads %q (%v), want %q", on, state, ok, wantState)
				}
				text, _ := e.open()
				if got := protectionOn(t, text); !slices.Equal(got, want) {
					t.Errorf("set %v: the page shows %v on, want %v", on, got, want)
				}
			}
		})
	}

	t.Run("what is no protection counts as none", func(t *testing.T) {
		e := newProtectionEnv(t)
		setStaffLogChannel(t, e.chat.Id, uniqueModuleChatID())
		e.must(aispam.SetMode(bg, e.chat.Id, aispam.ModePractice),
			e.newcomerRules(func(s *newcomers.Settings) { s.AIOnlyRisky, s.ReactionGuard = true, true }))
		text, _ := e.open()
		if got := protectionOn(t, text); !slices.Equal(got, []string{"settings_page_log"}) {
			t.Errorf("on = %v, want the log channel alone", got)
		}
		if !strings.Contains(text, staffMarker("settings_prot_ai")+" — "+staffMarker("settings_btn_as_mode_practice")) {
			t.Errorf("the AI line does not say practice:\n%s", text)
		}
	})
}

func TestSettingsProtectionProblems(t *testing.T) {
	bg := context.Background()
	line := func(key string, features ...string) string {
		text := staffMarker(key)
		names := make([]string, 0, len(features))
		for _, f := range features {
			names = append(names, staffMarker(f))
		}
		if len(names) > 0 {
			text += " " + strings.Join(names, ", ")
		}
		return text
	}
	no := func(key string, features ...string) string { return "🚫 " + line(key, features...) }
	unknown := "❔ " + line("settings_prot_unknown")
	rights := func(restrict, del, invite bool) func(*protectionEnv) {
		return func(e *protectionEnv) {
			e.fake.setBotMember(e.chat.Id, lockdownBotAdminJSON(restrict, del, invite))
		}
	}
	allOn := func(e *protectionEnv) {
		e.must(captcha.SetCaptchaEnabled(e.chat.Id, true), antiflood.SetFlood(e.chat.Id, 5),
			e.newcomerRules(func(s *newcomers.Settings) { s.NoLinks, s.RepeatAction = true, newcomers.RepeatDelete }),
			aispam.SetAISpamEnabled(e.chat.Id, true), greetings.SetShouldAutoApprove(e.chat.Id, true))
	}
	aiPaused := func(e *protectionEnv) {
		e.must(aispam.SetAISpamEnabled(e.chat.Id, true))
		aispamRightless.mu.Lock()
		aispamRightless.next[e.chat.Id] = raidNow().Add(aispamRightEvery)
		aispamRightless.mu.Unlock()
	}
	for _, c := range []struct {
		name string
		set  []func(*protectionEnv)
		want []string
		// main is whether Main says that something does not work: only what needs no Telegram call.
		main bool
	}{
		{"every right, everything on", []func(*protectionEnv){allOn}, nil, false},
		{"no administrator", []func(*protectionEnv){allOn, func(e *protectionEnv) {
			e.fake.setBotMember(e.chat.Id, fmt.Sprintf(`{"status":"member","user":{"id":%d,"is_bot":true,"first_name":"X"}}`, staffTestBotID))
		}}, []string{no("settings_prot_no_admin")}, false},
		{"no right to delete", []func(*protectionEnv){allOn, rights(true, false, true)}, []string{
			no("settings_prot_no_delete", "settings_page_aispam", "settings_page_newcomers", "bot_alarm_feature_repeat"),
		}, false},
		{"no right to restrict", []func(*protectionEnv){allOn, rights(false, true, true)}, []string{
			no("settings_prot_no_restrict", "settings_page_captcha", "settings_page_antiflood", "bot_alarm_feature_lockdown"),
		}, false},
		{"no right to invite", []func(*protectionEnv){allOn, rights(true, true, false)}, []string{
			no("settings_prot_no_invite", "settings_prot_autoapprove"),
		}, false},
		{"rights nothing here needs", []func(*protectionEnv){(*protectionEnv).raidsOff, rights(false, false, false)}, nil, false},
		{"a basic group", []func(*protectionEnv){(*protectionEnv).raidsOff, func(e *protectionEnv) {
			e.must(captcha.SetCaptchaEnabled(e.chat.Id, true))
			e.fake.setChatType(e.chat.Id, "group")
		}, rights(false, false, false)}, []string{no("settings_prot_basic", "settings_page_captcha")}, false},
		{"Telegram gives no answer", []func(*protectionEnv){allOn, func(e *protectionEnv) {
			e.fake.script("getChatMember", e.chat.Id, nil, errors.New("timeout"))
		}}, []string{unknown}, false},
		{"the AI filter without a provider", []func(*protectionEnv){func(e *protectionEnv) {
			e.must(aispam.SetAISpamEnabled(e.chat.Id, true))
			withAISpamNotConfigured(e.t, aispamProviderValueEmpty)
		}}, []string{no("settings_prot_ai_cannot")}, true},
		{"practice without a provider", []func(*protectionEnv){func(e *protectionEnv) {
			e.must(aispam.SetMode(bg, e.chat.Id, aispam.ModePractice))
			withAISpamNotConfigured(e.t, aispamSwitchOff)
		}}, []string{no("settings_prot_ai_cannot")}, true},
		{"practice without a log channel", []func(*protectionEnv){func(e *protectionEnv) {
			e.must(aispam.SetMode(bg, e.chat.Id, aispam.ModePractice))
		}}, []string{no("settings_prot_practice")}, true},
		{"practice with the category off", []func(*protectionEnv){func(e *protectionEnv) {
			channel := uniqueModuleChatID()
			e.fake.setBotMember(channel, protectionPosterJSON(true))
			setStaffLogChannel(e.t, e.chat.Id, channel)
			e.must(aispam.SetMode(bg, e.chat.Id, aispam.ModePractice),
				logchannels.SetCategory(e.chat.Id, logchannels.CategoryAutomated, false))
		}}, []string{no("settings_prot_practice")}, true},
		{"AI checks paused, the right still missing", []func(*protectionEnv){aiPaused, (*protectionEnv).raidsOff, rights(true, false, true)},
			[]string{no("settings_prot_no_delete", "settings_page_aispam")}, true},
		{"AI checks paused, no answer", []func(*protectionEnv){aiPaused, func(e *protectionEnv) {
			e.fake.script("getChatMember", e.chat.Id, nil, errors.New("timeout"))
		}}, []string{no("settings_prot_ai_paused"), unknown}, true},
		{"the web captcha is away", []func(*protectionEnv){func(e *protectionEnv) {
			settingsCaptchaInstallDeadWeb(e.t, e.settingsEnv)
			settingsCaptchaStoreMode(e.t, e.chat.Id, "turnstile")
			e.must(captcha.SetCaptchaEnabled(e.chat.Id, true))
		}}, []string{no("settings_prot_captcha_web")}, true},
		{"the web captcha works", []func(*protectionEnv){func(e *protectionEnv) {
			settingsCaptchaInstallWeb(e.t, e.settingsEnv)
			settingsCaptchaStoreMode(e.t, e.chat.Id, "turnstile")
			e.must(captcha.SetCaptchaEnabled(e.chat.Id, true))
		}}, nil, false},
		{"Redis is away", []func(*protectionEnv){func(e *protectionEnv) {
			e.must(e.newcomerRules(func(s *newcomers.Settings) { s.ReactionGuard, s.RepeatAction = true, newcomers.RepeatDelete }))
			e.redis.SetError("the server is gone")
		}}, []string{no("settings_prot_no_redis", "bot_alarm_feature_repeat", "modlog_rule_reaction", "bot_alarm_feature_lockdown")}, true},
		{"Redis is away and nothing needs it", []func(*protectionEnv){(*protectionEnv).raidsOff, func(e *protectionEnv) {
			e.redis.SetError("the server is gone")
		}}, nil, false},
		{"a log channel the bot cannot post in", []func(*protectionEnv){func(e *protectionEnv) {
			channel := uniqueModuleChatID()
			e.fake.setBotMember(channel, protectionPosterJSON(false))
			setStaffLogChannel(e.t, e.chat.Id, channel)
		}}, []string{no("settings_prot_log_refused")}, false},
		{"a log channel the bot was removed from", []func(*protectionEnv){func(e *protectionEnv) {
			channel := uniqueModuleChatID()
			e.fake.setBotMember(channel, protectionPosterJSON(true))
			e.fake.script("getChatMember", channel, staffFakeError(403, "Forbidden: bot is not a member of the channel chat"))
			setStaffLogChannel(e.t, e.chat.Id, channel)
		}}, []string{no("settings_prot_log_refused")}, false},
		{"a log channel that gives no answer", []func(*protectionEnv){func(e *protectionEnv) {
			channel := uniqueModuleChatID()
			e.fake.setBotMember(channel, protectionPosterJSON(true))
			e.fake.script("getChatMember", channel, staffFakeError(500, "Internal Server Error"))
			setStaffLogChannel(e.t, e.chat.Id, channel)
		}}, []string{unknown}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newProtectionEnv(t)
			for _, set := range c.set {
				set(e)
			}
			state, ok := settingsProtMainState(e.bot, i18n.MustNewTranslator("en"), &e.chat)
			if got := state == staffMarker("settings_state_prot_problem"); !ok || got != c.main {
				t.Errorf("Main reads %q (%v), want the problem state %v", state, ok, c.main)
			}
			text, _ := e.open()
			if got := protectionProblems(text); !slices.Equal(got, c.want) {
				t.Errorf("problems = %q\nwant %q", got, c.want)
			}
			broken := slices.ContainsFunc(c.want, func(line string) bool { return line != unknown })
			if got := strings.Contains(text, staffMarker("settings_prot_broken")); got != broken {
				t.Errorf("the page says that something does not work: %v, want %v:\n%s", got, broken, text)
			}
		})
	}

	t.Run("a draw that finds the right back ends the pause", func(t *testing.T) {
		e := newProtectionEnv(t)
		aiPaused(e)
		text, _ := e.open()
		if got := protectionProblems(text); got != nil || aispamPausedForRight(e.chat.Id) {
			t.Errorf("problems = %q, paused = %v, want neither", got, aispamPausedForRight(e.chat.Id))
		}
	})
}

// protectionPosterJSON is the bot as an administrator of a channel.
func protectionPosterJSON(canPost bool) string {
	return fmt.Sprintf(`{"status":"administrator","user":{"id":%d,"is_bot":true,"first_name":"Xenobot-72"},"can_manage_chat":true,"can_post_messages":%t}`,
		staffTestBotID, canPost)
}

func TestSettingsProtectionTelegramHints(t *testing.T) {
	slow, open := staffMarker("settings_prot_slow"), staffMarker("settings_prot_open_write")
	for _, c := range []struct {
		name, chat, typ string
		want            []string
	}{
		{"a private group without slow mode", ``, "supergroup", []string{slow}},
		{"slow mode on", `,"slow_mode_delay":30`, "supergroup", nil},
		{"a public group", `,"username":"somegroup"`, "supergroup", []string{slow, open}},
		{"a group linked to a channel", `,"linked_chat_id":-1001234567890,"slow_mode_delay":10`, "supergroup", []string{open}},
		{"only members write", `,"username":"somegroup","join_to_send_messages":true`, "supergroup", []string{slow}},
		{"a basic group has neither", ``, "group", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newProtectionEnv(t)
			e.fake.setChatType(e.chat.Id, c.typ)
			e.fake.setChatExtra(e.chat.Id, c.chat)
			text, _ := e.open()
			_, block, found := strings.Cut(text, staffMarker("settings_prot_telegram")+"\n")
			if found != (len(c.want) > 0) {
				t.Fatalf("heading shown = %v, want %v:\n%s", found, len(c.want) > 0, text)
			}
			var got []string
			if found {
				for _, line := range strings.Split(block, "\n") {
					got = append(got, strings.TrimPrefix(line, "• "))
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("hints = %q, want %q", got, c.want)
			}
		})
	}
}

// The page is the group's own: it does not exist in a Staff Group, and it names neither the Staff Group
// nor the log channel of a linked one.
func TestSettingsProtectionStaffGroup(t *testing.T) {
	for name, lookup := range map[string]func(int64) (*models.StaffGroup, error){
		"a Staff Group": func(int64) (*models.StaffGroup, error) { return &models.StaffGroup{}, nil },
		"a failed read": func(int64) (*models.StaffGroup, error) { return nil, errors.New("boom") },
	} {
		t.Run(name, func(t *testing.T) {
			e := newProtectionEnv(t)
			mreqSwap(t, &settingsProtStaffLookup, lookup)
			if slicesHasKey(settingsMainEntries(e.bot, i18n.MustNewTranslator("en"), &e.chat, true, true), settingsPageProtection) {
				t.Error("Protection is on Main")
			}
			for _, fields := range [][]string{
				{"a", settingsActOpen, "p", settingsPageProtection},
				{"a", settingsActProtSet},
				protectionYes(),
			} {
				e.press(fields...)
				settingsNCWantAlert(t, e.settingsEnv, "common_callback_invalid_request")
			}
			if s := e.stored(); protectionCount(s) != 0 {
				t.Errorf("a refused press wrote %+v", s)
			}
		})
	}
	t.Run("a linked group's page names nobody", func(t *testing.T) {
		e := newProtectionEnv(t)
		staffChat := linkLockdownStaffGroup(e.lockdownEnv)
		channel := uniqueModuleChatID()
		e.fake.setBotMember(channel, protectionPosterJSON(false))
		setStaffLogChannel(t, e.chat.Id, channel)
		e.open()
		if group, log := e.memberLookupsOf(e.chat.Id, staffTestBotID), e.memberLookupsOf(channel, staffTestBotID); group != 1 || log != 1 {
			t.Errorf("a draw read the bot %d times in the group and %d times in the log channel, want once each", group, log)
		}
		for _, call := range callsToChat(e.fake.staffBotClient, "editMessageText", e.owner.Id) {
			all := fmt.Sprint(call.Params)
			for _, secret := range []string{staffChat.Title, fmt.Sprint(staffChat.Id), fmt.Sprint(channel)} {
				if strings.Contains(all, secret) {
					t.Errorf("the page names %q", secret)
				}
			}
		}
	})
}

// A blocked word gives the bot something to delete, whatever the eight lines say.
func TestSettingsProtectionNamesOtherFeatures(t *testing.T) {
	e := newProtectionEnv(t)
	e.raidsOff()
	e.must(blacklists.AddBlacklistTimedContext(context.Background(), e.chat.Id, "spam", "none", 0))
	e.fake.setBotMember(e.chat.Id, lockdownBotAdminJSON(true, false, true))
	text, _ := e.open()
	want := []string{"🚫 " + staffMarker("settings_prot_no_delete") + " " + staffMarker("settings_page_blacklist")}
	if got := protectionProblems(text); !slices.Equal(got, want) {
		t.Errorf("problems = %q, want %q", got, want)
	}
}

// protectionWorstFacts draws every problem at once, naming every feature, and every hint.
func protectionWorstFacts(on bool) settingsProtFacts {
	var features []string
	for _, f := range botRightFeatures {
		features = append(features, f.NameKey)
	}
	s := protectionState{
		Captcha: &models.CaptchaSettings{Enabled: on, CaptchaMode: "turnstile"}, Flood: &models.AntifloodSettings{Action: "tmute", ActionSecs: 5400},
		AI: aispam.ModePractice, Disguised: on,
	}
	facts := settingsProtFacts{State: s, Unknown: true, Hints: []string{"settings_prot_slow", "settings_prot_open_write"}}
	for _, key := range []string{
		"settings_prot_no_delete", "settings_prot_basic", "settings_prot_no_invite", "settings_prot_ai_paused",
		"settings_prot_log_refused", "settings_prot_practice", "settings_prot_captcha_web", "settings_prot_no_redis",
	} {
		facts.Problems = append(facts.Problems, protectionProblem{Key: key, Features: features})
	}
	return facts
}

func TestSettingsProtectionFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		view := settingsWarnsViews(tr, strings.Repeat("&", 64))[0].view
		notice := settingsNoticeWarn(settingsText(tr, "chat_status_bot_restrict_error"))
		for name, screen := range map[string]settingsScreen{
			"worst page": renderSettingsProtection(view, protectionWorstFacts(false), notice),
			"calm page":  renderSettingsProtection(view, settingsProtFacts{State: protectionWorstFacts(true).State}, ""),
			"card":       renderSettingsProtectionCard(view, protectionWorstFacts(false).State),
			"result":     renderSettingsProtection(view, protectionWorstFacts(false), settingsProtSetNotice(tr, protectionSet, protectionSet)),
		} {
			settingsProtWantFit(t, code+" "+name, screen)
		}
		if state := settingsText(tr, "settings_state_prot_problem"); len([]rune(state)) > 40 {
			t.Errorf("%s: the state on Main is %q", code, state)
		}
	}
}

// settingsProtWantFit holds a screen to a menu message's limits: 3800 units, 64 bytes of callback data,
// 20 characters on a half-width button and 40 on a full one, eight rows and no unfilled placeholder.
func settingsProtWantFit(t *testing.T, name string, screen settingsScreen) {
	t.Helper()
	if units := panelUTF16Len(screen.Text); units > 3800 {
		t.Errorf("%s has %d UTF-16 units", name, units)
	}
	if strings.Contains(screen.Text, "{") || strings.Contains(screen.Text, "%!") || screen.Omitted != 0 {
		t.Errorf("%s: %d buttons left out, text %q", name, screen.Omitted, screen.Text)
	}
	if rows := len(screen.Keyboard.InlineKeyboard); rows > 8 {
		t.Errorf("%s has %d rows", name, rows)
	}
	for _, row := range screen.Keyboard.InlineKeyboard {
		for _, button := range row {
			limit := 40
			if len(row) == 2 {
				limit = 20
			}
			if n := len([]rune(button.Text)); n == 0 || n > limit || len(button.CallbackData) > 64 {
				t.Errorf("%s: button %q has %d characters and %d bytes of data", name, button.Text, n, len(button.CallbackData))
			}
		}
	}
}

func TestSettingsProtectionSet(t *testing.T) {
	bg := context.Background()
	cardLines := func(text string) (lines []string) {
		for _, line := range strings.Split(text, "\n") {
			if rest, ok := strings.CutPrefix(line, "• "); ok {
				lines = append(lines, rest)
			}
		}
		return lines
	}
	captchaLine := func(mode, action string) string {
		return staffMarker("settings_prot_set_captcha") + " " + staffMarker(mode) + " " + staffMarker(action)
	}
	floodLine := func(limit int, action string) string {
		return fmt.Sprintf("%s %d %s", staffMarker("settings_prot_set_flood"), limit, action)
	}
	timedMute := staffMarker("settings_opt_timed") + " " + staffMarker("settings_opt_tmute")
	const newcomerLimits = "settings_prot_newcomers"
	links := staffMarker(newcomerLimits) + " (" + staffMarker("settings_nc_rule_links") + ")"
	forwards := staffMarker(newcomerLimits) + " (" + staffMarker("settings_nc_rule_forwards") + ")"
	done := func(names ...string) string {
		return staffMarker("settings_prot_set_done") + " " + strings.Join(names, ", ")
	}

	t.Run("a group with nothing on gets the whole set", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.open()
		card, _ := e.tap("settings_btn_prot_set")
		lines := cardLines(card)
		if len(lines) != 6 || lines[0] != captchaLine("settings_opt_math", "settings_opt_kick") ||
			!strings.HasPrefix(lines[1], floodLine(protectionFloodLimit, timedMute)) || lines[2] != staffMarker("settings_prot_set_repeat") ||
			lines[3] != staffMarker("settings_prot_set_links") || lines[4] != staffMarker("settings_prot_set_forwards") ||
			lines[5] != staffMarker("settings_prot_set_disguised") || !strings.Contains(card, staffMarker("settings_prot_set_keep")) {
			t.Fatalf("the card lists %q", lines)
		}
		if back, _ := e.tap("settings_btn_no"); !strings.Contains(back, staffMarker("settings_prot_ai")) {
			t.Errorf("No drew %q, want the page", back)
		}
		if n := protectionCount(e.stored()); n != 0 {
			t.Fatalf("the card alone turned %d parts on", n)
		}

		e.tap("settings_btn_prot_set")
		text, keyboard := e.tap("settings_btn_yes")
		s := e.stored()
		if !s.Captcha.Enabled || s.Captcha.CaptchaMode != "math" || s.Captcha.FailureAction != "kick" {
			t.Errorf("captcha = %+v", s.Captcha)
		}
		if s.Flood.Limit != protectionFloodLimit || s.Flood.Action != "tmute" || s.Flood.ActionSecs != 3600 {
			t.Errorf("antiflood = %+v, want %d and a mute of an hour", s.Flood, protectionFloodLimit)
		}
		if want := (newcomers.Settings{NoLinks: true, NoForwards: true, RepeatAction: newcomers.RepeatDelete}); s.Newcomers != want {
			t.Errorf("newcomers = %+v, want %+v", s.Newcomers, want)
		}
		if !s.Disguised || s.AI != aispam.ModeOff || s.Log != nil {
			t.Errorf("disguised %v, AI %v, log %v: want the first on and the others untouched", s.Disguised, s.AI, s.Log)
		}
		want := done(staffMarker("settings_page_captcha"), staffMarker("settings_page_antiflood"), staffMarker("settings_prot_repeat"),
			links, forwards, staffMarker("settings_prot_disguised"))
		if !strings.Contains(text, want) || strings.Contains(text, staffMarker("settings_prot_set_failed")) {
			t.Errorf("the page does not say %q:\n%s", want, text)
		}
		if _, ok := settingsButtonByMarker(keyboard, "settings_btn_prot_set"); ok {
			t.Error("the button is still drawn with the whole set on")
		}
		if on := protectionOn(t, text); len(on) != 5 {
			t.Errorf("on = %v, want everything but the AI filter and the log channel", on)
		}
	})

	t.Run("what is set already is not listed and not touched", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.must(captcha.SetCaptchaMode(e.chat.Id, "text"), captcha.SetCaptchaFailureAction(e.chat.Id, "ban"),
			antiflood.SetFlood(e.chat.Id, 5), antiflood.SetFloodMode(e.chat.Id, "ban"),
			e.newcomerRules(func(s *newcomers.Settings) {
				s.NoLinks, s.NoMedia, s.RepeatAction = true, true, newcomers.RepeatDeleteMute
			}))
		e.open()
		card, _ := e.tap("settings_btn_prot_set")
		want := []string{captchaLine("settings_opt_text", "settings_opt_ban"), staffMarker("settings_prot_set_forwards"), staffMarker("settings_prot_set_disguised")}
		if got := cardLines(card); !slices.Equal(got, want) {
			t.Fatalf("the card lists %q, want %q", got, want)
		}
		text, _ := e.tap("settings_btn_yes")
		s := e.stored()
		if !s.Captcha.Enabled || s.Captcha.CaptchaMode != "text" || s.Captcha.FailureAction != "ban" || s.Flood.Limit != 5 || s.Flood.Action != "ban" {
			t.Errorf("captcha %+v, antiflood %+v", s.Captcha, s.Flood)
		}
		if want := (newcomers.Settings{NoLinks: true, NoForwards: true, NoMedia: true, RepeatAction: newcomers.RepeatDeleteMute}); s.Newcomers != want {
			t.Errorf("newcomers = %+v, want %+v", s.Newcomers, want)
		}
		if want := done(staffMarker("settings_page_captcha"), forwards, staffMarker("settings_prot_disguised")); !strings.Contains(text, want) {
			t.Errorf("the page does not say %q:\n%s", want, text)
		}
	})

	t.Run("the action of an antiflood that was off is kept", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.must(antiflood.SetFlood(e.chat.Id, 5), antiflood.SetFloodMode(e.chat.Id, "kick"), antiflood.SetFlood(e.chat.Id, 0))
		e.press("a", settingsActProtSet)
		card, _ := e.page()
		if want := floodLine(protectionFloodLimit, staffMarker("settings_opt_kick")); !slices.Contains(cardLines(card), want) {
			t.Errorf("the card lists %q, want %q", cardLines(card), want)
		}
		e.tap("settings_btn_yes")
		if s := e.stored(); s.Flood.Limit != protectionFloodLimit || s.Flood.Action != "kick" {
			t.Errorf("antiflood = %+v", s.Flood)
		}
	})

	t.Run("another admin's change between the two taps stands", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.press("a", settingsActProtSet)
		e.must(antiflood.SetFlood(e.chat.Id, 4), e.newcomerRules(func(s *newcomers.Settings) { s.RepeatAction = newcomers.RepeatDeleteMute }))
		text, _ := e.tap("settings_btn_yes")
		if s := e.stored(); s.Flood.Limit != 4 || s.Newcomers.RepeatAction != newcomers.RepeatDeleteMute || !s.Captcha.Enabled {
			t.Errorf("antiflood %+v, newcomers %+v, captcha %+v", s.Flood, s.Newcomers, s.Captcha)
		}
		if strings.Contains(text, done()+staffMarker("settings_page_captcha")+", "+staffMarker("settings_page_antiflood")) {
			t.Errorf("the page claims to have turned antiflood on:\n%s", text)
		}
	})

	t.Run("Yes turns on only what the card listed", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.must(antiflood.SetFlood(e.chat.Id, 5), filteropts.SetCatchDisguised(bg, e.chat.Id, true, 1),
			e.newcomerRules(func(s *newcomers.Settings) {
				s.NoLinks, s.NoForwards, s.RepeatAction = true, true, newcomers.RepeatDelete
			}))
		e.press("a", settingsActProtSet)
		card, keyboard := e.page()
		if want := []string{captchaLine("settings_opt_math", "settings_opt_kick")}; !slices.Equal(cardLines(card), want) {
			t.Fatalf("the card lists %q, want %q", cardLines(card), want)
		}
		yes, _ := settingsButtonByMarker(keyboard, "settings_btn_yes")
		e.must(antiflood.SetFlood(e.chat.Id, 0)) // another admin does not want it
		text, _ := e.tap("settings_btn_yes")
		if s := e.stored(); !s.Captcha.Enabled || s.Flood.Limit != 0 {
			t.Errorf("captcha %+v, antiflood %+v: want the captcha on and antiflood left off", s.Captcha, s.Flood)
		}
		if want := done(staffMarker("settings_page_captcha")); !strings.HasSuffix(text, want) {
			t.Errorf("the page does not end with %q:\n%s", want, text)
		}

		// The same Yes once more: nothing it stands for is off, and yet not everything is on.
		e.pressRaw(settingsPrivateChat(e.owner), e.owner, settingsProtMsgID, yes.CallbackData)
		text, _ = e.page()
		if s := e.stored(); s.Flood.Limit != 0 || strings.Contains(text, staffMarker("settings_prot_set_none")) {
			t.Errorf("antiflood %+v, page:\n%s", s.Flood, text)
		}
	})

	t.Run("a limit set since the state was read stands", func(t *testing.T) {
		e := newProtectionEnv(t)
		off := protectionSetOff(e.stored())
		e.must(antiflood.SetFlood(e.chat.Id, 4))
		if _, failed := protectionTurnOn(e.bot, &e.chat, e.owner.Id, off); len(failed) != 0 {
			t.Fatalf("%d parts failed", len(failed))
		}
		if s := e.stored(); s.Flood.Limit != 4 || !s.Captcha.Enabled || !s.Disguised {
			t.Errorf("antiflood %+v, captcha %+v, disguised %v: want the other admin's 4 and the rest on", s.Flood, s.Captcha, s.Disguised)
		}
	})

	t.Run("a choice made while the set is being turned on stands", func(t *testing.T) {
		e := newProtectionEnv(t)
		var other sync.Once
		mreqSwap(t, &newcomerSettingsWrite, func(ctx context.Context, chatID, by int64, change func(*newcomers.Settings)) (newcomers.Settings, error) {
			// Right before the first of the three writes, the one of the repeated messages.
			other.Do(func() {
				e.must(e.newcomerRules(func(s *newcomers.Settings) { s.RepeatAction = newcomers.RepeatDeleteMute }))
			})
			return newcomers.Set(ctx, chatID, by, change)
		})
		e.press("a", settingsActProtSet)
		e.tap("settings_btn_yes")
		if s := e.stored(); s.Newcomers.RepeatAction != newcomers.RepeatDeleteMute || !s.Newcomers.NoLinks {
			t.Errorf("newcomers = %+v, want the other admin's Delete and mute kept", s.Newcomers)
		}
	})

	t.Run("an expired card changes nothing", func(t *testing.T) {
		e := newProtectionEnv(t)
		mreqSwap(t, &settingsCardLifetime, -2*time.Minute)
		e.press("a", settingsActProtSet)
		text, _ := e.tap("settings_btn_yes")
		if n := protectionCount(e.stored()); n != 0 || !strings.Contains(text, staffMarker("settings_card_expired")) {
			t.Errorf("%d parts on, page:\n%s", n, text)
		}
	})

	t.Run("a failure does not stop the rest", func(t *testing.T) {
		e := newProtectionEnv(t)
		mreqSwap(t, &newcomerSettingsWrite, func(context.Context, int64, int64, func(*newcomers.Settings)) (newcomers.Settings, error) {
			return newcomers.Settings{}, errors.New("the database is gone")
		})
		e.press("a", settingsActProtSet)
		text, keyboard := e.tap("settings_btn_yes")
		if s := e.stored(); !s.Captcha.Enabled || s.Flood.Limit == 0 || !s.Disguised {
			t.Errorf("stored = %+v", s)
		}
		ok := done(staffMarker("settings_page_captcha"), staffMarker("settings_page_antiflood"), staffMarker("settings_prot_disguised"))
		failed := staffMarker("settings_prot_set_failed") + " " + staffMarker("settings_prot_repeat") + ", " + links + ", " + forwards
		if !strings.Contains(text, ok) || !strings.Contains(text, failed) {
			t.Errorf("the page does not say %q and %q:\n%s", ok, failed, text)
		}
		if _, drawn := settingsButtonByMarker(keyboard, "settings_btn_prot_set"); !drawn {
			t.Error("the button is gone with a part of the set still off")
		}
	})

	t.Run("nothing left to turn on", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.must(captcha.SetCaptchaEnabled(e.chat.Id, true), antiflood.SetFlood(e.chat.Id, 3), filteropts.SetCatchDisguised(bg, e.chat.Id, true, 1),
			e.newcomerRules(func(s *newcomers.Settings) {
				s.NoLinks, s.NoForwards, s.RepeatAction = true, true, newcomers.RepeatDelete
			}))
		for _, fields := range [][]string{{"a", settingsActProtSet}, protectionYes()} {
			e.press(fields...)
			if text, _ := e.page(); !strings.Contains(text, staffMarker("settings_prot_set_none")) {
				t.Errorf("%v: page = %q", fields, text)
			}
		}
	})
}

func TestSettingsAuthorityProtectionSet(t *testing.T) {
	untouched := func(t *testing.T, e *protectionEnv) {
		t.Helper()
		if n := protectionCount(e.stored()); n != 0 {
			t.Errorf("%d parts were turned on", n)
		}
	}

	t.Run("an admin without the right to restrict reads the page and changes nothing", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.fake.setMember(e.chat.Id, e.admin.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator})
		e.pressBy(e.admin, "a", settingsActOpen, "p", settingsPageProtection)
		if text, _ := e.lastEdit(e.admin.Id, settingsProtMsgID); !strings.Contains(text, staffMarker("settings_prot_ai")) {
			t.Errorf("page = %q", text)
		}
		for _, fields := range [][]string{{"a", settingsActProtSet}, protectionYes()} {
			e.pressBy(e.admin, fields...)
			settingsNCWantAlert(t, e.settingsEnv, "settings_no_restrict")
		}
		untouched(t, e)
	})
	t.Run("an admin with the right may", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.fake.setMember(e.chat.Id, e.admin.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator, CanRestrictMembers: true})
		e.pressBy(e.admin, protectionYes()...)
		if s := e.stored(); !s.Captcha.Enabled {
			t.Errorf("stored = %+v", s)
		}
	})
	t.Run("demoted between the two taps", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.fake.setMember(e.chat.Id, e.admin.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator, CanRestrictMembers: true})
		e.pressBy(e.admin, "a", settingsActProtSet)
		e.fake.setMember(e.chat.Id, e.admin.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		e.pressBy(e.admin, protectionYes()...)
		settingsNCWantAlert(t, e.settingsEnv, "settings_not_admin")
		untouched(t, e)
	})
	t.Run("the owner let no admin in", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.setAdminsAllowed(e.chat.Id, false)
		e.pressBy(e.admin, protectionYes()...)
		settingsNCWantAlert(t, e.settingsEnv, "settings_gate_owner_only")
		untouched(t, e)
	})
	t.Run("a bot that may not restrict", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.fake.setBotRole(e.chat.Id, staffRoleAdminNoRestrict)
		e.fake.setBotMember(e.chat.Id, lockdownBotAdminJSON(false, true, true))
		cache.InvalidateAdminCache(e.chat.Id)
		e.press(protectionYes()...)
		text, _ := e.page()
		if !strings.Contains(text, settingsNoticeWarnIcon+staffMarker("chat_status_bot_restrict_error")) || !strings.Contains(text, staffMarker("settings_prot_ai")) {
			t.Errorf("page = %q, want the page with the refusal", text)
		}
		untouched(t, e)
	})
}

func TestSettingsProtectionForged(t *testing.T) {
	e := newProtectionEnv(t)
	expiry := settingsCardExpiry(time.Now())
	members := len(e.fake.callsFor("getChatMember"))
	for name, fields := range map[string][]string{
		"an ask with an extra key":            {"a", settingsActProtSet, "v", "1"},
		"an ask with an expiry":               {"a", settingsActProtSet, "e", expiry},
		"a Yes without an expiry":             {"a", settingsActProtSetYes, "v", "63"},
		"a Yes with a signed expiry":          {"a", settingsActProtSetYes, "v", "63", "e", "+" + expiry},
		"a Yes with an empty expiry":          {"a", settingsActProtSetYes, "v", "63", "e", ""},
		"a Yes with words":                    {"a", settingsActProtSetYes, "v", "63", "e", "soon"},
		"a Yes with an extra key":             append(protectionYes(), "t", "x"),
		"a Yes without its items":             {"a", settingsActProtSetYes, "e", expiry},
		"a Yes for no items":                  {"a", settingsActProtSetYes, "e", expiry, "v", "0"},
		"a Yes with signed items":             {"a", settingsActProtSetYes, "e", expiry, "v", "-1"},
		"a toggle on a page with no switches": {"a", settingsActToggle, "p", settingsPageProtection, "t", "a", "v", "1"},
	} {
		t.Run(name, func(t *testing.T) {
			e.press(fields...)
			settingsNCWantAlert(t, e.settingsEnv, "common_callback_invalid_request")
		})
	}
	t.Run("a press from a group menu", func(t *testing.T) {
		msgID := e.openMenu(e.owner)
		members = len(e.fake.callsFor("getChatMember"))
		for _, fields := range []map[string]string{
			{"a": settingsActProtSet, "u": fmt.Sprint(e.owner.Id)}, {"a": settingsActProtSetYes, "e": expiry, "v": "63", "u": fmt.Sprint(e.owner.Id)},
		} {
			e.pressRaw(e.chat, e.owner, msgID, encodeCallbackData(settingsCallbackNamespace, fields))
			settingsNCWantAlert(t, e.settingsEnv, "common_callback_invalid_request")
		}
	})
	if got := len(e.fake.callsFor("getChatMember")); got != members {
		t.Errorf("forged presses made %d member lookups, want none", got-members)
	}
	if n := protectionCount(e.stored()); n != 0 {
		t.Errorf("forged presses turned %d parts on", n)
	}
}
