//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/callbackcodec"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// memoriesTelegram answers getChatMember per (group, member) so a test can make a member a creator, an
// administrator, a member, a restricted member who is or is not in the group, left, kicked or unreadable; every
// other method goes to the wrapped client.
type memoriesTelegram struct {
	gotgbot.BotClient
	mu     sync.Mutex
	status map[[2]int64]string
	// asked records every getChatMember as (group, member), in order.
	asked [][2]int64
}

const memoriesSentinelDescription = "octopus-sentinel-description"

func (m *memoriesTelegram) set(chatID, userID int64, status string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status[[2]int64{chatID, userID}] = status
}

func (m *memoriesTelegram) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method != "getChatMember" {
		return m.BotClient.RequestWithContext(ctx, token, method, params, opts)
	}
	chatID, _ := strconv.ParseInt(fmt.Sprint(params["chat_id"]), 10, 64)
	userID, _ := strconv.ParseInt(fmt.Sprint(params["user_id"]), 10, 64)
	m.mu.Lock()
	m.asked = append(m.asked, [2]int64{chatID, userID})
	status, ok := m.status[[2]int64{chatID, userID}]
	m.mu.Unlock()
	if !ok {
		status = "member"
	}
	user := fmt.Sprintf(`"user":{"id":%d,"is_bot":false,"first_name":"Member"}`, userID)
	switch status {
	case "error":
		return nil, &gotgbot.TelegramError{Method: method, Code: 400, Description: memoriesSentinelDescription}
	case "restricted+", "restricted-":
		return json.RawMessage(fmt.Sprintf(`{"status":"restricted","is_member":%t,%s}`, status == "restricted+", user)), nil
	}
	return json.RawMessage(fmt.Sprintf(`{"status":%q,%s}`, status, user)), nil
}

// memoriesEnv is the conversation group of newChatEnv with a membership-scripted Telegram.
type memoriesEnv struct {
	*chatEnv
	tg *memoriesTelegram
}

func newMemoriesEnv(t *testing.T) *memoriesEnv {
	t.Helper()
	env := newChatEnv(t)
	tg := &memoriesTelegram{BotClient: env.bot.BotClient, status: map[[2]int64]string{}}
	env.bot.BotClient = tg
	t.Cleanup(func() { _ = membermem.DeleteChat(context.Background(), env.chatID) })
	// The list-draw throttle is proved by its own test; the others redraw the list as often as they need.
	chatSwap(t, &memListCooldown, 0)
	return &memoriesEnv{chatEnv: env, tg: tg}
}

// otherGroup is a second group, cleaned at the end of the test.
func (e *memoriesEnv) otherGroup() int64 {
	id := uniqueModuleChatID()
	e.t.Cleanup(func() { _ = membermem.DeleteChat(context.Background(), id) })
	return id
}

func (e *memoriesEnv) private(from *gotgbot.User, text string) *gotgbot.Message {
	e.nextMsg++
	return &gotgbot.Message{
		MessageId: e.nextMsg, Date: time.Now().Unix(), From: from, Text: text,
		Chat: gotgbot.Chat{Id: from.Id, Type: "private", FirstName: from.FirstName},
	}
}

func (e *memoriesEnv) process(update *gotgbot.Update) {
	e.t.Helper()
	e.nextUpdate++
	update.UpdateId = e.nextUpdate
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatalf("ProcessUpdate: %v", err)
	}
	chatJobs.wait()
}

// command runs /memories from a member in a private or group chat.
func (e *memoriesEnv) command(from *gotgbot.User, private bool) {
	e.t.Helper()
	msg := e.message(from, "/memories")
	if private {
		msg = e.private(from, "/memories")
	}
	msg.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: int64(len("/memories"))}}
	e.process(&gotgbot.Update{Message: msg})
}

// deepLink runs the registered deep link handler for a payload as the member's private /start would.
func (e *memoriesEnv) deepLink(from *gotgbot.User, arg string) {
	e.t.Helper()
	e.nextUpdate++
	ctx := ext.NewContext(e.bot, &gotgbot.Update{UpdateId: e.nextUpdate, Message: e.private(from, "/start "+arg)}, nil)
	_ = HandleDeepLink(e.bot, ctx, from, arg)
}

// press taps a button of a message that sits in chat.
func (e *memoriesEnv) press(from *gotgbot.User, chat gotgbot.Chat, data string) {
	e.t.Helper()
	e.nextMsg++
	msg := gotgbot.Message{MessageId: e.nextMsg, Date: time.Now().Unix(), Chat: chat, Text: "inspector"}
	query := &gotgbot.CallbackQuery{Id: "mem-" + strconv.FormatInt(e.nextMsg, 10), From: *from, Message: msg, Data: data, ChatInstance: "memories"}
	e.process(&gotgbot.Update{CallbackQuery: query})
}

func (e *memoriesEnv) pm(from *gotgbot.User) gotgbot.Chat {
	return gotgbot.Chat{Id: from.Id, Type: "private", FirstName: from.FirstName}
}

// pmSends are the messages sent to one member's private chat.
func (e *memoriesEnv) pmSends(userID int64) []moduleBotCall {
	var out []moduleBotCall
	for _, call := range e.client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(userID, 10) {
			out = append(out, call)
		}
	}
	return out
}

func (e *memoriesEnv) lastEdit() moduleBotCall {
	e.t.Helper()
	calls := e.client.callsFor("editMessageText")
	if len(calls) == 0 {
		e.t.Fatal("no editMessageText")
	}
	return calls[len(calls)-1]
}

// lastAnswer is the text and alert flag of the last answerCallbackQuery.
func (e *memoriesEnv) lastAnswer() (string, bool) {
	e.t.Helper()
	calls := e.client.callsFor("answerCallbackQuery")
	if len(calls) == 0 {
		e.t.Fatal("no answerCallbackQuery")
	}
	last := calls[len(calls)-1].Params
	alert, _ := last["show_alert"].(bool)
	return fmt.Sprint(last["text"]), alert
}

func memoriesButtonsOf(call moduleBotCall) []gotgbot.InlineKeyboardButton {
	var out []gotgbot.InlineKeyboardButton
	for _, row := range staffKeyboardOf(call.Params["reply_markup"]) {
		out = append(out, row...)
	}
	return out
}

// memoriesButtonWith finds the callback data of the button whose decoded fields include all of want.
func memoriesButtonWith(t *testing.T, call moduleBotCall, want map[string]string) string {
	t.Helper()
	for _, button := range memoriesButtonsOf(call) {
		decoded, err := callbackcodec.Decode(button.CallbackData)
		if err != nil {
			continue
		}
		match := true
		for k, v := range want {
			if decoded.Fields[k] != v {
				match = false
			}
		}
		if match {
			return button.CallbackData
		}
	}
	t.Fatalf("no button with %v", want)
	return ""
}

func memoriesSeed(t *testing.T, chatID, userID int64, notes ...string) {
	t.Helper()
	if _, err := membermem.Replace(context.Background(), chatID, userID, notes); err != nil {
		t.Fatalf("seed notes: %v", err)
	}
}

// TestMemoriesGroupNeverLeaksNotesAndLinksPM: in a group /memories sends the inspector to the member's private
// chat and says so, or, when the private chat cannot be reached or the member is not provably in the group,
// answers with a deep-link button; no group message carries a note or a count.
func TestMemoriesGroupNeverLeaksNotesAndLinksPM(t *testing.T) {
	env := newMemoriesEnv(t)
	alice, bob := env.member("Alice"), env.member("Bob")
	memoriesSeed(t, env.chatID, alice.Id, "Has two cats", "Plays chess & go")
	memoriesSeed(t, env.chatID, bob.Id, "Rides a bike")

	env.command(alice, false)
	sends := env.pmSends(alice.Id)
	if len(sends) != 1 || !strings.Contains(fmt.Sprint(sends[0].Params["text"]), "Plays chess &amp; go") {
		t.Fatalf("the private chat got %v", sends)
	}
	groupSends := env.sends()
	if len(groupSends) != 1 || groupSends[0] != chatCanned(t, "memories_group_sent_pm") {
		t.Fatalf("the group saw %q", groupSends)
	}
	for _, call := range env.client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(env.chatID, 10) && call.Params["reply_markup"] != nil {
			t.Error("the PM-sent group notice carries a keyboard")
		}
	}

	// A private chat that cannot be reached: a deep-link button, still no note in the group.
	env.fake.refuse(alice.Id)
	env.command(alice, false)
	groupSends = env.sends()
	if len(groupSends) != 2 || groupSends[1] != chatCanned(t, "memories_group_open_pm") {
		t.Fatalf("the group saw %q", groupSends)
	}
	buttons := memoriesButtonsOf(moduleBotCall{Params: env.lastSend()})
	wantURL := "https://t.me/XenobotTestBot?start=mem_" + strconv.FormatInt(env.chatID, 10)
	if len(buttons) != 1 || buttons[0].Url != wantURL {
		t.Fatalf("the deep-link button = %+v, want %s", buttons, wantURL)
	}

	// A sender whose membership cannot be proved gets the button and no private message.
	env.tg.set(env.chatID, bob.Id, "left")
	env.command(bob, false)
	if len(env.pmSends(bob.Id)) != 0 {
		t.Error("a member who is not provably in the group was sent notes")
	}
	for _, text := range env.sends() {
		for _, secret := range []string{"cats", "chess", "bike", "Plays"} {
			if strings.Contains(text, secret) {
				t.Errorf("a group message carries %q: %s", secret, text)
			}
		}
	}
}

// TestMemoriesPMFailClosedMembership: the private inspector and the deep link show a group's notes only after a
// live check proves the member is still in it, and a payload that is not a group chat ID shows nothing.
func TestMemoriesPMFailClosedMembership(t *testing.T) {
	env := newMemoriesEnv(t)
	secret := "Keeps bees in the garden"
	unavailable := chatCanned(t, "memories_pm_unavailable")
	for _, status := range []string{"creator", "administrator", "member", "restricted+"} {
		user := env.member("Ok-" + status)
		memoriesSeed(t, env.chatID, user.Id, secret)
		env.tg.set(env.chatID, user.Id, status)
		env.deepLink(user, "mem_"+strconv.FormatInt(env.chatID, 10))
		sends := env.pmSends(user.Id)
		if len(sends) != 1 || !strings.Contains(fmt.Sprint(sends[0].Params["text"]), secret) {
			t.Errorf("%s: the notes were not shown: %v", status, sends)
		}
	}
	for _, status := range []string{"restricted-", "left", "kicked", "error"} {
		user := env.member("No-" + status)
		memoriesSeed(t, env.chatID, user.Id, secret)
		env.tg.set(env.chatID, user.Id, status)
		env.deepLink(user, "mem_"+strconv.FormatInt(env.chatID, 10))
		env.command(user, true)
		for _, call := range env.pmSends(user.Id) {
			text := fmt.Sprint(call.Params["text"])
			if strings.Contains(text, secret) {
				t.Errorf("%s: a note was shown: %s", status, text)
			}
		}
		if sends := env.pmSends(user.Id); len(sends) != 2 || fmt.Sprint(sends[0].Params["text"]) != unavailable {
			t.Errorf("%s: the deep link answered %v", status, sends)
		}
	}
	carol := env.member("Carol")
	memoriesSeed(t, env.chatID, carol.Id, secret)
	for _, arg := range []string{"mem_abc", "mem_5", "mem_0", "mem_-0", "mem_+" + strconv.FormatInt(-env.chatID, 10), "mem_-" + strings.Repeat("9", 25), "mem_"} {
		env.deepLink(carol, arg)
	}
	for _, call := range env.pmSends(carol.Id) {
		if text := fmt.Sprint(call.Params["text"]); text != unavailable {
			t.Errorf("a forged payload answered %q", text)
		}
	}
	if got := len(env.pmSends(carol.Id)); got != 7 {
		t.Errorf("forged payloads were answered %d times, want 7", got)
	}

	// The picker lists only the groups the member is still in.
	dave, second := env.member("Dave"), env.otherGroup()
	memoriesSeed(t, env.chatID, dave.Id, secret)
	memoriesSeed(t, second, dave.Id, "Collects stamps")
	env.command(dave, true)
	list := env.pmSends(dave.Id)
	if len(list) != 1 || len(memoriesButtonsOf(list[0])) != 2+1 {
		t.Fatalf("the picker = %v", list)
	}
	env.tg.set(second, dave.Id, "kicked")
	env.command(dave, true)
	if sends := env.pmSends(dave.Id); len(sends) != 2 || !strings.Contains(fmt.Sprint(sends[1].Params["text"]), secret) || strings.Contains(fmt.Sprint(sends[1].Params["text"]), "stamps") {
		t.Fatalf("after leaving one group the inspector showed %v", sends)
	}
}

// TestMemoriesDeleteNoteByHashAndStalePress: the delete buttons carry a hash, four to a row and at most 64
// bytes; a press deletes exactly that note of the presser, a second press is stale, and a press from another
// member, a group message, a left member or forged data changes nothing.
func TestMemoriesDeleteNoteByHashAndStalePress(t *testing.T) {
	env := newMemoriesEnv(t)
	alice, bob := env.member("Alice"), env.member("Bob")
	blocked := "п1зда"
	if !lexguard.Check(blocked).Blocked {
		t.Fatalf("lexguard no longer blocks %q, the test would prove nothing", blocked)
	}
	notes := []string{"Has two cats", "Likes <b>tea</b> & jam", "Plays chess", "Hikes on weekends", "Knits scarves", blocked}
	memoriesSeed(t, env.chatID, alice.Id, notes...)
	chat := strconv.FormatInt(env.chatID, 10)

	env.command(alice, true)
	first := env.pmSends(alice.Id)[0]
	text := fmt.Sprint(first.Params["text"])
	if !strings.Contains(text, "1. Has two cats") || !strings.Contains(text, "&lt;b&gt;tea&lt;/b&gt; &amp; jam") || strings.Contains(text, blocked) {
		t.Fatalf("the notes screen = %q", text)
	}
	var deletes []gotgbot.InlineKeyboardButton
	for i, row := range staffKeyboardOf(first.Params["reply_markup"]) {
		for _, button := range row {
			if decoded, err := callbackcodec.Decode(button.CallbackData); err == nil && decoded.Fields["a"] == "d" {
				deletes = append(deletes, button)
				if i == 0 && len(row) != 4 {
					t.Errorf("the first row of delete buttons has %d buttons, want 4", len(row))
				}
			}
		}
	}
	if len(deletes) != 5 {
		t.Fatalf("%d delete buttons, want 5 (the blocked note has none)", len(deletes))
	}
	for i, button := range deletes {
		if len(button.CallbackData) > 64 {
			t.Errorf("button %d carries %d bytes", i+1, len(button.CallbackData))
		}
		decoded, _ := callbackcodec.Decode(button.CallbackData)
		if decoded.Fields["c"] != chat || decoded.Fields["h"] != membermem.NoteHash(notes[i]) {
			t.Errorf("button %d decodes to %v", i+1, decoded.Fields)
		}
	}

	stored := func(who *gotgbot.User) int { return len(chatMemoryNotes(t, env.chatID, who.Id)) }
	env.press(alice, env.pm(alice), deletes[1].CallbackData)
	if answer, _ := env.lastAnswer(); answer != chatCanned(t, "memories_note_deleted") || stored(alice) != 5 {
		t.Fatalf("delete: answer %q, %d notes stored", answer, stored(alice))
	}
	if edit := fmt.Sprint(env.lastEdit().Params["text"]); strings.Contains(edit, "tea") || !strings.Contains(edit, "Plays chess") {
		t.Errorf("the redrawn screen = %q", edit)
	}
	env.press(alice, env.pm(alice), deletes[1].CallbackData)
	if answer, _ := env.lastAnswer(); answer != chatCanned(t, "memories_note_stale") || stored(alice) != 5 {
		t.Fatalf("a second tap: answer %q, %d notes stored", answer, stored(alice))
	}

	unavailable := chatCanned(t, "memories_unavailable")
	forged := func(name string, from *gotgbot.User, where gotgbot.Chat, data string) {
		t.Helper()
		env.press(from, where, data)
		if answer, alert := env.lastAnswer(); answer != unavailable || !alert || stored(alice) != 5 {
			t.Errorf("%s: answer %q alert %v, %d notes stored", name, answer, alert, stored(alice))
		}
	}
	forged("another member's private chat", bob, env.pm(alice), deletes[0].CallbackData)
	forged("a group message", alice, gotgbot.Chat{Id: env.chatID, Type: "supergroup"}, deletes[0].CallbackData)
	forged("a positive chat ID", alice, env.pm(alice), encodeCallbackData("mem", map[string]string{"a": "d", "c": "5", "h": "abcdef12"}))
	forged("an extra field", alice, env.pm(alice), encodeCallbackData("mem", map[string]string{"a": "d", "c": chat, "h": "abcdef12", "x": "1"}))
	forged("a bad hash", alice, env.pm(alice), encodeCallbackData("mem", map[string]string{"a": "d", "c": chat, "h": "ABCDEF12"}))
	forged("garbage", alice, env.pm(alice), "mem|v1|zzz")
	env.tg.set(env.chatID, alice.Id, "left")
	forged("a member who left", alice, env.pm(alice), deletes[0].CallbackData)
	env.tg.set(env.chatID, alice.Id, "member")

	// Bob presses Alice's hash from his own private chat: scoped to Bob, it deletes nothing of Alice's.
	env.press(bob, env.pm(bob), deletes[0].CallbackData)
	if answer, _ := env.lastAnswer(); answer != chatCanned(t, "memories_note_stale") || stored(alice) != 5 {
		t.Errorf("a foreign hash: answer %q, %d notes stored", answer, stored(alice))
	}

	// Deleting a member's last note leaves nothing to show.
	carol := env.member("Carol")
	memoriesSeed(t, env.chatID, carol.Id, "Only note")
	env.command(carol, true)
	env.press(carol, env.pm(carol), memoriesButtonWith(t, env.pmSends(carol.Id)[0], map[string]string{"a": "d"}))
	if stored(carol) != 0 || fmt.Sprint(env.lastEdit().Params["text"]) != chatCanned(t, "memories_pm_empty") {
		t.Errorf("after the last note: %d stored, screen %q", stored(carol), env.lastEdit().Params["text"])
	}
}

// TestMemoriesClearAllConfirmationAndForgetMarker: Clear all asks first, No goes back, Yes deletes the member's
// notes, follow-ups and reminders of that group only and writes the forget marker.
func TestMemoriesClearAllConfirmationAndForgetMarker(t *testing.T) {
	env := newMemoriesEnv(t)
	alice, bob := env.member("Alice"), env.member("Bob")
	other := env.otherGroup()
	memoriesSeed(t, env.chatID, alice.Id, "Has two cats", "Plays chess")
	memoriesSeed(t, env.chatID, bob.Id, "Rides a bike")
	memoriesSeed(t, other, alice.Id, "Collects stamps")
	forgetSeedFollowup(t, env.chatID, alice.Id, 31, "2026-12-09", false)
	forgetSeedReminder(t, env.chatID, alice.Id, 32, false)
	chat := strconv.FormatInt(env.chatID, 10)

	env.tg.set(other, alice.Id, "left")
	env.command(alice, true)
	screen := env.pmSends(alice.Id)[0]
	ask := memoriesButtonWith(t, screen, map[string]string{"a": "q", "c": chat})
	env.press(alice, env.pm(alice), ask)
	if edit := fmt.Sprint(env.lastEdit().Params["text"]); !strings.Contains(edit, chat) || len(chatMemoryNotes(t, env.chatID, alice.Id)) != 2 {
		t.Fatalf("the confirmation = %q", edit)
	}
	yes := memoriesButtonWith(t, env.lastEdit(), map[string]string{"a": "y", "c": chat})
	env.press(alice, env.pm(alice), memoriesButtonWith(t, env.lastEdit(), map[string]string{"a": "o", "c": chat}))
	if edit := fmt.Sprint(env.lastEdit().Params["text"]); !strings.Contains(edit, "Has two cats") {
		t.Fatalf("No did not go back to the notes: %q", edit)
	}

	env.press(bob, env.pm(alice), yes)
	if answer, alert := env.lastAnswer(); answer != chatCanned(t, "memories_unavailable") || !alert || len(chatMemoryNotes(t, env.chatID, alice.Id)) != 2 {
		t.Fatalf("another member's Yes: %q %v", answer, alert)
	}
	env.press(alice, env.pm(alice), yes)
	if len(chatMemoryNotes(t, env.chatID, alice.Id)) != 0 || forgetFollowupCount(t, env.chatID, alice.Id) != 0 || forgetReminderCount(t, env.chatID, alice.Id) != 0 {
		t.Error("Clear all left notes, follow-ups or reminders of the group")
	}
	if len(chatMemoryNotes(t, env.chatID, bob.Id)) != 1 || len(chatMemoryNotes(t, other, alice.Id)) != 1 {
		t.Error("Clear all touched another member or another group")
	}
	if !env.mr.Exists(chatForgetKey(env.chatID, alice.Id)) || env.mr.Exists(chatForgetKey(other, alice.Id)) {
		t.Error("the forget marker is missing for the group, or present for another one")
	}
	if edit := fmt.Sprint(env.lastEdit().Params["text"]); !strings.Contains(edit, chatCanned(t, "memories_cleared")) {
		t.Errorf("the final screen = %q", edit)
	}
}

// TestMemoriesLogsCarryIDsOnly: no log line of the inspector holds a note, a group title, a member's name or a
// Telegram or database error message.
func TestMemoriesLogsCarryIDsOnly(t *testing.T) {
	hook := mreqLogCapture(t)
	const (
		secretNote  = "walrus-sentinel-note"
		secretTitle = "Zebra-Sentinel-Title"
		secretName  = "Quasimodo"
		secretError = "heron-sentinel-failure"
	)
	env := newMemoriesEnv(t)
	if err := db.DB.Create(&models.Chat{ChatId: env.chatID, ChatName: secretTitle}).Error; err != nil {
		t.Fatalf("create the chat row: %v", err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", env.chatID).Delete(&models.Chat{}) })
	alice := env.member(secretName)
	memoriesSeed(t, env.chatID, alice.Id, secretNote)
	chat := strconv.FormatInt(env.chatID, 10)

	env.tg.set(env.chatID, alice.Id, "error")
	env.command(alice, true)
	env.command(alice, false)
	env.tg.set(env.chatID, alice.Id, "member")
	env.fake.refuse(alice.Id)
	env.command(alice, false)
	env.fake.refused = nil
	env.command(alice, true)
	open := memoriesButtonWith(t, env.pmSends(alice.Id)[len(env.pmSends(alice.Id))-1], map[string]string{"a": "d"})

	failure := &gotgbot.TelegramError{Code: 500, Description: secretError}
	env.client.errors["editMessageText"] = failure
	env.client.errors["answerCallbackQuery"] = failure
	env.press(alice, env.pm(alice), encodeCallbackData("mem", map[string]string{"a": "o", "c": chat}))
	delete(env.client.errors, "editMessageText")
	delete(env.client.errors, "answerCallbackQuery")
	chatSwap(t, &memoriesDeleteByHash, func(context.Context, int64, int64, string) (bool, []string, error) {
		return false, nil, errors.New(secretError + " " + secretNote)
	})
	env.press(alice, env.pm(alice), open)
	chatSwap(t, &memoriesListByUser, func(context.Context, int64) ([]membermem.UserChatMemory, error) {
		return nil, errors.New(secretError + " " + secretNote)
	})
	env.command(alice, true)

	var memoryLines int
	for _, line := range mreqLogLines(hook) {
		if strings.Contains(line, "/memories") {
			memoryLines++
		}
		for _, value := range []string{secretNote, secretTitle, secretName, secretError, memoriesSentinelDescription} {
			if strings.Contains(line, value) {
				t.Fatalf("a log line carries %q: %s", value, line)
			}
		}
	}
	if memoryLines < 4 {
		t.Fatalf("only %d /memories lines were logged, so the sweep proves little", memoryLines)
	}
}

// TestMemoriesDeepLinkChecksOnlyTheNamedGroup (Phase 46 review WR-01): the deep link proves membership of the one
// group it names and nothing else; it never re-verifies the member's other groups first, so a busy pacer cannot
// make a member who is in the named group read "unavailable".
func TestMemoriesDeepLinkChecksOnlyTheNamedGroup(t *testing.T) {
	env := newMemoriesEnv(t)
	alice := env.member("Alice")
	second, third := env.otherGroup(), env.otherGroup()
	memoriesSeed(t, env.chatID, alice.Id, "Keeps bees in the garden")
	memoriesSeed(t, second, alice.Id, "Collects stamps")
	memoriesSeed(t, third, alice.Id, "Plays chess")

	env.deepLink(alice, "mem_"+strconv.FormatInt(env.chatID, 10))
	env.tg.mu.Lock()
	asked := append([][2]int64(nil), env.tg.asked...)
	env.tg.mu.Unlock()
	if len(asked) != 1 || asked[0] != [2]int64{env.chatID, alice.Id} {
		t.Fatalf("getChatMember calls = %v, want exactly the named group's", asked)
	}
	sends := env.pmSends(alice.Id)
	if len(sends) != 1 || !strings.Contains(fmt.Sprint(sends[0].Params["text"]), "Keeps bees in the garden") {
		t.Fatalf("the named group's notes were not shown: %v", sends)
	}

	// A payload that names no group, or names one that does not parse, makes no live check at all.
	env.tg.mu.Lock()
	env.tg.asked = nil
	env.tg.mu.Unlock()
	env.deepLink(alice, "mem_")
	env.deepLink(alice, "mem_abc")
	env.tg.mu.Lock()
	defer env.tg.mu.Unlock()
	if len(env.tg.asked) != 0 {
		t.Errorf("a payload naming no group made getChatMember calls: %v", env.tg.asked)
	}
}

// TestMemoriesGroupEmptyStateNamesOnlyThatGroup (Phase 46 review WR-06): when the one group looked at holds no
// notes the screen says so about that group, never "in any of your groups", whichever way it was reached (the
// command in the group, the deep link, the open button); the aggregate empty text stays for the all-groups list.
func TestMemoriesGroupEmptyStateNamesOnlyThatGroup(t *testing.T) {
	env := newMemoriesEnv(t)
	alice, second := env.member("Alice"), env.otherGroup()
	memoriesSeed(t, second, alice.Id, "Collects stamps")
	aggregate := chatCanned(t, "memories_pm_empty")
	groupID := strconv.FormatInt(env.chatID, 10)

	check := func(label, text string) {
		t.Helper()
		if text == aggregate || !strings.Contains(text, groupID) {
			t.Errorf("%s: the empty state of one group read %q", label, text)
		}
	}

	env.command(alice, false)
	sends := env.pmSends(alice.Id)
	if len(sends) != 1 {
		t.Fatalf("the group command sent %v", sends)
	}
	check("group command", fmt.Sprint(sends[0].Params["text"]))
	if len(memoriesButtonsOf(sends[0])) != 3 {
		t.Error("the group's empty screen has no daily memory button, Back and Close")
	}
	memoriesButtonWith(t, sends[0], map[string]string{"a": memActList, "p": "1"})

	env.deepLink(alice, "mem_"+groupID)
	sends = env.pmSends(alice.Id)
	if len(sends) != 2 {
		t.Fatalf("the deep link sent %v", sends)
	}
	check("deep link", fmt.Sprint(sends[1].Params["text"]))

	env.press(alice, env.pm(alice), encodeCallbackData(memCallbackNamespace, map[string]string{"a": memActOpen, "c": groupID}))
	check("open button", fmt.Sprint(env.lastEdit().Params["text"]))

	// The list across every group, with nothing anywhere, keeps the aggregate text.
	nobody := env.member("Nobody")
	env.command(nobody, true)
	if sends := env.pmSends(nobody.Id); len(sends) != 1 || fmt.Sprint(sends[0].Params["text"]) != aggregate {
		t.Errorf("a member with no notes anywhere read %v, want the aggregate text", sends)
	}
}

// TestMemoriesClearAllReportsFailedDeletes (Phase 46 review WR-05): Clear all says "deleted" only when the
// marker write and all three deletes succeeded. A failed follow-up or reminder delete is the failure alert with
// no "Done" screen (as /forgetme answers), every delete is still tried, and the forget marker is in place so a
// worker drops what the delete missed.
func TestMemoriesClearAllReportsFailedDeletes(t *testing.T) {
	cases := []struct {
		name string
		fail func(t *testing.T)
	}{
		{"follow-ups", func(t *testing.T) {
			chatSwap(t, &chatFollowupsDeleteMember, func(context.Context, int64, int64) (int64, error) {
				return 0, errors.New("follow-up delete failed")
			})
		}},
		{"reminders", func(t *testing.T) {
			chatSwap(t, &chatRemindersDeleteMember, func(context.Context, int64, int64) (int64, error) {
				return 0, errors.New("reminder delete failed")
			})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newMemoriesEnv(t)
			alice := env.member("Alice")
			memoriesSeed(t, env.chatID, alice.Id, "Has two cats")
			forgetSeedFollowup(t, env.chatID, alice.Id, 31, "2026-12-09", false)
			forgetSeedReminder(t, env.chatID, alice.Id, 32, false)
			c.fail(t)
			chat := strconv.FormatInt(env.chatID, 10)

			env.press(alice, env.pm(alice), encodeCallbackData(memCallbackNamespace, map[string]string{"a": memActYes, "c": chat}))
			if answer, alert := env.lastAnswer(); answer != chatCanned(t, "memories_delete_failed") || !alert {
				t.Fatalf("the answer = %q alert=%v, want the failure alert", answer, alert)
			}
			for _, call := range env.client.callsFor("editMessageText") {
				if strings.Contains(fmt.Sprint(call.Params["text"]), chatCanned(t, "memories_cleared")) {
					t.Error("a failed Clear all drew the Done screen")
				}
			}
			if len(chatMemoryNotes(t, env.chatID, alice.Id)) != 0 {
				t.Error("the delete that could run was not tried")
			}
			if !env.mr.Exists(chatForgetKey(env.chatID, alice.Id)) {
				t.Error("the forget marker was not written before the deletes")
			}
		})
	}
}

// TestMemoriesListDrawIsThrottledPerMember (Phase 46 review WR-02): a list draw re-proves the membership of every
// group the member keeps notes in on the shared pacer, so a second /memories or a Prev, Next or Back press inside
// the cooldown makes no getChatMember call and draws nothing new, while the live check of an action naming one
// group and another member's draw are not held up by it.
func TestMemoriesListDrawIsThrottledPerMember(t *testing.T) {
	env := newMemoriesEnv(t)
	chatSwap(t, &memListCooldown, time.Minute)
	alice, bob := env.member("Alice"), env.member("Bob")
	second, third := env.otherGroup(), env.otherGroup()
	for _, chatID := range []int64{env.chatID, second, third} {
		memoriesSeed(t, chatID, alice.Id, "Keeps bees")
	}
	memoriesSeed(t, env.chatID, bob.Id, "Plays chess")
	askedBy := func(userID int64) int {
		env.tg.mu.Lock()
		defer env.tg.mu.Unlock()
		n := 0
		for _, ask := range env.tg.asked {
			if ask[1] == userID {
				n++
			}
		}
		return n
	}

	env.command(alice, true)
	if got := askedBy(alice.Id); got != 3 || len(env.pmSends(alice.Id)) != 1 {
		t.Fatalf("the first draw made %d membership checks and %d sends, want 3 and 1", got, len(env.pmSends(alice.Id)))
	}
	list := env.pmSends(alice.Id)[0]

	// A repeated /memories inside the cooldown draws no list and checks no membership, but the member is told
	// why, once per window and never twice (review WR-02).
	env.command(alice, true)
	wait := chatCanned(t, "memories_wait")
	if sends := env.pmSends(alice.Id); len(sends) != 2 || fmt.Sprint(sends[1].Params["text"]) != wait {
		t.Fatalf("a repeat inside the cooldown was not answered with the wait text once: %d sends", len(env.pmSends(alice.Id)))
	}
	env.command(alice, true)
	if len(env.pmSends(alice.Id)) != 2 {
		t.Error("a second repeat inside the same window was answered again")
	}
	edits := len(env.client.callsFor("editMessageText"))
	answers := len(env.client.callsFor("answerCallbackQuery"))
	env.press(alice, env.pm(alice), memoriesButtonWith(t, moduleBotCall{Params: map[string]any{"reply_markup": list.Params["reply_markup"]}}, map[string]string{"a": memActClose}))
	env.press(alice, env.pm(alice), encodeCallbackData(memCallbackNamespace, map[string]string{"a": memActList, "p": "1"}))
	if got := askedBy(alice.Id); got != 3 {
		t.Errorf("a draw inside the cooldown made %d more membership checks", got-3)
	}
	if len(env.pmSends(alice.Id)) != 2 || len(env.client.callsFor("editMessageText")) != edits {
		t.Error("a draw inside the cooldown sent or edited a message")
	}
	// Each of the two presses was answered exactly once, and the refused one with the wait toast, not an alert.
	if got := len(env.client.callsFor("answerCallbackQuery")) - answers; got != 2 {
		t.Errorf("two presses were answered %d times", got)
	}
	if answer, alert := env.lastAnswer(); alert || answer != wait {
		t.Errorf("a throttled press was answered %q (alert %v), want the wait toast", answer, alert)
	}

	// An action naming one group is one live check and is not throttled.
	env.press(alice, env.pm(alice), encodeCallbackData(memCallbackNamespace, map[string]string{"a": memActOpen, "c": strconv.FormatInt(env.chatID, 10)}))
	env.tg.mu.Lock()
	for _, ask := range env.tg.asked[3:] {
		if ask[0] != env.chatID {
			t.Errorf("opening one group checked another group: %v", ask)
		}
	}
	env.tg.mu.Unlock()
	if len(env.client.callsFor("editMessageText")) != edits+1 {
		t.Errorf("opening one group drew %d screens", len(env.client.callsFor("editMessageText"))-edits)
	}

	// Another member is not held up, and Alice draws again once the cooldown ended.
	env.command(bob, true)
	if len(env.pmSends(bob.Id)) != 1 {
		t.Error("another member's draw was throttled")
	}
	env.mr.FastForward(time.Minute + time.Second)
	env.command(alice, true)
	if len(env.pmSends(alice.Id)) != 3 {
		t.Error("the draw after the cooldown was refused")
	}
}

// Deleting the last note, or Clear all, inside the cooldown checks no group but the named one.
func TestMemoriesRedrawAfterDeleteIsThrottled(t *testing.T) {
	env := newMemoriesEnv(t)
	chatSwap(t, &memListCooldown, time.Minute)
	alice := env.member("Alice")
	second := env.otherGroup()
	memoriesSeed(t, env.chatID, alice.Id, "Keeps bees")
	memoriesSeed(t, second, alice.Id, "Plays chess")
	env.command(alice, true)
	asked := func() int {
		env.tg.mu.Lock()
		defer env.tg.mu.Unlock()
		return len(env.tg.asked)
	}
	before := asked()
	chat := strconv.FormatInt(env.chatID, 10)
	for range 3 {
		env.press(alice, env.pm(alice), encodeCallbackData(memCallbackNamespace, map[string]string{"a": memActDelete, "c": chat, "h": "00000000"}))
		env.press(alice, env.pm(alice), encodeCallbackData(memCallbackNamespace, map[string]string{"a": memActYes, "c": chat}))
	}
	if got := asked() - before; got != 6 {
		t.Errorf("6 presses made %d membership checks, want 6", got)
	}
	if text := fmt.Sprint(env.lastEdit().Params["text"]); text != chatCanned(t, "memories_cleared") {
		t.Errorf("screen after Clear all = %q, want the cleared text", text)
	}
}
