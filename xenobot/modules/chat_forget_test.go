//go:build testtools

package modules

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/greetings"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberactivity"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reminder"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
)

// forgetSeedFollowup stores one open follow-up of a member, acting (claimed by a worker) when acting is
// true, and removes the chat's follow-ups at the end of the test.
func forgetSeedFollowup(t *testing.T, chatID, userID, msgID int64, eventOn string, acting bool) {
	t.Helper()
	t.Cleanup(func() { _ = followup.DeleteChat(context.Background(), chatID) })
	res, err := followup.Add(context.Background(), followup.Entry{
		ChatID: chatID, UserID: userID, MessageID: msgID, What: "has an exam", EventOn: eventOn,
		DueAt: time.Now().Add(-time.Hour),
	})
	if err != nil || res != followup.Added {
		t.Fatalf("followup.Add = %v, %v", res, err)
	}
	if !acting {
		return
	}
	err = db.DB.Model(&models.ChatFollowup{}).
		Where("chat_id = ? AND user_id = ? AND message_id = ?", chatID, userID, msgID).
		Updates(map[string]any{"state": "acting", "claim_token": "forget-test-token", "claimed_at": time.Now()}).Error
	if err != nil {
		t.Fatalf("mark the follow-up acting: %v", err)
	}
}

// forgetFollowupCount is how many follow-ups (any state) a member has in a chat.
func forgetFollowupCount(t *testing.T, chatID, userID int64) int64 {
	t.Helper()
	var n int64
	if err := db.DB.Model(&models.ChatFollowup{}).Where("chat_id = ? AND user_id = ?", chatID, userID).Count(&n).Error; err != nil {
		t.Fatalf("count follow-ups: %v", err)
	}
	return n
}

// forgetSeedReminder stores one reminder of a member (Phase 39), acting (claimed by a worker) when acting is true,
// and removes the chat's reminders at the end of the test.
func forgetSeedReminder(t *testing.T, chatID, userID, msgID int64, acting bool) {
	t.Helper()
	t.Cleanup(func() { _ = reminder.DeleteChat(context.Background(), chatID) })
	res, err := reminder.Add(context.Background(), reminder.Entry{ChatID: chatID, UserID: userID, MessageID: msgID, DueAt: time.Now().Add(time.Hour)})
	if err != nil || res != reminder.Added {
		t.Fatalf("reminder.Add = %v, %v", res, err)
	}
	if !acting {
		return
	}
	err = db.DB.Model(&models.ChatReminder{}).
		Where("chat_id = ? AND user_id = ? AND message_id = ?", chatID, userID, msgID).
		Updates(map[string]any{"state": models.ChatReminderActing, "claim_token": "forget-test-token", "claimed_at": time.Now()}).Error
	if err != nil {
		t.Fatalf("mark the reminder acting: %v", err)
	}
}

// forgetReminderCount is how many reminders (any state) a member has in a chat.
func forgetReminderCount(t *testing.T, chatID, userID int64) int64 {
	t.Helper()
	var n int64
	if err := db.DB.Model(&models.ChatReminder{}).Where("chat_id = ? AND user_id = ?", chatID, userID).Count(&n).Error; err != nil {
		t.Fatalf("count reminders: %v", err)
	}
	return n
}

// forgetSeedCommunity stores a member's birthday and activity row of a group (Phase 47) and removes the chat's
// birthdays and activity rows at the end of the test.
func forgetSeedCommunity(t *testing.T, chatID, userID int64) {
	t.Helper()
	t.Cleanup(func() {
		_ = birthdays.DeleteChat(context.Background(), chatID)
		_ = memberactivity.DeleteChat(context.Background(), chatID)
	})
	if err := birthdays.Set(context.Background(), chatID, userID, 6, 15); err != nil {
		t.Fatalf("birthdays.Set: %v", err)
	}
	if _, err := memberactivity.Observe(context.Background(), chatID, userID, time.Now(), memberactivity.WelcomeRule{}); err != nil {
		t.Fatalf("memberactivity.Observe: %v", err)
	}
}

// forgetCommunityCount is how many birthday and activity rows a member has in a chat.
func forgetCommunityCount(t *testing.T, chatID, userID int64) (birthdayRows, activityRows int64) {
	t.Helper()
	if err := db.DB.Model(&models.ChatMemberBirthday{}).Where("chat_id = ? AND user_id = ?", chatID, userID).Count(&birthdayRows).Error; err != nil {
		t.Fatalf("count birthdays: %v", err)
	}
	if err := db.DB.Model(&models.ChatMemberActivity{}).Where("chat_id = ? AND user_id = ?", chatID, userID).Count(&activityRows).Error; err != nil {
		t.Fatalf("count activity: %v", err)
	}
	return birthdayRows, activityRows
}

// forgetEnv is a conversation group with the greetings module loaded and a goodbye text stored, with
// notes and follow-ups of Alice and Bob in it and of Alice in another group.
type forgetEnv struct {
	*chatEnv
	alice, bob *gotgbot.User
	otherChat  int64
}

func newForgetEnv(t *testing.T) *forgetEnv {
	t.Helper()
	env := newChatMemoryEnv(t)
	LoadGreetings(env.dispatcher)
	if err := greetings.SetGoodbyeText(env.chatID, "Goodbye {first}", "", nil, db.TEXT); err != nil {
		t.Fatalf("SetGoodbyeText: %v", err)
	}
	f := &forgetEnv{chatEnv: env, alice: env.member("Alice"), bob: env.member("Bob"), otherChat: uniqueModuleChatID()}
	t.Cleanup(func() { _ = membermem.DeleteChat(context.Background(), f.otherChat) })
	chatMemorySeed(t, env.chatID, f.alice.Id, "Has two cats")
	chatMemorySeed(t, env.chatID, f.bob.Id, "Plays chess")
	chatMemorySeed(t, f.otherChat, f.alice.Id, "Collects stamps")
	forgetSeedFollowup(t, env.chatID, f.alice.Id, 11, "2026-12-02", false)
	forgetSeedFollowup(t, env.chatID, f.alice.Id, 12, "2026-12-03", true)
	forgetSeedFollowup(t, env.chatID, f.bob.Id, 13, "2026-12-02", false)
	forgetSeedFollowup(t, f.otherChat, f.alice.Id, 14, "2026-12-02", false)
	// Phase 39: reminders of Alice (one pending, one claimed by a worker) and Bob, and of Alice in the other group.
	forgetSeedReminder(t, env.chatID, f.alice.Id, 31, false)
	forgetSeedReminder(t, env.chatID, f.alice.Id, 32, true)
	forgetSeedReminder(t, env.chatID, f.bob.Id, 33, false)
	forgetSeedReminder(t, f.otherChat, f.alice.Id, 34, false)
	return f
}

// leave delivers a chat_member update that takes the member from member to the given status.
func (f *forgetEnv) leave(member *gotgbot.User, status gotgbot.ChatMember) {
	f.t.Helper()
	f.nextUpdate++
	update := &gotgbot.Update{UpdateId: f.nextUpdate, ChatMember: &gotgbot.ChatMemberUpdated{
		Chat:          gotgbot.Chat{Id: f.chatID, Type: "supergroup", Title: "Facility 7"},
		From:          gotgbot.User{Id: 777000, FirstName: "Telegram"},
		Date:          time.Now().Unix(),
		OldChatMember: gotgbot.ChatMemberMember{User: *member},
		NewChatMember: status,
	}}
	if err := f.dispatcher.ProcessUpdate(f.bot, update, nil); err != nil {
		f.t.Fatalf("ProcessUpdate: %v", err)
	}
}

// want checks who still has what: Alice's data of the group is gone, everything else is untouched.
func (f *forgetEnv) want(t *testing.T) {
	t.Helper()
	if got := chatMemoryNotes(t, f.chatID, f.alice.Id); len(got) != 0 {
		t.Errorf("Alice's notes remain: %q", got)
	}
	if n := forgetFollowupCount(t, f.chatID, f.alice.Id); n != 0 {
		t.Errorf("Alice has %d follow-ups left (pending and acting alike must go)", n)
	}
	if got := chatMemoryNotes(t, f.chatID, f.bob.Id); len(got) != 1 {
		t.Errorf("Bob's notes changed: %q", got)
	}
	if n := forgetFollowupCount(t, f.chatID, f.bob.Id); n != 1 {
		t.Errorf("Bob's follow-ups = %d, want 1", n)
	}
	if got := chatMemoryNotes(t, f.otherChat, f.alice.Id); len(got) != 1 {
		t.Errorf("Alice's notes of another group changed: %q", got)
	}
	if n := forgetFollowupCount(t, f.otherChat, f.alice.Id); n != 1 {
		t.Errorf("Alice's follow-ups of another group = %d, want 1", n)
	}
	if n := forgetReminderCount(t, f.chatID, f.alice.Id); n != 0 {
		t.Errorf("Alice has %d reminders left (pending and acting alike must go)", n)
	}
	if n := forgetReminderCount(t, f.chatID, f.bob.Id); n != 1 {
		t.Errorf("Bob's reminders = %d, want 1", n)
	}
	if n := forgetReminderCount(t, f.otherChat, f.alice.Id); n != 1 {
		t.Errorf("Alice's reminders of another group = %d, want 1", n)
	}
}

func forgetSentGoodbye(f *forgetEnv) bool {
	for _, text := range f.sends() {
		if strings.Contains(text, "Goodbye") {
			return true
		}
	}
	return false
}

// TestChatForgetMember: a member who leaves or is kicked, seen as a chat_member update or as a
// left_chat_member service message, leaves no notes or follow-ups in that group, and only in that
// group; a failed delete is logged by IDs and never blocks the goodbye.
func TestChatForgetMember(t *testing.T) {
	t.Run("a leave", func(t *testing.T) {
		f := newForgetEnv(t)
		f.leave(f.alice, gotgbot.ChatMemberLeft{User: *f.alice})
		f.want(t)
		if !forgetSentGoodbye(f) {
			t.Errorf("no goodbye after the leave: %q", f.sends())
		}
	})

	t.Run("a kick", func(t *testing.T) {
		f := newForgetEnv(t)
		f.leave(f.alice, gotgbot.ChatMemberBanned{User: *f.alice})
		f.want(t)
	})

	t.Run("a service message", func(t *testing.T) {
		f := newForgetEnv(t)
		msg := f.message(f.alice, "")
		msg.LeftChatMember = f.alice
		f.deliver(msg)
		f.want(t)
	})

	t.Run("a bot that leaves is not a member", func(t *testing.T) {
		f := newForgetEnv(t)
		robot := f.member("Robot")
		robot.IsBot = true
		forgetSeedFollowup(t, f.chatID, robot.Id, 15, "2026-12-02", false)
		msg := f.message(f.alice, "")
		msg.LeftChatMember = robot
		f.deliver(msg)
		if n := forgetFollowupCount(t, f.chatID, robot.Id); n != 1 {
			t.Errorf("a bot's leave deleted its rows: %d", n)
		}
		if n := forgetFollowupCount(t, f.chatID, f.alice.Id); n != 2 {
			t.Errorf("the sender of a bot's leave lost follow-ups: %d", n)
		}
		if n := forgetReminderCount(t, f.chatID, f.alice.Id); n != 2 {
			t.Errorf("the sender of a bot's leave lost reminders: %d", n)
		}
	})

	t.Run("a failed delete is logged by IDs and the goodbye still goes", func(t *testing.T) {
		f := newForgetEnv(t)
		chatSwap(t, &chatFollowupsDeleteMember, func(context.Context, int64, int64) (int64, error) {
			return 0, errors.New("sentinelerror db down")
		})
		var lines []string
		hook := &chatMemoryLogHook{lines: &lines}
		logrus.AddHook(hook)
		prev := logrus.GetLevel()
		logrus.SetLevel(logrus.DebugLevel)
		t.Cleanup(func() { logrus.SetLevel(prev); hook.off.Store(true) })

		f.leave(f.alice, gotgbot.ChatMemberLeft{User: *f.alice})
		hook.off.Store(true)

		if !forgetSentGoodbye(f) {
			t.Errorf("the failed delete blocked the goodbye: %q", f.sends())
		}
		if got := chatMemoryNotes(t, f.chatID, f.alice.Id); len(got) != 0 {
			t.Errorf("the failed follow-up delete stopped the notes delete: %q", got)
		}
		if n := forgetFollowupCount(t, f.chatID, f.alice.Id); n != 2 {
			t.Errorf("follow-ups = %d, want the 2 that could not be deleted", n)
		}
		if n := forgetReminderCount(t, f.chatID, f.alice.Id); n != 0 {
			t.Errorf("the failed follow-up delete stopped the reminder delete: %d left", n)
		}
		var forgetLines []string
		for _, line := range lines {
			if strings.Contains(line, "leaving member") {
				forgetLines = append(forgetLines, line)
			}
		}
		if len(forgetLines) != 1 {
			t.Fatalf("log lines about the failed delete = %d, want 1: %q", len(forgetLines), forgetLines)
		}
		line := forgetLines[0]
		if strings.Contains(line, "sentinelerror") || strings.Contains(line, "Alice") {
			t.Errorf("the line holds the error text or a name: %s", line)
		}
		if !strings.Contains(line, "chat_id") || !strings.Contains(line, "user_id") {
			t.Errorf("the line lacks the IDs: %s", line)
		}
	})

	t.Run("a failed reminder delete is logged by IDs and the goodbye still goes", func(t *testing.T) {
		f := newForgetEnv(t)
		chatSwap(t, &chatRemindersDeleteMember, func(context.Context, int64, int64) (int64, error) {
			return 0, errors.New("sentinelerror db down")
		})
		var lines []string
		hook := &chatMemoryLogHook{lines: &lines}
		logrus.AddHook(hook)
		prev := logrus.GetLevel()
		logrus.SetLevel(logrus.DebugLevel)
		t.Cleanup(func() { logrus.SetLevel(prev); hook.off.Store(true) })

		f.leave(f.alice, gotgbot.ChatMemberLeft{User: *f.alice})
		hook.off.Store(true)

		if !forgetSentGoodbye(f) {
			t.Errorf("the failed reminder delete blocked the goodbye: %q", f.sends())
		}
		if got := chatMemoryNotes(t, f.chatID, f.alice.Id); len(got) != 0 {
			t.Errorf("the failed reminder delete stopped the notes delete: %q", got)
		}
		if n := forgetFollowupCount(t, f.chatID, f.alice.Id); n != 0 {
			t.Errorf("the failed reminder delete stopped the follow-up delete: %d left", n)
		}
		if n := forgetReminderCount(t, f.chatID, f.alice.Id); n != 2 {
			t.Errorf("reminders = %d, want the 2 that could not be deleted", n)
		}
		var reminderLines []string
		for _, line := range lines {
			if strings.Contains(line, "reminders of a leaving member") {
				reminderLines = append(reminderLines, line)
			}
		}
		if len(reminderLines) != 1 {
			t.Fatalf("log lines about the failed reminder delete = %d, want 1: %q", len(reminderLines), reminderLines)
		}
		if line := reminderLines[0]; strings.Contains(line, "sentinelerror") || strings.Contains(line, "Alice") ||
			!strings.Contains(line, "chat_id") || !strings.Contains(line, "user_id") {
			t.Errorf("the line holds the error text or a name, or lacks the IDs: %s", line)
		}
	})

	t.Run("a leave deletes the member's birthday and activity", func(t *testing.T) {
		f := newForgetEnv(t)
		forgetSeedCommunity(t, f.chatID, f.alice.Id)
		forgetSeedCommunity(t, f.chatID, f.bob.Id)
		forgetSeedCommunity(t, f.otherChat, f.alice.Id)
		f.leave(f.alice, gotgbot.ChatMemberLeft{User: *f.alice})
		if b, a := forgetCommunityCount(t, f.chatID, f.alice.Id); b != 0 || a != 0 {
			t.Errorf("Alice's birthday and activity rows = %d and %d, want 0 and 0", b, a)
		}
		if b, a := forgetCommunityCount(t, f.chatID, f.bob.Id); b != 1 || a != 1 {
			t.Errorf("Bob's rows = %d and %d, want 1 and 1", b, a)
		}
		if b, a := forgetCommunityCount(t, f.otherChat, f.alice.Id); b != 1 || a != 1 {
			t.Errorf("Alice's rows of another group = %d and %d, want 1 and 1", b, a)
		}
		if !forgetSentGoodbye(f) {
			t.Errorf("no goodbye after the leave: %q", f.sends())
		}
	})

	t.Run("a failed birthday delete is logged by IDs and the goodbye still goes", func(t *testing.T) {
		f := newForgetEnv(t)
		forgetSeedCommunity(t, f.chatID, f.alice.Id)
		chatSwap(t, &chatBirthdaysDeleteMember, func(context.Context, int64, int64) (bool, error) {
			return false, errors.New("sentinelerror db down")
		})
		var lines []string
		hook := &chatMemoryLogHook{lines: &lines}
		logrus.AddHook(hook)
		prev := logrus.GetLevel()
		logrus.SetLevel(logrus.DebugLevel)
		t.Cleanup(func() { logrus.SetLevel(prev); hook.off.Store(true) })

		f.leave(f.alice, gotgbot.ChatMemberLeft{User: *f.alice})
		hook.off.Store(true)

		if !forgetSentGoodbye(f) {
			t.Errorf("the failed birthday delete blocked the goodbye: %q", f.sends())
		}
		if b, a := forgetCommunityCount(t, f.chatID, f.alice.Id); b != 1 || a != 0 {
			t.Errorf("birthday and activity rows = %d and %d, want the birthday that could not be deleted and no activity", b, a)
		}
		var birthdayLines []string
		for _, line := range lines {
			if strings.Contains(line, "birthday of a leaving member") {
				birthdayLines = append(birthdayLines, line)
			}
		}
		if len(birthdayLines) != 1 {
			t.Fatalf("log lines about the failed birthday delete = %d, want 1: %q", len(birthdayLines), birthdayLines)
		}
		if line := birthdayLines[0]; strings.Contains(line, "sentinelerror") || strings.Contains(line, "Alice") ||
			!strings.Contains(line, "chat_id") || !strings.Contains(line, "user_id") {
			t.Errorf("the line holds the error text or a name, or lacks the IDs: %s", line)
		}
	})

	t.Run("a leave writes the forget marker when memories or Remind are on", func(t *testing.T) {
		f := newForgetEnv(t)
		ctx := context.Background()
		if err := chatconv.SetMemoriesEnabled(ctx, f.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			db.DB.Where("chat_id = ?", f.chatID).Delete(&models.ChatPresence{})
			cache.DeleteCache(presence.CacheKey(f.chatID))
		})
		marker := func(userID int64) int64 {
			t.Helper()
			at, err := chatForgottenAt(ctx, f.rc, f.chatID, userID)
			if err != nil {
				t.Fatalf("chatForgottenAt: %v", err)
			}
			return at
		}

		// Memories and Remind both off: no marker, as before Phase 39.
		f.leave(f.bob, gotgbot.ChatMemberLeft{User: *f.bob})
		if at := marker(f.bob.Id); at != 0 {
			t.Fatalf("a leave with memories and Remind off wrote a marker: %d", at)
		}
		// Remind on: the marker is written.
		if err := presence.SetReactRemind(ctx, f.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		f.leave(f.alice, gotgbot.ChatMemberLeft{User: *f.alice})
		if at := marker(f.alice.Id); at == 0 {
			t.Fatal("a leave with Remind on wrote no forget marker")
		}
		// A Remind switch that cannot be read counts as on.
		carol := f.member("Carol")
		chatSwap(t, &presenceSettingsGet, func(context.Context, int64) (presence.Settings, error) {
			return presence.Settings{}, errors.New("db down")
		})
		f.leave(carol, gotgbot.ChatMemberLeft{User: *carol})
		if at := marker(carol.Id); at == 0 {
			t.Fatal("a leave with an unreadable Remind switch wrote no forget marker")
		}
	})
}

func TestForgetMeLogAndSummaries(t *testing.T) {
	ctx := context.Background()
	forget := func(env *chatEnv, from *gotgbot.User) []string {
		msg := env.message(from, "/forgetme")
		msg.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: int64(len("/forgetme"))}}
		env.deliver(msg)
		return env.sends()
	}

	t.Run("member log entries and chat summaries are deleted while others stay", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		otherChat := uniqueModuleChatID()
		alice := env.member("Alice")
		bob := env.member("Bob")
		t.Cleanup(func() {
			_ = topicsummary.DeleteChat(ctx, env.chatID)
			_ = topicsummary.DeleteChat(ctx, otherChat)
			_ = recall.DeleteChat(ctx, env.chatID)
			_ = recall.DeleteChat(ctx, otherChat)
		})
		for _, e := range []chatLogEntry{
			{MessageID: 10, UserID: alice.Id, Name: "Alice", Text: "one", Thread: 0, At: 100},
			{MessageID: 11, UserID: bob.Id, Name: "Bob", Text: "keep bob", Thread: 0, At: 101},
			{MessageID: 12, UserID: alice.Id, Name: "Alice", Text: "two", Thread: 3, At: 102},
			{MessageID: 13, UserID: alice.Id, Name: "Alice", Text: "three", Thread: 5, At: 103},
		} {
			if err := chatLogRecord(env.rc, env.chatID, e); err != nil {
				t.Fatalf("seed log: %v", err)
			}
		}
		if _, err := topicsummary.ReplaceIf(ctx, env.chatID, 0, topicsummary.Summary{}, "General summary.", 10); err != nil {
			t.Fatal(err)
		}
		if _, err := topicsummary.ReplaceIf(ctx, env.chatID, 3, topicsummary.Summary{}, "Thread 3 summary.", 12); err != nil {
			t.Fatal(err)
		}
		if _, err := topicsummary.ReplaceIf(ctx, otherChat, 3, topicsummary.Summary{}, "Other chat summary.", 5); err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			chatID int64
			chunk  recall.Chunk
		}{
			{env.chatID, recall.Chunk{FirstMsgID: 10, LastMsgID: 12, MsgIDs: []int64{10, 12}, UserIDs: []int64{alice.Id}, Text: "Alice: one"}},
			{env.chatID, recall.Chunk{FirstMsgID: 11, LastMsgID: 11, MsgIDs: []int64{11}, UserIDs: []int64{bob.Id}, Text: "Bob: keep bob"}},
			{otherChat, recall.Chunk{FirstMsgID: 10, LastMsgID: 10, MsgIDs: []int64{10}, UserIDs: []int64{alice.Id}, Text: "other chat chunk"}},
		} {
			if _, _, err := recall.Insert(ctx, c.chatID, c.chunk); err != nil {
				t.Fatalf("seed chunk: %v", err)
			}
		}

		// Only log entries existed for Alice (no notes/followups/reminders/birthday/activity).
		sends := forget(env, alice)
		if len(sends) != 1 || sends[0] != chatCanned(t, "chat_forgetme_done") {
			t.Fatalf("/forgetme answered %q, want chat_forgetme_done", sends)
		}
		remaining, err := chatLogSince(ctx, env.rc, env.chatID, 0)
		if err != nil {
			t.Fatalf("chatLogSince: %v", err)
		}
		if len(remaining) != 1 || remaining[0].UserID != bob.Id || remaining[0].MessageID != 11 {
			t.Errorf("remaining log entries = %+v, want only Bob's msg 11", remaining)
		}
		if s0, _ := topicsummary.Get(ctx, env.chatID, 0); s0.Text != "" {
			t.Errorf("thread 0 summary remained: %+v", s0)
		}
		if s3, _ := topicsummary.Get(ctx, env.chatID, 3); s3.Text != "" {
			t.Errorf("thread 3 summary remained: %+v", s3)
		}
		if other, _ := topicsummary.Get(ctx, otherChat, 3); other.Text != "Other chat summary." {
			t.Errorf("other chat summary changed: %+v", other)
		}
		// Recall chunks holding Alice go whole (P50-04); Bob's chunk and the other
		// chat's chunk stay.
		left, err := recall.Candidates(ctx, env.chatID, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(left) != 1 || len(left[0].UserIDs) != 1 || left[0].UserIDs[0] != bob.Id {
			t.Errorf("remaining recall chunks = %+v, want only Bob's", left)
		}
		if otherLeft, _ := recall.Candidates(ctx, otherChat, 10); len(otherLeft) != 1 {
			t.Errorf("other chat recall chunks changed: %+v", otherLeft)
		}
	})

	t.Run("only recall chunks existed gives chat_forgetme_done", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		t.Cleanup(func() { _ = recall.DeleteChat(ctx, env.chatID) })
		alice := env.member("Alice")
		if _, _, err := recall.Insert(ctx, env.chatID, recall.Chunk{FirstMsgID: 10, LastMsgID: 10,
			MsgIDs: []int64{10}, UserIDs: []int64{alice.Id}, Text: "Alice: one"}); err != nil {
			t.Fatal(err)
		}
		sends := forget(env, alice)
		if len(sends) != 1 || sends[0] != chatCanned(t, "chat_forgetme_done") {
			t.Fatalf("/forgetme with only chunks answered %q, want chat_forgetme_done", sends)
		}
		if left, _ := recall.Candidates(ctx, env.chatID, 10); len(left) != 0 {
			t.Errorf("recall chunks remained: %+v", left)
		}
	})

	t.Run("failed recall chunk delete gives chat_forgetme_failed", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member("Alice")
		chatSwap(t, &chatRecallDeleteByUser, func(context.Context, int64, int64) (int64, error) {
			return 0, errors.New("db down")
		})
		sends := forget(env, alice)
		if len(sends) != 1 || sends[0] != chatCanned(t, "chat_forgetme_failed") {
			t.Fatalf("/forgetme with failing recall delete = %q, want chat_forgetme_failed", sends)
		}
	})

	t.Run("failed log delete gives chat_forgetme_failed", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member("Alice")
		chatSwap(t, &chatLogDeleteUserFor, func(context.Context, *redis.Client, int64, int64) (int, error) {
			return 0, errors.New("redis down")
		})
		sends := forget(env, alice)
		if len(sends) != 1 || sends[0] != chatCanned(t, "chat_forgetme_failed") {
			t.Fatalf("/forgetme with failing log delete = %q, want chat_forgetme_failed", sends)
		}
	})

	t.Run("failed summary delete gives chat_forgetme_failed", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member("Alice")
		chatSwap(t, &chatSummariesDeleteChat, func(context.Context, int64) error {
			return errors.New("db down")
		})
		sends := forget(env, alice)
		if len(sends) != 1 || sends[0] != chatCanned(t, "chat_forgetme_failed") {
			t.Fatalf("/forgetme with failing summary delete = %q, want chat_forgetme_failed", sends)
		}
	})

	t.Run("without Redis log part counts as nothing deleted with no error", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member("Alice")
		chatSwap(t, &chatRedisClient, func() *redis.Client { return nil })
		sends := forget(env, alice)
		if len(sends) != 1 || sends[0] != chatCanned(t, "chat_forgetme_nothing") {
			t.Fatalf("/forgetme without Redis = %q, want chat_forgetme_nothing", sends)
		}
	})

	t.Run("a seen leave deletes neither log lines nor summaries", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member("Alice")
		t.Cleanup(func() { _ = topicsummary.DeleteChat(ctx, env.chatID) })
		if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{MessageID: 20, UserID: alice.Id, Name: "Alice", Text: "still here", Thread: 0, At: 200}); err != nil {
			t.Fatal(err)
		}
		if _, err := topicsummary.ReplaceIf(ctx, env.chatID, 0, topicsummary.Summary{}, "Leave keeps summary.", 20); err != nil {
			t.Fatal(err)
		}
		chatForgetMemberAt(ctx, env.chatID, alice.Id, 200)
		entries, err := chatLogSince(ctx, env.rc, env.chatID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].MessageID != 20 {
			t.Errorf("leave modified log entries: %+v", entries)
		}
		if sum, err := topicsummary.Get(ctx, env.chatID, 0); err != nil || sum.Text == "" {
			t.Errorf("leave modified summary: %+v (%v)", sum, err)
		}
	})
}

// TestForgetMeTranscripts: /forgetme takes the member's own lines out of the transcript of every topic, also those of a
// reply that is on its way.
func TestForgetMeTranscripts(t *testing.T) {
	texts := func(env *chatEnv, threadID int64) string {
		return strings.Join(rebootLines(env, threadID), "|")
	}
	record := func(t *testing.T, env *chatEnv, threadID, messageID, userID int64, text string) {
		t.Helper()
		if err := chatRecordExchangeThread(env.rc, env.chatID, threadID,
			chatHistoryEntry{UserID: userID, Name: "M", Text: text, MessageID: messageID, At: 100},
			chatHistoryEntry{Text: "re " + text, MessageID: messageID + 1000}); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("in every topic", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice, bob := env.member("Alice"), env.member("Bob")
		record(t, env, 0, 10, alice.Id, "one")
		record(t, env, 0, 11, bob.Id, "two")
		record(t, env, 7, 12, alice.Id, "three")
		record(t, env, 7, 13, 0, "of an older build")
		env.deliver(env.commandMessage(alice, "/forgetme", nil))
		if got := env.sends(); len(got) != 1 || got[0] != chatCanned(t, "chat_forgetme_done") {
			t.Errorf("/forgetme = %q", got)
		}
		if got := texts(env, 0); got != "re one|two|re two" {
			t.Errorf("General = %q", got)
		}
		if got := texts(env, 7); got != "re three|of an older build|re of an older build" {
			t.Errorf("topic 7 = %q", got)
		}
		if ttl := env.mr.TTL(chatHistoryThreadKey(env.chatID, 7)); ttl <= 0 || ttl > chatHistoryTTL {
			t.Errorf("TTL = %v", ttl)
		}
		env.deliver(env.commandMessage(alice, "/forgetme", nil))
		if got := env.sends(); len(got) != 2 || got[1] != chatCanned(t, "chat_forgetme_nothing") {
			t.Errorf("a second /forgetme = %q", got)
		}
	})

	t.Run("what the bot was asked to remember", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		kate := env.member("Kate")
		env.deliver(env.mention(kate, "запам'ятай, що я веган"))
		if got := texts(env, 0); !strings.Contains(got, "веган") {
			t.Fatalf("transcript = %q", got)
		}
		env.deliver(env.commandMessage(kate, "/forgetme", nil))
		if got := texts(env, 0); strings.Contains(got, "веган") {
			t.Errorf("transcript = %q", got)
		}
	})

	t.Run("a reply on its way", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member("Alice")
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
			update := &gotgbot.Update{UpdateId: 900001, Message: env.commandMessage(alice, "/forgetme", nil)}
			if err := env.dispatcher.ProcessUpdate(env.bot, update, nil); err != nil {
				t.Error(err)
			}
			return chatAnswer{Text: "Understood."}, nil
		})
		env.deliver(env.mention(alice, "my cat is ill"))
		if got := texts(env, 0); got != "Understood." {
			t.Errorf("transcript = %q, want the bot's line alone", got)
		}
	})

	t.Run("a failed delete", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member("Alice")
		chatMemorySeed(t, env.chatID, alice.Id, "Has two cats")
		chatSwap(t, &chatHistoryDeleteUserFor, func(context.Context, *redis.Client, int64, int64) (int, error) {
			return 0, errors.New("redis down")
		})
		env.deliver(env.commandMessage(alice, "/forgetme", nil))
		if got := env.sends(); len(got) != 1 || got[0] != chatCanned(t, "chat_forgetme_failed") {
			t.Errorf("/forgetme = %q", got)
		}
		if got := chatMemoryNotes(t, env.chatID, alice.Id); len(got) != 0 {
			t.Errorf("notes = %q, want the other deletes done", got)
		}
	})
}
