//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/adminindex"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/greetings"
	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberreq"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/raiddetection"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// alarmEnv is a group whose bot's own rights change: the lockdown env with the bot updates and
// staff watchers on its dispatcher, every raid trigger off, and the roster fed by the admin cache.
type alarmEnv struct {
	*lockdownEnv
	owner   gotgbot.User
	channel int64
}

func newAlarmEnv(t *testing.T) *alarmEnv {
	t.Helper()
	e := &alarmEnv{
		lockdownEnv: newLockdownEnv(t),
		owner:       gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Owner"},
		channel:     uniqueModuleChatID(),
	}
	id := e.chat.Id
	raidCleanup(t, id)
	staffCleanup(t, id)
	clean := func() {
		for _, model := range []any{
			&models.ChatAdminIndex{}, &models.CaptchaSettings{}, &models.AntifloodSettings{}, &models.BlacklistSettings{},
			&models.LockSettings{}, &models.AISpamSettings{}, &models.ChatNewcomerSettings{},
		} {
			db.DB.Where("chat_id = ?", id).Delete(model)
		}
		for _, prefix := range []string{
			"captcha_settings", "antiflood", "blacklist", "locks_map", "ai_spam_settings", "newcomer_settings",
		} {
			dbcache.DeleteCache(dbcache.CacheKey(prefix, id))
		}
		cache.InvalidateAdminCache(id)
	}
	clean()
	t.Cleanup(clean)
	cache.SetAdminListObserver(adminIndexObserve)
	t.Cleanup(func() { cache.SetAdminListObserver(nil) })
	for _, off := range []func(int64, bool) error{
		raiddetection.SetJoinEnabled, raiddetection.SetFloodEnabled, raiddetection.SetAIEnabled,
	} {
		if err := off(id, false); err != nil {
			t.Fatal(err)
		}
	}
	LoadStaffWatchers(e.dispatcher)
	LoadBotUpdates(e.dispatcher)
	e.ownerRow()
	return e
}

// ownerRow puts the group's creator into the bot's roster.
func (e *alarmEnv) ownerRow() {
	e.t.Helper()
	err := adminindex.ReplaceChat(context.Background(), e.chat.Id,
		[]adminindex.Entry{{UserID: e.owner.Id, Role: models.AdminIndexRoleCreator}})
	if err != nil {
		e.t.Fatal(err)
	}
}

// features turns on captcha and antiflood (restrict), and a lock and the newcomer rules (delete).
func (e *alarmEnv) features() {
	e.t.Helper()
	e.lockOn("url")
	if err := captcha.SetCaptchaEnabled(e.chat.Id, true); err != nil {
		e.t.Fatal(err)
	}
	if err := antiflood.SetFlood(e.chat.Id, 5); err != nil {
		e.t.Fatal(err)
	}
	e.newcomerRules(func(s *newcomers.Settings) { s.NoLinks = true })
}

func (e *alarmEnv) lockOn(kind string) {
	e.t.Helper()
	if err := locks.UpdateLock(e.chat.Id, kind, true); err != nil {
		e.t.Fatal(err)
	}
}

func (e *alarmEnv) newcomerRules(change func(*newcomers.Settings)) {
	e.t.Helper()
	if _, err := newcomers.Set(context.Background(), e.chat.Id, 1, change); err != nil {
		e.t.Fatal(err)
	}
}

// alarmBotAdmin and alarmBotMember are the bot's own member records.
func alarmBotAdmin(b *gotgbot.Bot, canDelete, canRestrict bool) gotgbot.ChatMember {
	return gotgbot.ChatMemberAdministrator{User: b.User, CanManageChat: true, CanDeleteMessages: canDelete, CanRestrictMembers: canRestrict}
}

func alarmBotMember(b *gotgbot.Bot) gotgbot.ChatMember { return gotgbot.ChatMemberMember{User: b.User} }

// change runs one my_chat_member update through the dispatcher and waits for its posts.
func (e *alarmEnv) change(before, after gotgbot.ChatMember) {
	e.t.Helper()
	e.changeOn(e.dispatcher, before, after)
}

func (e *alarmEnv) changeOn(d *ext.Dispatcher, before, after gotgbot.ChatMember) {
	e.t.Helper()
	admin := after.MergeChatMember()
	if admin.Status == gotgbot.ChatMemberStatusAdministrator {
		e.fake.setBotMember(e.chat.Id, lockdownBotAdminJSON(admin.CanRestrictMembers, admin.CanDeleteMessages, false))
	} else {
		e.fake.setBotMember(e.chat.Id, fmt.Sprintf(`{"status":"member","user":{"id":%d,"is_bot":true,"first_name":"Xenobot-72"}}`, staffTestBotID))
	}
	update := &gotgbot.Update{UpdateId: e.updateID(), MyChatMember: &gotgbot.ChatMemberUpdated{
		Chat: e.chat, From: e.admin, Date: 1, OldChatMember: before, NewChatMember: after,
	}}
	if err := d.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatal(err)
	}
	raidPosts.wait()
}

// wantTexts fails unless chatID was sent exactly the wanted texts, in order.
func (e *alarmEnv) wantTexts(t *testing.T, name string, chatID int64, want ...string) {
	t.Helper()
	got := e.textsTo(chatID)
	if len(got) != len(want) {
		t.Fatalf("the %s got %d messages %q, want %d", name, len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("message %d to the %s = %q, want %q", i+1, name, got[i], want[i])
		}
	}
}

func (e *alarmEnv) header() string {
	return fmt.Sprintf("<b>Lock Chat</b> (<code>%d</code>)\n", e.chat.Id)
}

// wantLogAlarm fails unless got is the log channel's post about text.
func (e *alarmEnv) wantLogAlarm(t *testing.T, got, text string) {
	t.Helper()
	head := "🤖 #" + staffMarker("log_t_bot_alarm") + "\n" + text + "\n" + logGroupLine(e.chat.Title, e.chat.Id) + "\n"
	if !strings.HasPrefix(got, head) {
		t.Errorf("the log channel got %q, want it to start with %q", got, head)
	}
}

// alarmText is a lost-right alarm in the marker locale naming the features of the given name keys.
func alarmText(key string, features ...string) string {
	names := make([]string, 0, len(features))
	for _, f := range features {
		names = append(names, staffMarker(f))
	}
	return staffMarker(key) + " " + strings.Join(names, ", ")
}

func TestBotRightsLost(t *testing.T) {
	t.Run("the delete right, told in the log channel", func(t *testing.T) {
		e := newAlarmEnv(t)
		e.features()
		setStaffLogChannel(t, e.chat.Id, e.channel)
		e.change(alarmBotAdmin(e.bot, true, true), alarmBotAdmin(e.bot, false, true))
		got := e.textsTo(e.channel)
		if len(got) != 1 {
			t.Fatalf("the log channel got %d messages %q, want 1", len(got), got)
		}
		e.wantLogAlarm(t, got[0], alarmText("bot_alarm_lost_delete", "settings_page_locks", "settings_page_newcomers"))
		e.wantTexts(t, "owner", e.owner.Id)
		e.wantTexts(t, "group", e.chat.Id)
	})

	t.Run("admin lost, told to the owner although the roster is cleared with it", func(t *testing.T) {
		e := newAlarmEnv(t)
		e.features()
		e.change(alarmBotAdmin(e.bot, true, true), alarmBotMember(e.bot))
		e.wantTexts(t, "owner", e.owner.Id, e.header()+alarmText("bot_alarm_lost_admin",
			"settings_page_captcha", "settings_page_antiflood", "settings_page_locks", "settings_page_newcomers"))
		e.wantTexts(t, "group", e.chat.Id)
		rows, err := adminindex.ListChatFresh(context.Background(), e.chat.Id)
		if err != nil || len(rows) != 0 {
			t.Fatalf("the roster holds %v (%v), want it cleared: this case proves the owner is read before that", rows, err)
		}
	})

	t.Run("both rights lost, only the one a feature needs is named", func(t *testing.T) {
		e := newAlarmEnv(t)
		e.lockOn("url")
		e.change(alarmBotAdmin(e.bot, true, true), alarmBotAdmin(e.bot, false, false))
		e.wantTexts(t, "owner", e.owner.Id, e.header()+alarmText("bot_alarm_lost_delete", "settings_page_locks"))
	})

	t.Run("both rights lost", func(t *testing.T) {
		e := newAlarmEnv(t)
		e.features()
		e.change(alarmBotAdmin(e.bot, true, true), alarmBotAdmin(e.bot, false, false))
		e.wantTexts(t, "owner", e.owner.Id, e.header()+alarmText("bot_alarm_lost_both",
			"settings_page_captcha", "settings_page_antiflood", "settings_page_locks", "settings_page_newcomers"))
	})

	t.Run("admin lost in a basic group, where only deleting stops", func(t *testing.T) {
		e := newAlarmEnv(t)
		e.chat.Type = "group"
		e.features()
		e.change(alarmBotAdmin(e.bot, false, false), alarmBotMember(e.bot))
		e.wantTexts(t, "owner", e.owner.Id,
			e.header()+alarmText("bot_alarm_lost_admin", "settings_page_locks", "settings_page_newcomers"))
	})

	t.Run("an owner the bot cannot write to: the group", func(t *testing.T) {
		e := newAlarmEnv(t)
		e.features()
		e.fake.script("sendMessage", e.owner.Id, staffFakeError(403, "Forbidden: bot can't initiate conversation with a user"))
		e.change(alarmBotAdmin(e.bot, true, true), alarmBotAdmin(e.bot, true, false))
		e.wantTexts(t, "group", e.chat.Id, alarmText("bot_alarm_lost_restrict", "settings_page_captcha", "settings_page_antiflood"))
	})

	t.Run("an answer that never came may have arrived", func(t *testing.T) {
		e := newAlarmEnv(t)
		e.features()
		e.fake.script("sendMessage", e.owner.Id, errors.New("timeout awaiting response headers"))
		e.change(alarmBotAdmin(e.bot, true, true), alarmBotAdmin(e.bot, true, false))
		e.wantTexts(t, "group", e.chat.Id)
	})

	t.Run("the right to invite is no alarm, although auto-approval needs it", func(t *testing.T) {
		e := newAlarmEnv(t)
		if err := greetings.SetShouldAutoApprove(e.chat.Id, true); err != nil {
			t.Fatal(err)
		}
		admin := func(invite bool) gotgbot.ChatMember {
			return gotgbot.ChatMemberAdministrator{User: e.bot.User, CanDeleteMessages: true, CanRestrictMembers: true, CanInviteUsers: invite}
		}
		e.change(admin(true), admin(false))
		e.change(admin(false), admin(true))
		e.wantTexts(t, "owner", e.owner.Id)
		e.wantTexts(t, "group", e.chat.Id)
	})

	t.Run("no feature needs it, or the bot left, or nothing was lost", func(t *testing.T) {
		e := newAlarmEnv(t)
		e.lockOn("url")
		e.change(alarmBotAdmin(e.bot, true, true), alarmBotAdmin(e.bot, true, false))
		e.change(alarmBotAdmin(e.bot, true, true), alarmBotAdmin(e.bot, true, true))
		e.change(alarmBotAdmin(e.bot, false, true), alarmBotMember(e.bot))
		e.change(alarmBotAdmin(e.bot, true, true), gotgbot.ChatMemberLeft{User: e.bot.User})
		e.change(alarmBotAdmin(e.bot, true, true), gotgbot.ChatMemberBanned{User: e.bot.User})
		e.wantTexts(t, "owner", e.owner.Id)
		e.wantTexts(t, "group", e.chat.Id)
	})

	t.Run("a setting that cannot be read is not listed", func(t *testing.T) {
		e := newAlarmEnv(t)
		e.features()
		mreqSwap(t, &botAlarmLocksRead, func(context.Context, int64) (map[string]bool, error) {
			return nil, errors.New("the database is gone")
		})
		e.change(alarmBotAdmin(e.bot, true, true), alarmBotAdmin(e.bot, false, true))
		e.wantTexts(t, "owner", e.owner.Id, e.header()+alarmText("bot_alarm_lost_delete", "settings_page_newcomers"))
	})
}

func TestBotRightsBack(t *testing.T) {
	t.Run("one line, to whoever reads it, once", func(t *testing.T) {
		e := newAlarmEnv(t)
		e.features()
		e.change(alarmBotAdmin(e.bot, true, true), alarmBotMember(e.bot))
		replica := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
		LoadBotUpdates(replica)
		e.ownerRow()
		e.changeOn(replica, alarmBotMember(e.bot), alarmBotAdmin(e.bot, true, false))
		e.change(alarmBotMember(e.bot), alarmBotAdmin(e.bot, true, false))
		e.ownerRow()
		e.change(alarmBotAdmin(e.bot, true, false), alarmBotAdmin(e.bot, true, true))
		got := e.textsTo(e.owner.Id)
		got = append(got, e.textsTo(e.chat.Id)...)
		if len(got) != 3 || !strings.HasSuffix(got[1], staffMarker("bot_alarm_back_delete")) ||
			!strings.HasSuffix(got[2], staffMarker("bot_alarm_back_restrict")) {
			t.Fatalf("messages = %q, want the loss, the delete right back once and the restrict right back once", got)
		}
	})

	t.Run("both at once", func(t *testing.T) {
		e := newAlarmEnv(t)
		e.features()
		setStaffLogChannel(t, e.chat.Id, e.channel)
		e.change(alarmBotAdmin(e.bot, true, true), alarmBotMember(e.bot))
		e.change(alarmBotMember(e.bot), alarmBotAdmin(e.bot, true, true))
		got := e.textsTo(e.channel)
		if len(got) != 2 {
			t.Fatalf("the log channel got %q, want the loss and one line about both rights", got)
		}
		e.wantLogAlarm(t, got[1], staffMarker("bot_alarm_back_both"))
	})

	t.Run("a first promotion is nobody's news", func(t *testing.T) {
		e := newAlarmEnv(t)
		e.features()
		e.change(alarmBotMember(e.bot), alarmBotAdmin(e.bot, true, true))
		e.wantTexts(t, "owner", e.owner.Id)
		e.wantTexts(t, "group", e.chat.Id)
	})
}

// A linked group's Staff Group already hears that the bot is no admin or cannot restrict members;
// the delete right is the one fact it does not hear.
func TestBotRightsLostInLinkedGroup(t *testing.T) {
	e := newAlarmEnv(t)
	staffChat := linkLockdownStaffGroup(e.lockdownEnv)
	e.features()

	e.change(alarmBotAdmin(e.bot, true, true), alarmBotAdmin(e.bot, false, false))
	e.wantTexts(t, "owner", e.owner.Id,
		e.header()+alarmText("bot_alarm_lost_delete", "settings_page_locks", "settings_page_newcomers"))
	if got := e.textsTo(staffChat.Id); len(got) != 1 {
		t.Fatalf("the Staff Group got %q, want its one heads-up", got)
	}

	e.ownerRow()
	e.change(alarmBotAdmin(e.bot, false, false), alarmBotAdmin(e.bot, true, true))
	e.change(alarmBotAdmin(e.bot, true, true), alarmBotMember(e.bot))
	if got := e.textsTo(staffChat.Id); len(got) != 3 {
		t.Fatalf("the Staff Group got %q, want its three heads-ups", got)
	}
	got := append(e.textsTo(e.owner.Id), e.textsTo(e.chat.Id)...)
	if len(got) != 2 || !strings.HasSuffix(got[1], staffMarker("bot_alarm_back_delete")) {
		t.Fatalf("the owner and the group got %q, want the delete right lost and back, and nothing about admin", got)
	}
}

// TestBotRightFeatures ties every feature of the alarm to the rights it uses as it is set.
func TestBotRightFeatures(t *testing.T) {
	withAINotConfigured(t, mreqAINoKey)
	withAISpamConfigured(t)
	const none, del, restrict = botRight(0), botRightDelete, botRightRestrict
	word := func(action string, secs int) func(*alarmEnv) error {
		return func(e *alarmEnv) error {
			return blacklists.AddBlacklistTimedContext(context.Background(), e.chat.Id, "spam", action, secs)
		}
	}
	rule := func(change func(*newcomers.Settings)) func(*alarmEnv) error {
		return func(e *alarmEnv) error { e.newcomerRules(change); return nil }
	}
	requirement := func(rule memberreq.Rule, action int, deletes bool) func(*alarmEnv) error {
		return func(e *alarmEnv) error {
			return errors.Join(memberreq.SetRuleAction(context.Background(), e.chat.Id, rule, action),
				memberreq.SetDeleteMessages(context.Background(), e.chat.Id, deletes))
		}
	}
	sources := func(action string, listed bool) func(*alarmEnv) error {
		return func(e *alarmEnv) error {
			staffChat := linkLockdownStaffGroup(e.lockdownEnv)
			if listed {
				if _, err := staff.AddForwardBlock(context.Background(), staffChat.Id, uniqueModuleChatID(), "Adverts", e.owner.Id); err != nil {
					return err
				}
			}
			return staff.SetForwardBlockAction(context.Background(), staffChat.Id, e.owner.Id, action)
		}
	}
	deletes := func(kind string, delay int) func(*alarmEnv) error {
		return func(e *alarmEnv) error { return deletion.SetRule(context.Background(), e.chat.Id, kind, delay) }
	}
	for _, tt := range []struct {
		name    string
		set     func(e *alarmEnv) error
		feature string
		want    botRight
	}{
		{"nothing on", nil, "", none},
		{"captcha", func(e *alarmEnv) error { return captcha.SetCaptchaEnabled(e.chat.Id, true) }, "settings_page_captcha", restrict},
		{"antiflood", func(e *alarmEnv) error { return antiflood.SetFlood(e.chat.Id, 5) }, "settings_page_antiflood", restrict},
		{"antiflood that deletes the flood", func(e *alarmEnv) error {
			return errors.Join(antiflood.SetFlood(e.chat.Id, 5), antiflood.SetFloodMsgDel(e.chat.Id, true))
		}, "settings_page_antiflood", del | restrict},
		{"antiflood off", func(e *alarmEnv) error { return antiflood.SetFlood(e.chat.Id, 0) }, "", none},
		{"blocked words, delete only", word("none", 0), "settings_page_blacklist", del},
		{"blocked words, warn", word("warn", 0), "settings_page_blacklist", del},
		{"blocked words, timed mute", word("tmute", 3600), "settings_page_blacklist", del | restrict},
		{"locks", func(e *alarmEnv) error { return locks.UpdateLock(e.chat.Id, "url", true) }, "settings_page_locks", del},
		{"the bots lock", func(e *alarmEnv) error { return locks.UpdateLock(e.chat.Id, "bots", true) }, "settings_page_locks", restrict},
		{"an unlocked lock", func(e *alarmEnv) error { return locks.UpdateLock(e.chat.Id, "url", false) }, "", none},
		{"AI spam", func(e *alarmEnv) error { return aispam.SetMode(context.Background(), e.chat.Id, aispam.ModeOn) }, "settings_page_aispam", del},
		{"AI spam practice", func(e *alarmEnv) error { return aispam.SetMode(context.Background(), e.chat.Id, aispam.ModePractice) }, "", none},
		{"AI spam practice with pictures", func(e *alarmEnv) error {
			withAIConfigured(e.t)
			setStaffLogChannel(e.t, e.chat.Id, e.channel)
			err := errors.Join(aispam.SetMode(context.Background(), e.chat.Id, aispam.ModePractice),
				aispam.SetDeleteImages(context.Background(), e.chat.Id, true))
			if !aispamPicturesOn(context.Background(), e.chat.Id) {
				err = errors.Join(err, errors.New("no picture is judged, so the case proves nothing"))
			}
			return err
		}, "", none},
		{"newcomer links", rule(func(s *newcomers.Settings) { s.NoLinks = true }), "settings_page_newcomers", del},
		{"reaction spam", rule(func(s *newcomers.Settings) { s.ReactionGuard = true }), "settings_page_newcomers", del},
		{"AI only when risky", rule(func(s *newcomers.Settings) { s.AIOnlyRisky = true }), "", none},
		{"repeats, delete", rule(func(s *newcomers.Settings) { s.RepeatAction = newcomers.RepeatDelete }), "bot_alarm_feature_repeat", del},
		{"repeats, delete and mute", rule(func(s *newcomers.Settings) { s.RepeatAction = newcomers.RepeatDeleteMute }), "bot_alarm_feature_repeat", del | restrict},
		{"join surge", func(e *alarmEnv) error { return raiddetection.SetJoinEnabled(e.chat.Id, true) }, "bot_alarm_feature_lockdown", restrict},
		{"flood trigger", func(e *alarmEnv) error { return raiddetection.SetFloodEnabled(e.chat.Id, true) }, "bot_alarm_feature_lockdown", restrict},
		{"a requirement that mutes", requirement(memberreq.RuleUsername, models.RequirementActionMute, false), "settings_page_mreq", restrict},
		{"a requirement that warns", requirement(memberreq.RuleUsername, models.RequirementActionWarn, false), "", none},
		{"a requirement that warns and deletes", requirement(memberreq.RuleUsername, models.RequirementActionWarn, true), "settings_page_mreq", del},
		{"requirements off, delete messages on", requirement(memberreq.RuleUsername, models.RequirementActionOff, true), "", none},
		{"an AI name rule that cannot run", requirement(memberreq.RuleAI, models.RequirementActionBan, true), "", none},
		{"blocked sources, delete only", sources("none", true), "settings_page_fwdblock", del},
		{"blocked sources, ban", sources("ban", true), "settings_page_fwdblock", del | restrict},
		{"no blocked source", sources("ban", false), "", none},
		{"members' commands deleted", deletes(deletion.KindMemberCommands, 0), "settings_page_del", del},
		{"pin messages deleted", deletes(deletion.KindPinned, 0), "settings_page_del", del},
		{"join messages deleted", func(e *alarmEnv) error {
			return deletion.ApplyCleanServiceFlag(context.Background(), e.chat.Id, true)
		}, "settings_page_del", del},
		{"the bot's own messages deleted", deletes(deletion.KindBotWelcome, 60), "", none},
		{"a Staff Group's rules, which never act", func(e *alarmEnv) error {
			_, err := staff.CreateStaffGroup(e.chat.Id, e.owner.Id, e.chat.Title)
			return errors.Join(err, deletes(deletion.KindMemberCommands, 0)(e))
		}, "", none},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newAlarmEnv(t)
			deletionCleanup(t, e.chat.Id)
			memberReqCleanup(t, []int64{e.chat.Id}, nil)
			if tt.set != nil {
				if err := tt.set(e); err != nil {
					t.Fatal(err)
				}
			}
			for _, right := range []botRight{del, restrict} {
				got, _ := botRightFeaturesOf(e.chat.Id, right)
				want := ""
				if tt.want&right != 0 {
					want = tt.feature
				}
				if strings.Join(got, ",") != want {
					t.Errorf("without right %d these stop: %v, want %q", right, got, want)
				}
			}
		})
	}
}

func TestBotAlarmOnce(t *testing.T) {
	e := newAlarmEnv(t)
	setStaffLogChannel(t, e.chat.Id, e.channel)
	e.fake.script("sendMessage", e.channel, staffFakeError(403, "Forbidden: bot was kicked from the channel chat"))
	e.fake.script("sendMessage", e.owner.Id, staffFakeError(403, "Forbidden: bot was blocked by the user"))
	e.fake.script("sendMessage", e.chat.Id, staffFakeError(400, "Bad Request: not enough rights to send text messages"))
	alarm := func(kind string) bool { return postBotAlarmOnce(e.bot, &e.chat, kind, "bot_alarm_back_both", nil) }

	if alarm("captcha") {
		t.Fatal("an alarm nobody received was reported as told")
	}
	if !alarm("captcha") {
		t.Fatal("the latch of an alarm nobody received was not given back")
	}
	if alarm("captcha") {
		t.Fatal("the same alarm was told twice in a day")
	}
	if !alarm("aispam") {
		t.Fatal("an alarm of another kind was held back")
	}
	e.redis.FastForward(24*time.Hour + time.Second)
	if !alarm("captcha") {
		t.Fatal("the alarm was held back after a day")
	}
	if got := len(e.textsTo(e.channel)); got != 3 {
		t.Fatalf("the log channel got %d alarms, want 3", got)
	}

	e.redis.SetError("the server is gone")
	if alarm("later") || len(e.textsTo(e.channel)) != 3 {
		t.Fatal("an alarm that must come once a day was sent with no way to remember it")
	}
}

// A joiner the captcha cannot mute gets in unchecked, so the group hears it, once a day and only when
// the reason is the bot's missing right.
func TestCaptchaWithoutTheRightRaisesAnAlarm(t *testing.T) {
	e := newAlarmEnv(t)
	if err := captcha.SetCaptchaEnabled(e.chat.Id, true); err != nil {
		t.Fatal(err)
	}
	join := func(refusal error) {
		t.Helper()
		joiner := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Joiner"}
		t.Cleanup(func() {
			db.DB.Where("user_id = ?", joiner.Id).Delete(&models.CaptchaAttempts{})
			db.DB.Where("user_id = ?", joiner.Id).Delete(&models.User{})
			dbcache.DeleteCache(dbcache.CacheKey("user", joiner.Id))
		})
		e.fake.setMember(e.chat.Id, joiner.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		e.fake.script("restrictChatMember", e.chat.Id, refusal)
		if err := SendCaptcha(e.bot, &ext.Context{EffectiveChat: &e.chat}, joiner.Id, joiner.FirstName); err == nil {
			t.Fatal("the captcha went on although the joiner was not muted")
		}
		raidPosts.wait()
	}

	join(staffFakeError(400, "Bad Request: user is an administrator of the chat"))
	join(staffFakeError(500, "Internal Server Error: not enough rights"))
	e.wantTexts(t, "owner", e.owner.Id)

	noRight := staffFakeError(400, "Bad Request: not enough rights to restrict/unrestrict chat member")
	want := e.header() + staffMarker("bot_alarm_captcha")
	join(noRight)
	join(noRight)
	join(staffFakeError(400, "Bad Request: CHAT_ADMIN_REQUIRED"))
	e.wantTexts(t, "owner", e.owner.Id, want)

	e.redis.FastForward(24*time.Hour + time.Second)
	join(noRight)
	e.wantTexts(t, "owner", e.owner.Id, want, want)
	e.wantTexts(t, "group", e.chat.Id)

	// The alarm about the lost right names the captcha already, so the next joiner repeats nothing.
	e.redis.FastForward(24*time.Hour + time.Second)
	e.change(alarmBotAdmin(e.bot, true, true), alarmBotAdmin(e.bot, true, false))
	join(noRight)
	e.wantTexts(t, "owner", e.owner.Id, want, want, e.header()+alarmText("bot_alarm_lost_restrict", "settings_page_captcha"))
}
