//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
)

func TestAIForget(t *testing.T) {
	ctx := context.Background()
	cmdMsg := func(env *chatEnv, from *gotgbot.User, target *gotgbot.Message) *gotgbot.Message {
		return env.commandMessage(from, "/aiforget", target)
	}
	seedAll := func(t *testing.T, env *chatEnv, msgID, userID int64, name, text string, threadID int64) *gotgbot.Message {
		t.Helper()
		t.Cleanup(func() { _ = topicsummary.DeleteChat(ctx, env.chatID) })
		target := env.message(&gotgbot.User{Id: userID, FirstName: name}, text)
		target.MessageId = msgID
		target.Date = 1700000000 + msgID
		if threadID > 0 {
			target.IsTopicMessage = true
			target.MessageThreadId = threadID
		}
		if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{
			MessageID: msgID, UserID: userID, Name: name, Text: text, Thread: threadID, At: target.Date,
		}); err != nil {
			t.Fatal(err)
		}
		if err := chatRecordExchangeThread(env.rc, env.chatID, threadID,
			chatHistoryEntry{Name: name, Text: text, MessageID: msgID, At: target.Date},
			chatHistoryEntry{Text: "reply to " + text, MessageID: msgID + 100, At: target.Date + 1},
		); err != nil {
			t.Fatal(err)
		}
		if _, err := topicsummary.ReplaceIf(ctx, env.chatID, threadID, topicsummary.Summary{}, "Rolling topic summary.", msgID); err != nil {
			t.Fatal(err)
		}
		return target
	}

	t.Run("the follow-up made from the message goes too, also when nothing else is left of it", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice := env.member("Alice")
		followupSeed(t, env, alice.Id, 777, "2026-11-30")
		followupSeed(t, env, alice.Id, 778, "2026-12-02")
		target := env.message(alice, "tomorrow I have an exam")
		target.MessageId = 777
		env.deliver(cmdMsg(env.chatEnv, alice, target))
		if sends := env.sends(); len(sends) != 1 || sends[0] != chatCanned(t, "chat_aiforget_done") {
			t.Errorf("answers = %q, want chat_aiforget_done", sends)
		}
		if rows := chatFollowupRows(t, env.chatID); len(rows) != 1 || rows[0].MessageID != 778 {
			t.Errorf("follow-ups left = %+v, want the one of the other message", rows)
		}
	})
	t.Run("a follow-up that cannot be deleted is no success", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		target := seedAll(t, env, 505, alice.Id, "Alice", "an exam", 0)
		chatSwap(t, &chatFollowupsDeleteMessage, func(context.Context, int64, int64) (int64, error) {
			return 0, errors.New("db down")
		})
		env.deliver(cmdMsg(env, alice, target))
		if sends := env.sends(); len(sends) != 1 || sends[0] != chatCanned(t, "chat_aiforget_failed") {
			t.Errorf("answers = %q, want chat_aiforget_failed", sends)
		}
	})
	t.Run("author removes log entry, transcript line in topic 5, topic summary and sets tombstone", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		bob := env.member("Bob")
		target := seedAll(t, env, 501, alice.Id, "Alice", "secret draft", 5)
		if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{MessageID: 502, UserID: bob.Id, Name: "Bob", Text: "keep", Thread: 5, At: 1700000600}); err != nil {
			t.Fatal(err)
		}
		if _, err := topicsummary.ReplaceIf(ctx, env.chatID, 9, topicsummary.Summary{}, "Other topic summary.", 10); err != nil {
			t.Fatal(err)
		}

		env.deliver(cmdMsg(env, alice, target))
		sends := env.sends()
		if len(sends) != 1 || sends[0] != chatCanned(t, "chat_aiforget_done") {
			t.Fatalf("/aiforget by author answered %q, want chat_aiforget_done", sends)
		}
		if _, has, err := chatLogEntryAt(ctx, env.rc, env.chatID, 501); err != nil || has {
			t.Errorf("target log entry remained: has=%v err=%v", has, err)
		}
		if _, has, err := chatLogEntryAt(ctx, env.rc, env.chatID, 502); err != nil || !has {
			t.Errorf("other member log entry was removed: has=%v err=%v", has, err)
		}
		hist := chatReadHistoryEntriesThread(ctx, env.rc, env.chatID, 5)
		for _, h := range hist {
			if h.MessageID == 501 {
				t.Errorf("transcript entry 501 still present: %+v", h)
			}
		}
		if sum5, _ := topicsummary.Get(ctx, env.chatID, 5); sum5.Text != "" {
			t.Errorf("topic 5 summary remained: %+v", sum5)
		}
		if sum9, _ := topicsummary.Get(ctx, env.chatID, 9); sum9.Text != "Other topic summary." {
			t.Errorf("other topic 9 summary changed: %+v", sum9)
		}
		if !env.mr.Exists(chatAIForgetKey(env.chatID, 501)) {
			t.Error("tombstone key not written")
		}
		if ttl := env.mr.TTL(chatAIForgetKey(env.chatID, 501)); ttl < 6*24*time.Hour || ttl > 7*24*time.Hour+time.Minute {
			t.Errorf("tombstone TTL = %v, want ~7d", ttl)
		}
		if calls := len(env.client.callsFor("deleteMessage")); calls != 0 {
			t.Errorf("/aiforget deleted %d group messages", calls)
		}
	})

	t.Run("admin removes another member's message via live check", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		admin := env.member("Admin")
		target := seedAll(t, env, 510, alice.Id, "Alice", "admin remove this", 5)
		env.fake.setStatus(admin.Id, gotgbot.ChatMemberStatusAdministrator)

		env.deliver(cmdMsg(env, admin, target))
		if got := env.sends(); len(got) != 1 || got[0] != chatCanned(t, "chat_aiforget_done") {
			t.Fatalf("admin /aiforget answered %q, want chat_aiforget_done", got)
		}
		if !env.mr.Exists(chatAIForgetKey(env.chatID, 510)) {
			t.Error("tombstone key missing after admin /aiforget")
		}
	})

	t.Run("plain member replying to someone else's message is refused with nothing deleted and no tombstone", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		bob := env.member("Bob")
		target := seedAll(t, env, 520, alice.Id, "Alice", "alice msg", 5)
		env.fake.setStatus(bob.Id, gotgbot.ChatMemberStatusMember)

		env.deliver(cmdMsg(env, bob, target))
		if got := env.sends(); len(got) != 1 || got[0] != chatCanned(t, "chat_status_user_admin_cmd_error") {
			t.Fatalf("plain member /aiforget answered %q, want admin refusal", got)
		}
		if _, has, err := chatLogEntryAt(ctx, env.rc, env.chatID, 520); err != nil || !has {
			t.Errorf("refused /aiforget deleted log entry: has=%v err=%v", has, err)
		}
		if env.mr.Exists(chatAIForgetKey(env.chatID, 520)) {
			t.Error("refused /aiforget wrote tombstone")
		}
		if sum5, _ := topicsummary.Get(ctx, env.chatID, 5); sum5.Text == "" {
			t.Error("refused /aiforget deleted summary")
		}
	})

	t.Run("anonymous admin gets proof prompt and tap re-entry runs for tapper", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		tapper := env.member("AnonTapper")
		target := seedAll(t, env, 530, alice.Id, "Alice", "anon forget", 5)

		anonBot := &gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "GroupAnonymousBot"}
		anonCmd := cmdMsg(env, anonBot, target)
		anonCmd.SenderChat = &gotgbot.Chat{Id: env.chatID, Type: "supergroup"}
		env.deliver(anonCmd)

		if len(env.client.callsFor("sendMessage")) != 1 {
			t.Fatalf("sendMessage calls = %d, want proof prompt", len(env.client.callsFor("sendMessage")))
		}
		if env.mr.Exists(chatAIForgetKey(env.chatID, 530)) {
			t.Fatal("proof prompt ran /aiforget prematurely")
		}

		// Re-enter via HandleAnonymousAdmin as if tapper tapped the proof button.
		env.fake.setStatus(tapper.Id, gotgbot.ChatMemberStatusAdministrator)
		reenterMsg := *anonCmd
		reenterMsg.SenderChat = nil
		reenterMsg.From = tapper
		chatObj := anonCmd.Chat
		reenterCtx := ext.NewContext(env.bot, &gotgbot.Update{UpdateId: 999, Message: &reenterMsg}, nil)
		reenterCtx.EffectiveMessage = &reenterMsg
		reenterCtx.EffectiveChat = &chatObj
		reenterCtx.EffectiveUser = tapper
		reenterCtx.EffectiveSender = &gotgbot.Sender{User: tapper, ChatId: env.chatID}
		if err := HandleAnonymousAdmin(env.bot, reenterCtx, "aiforget"); err != nil && !errors.Is(err, ext.EndGroups) {
			t.Fatalf("HandleAnonymousAdmin returned unexpected error: %v", err)
		}
		if !env.mr.Exists(chatAIForgetKey(env.chatID, 530)) {
			t.Fatal("anonymous re-entry did not execute /aiforget for tapper")
		}
		if sum5, _ := topicsummary.Get(ctx, env.chatID, 5); sum5.Text != "" {
			t.Errorf("summary survived anonymous re-entry: %+v", sum5)
		}
	})

	t.Run("no reply sends usage", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		env.deliver(cmdMsg(env, alice, nil))
		if got := env.sends(); len(got) != 1 || got[0] != chatCanned(t, "chat_aiforget_usage") {
			t.Fatalf("/aiforget without reply = %q, want chat_aiforget_usage", got)
		}
	})

	t.Run("nothing kept replies chat_aiforget_nothing and still sets tombstone", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		target := env.message(alice, "never logged")
		target.MessageId = 540
		env.deliver(cmdMsg(env, alice, target))
		if got := env.sends(); len(got) != 1 || got[0] != chatCanned(t, "chat_aiforget_nothing") {
			t.Fatalf("/aiforget nothing = %q, want chat_aiforget_nothing", got)
		}
		if !env.mr.Exists(chatAIForgetKey(env.chatID, 540)) {
			t.Error("tombstone should still be set when nothing was kept yet")
		}
	})

	t.Run("failing delete reports chat_aiforget_failed while still trying remaining deletes", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		target := seedAll(t, env, 550, alice.Id, "Alice", "partial fail", 5)
		chatSwap(t, &chatLogDeleteMessageFor, func(context.Context, *redis.Client, int64, int64) (bool, error) {
			return false, errors.New("log redis boom")
		})
		env.deliver(cmdMsg(env, alice, target))
		if got := env.sends(); len(got) != 1 || got[0] != chatCanned(t, "chat_aiforget_failed") {
			t.Fatalf("/aiforget partial failure = %q, want chat_aiforget_failed", got)
		}
		if sum5, _ := topicsummary.Get(ctx, env.chatID, 5); sum5.Text != "" {
			t.Errorf("summary was not tried after log delete failure: %+v", sum5)
		}
	})

	t.Run("edit after /aiforget is not re-logged", func(t *testing.T) {
		env := newChatEnv(t)
		chatLogTurnOn(t, env)
		alice := env.member("Alice")
		msg := env.message(alice, "original text")
		msg.MessageId = 560
		env.deliver(msg)
		if _, has, err := chatLogEntryAt(ctx, env.rc, env.chatID, 560); err != nil || !has {
			t.Fatalf("initial message not logged: has=%v err=%v", has, err)
		}

		env.deliver(cmdMsg(env, alice, msg))
		if _, has, err := chatLogEntryAt(ctx, env.rc, env.chatID, 560); err != nil || has {
			t.Fatalf("/aiforget did not delete message: has=%v err=%v", has, err)
		}

		edited := *msg
		edited.Text = "edited text"
		edited.EditDate = msg.Date + 10
		env.deliverEdit(&edited)
		if _, has, err := chatLogEntryAt(ctx, env.rc, env.chatID, 560); err != nil || has {
			t.Fatalf("edit re-logged an /aiforget message: has=%v err=%v", has, err)
		}
	})

	t.Run("in-flight summary blocked by real /aiforget tombstone", func(t *testing.T) {
		env := newChatEnv(t)
		chatLogTurnOn(t, env)
		if err := presence.SetSummariesEnabled(ctx, env.chatID, true, 1); err != nil {
			t.Fatal(err)
		}
		alice := env.member("Alice")
		bob := env.member("Bob")
		target := env.message(alice, "should be forgotten mid-flight")
		target.MessageId = 570
		target.Date = 1700000570
		target.IsTopicMessage = true
		target.MessageThreadId = 7
		t.Cleanup(func() { _ = topicsummary.DeleteChat(ctx, env.chatID) })
		if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{MessageID: 570, UserID: alice.Id, Name: "Alice", Text: "secret midflight", Thread: 7, At: 1700000570}); err != nil {
			t.Fatal(err)
		}
		if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{MessageID: 571, UserID: bob.Id, Name: "Bob", Text: "normal talk", Thread: 7, At: 1700000571}); err != nil {
			t.Fatal(err)
		}
		chatSwap(t, &chatSummaryMinEntries, 1)

		// Trigger real /aiforget mid-flight during the provider call of chatSummaryProcessTask.
		env.provider.script(func(callCtx context.Context, req chatRequest) (chatAnswer, error) {
			env.deliver(cmdMsg(env, alice, target))
			raw, _ := json.Marshal(struct {
				Summary string `json:"summary"`
			}{Summary: "A member shared news."})
			return chatAnswer{Text: string(raw)}, nil
		})
		chatSummaryProcessTask(chatSummaryTask{chatID: env.chatID, threadID: 7, provider: "anthropic"})

		if got, _ := topicsummary.Get(ctx, env.chatID, 7); got.Text != "" {
			t.Errorf("summary table written despite /aiforget tombstone landing mid-flight: %+v", got)
		}
		// Even if re-seeded, a subsequent summary preparation excludes the tombstoned message ID.
		if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{MessageID: 570, UserID: alice.Id, Name: "Alice", Text: "secret survivor", Thread: 7, At: 1700000570}); err != nil {
			t.Fatal(err)
		}
		run2, ok2 := chatSummaryPrepare(ctx, env.rc, chatSummaryTask{chatID: env.chatID, threadID: 7, provider: "anthropic"})
		if !ok2 || strings.Contains(run2.request.User, "secret survivor") {
			t.Errorf("subsequent summary included tombstoned line: ok=%v user=%q", ok2, run2.request.User)
		}
	})

	t.Run("redis down still deletes summary row and answers failed", func(t *testing.T) {
		env := newChatEnv(t)
		alice := env.member("Alice")
		target := seedAll(t, env, 580, alice.Id, "Alice", "redis down", 5)
		chatSwap(t, &chatRedisClient, func() *redis.Client { return nil })

		env.deliver(cmdMsg(env, alice, target))
		if got := env.sends(); len(got) != 1 || got[0] != chatCanned(t, "chat_aiforget_failed") {
			t.Fatalf("redis down /aiforget = %q, want chat_aiforget_failed", got)
		}
		if sum5, _ := topicsummary.Get(ctx, env.chatID, 5); sum5.Text != "" {
			t.Errorf("summary survived Redis down: %+v", sum5)
		}
	})
}
