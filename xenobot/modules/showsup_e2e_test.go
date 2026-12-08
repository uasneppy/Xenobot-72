//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reminder"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	admincache "github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// showsUpE2EClient sits over the conversation environment's Telegram fake and answers what the module fake cannot
// (it answers true to a method it does not know, which is no message): getChat of the group, forwardMessage,
// copyMessage, sendSticker and sendAnimation. It records each of those.
type showsUpE2EClient struct {
	gotgbot.BotClient
	mu     sync.Mutex
	chatID int64
	calls  []moduleBotCall
}

func (c *showsUpE2EClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	switch method {
	case "getChat":
		if fmt.Sprint(params["chat_id"]) == strconv.FormatInt(c.chatID, 10) {
			return json.RawMessage(fmt.Sprintf(`{"id":%d,"type":"supergroup","title":"Facility 7"}`, c.chatID)), nil
		}
	case "forwardMessage", "copyMessage", "sendSticker", "sendAnimation":
		c.mu.Lock()
		c.calls = append(c.calls, moduleBotCall{Method: method, Params: params})
		n := len(c.calls)
		c.mu.Unlock()
		if method == "copyMessage" {
			return json.RawMessage(fmt.Sprintf(`{"message_id":%d}`, 8000+n)), nil
		}
		return json.RawMessage(fmt.Sprintf(`{"message_id":%d,"date":1,"chat":{"id":%v,"type":"supergroup"}}`, 8000+n, params["chat_id"])), nil
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// callsFor is the recorded calls of one method, in order.
func (c *showsUpE2EClient) callsFor(method string) []moduleBotCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []moduleBotCall
	for _, call := range c.calls {
		if call.Method == method {
			out = append(out, call)
		}
	}
	return out
}

// showsUpE2E is the whole of Phase 39 through the real dispatcher with only Telegram, the clock and the provider
// faked: the group's owner works the private menu (Conversations, the Message log, the Presence page's Gestures
// sub-page and its switches are real presses of the drawn buttons), and the group is then driven by members'
// messages and reactions and by the Shows Up loop's cycles on one settable clock in the group's zone (Kyiv).
type showsUpE2E struct {
	*chatEnv
	settings *settingsEnv
	owner    gotgbot.User
	menuMsg  int64
	tg       *showsUpE2EClient
	mu       sync.Mutex
	now      time.Time
}

func (e *showsUpE2E) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *showsUpE2E) at(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = now
}

// tap presses the drawn button of the menu message that matches, as the owner.
func (e *showsUpE2E) tap(t *testing.T, match func(map[string]string) bool, what string) {
	t.Helper()
	_, keyboard := e.settings.lastEdit(e.owner.Id, e.menuMsg)
	button, ok := settingsChatFind(t, keyboard, match)
	if !ok {
		t.Fatalf("the menu has no %s button: %+v", what, keyboard)
	}
	e.settings.pressRaw(settingsPrivateChat(e.owner), e.owner, e.menuMsg, button.CallbackData)
}

func (e *showsUpE2E) tapMarked(t *testing.T, key string) {
	t.Helper()
	_, keyboard := e.settings.lastEdit(e.owner.Id, e.menuMsg)
	button, ok := settingsButtonByMarker(keyboard, key)
	if !ok {
		t.Fatalf("the menu has no %s button: %+v", key, keyboard)
	}
	e.settings.pressRaw(settingsPrivateChat(e.owner), e.owner, e.menuMsg, button.CallbackData)
}

func (e *showsUpE2E) controlTap(t *testing.T, a, control, what string) {
	t.Helper()
	e.tap(t, func(f map[string]string) bool { return f["a"] == a && f["t"] == control }, what)
}

// newShowsUpE2E builds the group. The owner turns Conversations and the Message log on from the private
// Conversations page, opens the Presence page and its Gestures sub-page and presses the switch of each control, all
// of them drawn buttons; menu, when set, runs more presses before the group's environment exists. The Highlight
// switch needs a linked Highlights Archive, which the test links first.
func newShowsUpE2E(t *testing.T, menu func(e *showsUpE2E), controls ...string) *showsUpE2E {
	t.Helper()
	withChatProviders(t, true, true, true)
	settings := settingsChatEnv(t)
	owner := settings.newOwner(settings.chat)
	chatID := settings.chat.Id
	settingsPresenceCleanup(t, chatID)
	presenceArchiveCleanup(t, chatID)
	ctx := context.Background()
	t.Cleanup(func() {
		_ = reminder.DeleteChat(ctx, chatID)
		_ = presence.DeleteMediaChat(ctx, chatID)
	})
	e := &showsUpE2E{settings: settings, owner: owner}
	e.menuMsg = settingsChatOpenPrivate(t, settings, owner)
	e.controlTap(t, "tg", settingsChatControlSwitch, "conversations toggle")
	e.tap(t, func(f map[string]string) bool { return f["a"] == settingsActChatYes }, "conversations Yes")
	e.controlTap(t, "tg", settingsChatControlLog, "message log toggle")
	e.tapMarked(t, "settings_btn_chat_presence")
	e.tapMarked(t, "settings_btn_pr_gestures")
	onRituals := false
	for _, control := range controls {
		isRitual := control == settingsPresenceControlMorning || control == settingsPresenceControlNight
		if isRitual && !onRituals {
			e.tapMarked(t, "settings_btn_pa_rituals")
			onRituals = true
		} else if !isRitual && onRituals {
			e.tapMarked(t, "settings_btn_back")
			onRituals = false
		}
		if control == settingsPresenceControlHighlight {
			settingsGesturesLinkArchive(t, chatID)
		}
		e.controlTap(t, settingsActToggle, control, control+" toggle")
	}
	if onRituals {
		e.tapMarked(t, "settings_btn_back")
	}
	stored := settingsPresenceStored(t, chatID)
	on := map[string]bool{
		settingsPresenceControlTranslate: stored.ReactTranslate, settingsPresenceControlRemind: stored.ReactRemind,
		settingsPresenceControlHighlight: stored.ReactHighlight, settingsPresenceControlMedia: stored.MediaBanter,
		settingsPresenceControlMorning: stored.RitualMorning, settingsPresenceControlNight: stored.RitualNight,
	}
	for _, control := range controls {
		if !on[control] {
			t.Fatalf("the Gestures page did not store the %s switch on: %+v", control, stored)
		}
	}
	if menu != nil {
		menu(e)
	}

	env := newChatEnvFor(t, chatID)
	e.chatEnv = env
	LoadPresence(env.dispatcher)
	e.tg = &showsUpE2EClient{BotClient: env.bot.BotClient, chatID: chatID}
	env.bot.BotClient = e.tg
	if err := chats.EnsureChatInDb(chatID, "Facility 7"); err != nil {
		t.Fatalf("EnsureChatInDb: %v", err)
	}
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{})
		cache.DeleteCache(cache.CacheKey("chat", chatID))
	})
	e.at(showsUpRemindDefaultNow(t))
	chatSwap(t, &showsUpNow, e.clock)
	mreqSwap(t, &chatTimezoneLookup, func(context.Context, int64) (string, error) { return "Europe/Kyiv", nil })
	return e
}

// react runs one reaction update of user on msgID through the dispatcher and waits for the jobs it started.
func (e *showsUpE2E) react(user *gotgbot.User, msgID int64, oldEmojis, newEmojis []string) {
	e.t.Helper()
	e.nextUpdate++
	mru := &gotgbot.MessageReactionUpdated{
		Chat:        gotgbot.Chat{Id: e.chatID, Type: "supergroup", Title: "Facility 7"},
		MessageId:   msgID,
		User:        user,
		Date:        e.clock().Unix(),
		OldReaction: emojiReactions(oldEmojis...),
		NewReaction: emojiReactions(newEmojis...),
	}
	if err := e.dispatcher.ProcessUpdate(e.bot, &gotgbot.Update{UpdateId: e.nextUpdate, MessageReaction: mru}, nil); err != nil {
		e.t.Fatalf("ProcessUpdate: %v", err)
	}
	chatJobs.wait()
}

// privateSends is the sendMessage calls to userID's private chat.
func (e *showsUpE2E) privateSends(userID int64) []map[string]any {
	var out []map[string]any
	for _, call := range e.client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(userID, 10) {
			out = append(out, call.Params)
		}
	}
	return out
}

// TestShowsUpEndToEnd: the owner turns each Shows Up feature on from the private menu with real presses, and the group
// then sees it work through the real dispatcher: a 🤓 translates a logged message once; a 🫡 confirms in private and is
// delivered the next morning, while a removed 🫡 is never delivered; an admin's 🏆 copies the message to the linked
// Highlights Archive; a sticker reply to the bot is answered with the sticker the admins added on the media screen;
// and a morning line follows a member's message once, though a second replica runs its loop in the same minute.
func TestShowsUpEndToEnd(t *testing.T) {
	t.Run("a member's 🤓 on a logged message gets one translation, a second tap nothing", func(t *testing.T) {
		e := newShowsUpE2E(t, nil, settingsPresenceControlTranslate)
		alice, bob, carol := e.member("Alice"), e.member("Bob"), e.member("Carol")
		msg := e.message(alice, "Guten Morgen, wie geht es euch heute?")
		e.deliver(msg)
		e.provider.script(chatAnswerText("<reply>Good morning, how are you all today?</reply>"))

		e.react(bob, msg.MessageId, nil, []string{showsUpCmdTranslate})
		e.react(carol, msg.MessageId, nil, []string{showsUpCmdTranslate})
		calls := e.provider.calls()
		if len(calls) != 1 || calls[0].User != chatprompt.TranslateUser("Guten Morgen, wie geht es euch heute?") {
			t.Fatalf("provider calls = %+v, want one translation of the logged text", calls)
		}
		sends := e.sends()
		if len(sends) != 1 || sends[0] != showsUpE2EHeader(t, e)+"\nGood morning, how are you all today?" {
			t.Fatalf("group sends = %q, want the one framed translation", sends)
		}
		if reply := chatReplyTo(t, e.lastSend()); reply.MessageId != msg.MessageId || reply.AllowSendingWithoutReply {
			t.Fatalf("the translation replies to %+v, want message %d and never without it", reply, msg.MessageId)
		}
	})

	t.Run("a 🫡 confirms in private and is delivered the next morning; a removed 🫡 never is", func(t *testing.T) {
		e := newShowsUpE2E(t, nil, settingsPresenceControlRemind)
		alice, bob, carol := e.member("Alice"), e.member("Bob"), e.member("Carol")
		msg := e.message(alice, "The quarterly report is due on Friday.")
		e.deliver(msg)

		e.react(bob, msg.MessageId, nil, []string{showsUpCmdRemind})
		e.react(carol, msg.MessageId, nil, []string{showsUpCmdRemind})
		e.react(carol, msg.MessageId, []string{showsUpCmdRemind}, nil)
		confirm := e.privateSends(bob.Id)
		if len(confirm) != 1 || fmt.Sprint(confirm[0]["text"]) != showsUpRemindConfirmText(t, "Facility 7", "2026-12-02", "10:00", "UTC+2") {
			t.Fatalf("Bob's private sends = %+v, want the one confirmation for Wednesday 10:00", confirm)
		}
		rows := showsUpRemindRows(t, e.chatID)
		if len(rows) != 1 || rows[0].UserID != bob.Id || rows[0].MessageID != msg.MessageId {
			t.Fatalf("reminders = %+v, want Bob's alone (Carol removed hers)", rows)
		}

		e.fake.setStatus(bob.Id, "member")
		e.fake.setStatus(carol.Id, "member")
		e.at(showsUpWorkerDefaultNow(t))
		if claimed := runShowsUpRemindCycle(context.Background(), e.bot); claimed != 1 {
			t.Fatalf("the morning cycle claimed %d reminders, want 1", claimed)
		}
		forwards := e.tg.callsFor("forwardMessage")
		if len(forwards) != 1 || fmt.Sprint(forwards[0].Params["chat_id"]) != strconv.FormatInt(bob.Id, 10) ||
			fmt.Sprint(forwards[0].Params["message_id"]) != strconv.FormatInt(msg.MessageId, 10) {
			t.Fatalf("forwards = %+v, want Alice's message forwarded to Bob once", forwards)
		}
		lines := e.privateSends(bob.Id)
		if len(lines) != 2 || fmt.Sprint(lines[1]["text"]) != showsUpRemindLineText(t, "Facility 7") {
			t.Fatalf("Bob's private sends = %+v, want the confirmation and then the delivery line", lines)
		}
		if got := e.privateSends(carol.Id); len(got) != 1 {
			t.Fatalf("Carol's private sends = %+v, want only her own confirmation (her 🫡 was removed)", got)
		}
		if rows := showsUpRemindRows(t, e.chatID); len(rows) != 0 {
			t.Fatalf("the delivered reminder was kept: %+v", rows)
		}
	})

	t.Run("an admin's 🏆 copies the message to the linked Highlights Archive once", func(t *testing.T) {
		e := newShowsUpE2E(t, nil, settingsPresenceControlHighlight)
		alice, admin := e.member("Alice"), e.member("Admin")
		e.fake.listAdmins(admin.Id)
		t.Cleanup(func() { admincache.InvalidateAdminCache(e.chatID) })
		msg := e.message(alice, "The new door code works for the whole floor.")
		e.deliver(msg)

		e.react(admin, msg.MessageId, nil, []string{showsUpCmdHighlight})
		e.react(admin, msg.MessageId, []string{showsUpCmdHighlight}, nil)
		e.react(admin, msg.MessageId, nil, []string{showsUpCmdHighlight})
		copies := e.tg.callsFor("copyMessage")
		if len(copies) != 1 || fmt.Sprint(copies[0].Params["chat_id"]) != "-1009900112233" ||
			fmt.Sprint(copies[0].Params["message_id"]) != strconv.FormatInt(msg.MessageId, 10) {
			t.Fatalf("copies = %+v, want one copy of the message in the archive", copies)
		}
	})

	t.Run("a sticker reply to the bot is answered with the sticker the admins added", func(t *testing.T) {
		e := newShowsUpE2E(t, func(e *showsUpE2E) {
			e.tapMarked(t, "settings_btn_pa_media_list")
			e.tapMarked(t, "settings_btn_pe_add")
			sendPrivateMessage(e.settings, e.owner, settingsMediaSticker("e2e-sticker", "😀"))
			items := settingsMediaStored(t, e.settings.chat.Id)
			if len(items) != 1 || items[0].FileID != "file-e2e-sticker" {
				t.Fatalf("the media screen stored %+v, want the one sticker", items)
			}
		}, settingsPresenceControlMedia)
		chatSwap(t, &showsUpBanterRoll, func() bool { return true })
		const botMsg = 400
		if err := chatRememberOwn(e.rc, e.chatID, botMsg); err != nil {
			t.Fatalf("chatRememberOwn: %v", err)
		}
		alice := e.member("Alice")
		msg := e.message(alice, "")
		msg.Sticker = &gotgbot.Sticker{FileId: "in-st", FileUniqueId: "in-ust", Emoji: "😀", IsAnimated: true, Type: "regular"}
		msg.ReplyToMessage = &gotgbot.Message{
			MessageId: botMsg, Date: msg.Date, Chat: msg.Chat, Text: "Notice. Acknowledged.",
			From: &gotgbot.User{Id: e.bot.Id, IsBot: true, FirstName: "Xenobot-72"},
		}
		e.deliver(msg)

		stickers := e.tg.callsFor("sendSticker")
		if len(stickers) != 1 || fmt.Sprint(stickers[0].Params["chat_id"]) != strconv.FormatInt(e.chatID, 10) {
			t.Fatalf("sendSticker = %+v, want one answer in the group", stickers)
		}
		var file string
		if raw, err := json.Marshal(stickers[0].Params["sticker"]); err != nil || json.Unmarshal(raw, &file) != nil || file != "file-e2e-sticker" {
			t.Fatalf("the answer sent %s, want the stored sticker", stickers[0].Params["sticker"])
		}
		if reply := chatReplyTo(t, stickers[0].Params); reply.MessageId != msg.MessageId {
			t.Fatalf("the sticker replies to %d, want the member's %d", reply.MessageId, msg.MessageId)
		}
		if len(e.provider.calls()) != 0 || len(e.sends()) != 0 {
			t.Fatalf("an answer in kind also asked the provider (%d calls) or sent text %q", len(e.provider.calls()), e.sends())
		}
	})

	t.Run("a morning line follows a member's message once, though a second replica runs its loop", func(t *testing.T) {
		e := newShowsUpE2E(t, nil, settingsPresenceControlMorning)
		showsUpRitualMu.Lock()
		savedCursor, savedQueued := showsUpRitualCursor, showsUpRitualQueued
		showsUpRitualCursor, showsUpRitualQueued = presence.RitualCursorStart, map[string]struct{}{}
		showsUpRitualMu.Unlock()
		t.Cleanup(func() {
			showsUpRitualMu.Lock()
			showsUpRitualCursor, showsUpRitualQueued = savedCursor, savedQueued
			showsUpRitualMu.Unlock()
		})
		e.at(showsUpRitualMorningAt(t, e.chatID, "Europe/Kyiv", 2026, time.December, 2, time.Minute))
		alice := e.member("Alice")
		e.deliver(e.message(alice, "Morning all, the coffee in the lab is ready."))
		e.provider.script(chatAnswerText("<reply>Good morning, Facility 7. Coffee noted.</reply>"))

		if handed := runShowsUpRitualCycle(context.Background(), e.bot); handed != 1 {
			t.Fatalf("the loop handed %d rituals, want 1", handed)
		}
		chatJobs.wait()
		sends := e.sends()
		if len(sends) != 1 || sends[0] != "Good morning, Facility 7. Coffee noted." {
			t.Fatalf("group sends = %q, want the one morning line", sends)
		}
		line := e.lastSend()
		if line["disable_notification"] != true || line["reply_parameters"] != nil {
			t.Fatalf("the line was sent with %+v, want no notification and no reply", line)
		}

		// A minute later, still inside the window, a member speaks again, so the group is heard after the line; a
		// second replica (another bot over the same database and Redis, with its own empty cursor and queued set) runs
		// its loop and finds the day's claim taken.
		e.at(e.clock().Add(time.Minute))
		e.deliver(e.message(e.member("Bob"), "Thanks, on my way to the lab."))
		if !showsUpRitualHeard(context.Background(), e.rc, e.chatID, e.clock()) {
			t.Fatal("the group is not heard after the line, so the replica would stop before the claim")
		}
		replica := newModuleTestBot(newModuleBotClient())
		showsUpRitualMu.Lock()
		showsUpRitualCursor, showsUpRitualQueued = presence.RitualCursorStart, map[string]struct{}{}
		showsUpRitualMu.Unlock()
		if handed := runShowsUpRitualCycle(context.Background(), replica); handed != 0 {
			t.Fatalf("the second replica handed %d rituals, want none (the day is claimed)", handed)
		}
		chatJobs.wait()
		day := e.clock().In(chatClockOf(e.chatID)).Format("20060102")
		if n, err := e.rc.Exists(context.Background(), showsUpRitualClaimKey(e.chatID, chatprompt.RitualMorning, day)).Result(); err != nil || n != 1 {
			t.Fatalf("the day's claim = %d, %v; want it kept", n, err)
		}
		if len(e.sends()) != 1 || len(e.provider.calls()) != 1 {
			t.Fatalf("the second replica sent again: %d lines, %d provider calls", len(e.sends()), len(e.provider.calls()))
		}
		if got := len(replica.BotClient.(*moduleBotClient).callsFor("sendMessage")); got != 0 {
			t.Fatalf("the second replica's bot sent %d messages", got)
		}
	})
}

// showsUpE2EHeader is the translation header the group's language gives.
func showsUpE2EHeader(t *testing.T, e *showsUpE2E) string {
	t.Helper()
	code, name := chatLanguageName(context.Background(), e.chatID)
	text, err := i18n.MustNewTranslator(code).GetString("showsup_translate_header", i18n.TranslationParams{"language": name})
	if err != nil || strings.TrimSpace(text) == "" {
		t.Fatalf("showsup_translate_header: %q, %v", text, err)
	}
	return strings.TrimSpace(text)
}
