//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberactivity"
	"github.com/uasneppy/Xenobot-72/xenobot/db/milestones"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// newPhase47E2E builds the Shows Up end-to-end group and, before the group's environment exists, works the private
// menu as the owner: Back from the Gestures page to Presence, Room & catch-up, Community & Birthdays and then a toggle
// press for each control asked for (bd, ms, wb), every press a drawn button. It asserts the stored switches, removes the
// three Phase 47 tables' rows of the group at the end and gives the birthday listing its own cursor.
func newPhase47E2E(t *testing.T, controls ...string) *showsUpE2E {
	t.Helper()
	e := newShowsUpE2E(t, func(e *showsUpE2E) {
		e.tapMarked(t, "settings_btn_back")
		e.tapMarked(t, "settings_btn_pr_room")
		e.tapMarked(t, "settings_btn_pc_community")
		for _, control := range controls {
			e.controlTap(t, settingsActToggle, control, control+" toggle")
		}
		stored := settingsPresenceStored(t, e.settings.chat.Id)
		on := map[string]bool{
			settingsPresenceControlBirthdays:   stored.BirthdaysEnabled,
			settingsPresenceControlMilestones:  stored.MilestonesEnabled,
			settingsPresenceControlWelcomeBack: stored.WelcomeBackEnabled,
		}
		for _, control := range controls {
			if !on[control] {
				t.Fatalf("the Community & Birthdays page did not store the %s switch on: %+v", control, stored)
			}
		}
	})
	chatID := e.chatID
	ctx := context.Background()
	t.Cleanup(func() {
		_ = birthdays.DeleteChat(ctx, chatID)
		_ = milestones.DeleteChat(ctx, chatID)
		_ = memberactivity.DeleteChat(ctx, chatID)
	})
	showsUpRitualMu.Lock()
	cursor, queued := showsUpBirthdayCursor, showsUpRitualQueued
	showsUpBirthdayCursor, showsUpRitualQueued = presence.RitualCursorStart, map[string]struct{}{}
	showsUpRitualMu.Unlock()
	t.Cleanup(func() {
		showsUpRitualMu.Lock()
		showsUpBirthdayCursor, showsUpRitualQueued = cursor, queued
		showsUpRitualMu.Unlock()
	})
	return e
}

// phase47Quiet is the quiet group messages (no reply target) whose text holds want.
func phase47Quiet(e *showsUpE2E, want string) []map[string]any {
	var out []map[string]any
	for _, call := range e.client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == fmt.Sprint(e.chatID) && call.Params["reply_parameters"] == nil &&
			strings.Contains(fmt.Sprint(call.Params["text"]), want) {
			out = append(out, call.Params)
		}
	}
	return out
}

// phase47Join runs one real chat_member join of a human through the dispatcher (the greetings module's welcome path,
// where a member-count milestone is offered) and waits for the jobs it started.
func phase47Join(e *showsUpE2E, user *gotgbot.User) {
	e.t.Helper()
	e.fake.setStatus(user.Id, "member")
	e.nextUpdate++
	update := &gotgbot.Update{UpdateId: e.nextUpdate, ChatMember: &gotgbot.ChatMemberUpdated{
		Chat:          gotgbot.Chat{Id: e.chatID, Type: "supergroup", Title: "Facility 7"},
		From:          *user,
		Date:          e.clock().Unix(),
		OldChatMember: gotgbot.ChatMemberLeft{User: *user},
		NewChatMember: gotgbot.ChatMemberMember{User: *user},
	}}
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatalf("ProcessUpdate: %v", err)
	}
	chatJobs.wait()
}

// phase47SeedRegular stores a member as an established regular: days distinct active days and last seen away before the
// group's clock, never welcomed back.
func phase47SeedRegular(e *showsUpE2E, name string, days int, away time.Duration) *gotgbot.User {
	e.t.Helper()
	user := e.member(name)
	lastSeen := e.clock().Add(-away)
	row := models.ChatMemberActivity{
		ChatID: e.chatID, UserID: user.Id,
		FirstSeenUnix: lastSeen.AddDate(0, -6, 0).Unix(), LastSeenUnix: lastSeen.Unix(),
		ActiveDays: days, LastActiveDay: int(memberactivity.UTCDay(lastSeen)),
	}
	if err := db.DB.Create(&row).Error; err != nil {
		e.t.Fatalf("seed activity: %v", err)
	}
	return user
}

// TestPhase47EndToEnd is the phase's proof through the real dispatcher with only Telegram and the clock faked.
func TestPhase47EndToEnd(t *testing.T) {
	t.Run("a member's birthday is greeted once and forgotten on request", func(t *testing.T) {
		e := newPhase47E2E(t, settingsPresenceControlBirthdays)
		member := e.member("Alice")
		e.fake.setStatus(member.Id, "member")

		e.deliver(e.commandMessage(member, "/birthday 14 March", nil))
		row, found, err := birthdays.Get(context.Background(), e.chatID, member.Id)
		if err != nil || !found || row.Month != 3 || row.Day != 14 {
			t.Fatalf("stored birthday = %+v found=%v err=%v, want 3/14", row, found, err)
		}
		if sends := e.sends(); len(sends) != 1 || !strings.Contains(sends[0], "14") {
			t.Fatalf("the /birthday reply = %q, want one text naming 14 March", sends)
		}

		slot := birthdayGreetingSlot(t, e.chatID, 2027, time.March, 14, time.Minute)
		if _, due := showsUpBirthdayDueAt(slot, chatClockOf(e.chatID), e.chatID, presence.DefaultBirthdayHour); !due {
			t.Fatalf("%s is not inside the group's greeting window", slot)
		}
		e.at(slot)
		showsUpTickOnce(context.Background(), e.bot)
		chatJobs.wait()
		mention := fmt.Sprintf("tg://user?id=%d", member.Id)
		greetings := phase47Quiet(e, mention)
		if len(greetings) != 1 || greetings[0]["disable_notification"] != true {
			t.Fatalf("greetings = %+v, want exactly one quiet message naming the member", greetings)
		}
		e.at(slot.Add(5 * time.Minute))
		showsUpTickOnce(context.Background(), e.bot)
		chatJobs.wait()
		if got := len(phase47Quiet(e, mention)); got != 1 {
			t.Fatalf("greetings after a second tick in the window = %d, want 1", got)
		}

		e.deliver(e.commandMessage(member, "/forgetme", nil))
		sends := e.sends()
		if last := sends[len(sends)-1]; last != chatCanned(t, "chat_forgetme_done") {
			t.Fatalf("/forgetme answered %q, want chat_forgetme_done", last)
		}
		for code, word := range map[string]string{"en": "birthday", "uk": "день народження"} {
			text, _ := i18n.MustNewTranslator(code).GetString("chat_forgetme_done")
			if !strings.Contains(text, word) {
				t.Fatalf("%s chat_forgetme_done %q does not name the birthday", code, text)
			}
		}
		if _, found, err := birthdays.Get(context.Background(), e.chatID, member.Id); err != nil || found {
			t.Fatalf("the birthday row survived /forgetme: found=%v err=%v", found, err)
		}

		next := birthdayGreetingSlot(t, e.chatID, 2028, time.March, 14, time.Minute)
		e.at(next)
		showsUpTickOnce(context.Background(), e.bot)
		chatJobs.wait()
		if got := len(phase47Quiet(e, mention)); got != 1 {
			t.Fatalf("greetings after the next 14 March = %d, want still 1", got)
		}
	})

	t.Run("a join reaching 100 members posts one milestone line", func(t *testing.T) {
		e := newPhase47E2E(t, settingsPresenceControlMilestones)
		LoadGreetings(e.dispatcher)
		var reads atomic.Int64
		chatSwap(t, &communityMemberCount, func(context.Context, *gotgbot.Bot, int64) (int64, error) {
			reads.Add(1)
			return 100, nil
		})
		if res, err := milestones.Observe(context.Background(), e.chatID, 50, e.clock()); err != nil || res.Outcome != milestones.Baseline {
			t.Fatalf("the baseline observation = %+v, %v, want a silent baseline", res, err)
		}

		phase47Join(e, e.member("Newcomer"))
		lines := phase47Quiet(e, communityMilestoneText(e.chatID, 100))
		if len(lines) != 1 || lines[0]["disable_notification"] != true || !strings.Contains(fmt.Sprint(lines[0]["text"]), "100") {
			t.Fatalf("milestone lines = %+v, want one quiet line naming 100", lines)
		}
		phase47Join(e, e.member("Second"))
		if got := reads.Load(); got != 1 {
			t.Fatalf("member count reads = %d, want 1 (the second join is inside the 60 s throttle)", got)
		}
		if got := len(phase47Quiet(e, communityMilestoneText(e.chatID, 100))); got != 1 {
			t.Fatalf("milestone lines after a second join = %d, want 1", got)
		}
	})

	t.Run("a returning regular is welcomed back once", func(t *testing.T) {
		e := newPhase47E2E(t, settingsPresenceControlWelcomeBack)
		user := phase47SeedRegular(e, "Rita", 10, 30*24*time.Hour)

		msg := e.message(user, "back after a while")
		e.deliver(msg)
		want := communityWelcomeBackText(e.chatID, *user)
		var replies []map[string]any
		for _, call := range e.client.callsFor("sendMessage") {
			if fmt.Sprint(call.Params["text"]) == want {
				replies = append(replies, call.Params)
			}
		}
		if len(replies) != 1 || replies[0]["disable_notification"] != true {
			t.Fatalf("welcome-backs = %+v, want one quiet reply", replies)
		}
		if reply := chatReplyTo(t, replies[0]); reply.MessageId != msg.MessageId || reply.AllowSendingWithoutReply {
			t.Fatalf("the welcome-back replies to %+v, want message %d and never without it", reply, msg.MessageId)
		}
		e.deliver(e.message(user, "and one more thing"))
		if got := len(e.sends()); got != 1 {
			t.Fatalf("group sends after the member's next message = %d, want only the one welcome-back", got)
		}
	})

	t.Run("/features lists exactly what is on", func(t *testing.T) {
		e := newPhase47E2E(t, settingsPresenceControlBirthdays, settingsPresenceControlMilestones, settingsPresenceControlWelcomeBack)
		e.deliver(e.commandMessage(e.member("Alice"), "/features", nil))
		sends := e.sends()
		if len(sends) != 1 {
			t.Fatalf("/features answered %q, want one card", sends)
		}
		for _, key := range []string{"features_line_birthdays", "features_line_milestones", "features_line_welcomeback"} {
			if !strings.Contains(sends[0], chatCannedTextWith(e.chatID, key, nil)) {
				t.Fatalf("the card does not list %s:\n%s", key, sends[0])
			}
		}
		for _, key := range []string{"features_line_translate", "features_line_remind", "features_line_rituals", "features_line_banter",
			"features_line_highlight", "features_line_archive", "features_line_chime", "features_line_lore"} {
			if strings.Contains(sends[0], chatCannedTextWith(e.chatID, key, nil)) {
				t.Fatalf("the card lists %s although it is off:\n%s", key, sends[0])
			}
		}
	})
}
