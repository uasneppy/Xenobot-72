//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/admin"
	"github.com/uasneppy/Xenobot-72/xenobot/db/adminguard"
	"github.com/uasneppy/Xenobot-72/xenobot/db/adminindex"
	"github.com/uasneppy/Xenobot-72/xenobot/db/connections"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lockdown"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// guardEnv is a settings environment with the Bans, Mutes, log watcher, callback gate and admin
// guard modules, a live owner the alert can reach, and the guard switched on.
type guardEnv struct {
	*settingsEnv
	owner gotgbot.User
}

func newGuardEnv(t *testing.T) *guardEnv {
	t.Helper()
	e := &guardEnv{settingsEnv: newSettingsEnv(t)}
	LoadBans(e.dispatcher)
	LoadMutes(e.dispatcher)
	LoadCallbackGate(e.dispatcher)
	LoadAdminGuard(e.dispatcher)
	LoadLogEvents(e.dispatcher)
	e.owner = e.newOwner(e.chat)
	e.guardRows(e.chat.Id)
	e.seedOwner(e.chat.Id)
	e.setGuard(e.chat.Id, true)
	t.Cleanup(raidPosts.wait)
	return e
}

func (e *guardEnv) guardRows(chatID int64) {
	e.t.Helper()
	e.t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatAdminGuard{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatAdminGuardPause{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatAdminIndex{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatModRecord{})
	})
}

func (e *guardEnv) seedOwner(chatID int64) {
	e.t.Helper()
	err := adminindex.ReplaceChat(context.Background(), chatID, []adminindex.Entry{
		{UserID: e.owner.Id, Role: models.AdminIndexRoleCreator},
		{UserID: e.admin.Id, Role: models.AdminIndexRoleAdministrator},
	})
	if err != nil {
		e.t.Fatalf("seed the owner: %v", err)
	}
}

func (e *guardEnv) setGuard(chatID int64, on bool) {
	e.t.Helper()
	if err := adminguard.SetEnabled(context.Background(), chatID, on, e.owner.Id); err != nil {
		e.t.Fatalf("SetEnabled(%v): %v", on, err)
	}
}

func (e *guardEnv) pause(userID int64) {
	e.t.Helper()
	added, err := adminguard.AddPause(context.Background(), adminguard.Pause{ChatID: e.chat.Id, UserID: userID, Removed: 10})
	if err != nil || !added {
		e.t.Fatalf("AddPause(%d) = %v, %v", userID, added, err)
	}
}

func (e *guardEnv) paused(userID int64) bool {
	return adminguard.IsPaused(context.Background(), e.chat.Id, userID)
}

// people returns n fresh user IDs.
func guardPeople(n int) []int64 {
	ids := make([]int64, n)
	base := uniqueLinkOwnerID() + 3_000_000
	for i := range ids {
		ids[i] = base + int64(i)
	}
	return ids
}

// command sends one command as from and waits for the background count.
func (e *guardEnv) command(from gotgbot.User, format string, args ...any) {
	e.t.Helper()
	e.send(from, fmt.Sprintf(format, args...))
	raidPosts.wait()
}

func (e *guardEnv) banAll(from gotgbot.User, ids []int64) {
	e.t.Helper()
	for _, id := range ids {
		e.command(from, "/ban %d", id)
	}
}

func (e *guardEnv) bans() int { return len(e.calls("banChatMember")) }

// hand runs the chat_member update of by removing target, a ban when banned and otherwise a kick.
func (e *guardEnv) hand(by gotgbot.User, target int64, banned bool) {
	e.t.Helper()
	user := gotgbot.User{Id: target, FirstName: "Gone"}
	var now gotgbot.ChatMember = gotgbot.ChatMemberLeft{User: user}
	if banned {
		now = gotgbot.ChatMemberBanned{User: user}
	}
	e.change(by, gotgbot.ChatMemberMember{User: user}, now)
}

func (e *guardEnv) change(by gotgbot.User, old, now gotgbot.ChatMember) {
	e.t.Helper()
	id := e.updateID()
	update := &gotgbot.Update{UpdateId: id, ChatMember: &gotgbot.ChatMemberUpdated{
		Chat: e.chat, From: by, Date: time.Now().Unix(), OldChatMember: old, NewChatMember: now,
	}}
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatalf("ProcessUpdate(%d) error = %v", id, err)
	}
	raidPosts.wait()
}

// alerts are the guard's alerts sent to chatID.
func (e *guardEnv) alerts(chatID int64) (found []staffSentMessage) {
	for _, sent := range e.fake.sentTo(chatID) {
		text := fmt.Sprint(sent.Params["text"])
		if strings.Contains(text, staffMarker("guard_alert")) || strings.Contains(text, staffMarker("guard_alert_lockdown")) ||
			strings.Contains(text, staffMarker("guard_alert_anonymous")) {
			found = append(found, sent)
		}
	}
	return found
}

// buttons are the callback data of a sent message's keyboard, by the locale key of the label.
func guardButtons(sent staffSentMessage) map[string]string {
	buttons := map[string]string{}
	markup, _ := sent.Params["reply_markup"].(gotgbot.InlineKeyboardMarkup)
	for _, row := range markup.InlineKeyboard {
		for _, b := range row {
			buttons[b.Text] = b.CallbackData
		}
	}
	return buttons
}

// press presses a button of a sent message, whose keyboard the update carries as Telegram's does.
func (e *guardEnv) press(from gotgbot.User, chat gotgbot.Chat, sent staffSentMessage, data string) (answer string) {
	e.t.Helper()
	markup, _ := sent.Params["reply_markup"].(gotgbot.InlineKeyboardMarkup)
	return e.pressMarkup(from, chat, sent.MessageID, &markup, data)
}

func (e *guardEnv) pressMarkup(
	from gotgbot.User, chat gotgbot.Chat, msgID int64, markup *gotgbot.InlineKeyboardMarkup, data string,
) string {
	e.t.Helper()
	before := len(e.fake.callsFor("answerCallbackQuery"))
	id := e.updateID()
	update := &gotgbot.Update{UpdateId: id, CallbackQuery: &gotgbot.CallbackQuery{
		Id: fmt.Sprintf("guard-%d", id), From: from, Data: data, ChatInstance: "guard",
		Message: gotgbot.Message{MessageId: msgID, Date: 1, Chat: chat, ReplyMarkup: markup},
	}}
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatalf("ProcessUpdate(%d) error = %v", id, err)
	}
	raidPosts.wait()
	answers := e.fake.callsFor("answerCallbackQuery")
	if len(answers) != before+1 {
		e.t.Fatalf("the press was answered %d times, want once", len(answers)-before)
	}
	text, _ := answers[len(answers)-1].Params["text"].(string)
	return text
}

func ownerChat(owner gotgbot.User) gotgbot.Chat {
	return gotgbot.Chat{Id: owner.Id, Type: "private"}
}

// pausedByTen bans ten people by command and returns the owner's alert.
func (e *guardEnv) pausedByTen() (staffSentMessage, []int64) {
	e.t.Helper()
	people := guardPeople(10)
	e.banAll(e.admin, people)
	alerts := e.alerts(e.owner.Id)
	if len(alerts) != 1 {
		e.t.Fatalf("alerts to the owner = %d, want 1", len(alerts))
	}
	return alerts[0], people
}

func TestAdminGuardPausesByCommand(t *testing.T) {
	env := newGuardEnv(t)
	people := guardPeople(11)

	env.banAll(env.admin, people[:9])
	if env.paused(env.admin.Id) || len(env.alerts(env.owner.Id)) != 0 {
		t.Fatal("nine removals paused or alerted")
	}
	env.banAll(env.admin, people[9:10])
	alerts := env.alerts(env.owner.Id)
	if !env.paused(env.admin.Id) || len(alerts) != 1 {
		t.Fatalf("after ten: paused %v, alerts %d", env.paused(env.admin.Id), len(alerts))
	}
	text := fmt.Sprint(alerts[0].Params["text"])
	for _, id := range people[:10] {
		if !strings.Contains(text, fmt.Sprint(id)) {
			t.Errorf("the alert does not name %d:\n%s", id, text)
		}
	}
	if !strings.Contains(text, "10 5") {
		t.Errorf("the alert does not count 10 in 5:\n%s", text)
	}
	if len(env.alerts(env.chat.Id)) != 0 {
		t.Error("the group got an alert beside the owner")
	}

	banned := env.bans()
	env.command(env.admin, "/ban %d", people[10])
	if env.bans() != banned {
		t.Error("a paused admin's /ban reached banChatMember")
	}
	if got := env.lastReply(); !strings.Contains(got, staffMarker("guard_blocked")) {
		t.Errorf("reply to the paused admin = %q", got)
	}
	button := &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{{Text: "x", CallbackData: "x"}}}}
	if got := env.pressMarkup(env.admin, env.chat, 1, button, "x"); got != staffMarker("guard_blocked") {
		t.Errorf("a paused admin's button answered %q", got)
	}
	replies := len(env.replies())
	env.command(env.admin, "/ban %d", people[10])
	if len(env.replies()) != replies {
		t.Error("the paused admin was told twice within a minute")
	}
}

func TestAdminGuardPausesByHand(t *testing.T) {
	env := newGuardEnv(t)
	for i, id := range guardPeople(10) {
		env.hand(env.admin, id, i%2 == 0)
	}
	if !env.paused(env.admin.Id) || len(env.alerts(env.owner.Id)) != 1 {
		t.Fatalf("paused %v, alerts %d", env.paused(env.admin.Id), len(env.alerts(env.owner.Id)))
	}
}

func TestAdminGuardSpares(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T, env *guardEnv)
		who  func(env *guardEnv) int64
	}{
		{"the owner by command", func(t *testing.T, env *guardEnv) {
			env.banAll(env.owner, guardPeople(30))
			if env.bans() != 30 {
				t.Fatalf("bans = %d, want 30", env.bans())
			}
		},
			func(env *guardEnv) int64 { return env.owner.Id }},
		{"the owner by hand", func(_ *testing.T, env *guardEnv) {
			for _, id := range guardPeople(30) {
				env.hand(env.owner, id, true)
			}
		}, func(env *guardEnv) int64 { return env.owner.Id }},
		{"another bot", func(_ *testing.T, env *guardEnv) {
			for _, id := range guardPeople(12) {
				env.hand(gotgbot.User{Id: env.admin.Id, IsBot: true}, id, true)
			}
		}, func(env *guardEnv) int64 { return env.admin.Id }},
		{"mutes", func(t *testing.T, env *guardEnv) {
			for _, id := range guardPeople(12) {
				env.command(env.admin, "/mute %d", id)
			}
			if n := len(env.calls("restrictChatMember")); n != 12 {
				t.Fatalf("mutes = %d, want 12", n)
			}
		}, func(env *guardEnv) int64 { return env.admin.Id }},
		{"the same person ten times", func(_ *testing.T, env *guardEnv) {
			id := guardPeople(1)[0]
			for range 12 {
				env.hand(env.admin, id, true)
			}
		}, func(env *guardEnv) int64 { return env.admin.Id }},
		{"spread over more than five minutes", func(t *testing.T, env *guardEnv) {
			now := time.Now()
			mreqSwap(t, &raidNow, func() time.Time { return now })
			for _, id := range guardPeople(20) {
				env.hand(env.admin, id, true)
				now = now.Add(34 * time.Second)
			}
		}, func(env *guardEnv) int64 { return env.admin.Id }},
		{"the switch off", func(_ *testing.T, env *guardEnv) {
			env.setGuard(env.chat.Id, false)
			env.banAll(env.admin, guardPeople(12))
			env.setGuard(env.chat.Id, true)
		}, func(env *guardEnv) int64 { return env.admin.Id }},
		{"no Redis", func(t *testing.T, env *guardEnv) {
			cache.SetRedisClientForTest(t, nil)
			env.banAll(env.admin, guardPeople(12))
		}, func(env *guardEnv) int64 { return env.admin.Id }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newGuardEnv(t)
			c.run(t, env)
			if env.paused(c.who(env)) {
				t.Error("paused")
			}
			if n := len(env.alerts(env.owner.Id)) + len(env.alerts(env.chat.Id)); n != 0 {
				t.Errorf("alerts = %d, want none", n)
			}
		})
	}
}

// TestAdminGuardLockdown: during a lockdown that a trigger or somebody else started, the admin is
// only told of, so that they can clean up the raid. An admin who started it themself is paused as
// usual, so that /lockdown is no way round the guard.
func TestAdminGuardLockdown(t *testing.T) {
	alertOnly := map[string]func(env *guardEnv){
		"started by somebody else": func(env *guardEnv) {
			env.send(env.owner, "/lockdown raid")
		},
		"started by a trigger": func(env *guardEnv) {
			row := env.lockIn(env.chat)
			if err := db.DB.Model(row).Update("trigger_kind", models.LockdownTriggerJoinSurge).Error; err != nil {
				env.t.Fatal(err)
			}
		},
	}
	for name, lock := range alertOnly {
		t.Run(name, func(t *testing.T) {
			env := newGuardEnv(t)
			lock(env)
			if row, err := lockdown.GetActiveFresh(env.chat.Id); err != nil || row == nil {
				t.Fatalf("setup: no lockdown (%v)", err)
			}
			env.banAll(env.admin, guardPeople(12))
			if env.paused(env.admin.Id) {
				t.Error("paused")
			}
			alerts := env.alerts(env.owner.Id)
			if len(alerts) != 1 {
				t.Fatalf("alerts = %d, want one an hour", len(alerts))
			}
			if !strings.Contains(fmt.Sprint(alerts[0].Params["text"]), staffMarker("guard_alert_lockdown")) {
				t.Errorf("alert = %v", alerts[0].Params["text"])
			}
			if _, fine := guardButtons(alerts[0])[staffMarker("guard_btn_fine")]; fine {
				t.Error("It's fine on an alert that paused nobody")
			}
		})
	}
	t.Run("started by this admin", func(t *testing.T) {
		env := newGuardEnv(t)
		env.lockIn(env.chat)
		env.banAll(env.admin, guardPeople(10))
		if !env.paused(env.admin.Id) {
			t.Fatal("not paused")
		}
		alerts := env.alerts(env.owner.Id)
		if len(alerts) != 1 {
			t.Fatalf("alerts = %d", len(alerts))
		}
		if _, fine := guardButtons(alerts[0])[staffMarker("guard_btn_fine")]; !fine {
			t.Error("no It's fine on the alert of a pause")
		}
	})
}

// TestAdminGuardAnonymousAccount: the anonymous admin account is several people, the creator maybe
// among them, so it is never paused. The owner is told, once an hour.
func TestAdminGuardAnonymousAccount(t *testing.T) {
	env := newGuardEnv(t)
	if err := admin.SetAnonAdminMode(env.chat.Id, true); err != nil {
		t.Fatal(err)
	}
	for _, id := range guardPeople(12) {
		env.sendAnonymousMessage(fmt.Sprintf("/ban %d", id), nil)
		raidPosts.wait()
	}
	if env.bans() != 12 {
		t.Fatalf("bans = %d, want 12: the anonymous account is never stopped", env.bans())
	}
	if env.paused(lockdownGroupAnonymousBot) {
		t.Error("the anonymous account was paused")
	}
	alerts := env.alerts(env.owner.Id)
	if len(alerts) != 1 {
		t.Fatalf("alerts = %d, want one an hour", len(alerts))
	}
	if text := fmt.Sprint(alerts[0].Params["text"]); !strings.Contains(text, staffMarker("guard_alert_anonymous")) {
		t.Errorf("alert = %s", text)
	}
	if buttons := guardButtons(alerts[0]); len(buttons) != 0 {
		t.Errorf("buttons = %v, want none", buttons)
	}
}

// TestAdminGuardStaleOwner: the recorded owner is only told after a live read says they still are
// the creator.
func TestAdminGuardStaleOwner(t *testing.T) {
	env := newGuardEnv(t)
	channel := env.guardLogChannel()
	env.fake.setMember(env.chat.Id, env.owner.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
	env.banAll(env.admin, guardPeople(10))
	if n := len(env.alerts(env.owner.Id)); n != 0 {
		t.Errorf("the former owner got %d alerts", n)
	}
	if n := len(env.alerts(channel)); n != 1 {
		t.Errorf("log channel alerts = %d, want 1", n)
	}
}

func TestAdminGuardDatabaseDown(t *testing.T) {
	env := newGuardEnv(t)
	env.pause(env.admin.Id)
	if err := db.DB.Migrator().RenameTable(&models.ChatAdminGuardPause{}, "guard_pauses_away"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.DB.Migrator().RenameTable("guard_pauses_away", &models.ChatAdminGuardPause{}); err != nil {
			t.Fatal(err)
		}
	})
	banned := env.bans()
	env.command(env.admin, "/ban %d", guardPeople(1)[0])
	if env.bans() != banned+1 {
		t.Error("an unreadable pause stopped an admin")
	}
}

func TestAdminGuardButtons(t *testing.T) {
	t.Run("fine", func(t *testing.T) {
		env := newGuardEnv(t)
		alert, _ := env.pausedByTen()
		data := guardButtons(alert)[staffMarker("guard_btn_fine")]
		if got := env.press(env.admin, ownerChat(env.owner), alert, data); got != staffMarker("guard_not_owner") {
			t.Errorf("an admin's press answered %q", got)
		}
		if !env.paused(env.admin.Id) {
			t.Fatal("an admin ended the pause")
		}
		if got := env.press(env.owner, ownerChat(env.owner), alert, data); got != staffMarker("guard_done_fine") {
			t.Errorf("answer = %q", got)
		}
		if env.paused(env.admin.Id) {
			t.Fatal("still paused")
		}
		if got := env.press(env.owner, ownerChat(env.owner), alert, data); got != staffMarker("guard_done_ended") {
			t.Errorf("second press answered %q", got)
		}
		// The count started again: nine more pause nobody.
		env.banAll(env.admin, guardPeople(9))
		if env.paused(env.admin.Id) {
			t.Error("paused again before ten new removals")
		}
	})

	removeEnv := func(t *testing.T) (*guardEnv, staffSentMessage) {
		env := newGuardEnv(t)
		env.fake.setMemberRaw(env.chat.Id, env.admin.Id, strings.Replace(
			lockdownAdminJSON(env.admin.Id, true, false), `"can_be_edited":false`, `"can_be_edited":true`, 1))
		alert, _ := env.pausedByTen()
		return env, alert
	}
	t.Run("no Remove when the bot cannot edit the admin", func(t *testing.T) {
		env := newGuardEnv(t)
		alert, _ := env.pausedByTen()
		if _, ok := guardButtons(alert)[staffMarker("guard_btn_remove")]; ok {
			t.Error("Remove admin offered")
		}
		if !strings.Contains(fmt.Sprint(alert.Params["text"]), staffMarker("guard_alert_by_hand")) {
			t.Error("the alert does not say to remove them by hand")
		}
	})
	t.Run("remove", func(t *testing.T) {
		env, alert := removeEnv(t)
		data := guardButtons(alert)[staffMarker("guard_btn_remove")]
		if got := env.press(env.owner, ownerChat(env.owner), alert, data); got != staffMarker("guard_done_removed") {
			t.Errorf("answer = %q", got)
		}
		calls := env.calls("promoteChatMember")
		if len(calls) != 1 || staffParamInt(calls[0].Params, "user_id") != env.admin.Id {
			t.Fatalf("promoteChatMember = %+v", calls)
		}
		for key, value := range calls[0].Params {
			if right, ok := value.(*bool); ok && *right {
				t.Errorf("%s granted", key)
			}
			if right, ok := value.(bool); ok && right {
				t.Errorf("%s granted", key)
			}
		}
		if env.paused(env.admin.Id) {
			t.Error("still paused")
		}
	})
	t.Run("remove refused", func(t *testing.T) {
		env, alert := removeEnv(t)
		env.fake.script("promoteChatMember", env.chat.Id, staffFakeError(400, "Bad Request: CHAT_ADMIN_REQUIRED"))
		data := guardButtons(alert)[staffMarker("guard_btn_remove")]
		if got := env.press(env.owner, ownerChat(env.owner), alert, data); got != staffMarker("guard_done_refused") {
			t.Errorf("answer = %q", got)
		}
		if !env.paused(env.admin.Id) {
			t.Error("the pause did not stay")
		}
		edits := env.fake.callsFor("editMessageText")
		if len(edits) != 1 || !strings.Contains(fmt.Sprint(edits[0].Params["text"]), staffMarker("guard_done_refused")) {
			t.Errorf("edits = %+v", edits)
		}
	})
	t.Run("forged fields", func(t *testing.T) {
		env := newGuardEnv(t)
		env.pause(env.admin.Id)
		chat := fmt.Sprint(env.chat.Id)
		user := fmt.Sprint(env.admin.Id)
		for _, fields := range []map[string]string{
			{"a": "f", "c": chat},
			{"a": "f", "c": chat, "u": user, "z": "1"},
			{"a": "q", "c": chat, "u": user},
			{"a": "f", "c": "5", "u": user},
			{"a": "f", "c": chat, "u": "-5"},
			{"a": "f", "c": chat, "u": "x12"},
			{"a": "f", "c": chat, "u": "+" + user},
		} {
			data := encodeCallbackData("guard", fields)
			markup := &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{{Text: "x", CallbackData: data}}}}
			got := env.pressMarkup(env.owner, ownerChat(env.owner), 1, markup, data)
			if got != staffMarker("common_callback_invalid_request") {
				t.Errorf("%v answered %q", fields, got)
			}
		}
		if !env.paused(env.admin.Id) {
			t.Error("a forged press ended the pause")
		}
	})
}

// guardLogChannel links a log channel that takes the automatic category.
func (e *guardEnv) guardLogChannel() int64 {
	e.t.Helper()
	channel := uniqueModuleChatID()
	if err := logchannels.Set(e.chat.Id, e.chat.Title, channel); err != nil {
		e.t.Fatalf("link the log channel: %v", err)
	}
	e.t.Cleanup(func() { _ = logchannels.Unset(e.chat.Id) })
	return channel
}

func TestAdminGuardAlertTargets(t *testing.T) {
	t.Run("the owner refuses, the log channel takes it", func(t *testing.T) {
		env := newGuardEnv(t)
		channel := env.guardLogChannel()
		env.fake.script("sendMessage", env.owner.Id, staffFakeError(403, "Forbidden: bot can't initiate conversation"))
		env.banAll(env.admin, guardPeople(10))
		if len(env.alerts(channel)) != 1 || len(env.alerts(env.chat.Id)) != 0 {
			t.Fatalf("log channel alerts %d, group %d", len(env.alerts(channel)), len(env.alerts(env.chat.Id)))
		}
		data := guardButtons(env.alerts(channel)[0])[staffMarker("guard_btn_fine")]
		env.press(env.owner, gotgbot.Chat{Id: channel, Type: "channel"}, env.alerts(channel)[0], data)
		if env.paused(env.admin.Id) {
			t.Error("the owner's press in the log channel ended nothing")
		}
	})
	t.Run("nobody takes it, the pause stays", func(t *testing.T) {
		env := newGuardEnv(t)
		env.fake.script("sendMessage", env.owner.Id, staffFakeError(403, "Forbidden"))
		env.fake.script("sendMessage", env.chat.Id, staffFakeError(403, "Forbidden"))
		env.banAll(env.admin, guardPeople(10))
		if !env.paused(env.admin.Id) {
			t.Error("not paused")
		}
	})
	t.Run("an anonymous admin is unnamed outside the owner's chat", func(t *testing.T) {
		env := newGuardEnv(t)
		channel := env.guardLogChannel()
		env.fake.setMember(env.chat.Id, env.admin.Id, staffFakeMember{
			Status: gotgbot.ChatMemberStatusAdministrator, CanRestrictMembers: true, Anonymous: true,
		})
		env.fake.script("sendMessage", env.owner.Id, staffFakeError(403, "Forbidden"))
		for _, id := range guardPeople(10) {
			env.hand(env.admin, id, true)
		}
		alerts := env.alerts(channel)
		if len(alerts) != 1 {
			t.Fatalf("alerts = %d", len(alerts))
		}
		id := fmt.Sprint(env.admin.Id)
		data := guardButtons(alerts[0])[staffMarker("guard_btn_fine")]
		if text := fmt.Sprint(alerts[0].Params["text"]); strings.Contains(text, id) || strings.Contains(data, id) || len(data) > 64 {
			t.Errorf("the anonymous admin is named or the button is too long:\n%s\n%s", text, data)
		}
		env.press(env.owner, gotgbot.Chat{Id: channel, Type: "channel"}, alerts[0], data)
		if env.paused(env.admin.Id) {
			t.Error("the hidden reference ended nothing")
		}
	})
}

func TestAdminGuardEndsWithTheRole(t *testing.T) {
	env := newGuardEnv(t)
	env.pause(env.admin.Id)
	user := env.admin
	env.change(env.owner, gotgbot.ChatMemberAdministrator{User: user}, gotgbot.ChatMemberAdministrator{User: user})
	if !env.paused(env.admin.Id) {
		t.Fatal("a change of rights ended the pause")
	}
	env.change(env.bot.User, gotgbot.ChatMemberAdministrator{User: user}, gotgbot.ChatMemberMember{User: user})
	if env.paused(env.admin.Id) {
		t.Error("the pause outlived the role")
	}
}

func TestAdminGuardTwoReplicas(t *testing.T) {
	env := newGuardEnv(t)
	other := &guardEnv{settingsEnv: env.otherReplica(), owner: env.owner}
	LoadBans(other.dispatcher)
	LoadAdminGuard(other.dispatcher)
	other.fake.setMember(env.chat.Id, env.admin.Id, staffFakeMember{
		Status: gotgbot.ChatMemberStatusAdministrator, CanRestrictMembers: true,
	})
	other.fake.setMember(env.chat.Id, env.owner.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusCreator})
	other.fake.setCreator(env.chat.Id, env.owner.Id)
	people := guardPeople(12)
	env.banAll(env.admin, people[:10])
	// The other replica counts one more removal of the same admin and must not alert again.
	other.command(env.admin, "/ban %d", people[10])
	guardCount(other.bot, &env.chat, env.admin.Id, people[11])
	raidPosts.wait()
	if n := len(env.alerts(env.owner.Id)) + len(other.alerts(env.owner.Id)); n != 1 {
		t.Errorf("alerts = %d, want one", n)
	}
	if len(other.calls("banChatMember")) != 0 {
		t.Error("the other replica obeyed the paused admin")
	}
}

// TestAdminGuardDoors: every authority door refuses a paused admin, and admits them before the
// pause and after it ends. Each row reports whether the door admits.
func TestAdminGuardDoors(t *testing.T) {
	env := newGuardEnv(t)
	env.letAdminChangeInfo()
	chat, admin := env.chat, env.admin
	full := `{"status":"administrator","user":{"id":%d,"is_bot":false,"first_name":"Admin"},"can_be_edited":false,` +
		`"can_manage_chat":true,"can_delete_messages":true,"can_restrict_members":true,"can_promote_members":true,` +
		`"can_change_info":true,"can_invite_users":true,"can_pin_messages":true,"is_anonymous":false}`
	env.fake.setMemberRaw(chat.Id, admin.Id, fmt.Sprintf(full, admin.Id))

	newCtx := func(msgChat gotgbot.Chat) *ext.Context {
		return ext.NewContext(env.bot, &gotgbot.Update{Message: &gotgbot.Message{
			MessageId: 1, Date: 1, Chat: msgChat, From: &admin, Text: "/x",
		}}, nil)
	}
	for name, admits := range guardDoors(env, newCtx) {
		if !admits() {
			t.Errorf("%s: an admin was refused before any pause", name)
		}
	}
	env.pause(admin.Id)
	for name, admits := range guardDoors(env, newCtx) {
		if admits() {
			t.Errorf("%s: a paused admin was admitted", name)
		}
	}
	if !chat_status.IsUserAdmin(env.bot, chat.Id, admin.Id) {
		t.Error("IsUserAdmin changed: moderation must still spare a paused admin")
	}
}

// guardDoors are the authority doors, each answering whether it admits env's admin now.
func guardDoors(env *guardEnv, newCtx func(gotgbot.Chat) *ext.Context) map[string]func() bool {
	t, b, chat, admin := env.t, env.bot, env.chat, env.admin
	ctx := context.Background()
	tr := ctxTr(newCtx(chat))
	private := gotgbot.Chat{Id: admin.Id, Type: "private"}
	query := func() *gotgbot.CallbackQuery {
		return &gotgbot.CallbackQuery{Id: "door", From: admin, Message: gotgbot.Message{MessageId: 9, Date: 1, Chat: private}}
	}
	return map[string]func() bool{
		"hasUserPermission": func() bool { return chat_status.CanUserRestrict(b, newCtx(chat), &chat, admin.Id) },
		"RequireUserAdmin":  func() bool { return chat_status.RequireUserAdmin(b, newCtx(chat), &chat, admin.Id) },
		"IsUserConnected": func() bool {
			if err := connections.ConnectId(admin.Id, chat.Id); err != nil {
				t.Fatalf("connect: %v", err)
			}
			return chat_status.IsUserConnected(b, newCtx(private), true, false) != nil
		},
		"lockdownAuthorityMember": func() bool {
			member, err := lockdownLivePresser(b, chat.Id, admin.Id)
			return err == nil && member.Status == gotgbot.ChatMemberStatusAdministrator
		},
		"lockdownButtonAuthority": func() bool {
			ok, _, _ := lockdownButtonAuthority(b, chat.Id, admin.Id)
			return ok
		},
		"lockdownInviteAuthority": func() bool {
			ok, _, _ := lockdownInviteAuthority(b, chat.Id, admin.Id)
			return ok
		},
		"private settings": func() bool {
			env.sendPrivate(admin, fmt.Sprintf("/start settings_%d", chat.Id))
			sent := env.fake.sentTo(admin.Id)
			text := fmt.Sprint(sent[len(sent)-1].Params["text"])
			return !strings.Contains(text, staffMarker("settings_start_not_admin"))
		},
		"copy settings target": func() bool {
			_, verdict := settingsCopyVerifyTarget(ctx, b, admin, chat.Id-1, chat.Id)
			return verdict == copyTargetAllowed
		},
		"report card": func() bool {
			p := &cardPress{b: b, callCtx: ctx, chat: &chat, presser: &admin, action: reportActHistory}
			return p.presserRefusal() == ""
		},
		"wipe button": func() bool {
			p := &wipePress{b: b, ctx: ctx, query: query(), tr: tr, chatID: chat.Id, userID: guardPeople(1)[0], until: time.Now()}
			answer, _ := p.apply()
			return answer != settingsText(tr, "chat_status_delete_button_error")
		},
		"spam button": func() bool {
			id, err := modrecords.Add(ctx, modrecords.Record{
				ChatID: chat.Id, TargetID: guardPeople(1)[0], ActorKind: modrecords.ActorAI,
				Action: modrecords.ActionDelete, Source: modrecords.SourceAISpam,
			})
			if err != nil {
				t.Fatalf("add a record: %v", err)
			}
			spamApply(b, &correctionPress{ctx: ctx, query: query(), tr: tr, recordID: id}, spamNotSpam)
			rec, err := modrecords.Get(ctx, id)
			return err == nil && rec != nil && rec.CorrectedAt != nil
		},
		"requireRightsOfTarget": func() bool {
			target := guardPeople(1)[0]
			env.fake.setMember(chat.Id, target, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
			c := &helpers.CommandContext{
				Bot: b, Chat: &chat, User: &admin, Tr: tr, Msg: newCtx(chat).EffectiveMessage,
			}
			return requireRightsOfTarget(c, target)
		},
		"overwrite card in private": func() bool {
			_, verdict := overwritePressTarget(b, newCtx(private), &private, admin.Id, func() (*overwriteBase, error) {
				return &overwriteBase{UserID: admin.Id, ChatID: chat.Id}, nil
			})
			return verdict == overwritePressAllowed
		},
		"highlight and retraction": func() bool { return presenceIsAdmin(b, chat.Id, admin.Id) },
		"AI role": func() bool {
			role, err := chatLiveMemberRole(ctx, b, chat.Id, admin.Id)
			return err == nil && role == chatRoleAdmin
		},
		"/aiforget": func() bool {
			member, err := chatAIForgetLiveMember(b, chat.Id, admin.Id)
			return err == nil && member.Status == gotgbot.ChatMemberStatusAdministrator
		},
	}
}

func TestAdminGuardStaffDoor(t *testing.T) {
	env := newStaffActionEnv(t, 2)
	paused, free := env.groups[0], env.groups[1]
	t.Cleanup(func() {
		db.DB.Where("chat_id IN ?", env.groups).Delete(&models.ChatAdminGuard{})
		db.DB.Where("chat_id IN ?", env.groups).Delete(&models.ChatAdminGuardPause{})
	})
	for _, group := range env.groups {
		env.fake.setMember(group, staffTestTarget, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
	}
	ctx := context.Background()
	if err := adminguard.SetEnabled(ctx, paused, true, env.owner); err != nil {
		t.Fatal(err)
	}
	if _, err := adminguard.AddPause(ctx, adminguard.Pause{ChatID: paused, UserID: env.issuer.Id}); err != nil {
		t.Fatal(err)
	}
	summary, _ := env.runStaffCommand("/ban 4242")
	wantSkippedLine(t, summary, "Group A", "staff_act_skip_issuer_not_admin")
	wantDoneLine(t, summary, "Group B")
	if len(env.writes(paused)) != 0 || len(env.writes(free)) != 1 {
		t.Errorf("writes: paused group %d, free group %d", len(env.writes(paused)), len(env.writes(free)))
	}
}

// TestAdminGuardCountsStaffActions: a Staff Group action counts against its issuer, per group.
func TestAdminGuardCountsStaffActions(t *testing.T) {
	env := newGuardEnv(t)
	card := &staffActionCard{Issuer: env.admin.Id, Kind: staffKindBan}
	for _, id := range guardPeople(10) {
		card.Target = id
		recordStaffAction(env.bot, card, staffGroupResult{
			Link: models.StaffGroupLink{GroupChatID: env.chat.Id}, Reason: staffReasonBanned,
		}, 0)
		raidPosts.wait()
	}
	if !env.paused(env.admin.Id) {
		t.Error("ten staff bans paused nobody")
	}
}

func TestAdminGuardLogsCarryIDsOnly(t *testing.T) {
	env := newGuardEnv(t)
	hook := logtest.NewGlobal()
	level := log.GetLevel()
	log.SetLevel(log.DebugLevel)
	t.Cleanup(func() { log.SetLevel(level); log.StandardLogger().ReplaceHooks(make(log.LevelHooks)) })
	env.fake.script("sendMessage", env.owner.Id, staffFakeError(403, "Forbidden: secret-description"))
	env.fake.script("sendMessage", env.chat.Id, staffFakeError(403, "Forbidden: secret-description"))
	env.banAll(env.admin, guardPeople(10))
	env.command(env.admin, "/ban %d", guardPeople(1)[0])
	guarded := 0
	for _, entry := range hook.AllEntries() {
		if !strings.Contains(entry.Message, "[AdminGuard]") && !strings.Contains(entry.Message, "[BotAlarm]") {
			continue
		}
		guarded++
		for _, secret := range []string{"secret-description", env.admin.FirstName, env.chat.Title} {
			if strings.Contains(entry.Message, secret) {
				t.Errorf("a line holds %q: %s", secret, entry.Message)
			}
		}
	}
	if guarded == 0 {
		t.Error("no line was logged for an alert nobody took")
	}
}

// TestAdminGuardAnonymousProof: an anonymous admin who proved who they are is counted on their own
// account, which no record holds.
func TestAdminGuardAnonymousProof(t *testing.T) {
	env := &guardEnv{settingsEnv: newSettingsEnv(t)}
	LoadBans(env.dispatcher)
	LoadAdminGuard(env.dispatcher)
	env.owner = env.newOwner(env.chat)
	env.guardRows(env.chat.Id)
	env.seedOwner(env.chat.Id)
	env.setGuard(env.chat.Id, true)
	t.Cleanup(raidPosts.wait)
	env.fake.setMember(env.chat.Id, env.admin.Id, staffFakeMember{
		Status: gotgbot.ChatMemberStatusAdministrator, CanRestrictMembers: true, Anonymous: true,
	})
	people := guardPeople(10)
	for _, id := range people {
		env.sendAnonymous(fmt.Sprintf("/ban %d", id))
		env.tapProof(env.admin)
		raidPosts.wait()
	}
	if !env.paused(env.admin.Id) {
		t.Fatalf("not paused after %d bans", env.bans())
	}
	records, err := modrecords.ListForTarget(context.Background(), env.chat.Id, people[0], 0, 10)
	if err != nil || len(records) != 1 || records[0].ActorID != 0 {
		t.Errorf("records = %+v, %v, want one that names no actor", records, err)
	}
}

// guardSlowLookup answers getChatMember about userID slower than one Redis round trip may take.
type guardSlowLookup struct {
	gotgbot.BotClient
	userID int64
}

func (c guardSlowLookup) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	if method == "getChatMember" && fmt.Sprint(params["user_id"]) == strconv.FormatInt(c.userID, 10) {
		time.Sleep(raidRedisTimeout + 100*time.Millisecond)
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// TestAdminGuardSlowLookup: the live lookup of the admin uses up no Redis time.
func TestAdminGuardSlowLookup(t *testing.T) {
	for name, lockedByOwner := range map[string]bool{"a lockdown of the owner": true, "a pause": false} {
		t.Run(name, func(t *testing.T) {
			env := newGuardEnv(t)
			if lockedByOwner {
				env.send(env.owner, "/lockdown raid")
			}
			env.bot.BotClient = guardSlowLookup{BotClient: env.bot.BotClient, userID: env.admin.Id}
			ids := guardPeople(10)
			for _, id := range ids {
				env.hand(env.admin, id, true)
				raidPosts.wait()
			}
			alerts := env.alerts(env.owner.Id)
			if len(alerts) != 1 {
				t.Fatalf("alerts = %d, want 1", len(alerts))
			}
			if text := fmt.Sprint(alerts[0].Params["text"]); !strings.Contains(text, strconv.FormatInt(ids[0], 10)) {
				t.Errorf("the removed people are not listed: %s", text)
			}
		})
	}
}

// guardFailingLock fails the write of the alert-only latch.
type guardFailingLock struct{ off atomic.Bool }

func (h *guardFailingLock) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h *guardFailingLock) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (h *guardFailingLock) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if args := cmd.Args(); !h.off.Load() && cmd.Name() == "set" && len(args) > 1 &&
			strings.HasPrefix(fmt.Sprint(args[1]), "xenobot:mod:guard:lock:") {
			return errors.New("latch refused")
		}
		return next(ctx, cmd)
	}
}

func TestAdminGuardLatchFailureIsLogged(t *testing.T) {
	env := newGuardEnv(t)
	env.send(env.owner, "/lockdown raid")
	hook := &guardFailingLock{}
	raidRedis().AddHook(hook)
	t.Cleanup(func() { hook.off.Store(true) })
	lines, _ := attachHygieneLogHook(t)
	env.banAll(env.admin, guardPeople(10))
	var warned []string
	for _, line := range *lines {
		if strings.Contains(line, "[AdminGuard]") {
			warned = append(warned, line)
		}
	}
	if len(warned) != 1 || !strings.Contains(warned[0], strconv.FormatInt(env.chat.Id, 10)) {
		t.Errorf("warnings = %q, want one naming the chat", warned)
	}
	assertNoLogSubstrings(t, warned, strconv.FormatInt(env.admin.Id, 10), "latch refused")
}
