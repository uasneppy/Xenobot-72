//go:build testtools

package modules

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

const (
	remembersTalk     = "I have my driving test on Friday, wish me luck!"
	remembersWriter   = `{"notes":["Is learning to drive"],"followups":[{"what":"has a driving test","date":"2026-12-04"}]}`
	remembersFollowup = "Good luck with the driving test, how did it go?"
)

// remembersE2E is the whole of Phase 38 through the real dispatcher with only Telegram, the clock and the
// provider faked: the group's owner works the private menu (conversations, the message log, Memory, and the
// Remembers page's Lore and Follow-ups switches are real presses of the drawn buttons), and the group is then
// driven by members' messages, the lore gate and the follow-up worker's cycles on one settable clock.
type remembersE2E struct {
	*chatEnv
	settings *settingsEnv
	owner    gotgbot.User
	menuMsg  int64
	mu       sync.Mutex
	now      time.Time
}

func (e *remembersE2E) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

// at sets the clock of the follow-up worker and the notes writer, in the group's zone.
func (e *remembersE2E) at(t *testing.T, year int, month time.Month, day, hour, minute int) {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = time.Date(year, month, day, hour, minute, 0, 0, loc)
}

// tap presses the drawn button of the menu message that matches, as the owner.
func (e *remembersE2E) tap(t *testing.T, match func(map[string]string) bool, what string) {
	t.Helper()
	_, keyboard := e.settings.lastEdit(e.owner.Id, e.menuMsg)
	button, ok := settingsChatFind(t, keyboard, match)
	if !ok {
		t.Fatalf("the menu has no %s button: %+v", what, keyboard)
	}
	e.settings.pressRaw(settingsPrivateChat(e.owner), e.owner, e.menuMsg, button.CallbackData)
}

func (e *remembersE2E) tapMarked(t *testing.T, key string) {
	t.Helper()
	_, keyboard := e.settings.lastEdit(e.owner.Id, e.menuMsg)
	button, ok := settingsButtonByMarker(keyboard, key)
	if !ok {
		t.Fatalf("the menu has no %s button: %+v", key, keyboard)
	}
	e.settings.pressRaw(settingsPrivateChat(e.owner), e.owner, e.menuMsg, button.CallbackData)
}

func (e *remembersE2E) controlTap(t *testing.T, a, control, what string) {
	t.Helper()
	e.tap(t, func(f map[string]string) bool { return f["a"] == a && f["t"] == control }, what)
}

// newRemembersE2E builds the group. The owner turns Conversations, the Message log and (with memory) Memory
// on from the private Conversations page; with lore or followups the Remembers page's switches follow, each a
// press of the button the page drew.
func newRemembersE2E(t *testing.T, memory, lore, followups bool) *remembersE2E {
	t.Helper()
	withChatProviders(t, true, true, true)
	settings := settingsChatEnv(t)
	owner := settings.newOwner(settings.chat)
	settingsPresenceCleanup(t, settings.chat.Id)
	e := &remembersE2E{settings: settings, owner: owner}
	e.menuMsg = settingsChatOpenPrivate(t, settings, owner)
	e.controlTap(t, "tg", settingsChatControlSwitch, "conversations toggle")
	e.tap(t, func(f map[string]string) bool { return f["a"] == settingsActChatYes }, "conversations Yes")
	e.controlTap(t, "tg", settingsChatControlLog, "message log toggle")
	if memory {
		e.controlTap(t, "tg", settingsChatControlMemory, "memory toggle")
	}
	stored := settingsChatStored(t, settings.chat.Id)
	if !stored.Enabled || !stored.LogEnabled || stored.MemoriesEnabled != memory {
		t.Fatalf("the page left conversations %v, the log %v and memories %v", stored.Enabled, stored.LogEnabled, stored.MemoriesEnabled)
	}
	if lore || followups {
		e.tapMarked(t, "settings_btn_chat_presence")
		e.tapMarked(t, "settings_btn_pr_personality")
		e.tapMarked(t, "settings_btn_pf_remembers")
		if lore {
			e.controlTap(t, settingsActToggle, settingsPresenceControlLore, "lore toggle")
		}
		if followups {
			e.controlTap(t, settingsActToggle, settingsPresenceControlFollowups, "follow-ups toggle")
		}
		got := settingsPresenceStored(t, settings.chat.Id)
		if got.LoreEnabled != lore || got.FollowupsEnabled != followups {
			t.Fatalf("the page stored lore %v and follow-ups %v, want %v and %v", got.LoreEnabled, got.FollowupsEnabled, lore, followups)
		}
	}

	env := newChatEnvFor(t, settings.chat.Id)
	e.chatEnv = env
	LoadGreetings(env.dispatcher)
	ctx := context.Background()
	t.Cleanup(func() {
		_ = followup.DeleteChat(ctx, env.chatID)
		_ = membermem.DeleteChat(ctx, env.chatID)
		_ = grouplore.DeleteChat(ctx, env.chatID)
	})
	e.at(t, 2026, time.December, 1, 12, 0)
	chatSwap(t, &followupNow, e.clock)
	chatSwap(t, &chatMemoryNow, e.clock)
	mreqSwap(t, &chatTimezoneLookup, func(context.Context, int64) (string, error) { return "Europe/Kyiv", nil })
	chatSwap(t, &chatCooldown, time.Millisecond)
	return e
}

// tellPlan has Alice tell the bot of her driving test on the first Tuesday and runs the reply and the notes
// writer, which stores her note and the dated plan.
func (e *remembersE2E) tellPlan(t *testing.T) (*gotgbot.User, *gotgbot.Message) {
	t.Helper()
	alice := e.member("Alice")
	e.fake.setStatus(alice.Id, "member")
	e.provider.script(chatAnswerText("Noted. Good luck."), chatAnswerText(remembersWriter))
	msg := e.mention(alice, remembersTalk)
	e.deliver(msg)
	if calls := e.provider.calls(); len(calls) != 2 {
		t.Fatalf("provider calls = %d, want the reply and the writer", len(calls))
	}
	if got := chatMemoryNotes(t, e.chatID, alice.Id); len(got) != 1 {
		t.Fatalf("notes = %q, want the writer's one note", got)
	}
	if rows := chatFollowupRows(t, e.chatID); len(rows) != 1 || rows[0].UserID != alice.Id || rows[0].EventOn != "2026-12-04" {
		t.Fatalf("follow-up rows = %+v, want Alice's one plan", rows)
	}
	return alice, msg
}

func (e *remembersE2E) lastUser(t *testing.T) string {
	t.Helper()
	calls := e.provider.calls()
	if len(calls) == 0 {
		t.Fatal("the provider was never asked")
	}
	return calls[len(calls)-1].User
}

// lastBackground is the background block of the last request the provider saw, where the lore now travels.
func (e *remembersE2E) lastBackground(t *testing.T) string {
	t.Helper()
	calls := e.provider.calls()
	if len(calls) == 0 {
		t.Fatal("the provider was never asked")
	}
	return calls[len(calls)-1].Background
}

func TestRemembersEndToEnd(t *testing.T) {
	ctx := context.Background()

	t.Run("follow-up", func(t *testing.T) {
		e := newRemembersE2E(t, true, false, true)
		_, msg := e.tellPlan(t)
		if sends := e.sends(); len(sends) != 1 {
			t.Fatalf("sends after the talk = %q, want the one reply", sends)
		}

		// Saturday 09:30: the line is due at 10:00, so nothing is claimed or asked.
		e.at(t, 2026, time.December, 5, 9, 30)
		if claimed := runFollowupCycle(ctx, e.bot); claimed != 0 {
			t.Fatalf("a cycle at 09:30 claimed %d rows, want 0", claimed)
		}
		if len(e.sends()) != 1 || len(e.provider.calls()) != 2 {
			t.Fatalf("before 10:00 the bot posted %q and asked %d times", e.sends(), len(e.provider.calls()))
		}

		// 10:05: one line, a reply to Alice's own message.
		e.at(t, 2026, time.December, 5, 10, 5)
		e.provider.script(chatAnswerText("<reply>" + remembersFollowup + "</reply>"))
		if claimed := runFollowupCycle(ctx, e.bot); claimed != 1 {
			t.Fatalf("a cycle at 10:05 claimed %d rows, want 1", claimed)
		}
		sends := e.sends()
		if len(sends) != 2 || sends[1] != remembersFollowup {
			t.Fatalf("sends = %q, want the reply and then one follow-up line", sends)
		}
		if reply := chatReplyTo(t, e.lastSend()); reply.MessageId != msg.MessageId || reply.AllowSendingWithoutReply {
			t.Errorf("the line replies to %d (without-reply %v), want Alice's message %d with a required target", reply.MessageId, reply.AllowSendingWithoutReply, msg.MessageId)
		}
		if rows := chatFollowupRows(t, e.chatID); len(rows) != 0 {
			t.Errorf("the row was not deleted after the send: %+v", rows)
		}

		// A second cycle, even a minute later, sends nothing more.
		e.at(t, 2026, time.December, 5, 10, 6)
		if claimed := runFollowupCycle(ctx, e.bot); claimed != 0 {
			t.Errorf("a second cycle claimed %d rows, want 0", claimed)
		}
		if len(e.sends()) != 2 || len(e.provider.calls()) != 3 {
			t.Errorf("after the second cycle the bot posted %q and asked %d times, want 2 lines and 3 requests", e.sends(), len(e.provider.calls()))
		}
	})

	t.Run("lore callback", func(t *testing.T) {
		e := newRemembersE2E(t, false, true, false)
		chatSwap(t, &chatLoreThreshold, int64(3))
		chatSwap(t, &chatLoreMinEntries, 2)
		alice, bob := e.member("Alice"), e.member("Bob")
		e.provider.script(chatAnswerText(`{"lore":["` + chatLoreItem + `"]}`))
		e.deliver(e.message(alice, "Friday again, quiz night at the usual place"))
		e.deliver(e.message(bob, "I will bring the questions"))
		if calls := e.provider.calls(); len(calls) != 0 {
			t.Fatalf("the job ran before the threshold (%d requests)", len(calls))
		}
		e.deliver(e.message(alice, "Last time the coffee machine broke again"))
		if calls := e.provider.calls(); len(calls) != 1 {
			t.Fatalf("provider calls after the third message = %d, want the lore job", len(calls))
		}
		if got := chatLoreStored(t, e.chatID); len(got.Items) != 1 || got.Items[0] != chatLoreItem {
			t.Fatalf("stored lore = %+v, want the one item", got)
		}

		e.provider.script(chatAnswerText("Noted."))
		e.deliver(e.mention(bob, "what night is the quiz?"))
		if user := e.lastBackground(t); !strings.Contains(user, "- "+chatLoreItem) {
			t.Fatalf("the conversation request does not carry the lore item:\n%s", user)
		}
	})

	t.Run("leave", func(t *testing.T) {
		e := newRemembersE2E(t, true, false, true)
		alice, _ := e.tellPlan(t)
		other := e.member("Bob")
		chatMemorySeed(t, e.chatID, other.Id, "Plays chess")

		e.nextUpdate++
		update := &gotgbot.Update{UpdateId: e.nextUpdate, ChatMember: &gotgbot.ChatMemberUpdated{
			Chat:          gotgbot.Chat{Id: e.chatID, Type: "supergroup", Title: "Facility 7"},
			From:          gotgbot.User{Id: 777000, FirstName: "Telegram"},
			Date:          e.clock().Unix(),
			OldChatMember: gotgbot.ChatMemberMember{User: *alice},
			NewChatMember: gotgbot.ChatMemberLeft{User: *alice},
		}}
		if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
			t.Fatalf("ProcessUpdate: %v", err)
		}
		if got := chatMemoryNotes(t, e.chatID, alice.Id); len(got) != 0 {
			t.Errorf("a member who left keeps notes: %q", got)
		}
		if n := forgetFollowupCount(t, e.chatID, alice.Id); n != 0 {
			t.Errorf("a member who left keeps %d follow-ups", n)
		}
		if got := chatMemoryNotes(t, e.chatID, other.Id); len(got) != 1 {
			t.Errorf("another member's notes changed: %q", got)
		}

		// With the plan gone, the due time passes in silence.
		e.at(t, 2026, time.December, 5, 10, 5)
		if claimed := runFollowupCycle(ctx, e.bot); claimed != 0 {
			t.Errorf("a cycle after the leave claimed %d rows, want 0", claimed)
		}
	})

	t.Run("forgetme", func(t *testing.T) {
		e := newRemembersE2E(t, true, false, true)
		alice, _ := e.tellPlan(t)
		command := e.message(alice, "/forgetme")
		command.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: int64(len("/forgetme"))}}
		e.deliver(command)
		sends := e.sends()
		if len(sends) != 2 || sends[1] != chatCanned(t, "chat_forgetme_done") {
			t.Fatalf("/forgetme answered %q", sends)
		}
		if got := chatMemoryNotes(t, e.chatID, alice.Id); len(got) != 0 {
			t.Errorf("notes remain after /forgetme: %q", got)
		}
		if n := forgetFollowupCount(t, e.chatID, alice.Id); n != 0 {
			t.Errorf("%d follow-ups remain after /forgetme", n)
		}
		e.at(t, 2026, time.December, 5, 10, 5)
		if claimed := runFollowupCycle(ctx, e.bot); claimed != 0 {
			t.Errorf("a cycle after /forgetme claimed %d rows, want 0", claimed)
		}
		if len(e.sends()) != 2 {
			t.Errorf("the bot posted after /forgetme: %q", e.sends())
		}
	})

	t.Run("clear", func(t *testing.T) {
		e := newRemembersE2E(t, false, true, false)
		settingsRemembersSeedLore(t, e.chatID, chatLoreItem)
		header := strings.SplitN(chatprompt.LoreSection([]string{"x"}), "\n", 2)[0]

		e.provider.script(chatAnswerText("Noted."))
		e.deliver(e.mention(e.member("Bob"), "what night is the quiz?"))
		if user := e.lastBackground(t); !strings.Contains(user, "- "+chatLoreItem) || !strings.Contains(user, header) {
			t.Fatalf("with lore stored the request lacks the lore section:\n%s", user)
		}

		// The admin refreshes the Remembers page (it now shows stored lore), presses Clear lore and then Yes on the card it drew.
		e.settings.pressPrivate(e.owner, e.menuMsg, e.settings.privateFields(e.chatID, "a", settingsActPresenceRemembers))
		e.tap(t, func(f map[string]string) bool { return f["a"] == settingsActPresenceLoreClearAsk }, "Clear lore")
		e.tap(t, func(f map[string]string) bool { return f["a"] == settingsActPresenceLoreClearYes }, "Clear lore Yes")
		if got := settingsRemembersLoreItems(t, e.chatID); got != 0 {
			t.Fatalf("Clear left %d lore items", got)
		}

		e.provider.script(chatAnswerText("Noted."))
		e.deliver(e.mention(e.member("Carol"), "what night is the quiz?"))
		if user := e.lastBackground(t); strings.Contains(user, chatLoreItem) || strings.Contains(user, header) {
			t.Fatalf("after Clear the request still carries lore:\n%s", user)
		}
	})
}
