//go:build testtools

package modules

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
)

// rebootSeed records one answered exchange of the topic: a member's line and the bot's reply.
func rebootSeed(t *testing.T, e *chatEnv, thread, id int64, member, bot string) {
	t.Helper()
	err := chatRecordExchangeThread(e.rc, e.chatID, thread,
		chatHistoryEntry{Name: "Ann", Text: member, MessageID: id},
		chatHistoryEntry{Text: bot, MessageID: id + 1})
	if err != nil {
		t.Fatalf("chatRecordExchangeThread: %v", err)
	}
}

// rebootLines returns the topic's transcript texts as the replies read it.
func rebootLines(e *chatEnv, thread int64) []string {
	turns := chatReadHistoryThread(context.Background(), e.rc, e.chatID, thread)
	lines := make([]string, 0, len(turns))
	for _, turn := range turns {
		lines = append(lines, turn.Text)
	}
	return lines
}

func rebootAdmin(e *chatEnv) *gotgbot.User {
	admin := e.member("Ada")
	e.fake.setStatus(admin.Id, gotgbot.ChatMemberStatusAdministrator)
	return admin
}

func rebootCommand(e *chatEnv, from *gotgbot.User, thread int64) *gotgbot.Message {
	cmd := e.commandMessage(from, "/reboot", nil)
	if thread > 0 {
		cmd.IsTopicMessage, cmd.MessageThreadId = true, thread
	}
	return cmd
}

func TestChatReboot(t *testing.T) {
	env := newChatEnv(t)
	chatSwap(t, &chatRebootPick, func(int) int { return 0 })
	admin := rebootAdmin(env)
	line := chatCanned(t, "chat_reboot_line_1")
	old := "The tempe line is running as it always does today."
	rebootSeed(t, env, 0, 10, "hello general", "general bot line")
	rebootSeed(t, env, 7, 20, "hello topic", old)
	// An old entry with no message ID counts as said before the reboot.
	if _, err := env.mr.Lpush(chatHistoryThreadKey(env.chatID, 7), `{"r":"b","t":"ancient line"}`); err != nil {
		t.Fatal(err)
	}

	// An open active floor (the minute in which the bot answers without being addressed) closes with its
	// burst counter in this topic only, or a loop driven by it would go on.
	chatArmActiveFloor(context.Background(), env.chatID, 7, false)
	chatArmActiveFloor(context.Background(), env.chatID, 0, false)
	if err := env.mr.Set(presenceActiveFloorBurstKey(env.chatID, 7), "2"); err != nil {
		t.Fatal(err)
	}

	cmd := rebootCommand(env, admin, 7)
	env.markDeleted(cmd.MessageId) // the "Commands" deletion removes it before the answer goes out
	env.deliver(cmd)

	sent := env.sends()
	if len(sent) != 1 || sent[0] != line {
		t.Fatalf("/reboot sent %q, want %q", sent, line)
	}
	if reply := chatReplyTo(t, env.lastSend()); reply.MessageId != cmd.MessageId || !reply.AllowSendingWithoutReply {
		t.Errorf("reply parameters = %+v", reply)
	}
	if got := fmt.Sprint(env.lastSend()["message_thread_id"]); got != "7" {
		t.Errorf("answer topic = %s, want 7", got)
	}
	if got, want := rebootLines(env, 7), []string{"hello topic", line}; !slices.Equal(got, want) {
		t.Errorf("topic transcript = %q, want %q", got, want)
	}
	if got, want := rebootLines(env, 0), []string{"hello general", "general bot line"}; !slices.Equal(got, want) {
		t.Errorf("General transcript = %q, want %q", got, want)
	}
	for _, entry := range chatReadHistoryEntriesThread(context.Background(), env.rc, env.chatID, 7) {
		if entry.Role == "b" && entry.Text != line {
			t.Errorf("the chime-in reader still holds the bot line %q", entry.Text)
		}
	}
	if env.mr.Exists(presenceActiveFloorKey(env.chatID, 7)) || env.mr.Exists(presenceActiveFloorBurstKey(env.chatID, 7)) {
		t.Error("the topic's active floor stayed open")
	}
	if !env.mr.Exists(presenceActiveFloorKey(env.chatID, 0)) {
		t.Error("another topic's active floor was closed")
	}
	noteKey := chatRebootKey(env.chatID, 7)
	if ttl := env.mr.TTL(noteKey); ttl != chatHistoryTTL {
		t.Errorf("note TTL = %v, want %v", ttl, chatHistoryTTL)
	}

	t.Run("the next reply does not see the old line, and a quote of it stays", func(t *testing.T) {
		env.provider.script(chatAnswerText("Fine."), chatAnswerText("Fine again."))
		member := env.member("Ben")
		ask := env.mention(member, "status?")
		ask.IsTopicMessage, ask.MessageThreadId = true, 7
		env.deliver(ask)
		quote := env.mention(member, "what did you mean?")
		quote.IsTopicMessage, quote.MessageThreadId = true, 7
		quote.ReplyToMessage = &gotgbot.Message{
			MessageId: 21, Date: time.Now().Unix(), Text: old, Chat: quote.Chat,
			From: &gotgbot.User{Id: env.bot.Id, IsBot: true, FirstName: env.bot.FirstName},
		}
		env.mr.FastForward(chatCooldown + time.Second)
		env.deliver(quote)
		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		if strings.Contains(calls[0].User, old) || !strings.Contains(calls[0].User, "hello topic") {
			t.Errorf("request after the reboot:\n%s", calls[0].User)
		}
		if !strings.Contains(calls[1].User, old) {
			t.Errorf("the quoted old line is missing:\n%s", calls[1].User)
		}
	})

	t.Run("a new turn renews the note and both expire", func(t *testing.T) {
		env.mr.FastForward(time.Hour)
		rebootSeed(t, env, 7, 900, "still here", "yes")
		if ttl := env.mr.TTL(noteKey); ttl != chatHistoryTTL {
			t.Errorf("note TTL after an exchange = %v", ttl)
		}
		env.mr.FastForward(time.Hour)
		if err := chatRecordBotTurn(env.rc, env.chatID, 7, chatHistoryEntry{Text: "noted", MessageID: 950}); err != nil {
			t.Fatal(err)
		}
		if ttl := env.mr.TTL(noteKey); ttl != chatHistoryTTL {
			t.Errorf("note TTL after a bot turn = %v", ttl)
		}
		env.mr.FastForward(chatHistoryTTL + time.Second)
		if env.mr.Exists(noteKey) || env.mr.Exists(chatHistoryThreadKey(env.chatID, 7)) {
			t.Error("the note or the transcript outlived the expiry")
		}
	})
}

// TestChatRebootRepeatGuard: the hidden lines never reach a prompt but the repetition guard still sees them,
// so the loop that was rebooted cannot come straight back.
func TestChatRebootRepeatGuard(t *testing.T) {
	env := newChatEnv(t)
	admin := rebootAdmin(env)
	loop := "The tempe line is running as it always does today."
	rebootSeed(t, env, 0, 10, "hello", loop)
	env.deliver(rebootCommand(env, admin, 0))
	env.provider.script(chatAnswerText(loop), chatAnswerText("Something else entirely."))
	env.deliver(env.mention(env.member("Ben"), "status?"))
	calls := env.provider.calls()
	if len(calls) != 2 || strings.Contains(calls[0].User, loop) {
		t.Fatalf("provider calls = %d, want a style retry with no old line in the first", len(calls))
	}
	if sent := env.sends(); sent[len(sent)-1] != "Something else entirely." {
		t.Errorf("sent %q", sent)
	}
}

func TestChatRebootRefusals(t *testing.T) {
	env := newChatEnv(t)
	admin := rebootAdmin(env)
	key := chatRebootKey(env.chatID, 0)

	member := env.member("Mo")
	env.fake.setStatus(member.Id, gotgbot.ChatMemberStatusMember)
	env.deliver(rebootCommand(env, member, 0))
	if sent := env.sends(); len(sent) != 1 || sent[0] != chatCanned(t, "chat_status_user_admin_cmd_error") || env.mr.Exists(key) {
		t.Fatalf("a member's /reboot sent %q, note %v", sent, env.mr.Exists(key))
	}

	// The cached admin list still names Eve, whose live record is a plain member.
	eve := env.member("Eve")
	env.fake.setStatus(eve.Id, gotgbot.ChatMemberStatusMember)
	env.fake.listAdmins(eve.Id)
	t.Cleanup(func() { cache.InvalidateAdminCache(env.chatID) })
	if !chat_status.IsUserAdmin(env.bot, env.chatID, eve.Id) {
		t.Fatal("the cached admin list does not name Eve")
	}
	env.deliver(rebootCommand(env, eve, 0))
	if sent := env.sends(); len(sent) != 2 || sent[1] != chatCanned(t, "chat_status_user_admin_cmd_error") || env.mr.Exists(key) {
		t.Fatalf("a stale cached admin's /reboot sent %q, note %v", sent, env.mr.Exists(key))
	}

	// A topic the bot never spoke in still gets the answer and the note; /aiforget leaves the note.
	env.deliver(rebootCommand(env, admin, 9))
	if !env.mr.Exists(chatRebootKey(env.chatID, 9)) || len(env.sends()) != 3 {
		t.Fatalf("a silent topic: sends %q", env.sends())
	}
	rebootSeed(t, env, 0, 30, "forget me", "bot line")
	env.deliver(rebootCommand(env, admin, 0))
	aiforget := env.commandMessage(admin, "/aiforget", &gotgbot.Message{
		MessageId: 30, Date: time.Now().Unix(), From: member, Text: "forget me",
		Chat: gotgbot.Chat{Id: env.chatID, Type: "supergroup"},
	})
	env.deliver(aiforget)
	if !env.mr.Exists(key) || slices.Contains(rebootLines(env, 0), "bot line") {
		t.Errorf("after /aiforget: note %v, transcript %q", env.mr.Exists(key), rebootLines(env, 0))
	}

	// Turning conversations off wipes the note with the transcript, and then /reboot says as /ask does.
	if res := applyChatEnabled(context.Background(), env.chatID, false, admin.Id); res.Outcome != chatApplied {
		t.Fatalf("applyChatEnabled: %+v", res)
	}
	if env.mr.Exists(key) || env.mr.Exists(chatRebootKey(env.chatID, 9)) {
		t.Error("the note outlived the transcript wipe")
	}
	env.deliver(rebootCommand(env, admin, 0))
	sent := env.sends()
	if sent[len(sent)-1] != chatCanned(t, "chat_off_hint") || env.mr.Exists(key) {
		t.Fatalf("conversations off: sends %q", sent)
	}

	if res := applyChatEnabled(context.Background(), env.chatID, true, admin.Id); res.Outcome != chatApplied {
		t.Fatalf("applyChatEnabled: %+v", res)
	}
	chatSwap(t, &chatRedisClient, func() *redis.Client { return nil })
	env.deliver(rebootCommand(env, admin, 0))
	sent = env.sends()
	if sent[len(sent)-1] != chatCanned(t, "chat_reboot_failed") {
		t.Fatalf("without Redis: sends %q", sent)
	}
}

// TestChatRebootKeptLines: the bot does not say it forgot while the lines it kept for its daily memory stay.
func TestChatRebootKeptLines(t *testing.T) {
	env := newChatEnv(t)
	admin := rebootAdmin(env)
	ownDaysOn(t, env.chatID)
	// The lines cannot be read, so they cannot be dropped.
	if err := env.mr.Set(chatOwnKey(env.chatID), "not a set"); err != nil {
		t.Fatal(err)
	}
	env.deliver(rebootCommand(env, admin, 0))
	if sent := env.sends(); len(sent) != 1 || sent[0] != chatCanned(t, "chat_reboot_failed") {
		t.Fatalf("/reboot sent %q, want the failure", sent)
	}
}

// TestChatRebootAnonymousAdmin: an anonymous admin proves who they are first, and the re-entry reboots.
func TestChatRebootAnonymousAdmin(t *testing.T) {
	defer raidPosts.wait()
	env := newChatEnv(t)
	LoadBotUpdates(env.dispatcher)
	t.Cleanup(func() { cache.InvalidateAdminCache(env.chatID) })
	admin := rebootAdmin(env)
	env.fake.listAdmins(admin.Id)
	cmd := rebootCommand(env, &gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"}, 0)
	cmd.SenderChat = &gotgbot.Chat{Id: env.chatID, Type: "supergroup", Title: "Facility 7"}
	env.deliver(cmd)

	data := ""
	for _, call := range env.client.callsFor("sendMessage") {
		for _, row := range staffKeyboardOf(call.Params["reply_markup"]) {
			for _, button := range row {
				if _, ok := decodeCallbackData(button.CallbackData, "anon_admin"); ok {
					data = button.CallbackData
				}
			}
		}
	}
	key := chatRebootKey(env.chatID, 0)
	if data == "" || env.mr.Exists(key) {
		t.Fatalf("before the proof: prompt %q, note %v", data, env.mr.Exists(key))
	}
	env.nextUpdate++
	if err := env.dispatcher.ProcessUpdate(env.bot, &gotgbot.Update{UpdateId: env.nextUpdate, CallbackQuery: &gotgbot.CallbackQuery{
		Id: "reboot-anon", From: *admin, Data: data, ChatInstance: "reboot-anon",
		Message: gotgbot.Message{MessageId: 9001, Date: 1, Chat: gotgbot.Chat{Id: env.chatID, Type: "supergroup"}},
	}}, nil); err != nil {
		t.Fatalf("ProcessUpdate: %v", err)
	}
	if got, _ := env.mr.Get(key); got != fmt.Sprint(cmd.MessageId) {
		t.Errorf("note after the proof = %q, want %d", got, cmd.MessageId)
	}
}
