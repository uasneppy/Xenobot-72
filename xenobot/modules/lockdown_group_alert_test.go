//go:build testtools

package modules

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reports"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

const groupAlertLink = "https://t.me/+raidlink"

// groupAlertEnv is a group with neither a Staff Group nor a log channel that locks itself. Of its two
// admins the first takes report mentions and the second switched them off.
type groupAlertEnv struct {
	*lockdownEnv
	quiet gotgbot.User
	// raiders are the accounts whose joins started the lockdown.
	raiders []gotgbot.User
}

func newGroupAlertEnv(t *testing.T) *groupAlertEnv {
	t.Helper()
	e := &groupAlertEnv{lockdownEnv: newLockdownEnv(t), quiet: gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Quiet"}}
	raidCleanup(t, e.chat.Id)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.ChatLockdownAlert{})
		db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.ChatLockdownBurst{})
		db.DB.Where("user_id = ?", e.quiet.Id).Delete(&models.ReportUserSettings{})
	})
	if err := reports.SetUserReportSettings(e.quiet.Id, false); err != nil {
		t.Fatal(err)
	}
	seedCallbackAdmins(t, e.chat.Id,
		gotgbot.ChatMemberAdministrator{User: e.admin}.MergeChatMember(),
		gotgbot.ChatMemberAdministrator{User: e.quiet}.MergeChatMember())
	return e
}

// raid makes the group lock itself through a join surge and returns the lockdown.
func (e *groupAlertEnv) raid() *models.ChatLockdown {
	e.t.Helper()
	for i := range 15 {
		raider := e.newJoiner(fmt.Sprintf("Raider%d", i))
		e.raiders = append(e.raiders, raider)
		e.join(raider, raider, groupAlertLink)
	}
	raidPosts.wait() // the public notice goes out in the background, ahead of the alert
	row := e.activeLockdown()
	if row == nil || row.TriggerKind != models.LockdownTriggerJoinSurge || row.LockedAt == nil {
		e.t.Fatalf("setup: active lockdown = %+v, want a confirmed join surge lockdown", row)
	}
	return row
}

// wantForEveryone fails when a text every member of the group reads names a raider or the link, or
// does not mention exactly the admin who takes mentions.
func (e *groupAlertEnv) wantForEveryone(t *testing.T, text string) {
	t.Helper()
	for _, raider := range e.raiders {
		if strings.Contains(text, fmt.Sprint(raider.Id)) || strings.Contains(text, raider.FirstName) {
			t.Errorf("the group's copy %q names the account %d", text, raider.Id)
		}
	}
	if strings.Contains(text, groupAlertLink) {
		t.Errorf("the group's copy %q shows the invite link", text)
	}
	if !strings.Contains(text, fmt.Sprintf("tg://user?id=%d", e.admin.Id)) || strings.Contains(text, fmt.Sprint(e.quiet.Id)) {
		t.Errorf("the group's copy %q must mention admin %d and not admin %d, who switched mentions off", text, e.admin.Id, e.quiet.Id)
	}
}

// alertInGroup runs the worker and returns the alert it posted after the public notice.
func (e *groupAlertEnv) alertInGroup() staffSentMessage {
	e.t.Helper()
	e.cycle()
	e.cycle()
	sent := e.replies()
	if len(sent) != 2 {
		e.t.Fatalf("%d messages reached the group, want the public notice and one alert: %q", len(sent), e.textsTo(e.chat.Id))
	}
	return sent[1]
}

// ageCopies moves the planned time of the lockdown's copies of one kind back.
func (e *groupAlertEnv) ageCopies(kind string, by time.Duration) {
	e.t.Helper()
	err := db.DB.Model(&models.ChatLockdownAlert{}).Where("chat_id = ? AND kind = ?", e.chat.Id, kind).
		UpdateColumn("created_at", time.Now().UTC().Add(-by)).Error
	if err != nil {
		e.t.Fatal(err)
	}
}

func TestLockdownGroupAlert(t *testing.T) {
	t.Run("the alert", func(t *testing.T) {
		e := newGroupAlertEnv(t)
		e.raid()
		alert := e.alertInGroup()
		text := fmt.Sprint(alert.Params["text"])
		for _, want := range []string{
			staffMarker("lockdown_alert_title"), staffMarker("lockdown_alert_trigger_join_surge") + " 15 60",
			staffMarker("lockdown_alert_counts"), staffMarker("lockdown_alert_group_hint"),
		} {
			if !strings.Contains(text, want) {
				t.Errorf("the alert %q does not contain %q", text, want)
			}
		}
		e.wantForEveryone(t, text)
		lockdownButtonData(t, alert.Params["reply_markup"], "lk")
		lockdownButtonData(t, alert.Params["reply_markup"], "bn")
		if rows := staffKeyboardOf(alert.Params["reply_markup"]); len(rows) != 2 {
			t.Errorf("the alert has %d button rows, want Lift and Ban only", len(rows))
		}
		if rows := e.alertRows(); len(rows) != 1 || rows[0].Dest != models.AlertDestGroup || rows[0].Link != "" {
			t.Errorf("alert rows = %+v, want one group copy with no link stored", rows)
		}
	})

	t.Run("a manual lockdown stays quiet", func(t *testing.T) {
		e := newGroupAlertEnv(t)
		row := e.lockAsAdmin("raid")
		replies := len(e.replies())
		e.cycle()
		ageAlert(t, row.ID, 61*time.Minute)
		e.cycle()
		if got := len(e.replies()); got != replies || len(e.alertRows()) != 0 {
			t.Fatalf("%d messages after the /lockdown reply and %d copies, want none", got-replies, len(e.alertRows()))
		}
	})

	t.Run("lift", func(t *testing.T) {
		e := newGroupAlertEnv(t)
		row := e.raid()
		alert := e.alertInGroup()
		lift := lockdownButtonData(t, alert.Params["reply_markup"], "lk")

		member := e.newJoiner("Member")
		e.fake.setMember(e.chat.Id, member.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		pressLockdownButton(e.lockdownEnv, member, e.chat, alert.MessageID, lift)
		if got := len(e.replies()); got != 2 {
			t.Fatalf("a member's press posted a card (%d messages)", got)
		}

		pressLockdownButton(e.lockdownEnv, e.admin, e.chat, alert.MessageID, lift)
		card := e.replies()[2]
		pressLockdownButton(e.lockdownEnv, e.admin, e.chat, card.MessageID, lockdownButtonData(t, card.Params["reply_markup"], "lc"))
		if e.activeLockdown() != nil {
			t.Fatalf("lockdown %d is still active after the admin confirmed the lift", row.ID)
		}
		edits := e.cardEdits(e.chat.Id, card.MessageID)
		if len(edits) != 1 || !strings.Contains(edits[0], staffMarker("lockdown_lifted")) {
			t.Errorf("the card reads %q, want the group's lifted notice", edits)
		}
		if got := e.messagesWith(staffMarker("lockdown_lifted")); got != 0 {
			t.Errorf("%d more messages say the lockdown was lifted, want none: the card already says it here", got)
		}
		e.cycleUntilIdle()
		closed := e.alertEdits(e.chat.Id, alert.MessageID)
		if len(closed) != 1 || !strings.Contains(fmt.Sprint(closed[0].Params["text"]), staffMarker("lockdown_alert_lifted_footer")) {
			t.Fatalf("the alert was edited %d times, want once with the lifted footer", len(closed))
		}
		wantNoKeyboard(t, closed[0])
	})

	t.Run("a ban run names nobody here", func(t *testing.T) {
		e := newGroupAlertEnv(t)
		e.raid()
		alert := e.alertInGroup()
		stubborn := e.raiders[0]
		e.fake.setMember(e.chat.Id, stubborn.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		e.fake.setFailure("banChatMember", e.chat.Id, staffFakeError(400, "Bad Request: PARTICIPANT_ID_INVALID"))
		pressed := banAlert{staffChat: e.chat, alert: alert, banData: lockdownButtonData(t, alert.Params["reply_markup"], "bn")}
		card := e.confirmBan(pressed, e.admin)
		e.cycleUntilIdle()
		edits := e.cardEdits(e.chat.Id, card.msg.MessageID)
		if len(edits) == 0 || !strings.Contains(edits[len(edits)-1], staffMarker("lockdown_ban_result")) {
			t.Fatalf("card edits = %q, want the run's result", edits)
		}
		for _, raider := range e.raiders {
			if strings.Contains(edits[len(edits)-1], fmt.Sprint(raider.Id)) {
				t.Fatalf("the result %q names account %d in front of the group", edits[len(edits)-1], raider.Id)
			}
		}
	})
}

func TestLockdownGroupReminders(t *testing.T) {
	t.Run("after an hour, then every six", func(t *testing.T) {
		e := newGroupAlertEnv(t)
		row := e.raid()
		alert := e.alertInGroup()
		at := func(age, sinceLast time.Duration, want int) {
			t.Helper()
			ageAlert(t, row.ID, age)
			if sinceLast > 0 {
				e.ageCopies(models.AlertKindReminder, sinceLast)
			}
			e.cycle()
			e.cycle()
			if got := len(e.replies()) - 2; got != want {
				t.Fatalf("%d reminders in the group %s after the alert, want %d", got, age, want)
			}
		}
		at(59*time.Minute, 0, 0)
		at(61*time.Minute, 0, 1)
		at(3*time.Hour, 2*time.Hour, 1)
		at(7*time.Hour, 5*time.Hour+59*time.Minute, 1)
		at(7*time.Hour+2*time.Minute, 6*time.Hour+time.Minute, 2)

		first, second := e.replies()[2], e.replies()[3]
		text := fmt.Sprint(second.Params["text"])
		if !strings.Contains(text, staffMarker("lockdown_reminder_title")) || !strings.Contains(text, staffMarker("lockdown_trigger_join_surge")+" 15 60") {
			t.Errorf("the reminder reads %q, want the reminder title and the trigger", text)
		}
		e.wantForEveryone(t, text)
		if edits := e.alertEdits(e.chat.Id, first.MessageID); len(edits) != 1 {
			t.Errorf("the first reminder was edited %d times, want once: only the newest keeps its buttons", len(edits))
		}
		if edits := e.alertEdits(e.chat.Id, alert.MessageID); len(edits) != 0 {
			t.Errorf("the alert was edited %d times, want none", len(edits))
		}
	})

	t.Run("a Staff Group linked meanwhile takes over", func(t *testing.T) {
		e := newGroupAlertEnv(t)
		row := e.raid()
		e.alertInGroup()
		ageAlert(t, row.ID, 5*time.Hour+30*time.Minute)
		e.cycle()
		inGroup := len(e.replies())
		if inGroup != 3 {
			t.Fatalf("%d messages in the group, want the notice, the alert and one reminder", inGroup)
		}

		staffChat := linkLockdownStaffGroup(e.lockdownEnv)
		e.cycle()
		e.cycle()
		texts := e.textsTo(staffChat.Id)
		if len(texts) != 1 || !strings.Contains(texts[0], staffMarker("lockdown_alert_title")) || !strings.Contains(texts[0], groupAlertLink) {
			t.Fatalf("the Staff Group got %q, want one alert of its own, with the link", texts)
		}

		ageAlert(t, row.ID, 20*time.Hour)
		e.ageCopies(models.AlertKindReminder, 15*time.Hour)
		e.ageCopies(models.AlertKindAlert, 61*time.Minute)
		e.cycle()
		e.cycle()
		texts = e.textsTo(staffChat.Id)
		if len(texts) != 2 || !strings.Contains(texts[1], staffMarker("lockdown_reminder_title")) {
			t.Errorf("the Staff Group got %q, want its alert and one reminder an hour after it", texts)
		}
		if got := len(e.replies()); got != inGroup {
			t.Errorf("%d messages in the group, want still %d: its reminders stopped", got, inGroup)
		}
	})

	t.Run("a copy that still waits is not posted once a log channel exists", func(t *testing.T) {
		e := newGroupAlertEnv(t)
		e.raid()
		e.fake.script("sendMessage", e.chat.Id, staffFakeError(500, "Internal Server Error"))
		e.cycle()
		if got := len(e.replies()); got != 1 {
			t.Fatalf("%d messages in the group, want only the public notice: the alert's send failed", got)
		}
		channel := uniqueModuleChatID()
		setStaffLogChannel(t, e.chat.Id, channel)
		e.cycle()
		e.cycle()
		if got := len(e.replies()); got != 1 {
			t.Errorf("%d messages in the group, want still only the public notice", got)
		}
		if got := e.textsTo(channel); len(got) != 1 {
			t.Errorf("the log channel got %q, want the alert", got)
		}
	})
}

// A raid the bot cannot stop is told in the group itself when nobody else would hear it, once a day.
func TestRaidCannotLockWarnsTheGroup(t *testing.T) {
	e := newGroupAlertEnv(t)
	e.fake.setBotRole(e.chat.Id, staffRoleAdminNoRestrict)
	for range 2 {
		e.dropRaidLatch()
		raidFire(e.bot, &e.chat, raidTrigger{Kind: models.LockdownTriggerJoinSurge, Count: 15, Window: 60})
		raidPosts.wait()
	}
	texts := e.textsTo(e.chat.Id)
	if len(texts) != 1 || !strings.Contains(texts[0], staffMarker("lockdown_auto_cant_lock_rights")) {
		t.Fatalf("the group got %q, want one warning", texts)
	}
	e.wantForEveryone(t, texts[0])
}

// The admin cache is empty while the bot is no administrator, which is one reason it cannot lock a
// group: the warning asks Telegram who to mention then.
func TestRaidCannotLockMentionsAdminsAsAPlainMember(t *testing.T) {
	e := newGroupAlertEnv(t)
	cache.InvalidateAdminCache(e.chat.Id)
	e.fake.setBotRole(e.chat.Id, staffRoleMember)
	e.fake.setCreator(e.chat.Id, e.admin.Id)
	e.fake.listAdministrator(e.chat.Id, e.quiet.Id)
	raidFire(e.bot, &e.chat, raidTrigger{Kind: models.LockdownTriggerJoinSurge, Count: 15, Window: 60})
	raidPosts.wait()
	texts := e.textsTo(e.chat.Id)
	if len(texts) != 1 {
		t.Fatalf("the group got %q, want one warning", texts)
	}
	e.wantForEveryone(t, texts[0])
}
