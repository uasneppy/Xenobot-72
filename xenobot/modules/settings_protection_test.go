//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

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
)

const settingsProtMsgID = 9191

// protectionNames are the name keys of the seven lines, in the page's order.
var protectionNames = []string{
	"settings_page_captcha", "settings_page_antiflood", "settings_prot_repeat", "settings_prot_newcomers",
	"settings_prot_ai", "settings_prot_disguised", "settings_page_log",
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

// protectionProblems returns the lines under "Does not work right now".
func protectionProblems(text string) []string {
	_, block, found := strings.Cut(text, staffMarker("settings_prot_broken")+"\n")
	if !found {
		return nil
	}
	block, _, _ = strings.Cut(block, "\n\n")
	return strings.Split(block, "\n")
}

func TestSettingsProtectionOpens(t *testing.T) {
	t.Run("first on Main, then the seven lines and their pages", func(t *testing.T) {
		e := newProtectionEnv(t)
		e.sendPrivate(e.owner, fmt.Sprintf("/start settings_%d", e.chat.Id))
		sent := settingsPrivateOnlySent(t, e.settingsEnv, e.owner)
		main := staffKeyboardOf(sent.Params["reply_markup"])
		if len(main[0]) != 1 || settingsButtonFields(t, main[0][0])["p"] != settingsPageProtection {
			t.Fatalf("the first row of Main is %+v, want Protection alone", main[0])
		}
		lines := settingsMainLines(fmt.Sprint(sent.Params["text"]))
		want := staffMarker("settings_page_protection") + " " + staffMarker("settings_state_prot_on") + " 0 7"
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
		for _, row := range keyboard[:4] {
			for _, button := range row {
				pages = append(pages, settingsButtonFields(t, button)["p"])
			}
		}
		if want := []string{
			settingsPageCaptcha, settingsPageAntiflood, settingsPageNewcomers, settingsPageNewcomers,
			settingsPageAISpam, settingsPageBlacklist, settingsPageLog,
		}; !slices.Equal(pages, want) {
			t.Errorf("the buttons open %v, want %v", pages, want)
		}
		if got := settingsNCWidths(keyboard); !slices.Equal(got, []int{2, 2, 2, 1, 2}) {
			t.Errorf("rows = %v", got)
		}
		for i, name := range protectionNames {
			if !strings.Contains(settingsAllButtons(keyboard)[i].Text, staffMarker(name)) {
				t.Errorf("button %d = %q, want %s", i, settingsAllButtons(keyboard)[i].Text, name)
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
				if wantState := fmt.Sprintf("%s %d 7", staffMarker("settings_state_prot_on"), len(want)); !ok || state != wantState {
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
			e.press("a", settingsActOpen, "p", settingsPageProtection)
			settingsNCWantAlert(t, e.settingsEnv, "common_callback_invalid_request")
		})
	}
	t.Run("a linked group's page names nobody", func(t *testing.T) {
		e := newProtectionEnv(t)
		staffChat := linkLockdownStaffGroup(e.lockdownEnv)
		channel := uniqueModuleChatID()
		e.fake.setBotMember(channel, protectionPosterJSON(false))
		setStaffLogChannel(t, e.chat.Id, channel)
		e.open()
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

// A blocked word gives the bot something to delete, whatever the seven lines say.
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
	s := protectionState{Captcha: &models.CaptchaSettings{Enabled: on}, Flood: &models.AntifloodSettings{}, AI: aispam.ModePractice, Disguised: on}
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
