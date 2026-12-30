//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/db/connections"
	"github.com/uasneppy/Xenobot-72/xenobot/db/disabling"
	"github.com/uasneppy/Xenobot-72/xenobot/db/greetings"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/notes"
	"github.com/uasneppy/Xenobot-72/xenobot/db/pins"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reports"
	"github.com/uasneppy/Xenobot-72/xenobot/db/rules"
	"github.com/uasneppy/Xenobot-72/xenobot/db/warns"
)

// rightsEnv is one group with three administrators who are not its creator: one holding neither right,
// one with can_restrict_members alone and one with can_change_info alone.
type rightsEnv struct {
	*settingsEnv
	titleOnly, restricter, informer gotgbot.User
	target                          gotgbot.User
}

func newRightsEnv(t *testing.T) *rightsEnv {
	t.Helper()
	env := &rightsEnv{settingsEnv: newSettingsEnv(t)}
	LoadWarns(env.dispatcher)
	LoadLocks(env.dispatcher)
	LoadApprovals(env.dispatcher)
	LoadAISpam(env.dispatcher)
	LoadReports(env.dispatcher)
	LoadLogChannels(env.dispatcher)
	LoadRules(env.dispatcher)
	LoadDisabling(env.dispatcher)
	LoadLanguage(env.dispatcher)
	LoadGreetings(env.dispatcher)
	LoadNotes(env.dispatcher)
	LoadPin(env.dispatcher)
	LoadConnections(env.dispatcher)
	LoadBackup(env.dispatcher)

	env.titleOnly = gotgbot.User{Id: uniqueLinkOwnerID() + 8_100_000, FirstName: "Title"}
	env.restricter = gotgbot.User{Id: uniqueLinkOwnerID() + 8_200_000, FirstName: "Restricter"}
	env.informer = gotgbot.User{Id: uniqueLinkOwnerID() + 8_300_000, FirstName: "Informer"}
	env.fake.grantAdmin(env.chat.Id, env.titleOnly.Id, false, false)
	env.fake.grantAdmin(env.chat.Id, env.restricter.Id, true, false)
	env.fake.grantAdmin(env.chat.Id, env.informer.Id, false, true)
	env.target = env.newJoiner("Target")
	env.fake.setMember(env.chat.Id, env.target.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
	return env
}

func (e *rightsEnv) tap(from gotgbot.User, namespace string, fields map[string]string) {
	e.t.Helper()
	e.pressRaw(e.chat, from, e.updateID(), encodeCallbackData(namespace, fields))
}

// rightsCase is one write: act runs it as from, done reports whether it was stored or sent.
type rightsCase struct {
	name string
	act  func(from gotgbot.User)
	done func() bool
}

// check runs every case as the administrators who lack the right, which must store nothing, then as
// the one who holds exactly it.
func (e *rightsEnv) check(holder gotgbot.User, others []gotgbot.User, cases []rightsCase) {
	e.t.Helper()
	for _, c := range cases {
		e.t.Run(c.name, func(t *testing.T) {
			defer raidPosts.wait()
			for _, other := range others {
				c.act(other)
				if c.done() {
					t.Fatalf("%s by %s took effect without the right", c.name, other.FirstName)
				}
			}
			c.act(holder)
			if !c.done() {
				t.Fatalf("%s by %s did not take effect", c.name, holder.FirstName)
			}
		})
	}
}

func TestSettingCommandsNeedRestrictRight(t *testing.T) {
	defer raidPosts.wait()
	env := newRightsEnv(t)
	withAISpamConfigured(t)
	chatID, ctx := env.chat.Id, context.Background()
	command := func(text string) func(gotgbot.User) {
		return func(from gotgbot.User) { env.send(from, text) }
	}
	flood := func() (limit int, action string, del bool) {
		row, _, err := antiflood.GetFloodFreshContext(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		return row.Limit, row.Action, row.DeleteAntifloodMessage
	}
	captchaRow := func() (enabled bool, mode string, timeout, attempts int, action string) {
		row, err := captcha.GetCaptchaSettingsContext(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		return row.Enabled, row.CaptchaMode, row.Timeout, row.MaxAttempts, row.FailureAction
	}
	warnCount := func() int {
		n, _ := warns.GetWarnsContext(ctx, env.target.Id, chatID)
		return n
	}
	seedWarn := func() {
		if _, _, err := warns.WarnUser(env.target.Id, chatID, "seed"); err != nil {
			t.Fatal(err)
		}
	}
	locked := func(kind string) bool {
		all, err := locks.GetChatLocksCachedContext(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		return all[kind]
	}
	target := fmt.Sprint(env.target.Id)

	env.check(env.restricter, []gotgbot.User{env.titleOnly, env.informer}, []rightsCase{
		{"setflood", command("/setflood 11"), func() bool { l, _, _ := flood(); return l == 11 }},
		{"setfloodmode", command("/setfloodmode ban"), func() bool { _, a, _ := flood(); return a == "ban" }},
		{"delflood", command("/delflood on"), func() bool { _, _, d := flood(); return d }},
		{"setwarnlimit", command("/setwarnlimit 7"), func() bool { return warns.GetWarnSettingContext(ctx, chatID).WarnLimit == 7 }},
		{"setwarnmode", command("/setwarnmode ban"), func() bool { return warns.GetWarnSettingContext(ctx, chatID).WarnMode == "ban" }},
		{"resetwarns", func(from gotgbot.User) {
			if warnCount() == 0 {
				seedWarn()
			}
			env.send(from, "/resetwarns "+target)
		}, func() bool { return warnCount() == 0 }},
		{"rmwarn", func(from gotgbot.User) {
			if warnCount() == 0 {
				seedWarn()
			}
			env.send(from, "/rmwarn "+target)
		}, func() bool { return warnCount() == 0 }},
		{"remove warn button", func(from gotgbot.User) {
			if warnCount() == 0 {
				seedWarn()
			}
			env.tap(from, "rmWarn", map[string]string{"u": target})
		}, func() bool { return warnCount() == 0 }},
		{"lock", command("/lock url"), func() bool { return locked("url") }},
		{"unlock", func(from gotgbot.User) { env.send(from, "/unlock url") }, func() bool { return !locked("url") }},
		{"approve", command("/approve " + target), func() bool { return approvals.IsUserApproved(chatID, env.target.Id) }},
		{"unapprove", command("/unapprove " + target), func() bool { return !approvals.IsUserApproved(chatID, env.target.Id) }},
		{"captcha", command("/captcha on"), func() bool { on, _, _, _, _ := captchaRow(); return on }},
		{"captchamode", command("/captchamode text"), func() bool { _, m, _, _, _ := captchaRow(); return m == "text" }},
		{"captchatime", command("/captchatime 7"), func() bool { _, _, v, _, _ := captchaRow(); return v == 7 }},
		{"captchaaction", command("/captchaaction ban"), func() bool { _, _, _, _, a := captchaRow(); return a == "ban" }},
		{"captchamaxattempts", command("/captchamaxattempts 6"), func() bool { _, _, _, n, _ := captchaRow(); return n == 6 }},
		{"aispam", command("/aispam on"), func() bool {
			settings, err := aispam.LoadSettingsFresh(ctx, chatID)
			return err == nil && settings.Mode() == aispam.ModeOn
		}},
		{"reports off", command("/reports off"), func() bool {
			on, err := reports.LoadChatStatusContext(ctx, chatID)
			return err == nil && !on
		}},
	})
}

func TestSettingCommandsNeedChangeInfoRight(t *testing.T) {
	defer raidPosts.wait()
	env := newRightsEnv(t)
	chatID, ctx := env.chat.Id, context.Background()
	command := func(text string) func(gotgbot.User) {
		return func(from gotgbot.User) { env.send(from, text) }
	}
	rulesRow := func() (text, button string, private bool) {
		row, err := rules.LoadRulesSettingsContext(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if row == nil {
			return "", "", false
		}
		return row.Rules, row.RulesBtn, row.Private
	}
	greeting := func() (welcome, goodbye bool) {
		row, err := greetings.LoadSettingsContext(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		return row.WelcomeSettings.ShouldWelcome, row.GoodbyeSettings.ShouldGoodbye
	}
	logRow := func() (linked, admin bool) {
		row, err := logchannels.LoadContext(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if row == nil || row.LogChannelID == 0 {
			return false, false
		}
		return true, row.CatAdmin
	}
	if err := logchannels.Set(chatID, env.chat.Title, -1009999000001); err != nil {
		t.Fatal(err)
	}

	env.check(env.informer, []gotgbot.User{env.titleOnly, env.restricter}, []rightsCase{
		{"nolog", command("/nolog admin"), func() bool { _, on := logRow(); return !on }},
		{"log", command("/log admin"), func() bool { _, on := logRow(); return on }},
		{"unsetlog", command("/unsetlog"), func() bool { linked, _ := logRow(); return !linked }},
		{"setrules", command("/setrules be kind"), func() bool { s, _, _ := rulesRow(); return strings.Contains(s, "be kind") }},
		{"privaterules", command("/privaterules on"), func() bool { _, _, p := rulesRow(); return p }},
		{"rulesbutton", command("/rulesbutton Read"), func() bool { _, b, _ := rulesRow(); return b == "Read" }},
		{"resetrulesbutton", command("/resetrulesbutton"), func() bool { _, b, _ := rulesRow(); return b == "" }},
		{"clearrules", command("/clearrules"), func() bool { s, _, _ := rulesRow(); return s == "" }},
		{"disable", command("/disable warns"), func() bool { return len(disabling.GetChatDisabledCMDs(chatID)) == 1 }},
		{"enable", command("/enable warns"), func() bool { return len(disabling.GetChatDisabledCMDs(chatID)) == 0 }},
		{"disabledel", command("/disabledel on"), func() bool { return disabling.ShouldDel(chatID) }},
		{"welcome off", command("/welcome off"), func() bool { on, _ := greeting(); return !on }},
		{"goodbye off", command("/goodbye off"), func() bool { _, on := greeting(); return !on }},
		{"privnote", command("/privnote on"), func() bool { return notes.GetNotes(chatID).PrivateNotesEnabled() }},
		{"antichannelpin", command("/antichannelpin on"), func() bool { return pins.GetPinData(chatID).AntiChannelPin }},
		{"cleanlinked", command("/cleanlinked on"), func() bool { return pins.GetPinData(chatID).CleanLinked }},
		{"allowconnect", command("/allowconnect off"), func() bool {
			return !connections.GetChatConnectionSetting(chatID).AllowConnect
		}},
		{"lang button", func(from gotgbot.User) { env.tap(from, "change_language", map[string]string{"l": "en"}) },
			func() bool {
				code, err := lang.LoadGroupLanguageContext(ctx, chatID)
				return err == nil && code == "en"
			}},
		{"export", command("/export"), func() bool { return len(env.fake.callsFor("sendDocument")) > 0 }},
	})
}

// An anonymous admin proves who they are, and the tapper's own rights decide.
func TestSettingCommandsAnonymousAdminNeedsRight(t *testing.T) {
	env := newRightsEnv(t)
	limit := func() int {
		row, _, err := antiflood.GetFloodFreshContext(context.Background(), env.chat.Id)
		if err != nil {
			t.Fatal(err)
		}
		return row.Limit
	}
	env.sendAnonymous("/setflood 12")
	env.proofButton()
	env.tapProof(env.titleOnly)
	if limit() == 12 {
		t.Fatal("the flood limit changed for an admin without the right")
	}
	env.sendAnonymous("/setflood 12")
	env.tapProof(env.restricter)
	if limit() != 12 {
		t.Fatalf("flood limit = %d after the proof by an admin with the right, want 12", limit())
	}
}

// The buttons and forwards that write what a command writes ask for the same right.
func TestSettingDoorsBesideCommandsNeedRight(t *testing.T) {
	defer raidPosts.wait()
	env := newRightsEnv(t)
	chatID, ctx := env.chat.Id, context.Background()

	t.Run("note overwrite card", func(t *testing.T) {
		defer raidPosts.wait()
		env.send(env.informer, "/save greet old words")
		env.send(env.informer, "/save greet new words")
		var data string
		for _, sent := range env.replies() {
			for _, button := range settingsAllButtons(staffKeyboardOf(sent.Params["reply_markup"])) {
				if strings.HasPrefix(button.CallbackData, "notes.overwrite") && strings.Contains(button.CallbackData, "a=yes") {
					data = button.CallbackData
				}
			}
		}
		if data == "" {
			t.Fatal("no overwrite card was posted")
		}
		stored := func() string { return notes.GetNote(chatID, "greet").NoteContent }
		env.pressRaw(env.chat, env.titleOnly, env.updateID(), data)
		if strings.Contains(stored(), "new") {
			t.Fatal("an administrator without the right overwrote the note")
		}
		env.pressRaw(env.chat, env.informer, env.updateID(), data)
		if !strings.Contains(stored(), "new") {
			t.Fatalf("note = %q after the press by an administrator with the right", stored())
		}
	})

	t.Run("setlog forward", func(t *testing.T) {
		defer raidPosts.wait()
		const channelID, postID = int64(-1009999000002), int64(41)
		if err := storePendingMarker(setlogPendingKey(channelID, postID), []byte("1")); err != nil {
			t.Fatal(err)
		}
		forward := func(from gotgbot.User) {
			env.fake.setMember(channelID, from.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusCreator})
			id := env.updateID()
			update := &gotgbot.Update{UpdateId: id, Message: &gotgbot.Message{
				MessageId: id, Date: 1, Chat: env.chat, From: &from, Text: "/setlog",
				Entities: []gotgbot.MessageEntity{{Type: "bot_command", Length: 7}},
				ForwardOrigin: gotgbot.MessageOriginChannel{
					Date: 1, MessageId: postID, Chat: gotgbot.Chat{Id: channelID, Type: "channel"},
				},
			}}
			if err := env.dispatcher.ProcessUpdate(env.bot, update, nil); err != nil {
				t.Fatal(err)
			}
		}
		linked := func() bool {
			row, err := logchannels.LoadContext(ctx, chatID)
			return err == nil && row != nil && row.LogChannelID == channelID
		}
		forward(env.titleOnly)
		if linked() {
			t.Fatal("an administrator without the right linked a log channel")
		}
		forward(env.informer)
		if !linked() {
			t.Fatal("the marker did not stay for an administrator with the right")
		}
	})
}
