package modules

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/disabling"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// birthdayCleanup deletes the birthday rows of every chat a test used, now and when the test ends.
func birthdayCleanup(t *testing.T, chatIDs ...int64) {
	t.Helper()
	clean := func() { db.DB.Where("chat_id IN ?", chatIDs).Delete(&models.ChatMemberBirthday{}) }
	clean()
	t.Cleanup(clean)
}

// birthdayEnv is a group with Birthdays on, the Presence module loaded on the chat environment's dispatcher and a
// helper to say a command or press the button.
type birthdayEnv struct {
	*chatEnv
	t *testing.T
}

func newBirthdayEnv(t *testing.T, switchOn bool) *birthdayEnv {
	t.Helper()
	env := newChatEnv(t)
	LoadPresence(env.dispatcher)
	presenceCleanup(t, env.chatID)
	chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })
	birthdayCleanup(t, env.chatID)
	if switchOn {
		if err := presence.SetBirthdaysEnabled(context.Background(), env.chatID, true, 1); err != nil {
			t.Fatalf("SetBirthdaysEnabled: %v", err)
		}
	}
	return &birthdayEnv{chatEnv: env, t: t}
}

// say delivers a command of from and returns the texts the bot sent to the group meanwhile.
func (e *birthdayEnv) say(from *gotgbot.User, text string) []string {
	e.t.Helper()
	before := len(e.sendsTo(e.chatID))
	e.deliver(e.commandMessage(from, text, nil))
	return e.sendsTo(e.chatID)[before:]
}

// lastMarkup is the keyboard of the last message sent to the group.
func (e *birthdayEnv) lastMarkup() [][]gotgbot.InlineKeyboardButton {
	calls := e.client.callsFor("sendMessage")
	if len(calls) == 0 {
		return nil
	}
	return staffKeyboardOf(calls[len(calls)-1].Params["reply_markup"])
}

// canned is a locale line of the group's language with a date already rendered.
func (e *birthdayEnv) canned(key, date string) string {
	if date == "" {
		return chatCannedTextWith(e.chatID, key, nil)
	}
	return chatCannedTextWith(e.chatID, key, i18n.TranslationParams{"date": date})
}

// press presses a button with data on message msgID of chatID as from and returns the answers and edits it caused.
func (e *birthdayEnv) press(from gotgbot.User, chatID, msgID int64, data string) (answers, edits []moduleBotCall) {
	e.t.Helper()
	answersBefore := len(e.client.callsFor("answerCallbackQuery"))
	editsBefore := len(e.client.callsFor("editMessageText"))
	e.nextUpdate++
	update := &gotgbot.Update{
		UpdateId: e.nextUpdate,
		CallbackQuery: &gotgbot.CallbackQuery{
			Id:           fmt.Sprintf("birthday-%d", e.nextUpdate),
			From:         from,
			Message:      gotgbot.Message{MessageId: msgID, Date: 1, Chat: gotgbot.Chat{Id: chatID, Type: "supergroup"}},
			Data:         data,
			ChatInstance: "birthday-test",
		},
	}
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatalf("ProcessUpdate: %v", err)
	}
	return e.client.callsFor("answerCallbackQuery")[answersBefore:], e.client.callsFor("editMessageText")[editsBefore:]
}

// stored reads one member's row.
func birthdayStored(t *testing.T, chatID, userID int64) (birthdays.Birthday, bool) {
	t.Helper()
	row, found, err := birthdays.Get(context.Background(), chatID, userID)
	if err != nil {
		t.Fatalf("birthdays.Get: %v", err)
	}
	return row, found
}

// TestBirthdayCommand drives /birthday through the real dispatcher: set with the switch on and off, the feb 29
// note, ambiguous and impossible dates, view, every remove word, the Staff Group, a private chat, senders that
// are not members and a disabled command.
func TestBirthdayCommand(t *testing.T) {
	env := newBirthdayEnv(t, false)
	asker := env.member("Alice")

	t.Run("switch off refuses a set and stores nothing", func(t *testing.T) {
		got := env.say(asker, "/birthday 14.03")
		if len(got) != 1 || got[0] != env.canned("birthday_off", "") {
			t.Fatalf("answer = %q, want birthday_off", got)
		}
		if _, found := birthdayStored(t, env.chatID, asker.Id); found {
			t.Fatalf("a row was stored with the switch off")
		}
	})

	if err := presence.SetBirthdaysEnabled(context.Background(), env.chatID, true, 1); err != nil {
		t.Fatalf("SetBirthdaysEnabled: %v", err)
	}

	t.Run("a set stores month and day and offers the member's button", func(t *testing.T) {
		got := env.say(asker, "/birthday 14.03.1990")
		want := env.canned("birthday_set_done", "14 березня")
		if len(got) != 1 || got[0] != want {
			t.Fatalf("answer = %q, want %q", got, want)
		}
		if strings.Contains(got[0], "1990") {
			t.Fatalf("the reply echoes the year: %s", got[0])
		}
		row, found := birthdayStored(t, env.chatID, asker.Id)
		if !found || row.Month != 3 || row.Day != 14 {
			t.Fatalf("stored = %+v found=%v, want 3/14", row, found)
		}
		markup := env.lastMarkup()
		if len(markup) != 1 || len(markup[0]) != 1 {
			t.Fatalf("keyboard = %+v, want one row with one button", markup)
		}
		owner, ok := birthdayDecode(markup[0][0].CallbackData)
		if !ok || owner != asker.Id {
			t.Fatalf("button data %q decodes to %d ok=%v, want the member %d", markup[0][0].CallbackData, owner, ok, asker.Id)
		}
		decoded, ok := decodeCallbackData(markup[0][0].CallbackData, birthdayCallbackNamespace)
		if !ok || len(decoded.Fields) != 2 || decoded.Fields["a"] != "r" {
			t.Fatalf("button fields = %+v, want exactly a=r and u", decoded)
		}
	})

	t.Run("29 February is accepted with its note", func(t *testing.T) {
		member := env.member("Carol")
		got := env.say(member, "/birthday 29.02")
		if len(got) != 1 || !strings.Contains(got[0], env.canned("birthday_set_feb29", "")) {
			t.Fatalf("answer = %q, want the 28 February note", got)
		}
		row, found := birthdayStored(t, env.chatID, member.Id)
		if !found || row.Month != 2 || row.Day != 29 {
			t.Fatalf("stored = %+v found=%v, want 2/29", row, found)
		}
	})

	t.Run("an ambiguous date is refused with the usage and stores nothing", func(t *testing.T) {
		member := env.member("Dave")
		got := env.say(member, "/birthday 03/04")
		want := env.canned("birthday_ambiguous", "") + "\n\n" + env.canned("birthday_usage", "")
		if len(got) != 1 || got[0] != want {
			t.Fatalf("answer = %q, want %q", got, want)
		}
		if _, found := birthdayStored(t, env.chatID, member.Id); found {
			t.Fatalf("an ambiguous date was stored")
		}
	})

	t.Run("an impossible date is refused", func(t *testing.T) {
		member := env.member("Erin")
		got := env.say(member, "/birthday 31.04")
		want := env.canned("birthday_invalid", "") + "\n\n" + env.canned("birthday_usage", "")
		if len(got) != 1 || got[0] != want {
			t.Fatalf("answer = %q, want %q", got, want)
		}
		if _, found := birthdayStored(t, env.chatID, member.Id); found {
			t.Fatalf("an impossible date was stored")
		}
	})

	t.Run("view shows the saved date with the button, or that none is saved", func(t *testing.T) {
		got := env.say(asker, "/birthday")
		if len(got) != 1 || got[0] != env.canned("birthday_view", "14 березня") {
			t.Fatalf("view = %q, want the saved date", got)
		}
		if markup := env.lastMarkup(); len(markup) != 1 || len(markup[0]) != 1 {
			t.Fatalf("view keyboard = %+v, want the remove button", markup)
		}
		stranger := env.member("Frank")
		got = env.say(stranger, "/birthday")
		want := env.canned("birthday_view_none", "") + "\n\n" + env.canned("birthday_usage", "")
		if len(got) != 1 || got[0] != want {
			t.Fatalf("view of none = %q, want %q", got, want)
		}
	})

	t.Run("every remove word deletes, and a second one says there is none", func(t *testing.T) {
		for _, word := range []string{"remove", "OFF", "Clear"} {
			member := env.member("Gina")
			if err := birthdays.Set(context.Background(), env.chatID, member.Id, 6, 1); err != nil {
				t.Fatal(err)
			}
			got := env.say(member, "/birthday "+word)
			if len(got) != 1 || got[0] != env.canned("birthday_removed", "") {
				t.Fatalf("%s: answer = %q, want birthday_removed", word, got)
			}
			if _, found := birthdayStored(t, env.chatID, member.Id); found {
				t.Fatalf("%s: the row is still stored", word)
			}
			got = env.say(member, "/birthday "+word)
			if len(got) != 1 || got[0] != env.canned("birthday_none", "") {
				t.Fatalf("%s again: answer = %q, want birthday_none", word, got)
			}
		}
	})

	t.Run("view and remove work with the switch off", func(t *testing.T) {
		member := env.member("Hugo")
		if err := birthdays.Set(context.Background(), env.chatID, member.Id, 12, 31); err != nil {
			t.Fatal(err)
		}
		if err := presence.SetBirthdaysEnabled(context.Background(), env.chatID, false, 1); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = presence.SetBirthdaysEnabled(context.Background(), env.chatID, true, 1) })
		got := env.say(member, "/birthday")
		if len(got) != 1 || got[0] != env.canned("birthday_view", "31 грудня") {
			t.Fatalf("view with the switch off = %q", got)
		}
		got = env.say(member, "/birthday remove")
		if len(got) != 1 || got[0] != env.canned("birthday_removed", "") {
			t.Fatalf("remove with the switch off = %q", got)
		}
	})

	t.Run("an unreadable switch is birthday_failed and stores nothing", func(t *testing.T) {
		chatSwap(t, &birthdaySwitch, func(context.Context, int64) (presence.Settings, error) {
			return presence.Settings{}, errors.New("sentinel database fault")
		})
		member := env.member("Ivan")
		got := env.say(member, "/birthday 1 May")
		if len(got) != 1 || got[0] != env.canned("birthday_failed", "") || strings.Contains(got[0], "sentinel") {
			t.Fatalf("answer = %q, want birthday_failed", got)
		}
		if _, found := birthdayStored(t, env.chatID, member.Id); found {
			t.Fatalf("a row was stored although the switch could not be read")
		}
	})

	t.Run("a failed write is birthday_failed", func(t *testing.T) {
		chatSwap(t, &birthdaySet, func(context.Context, int64, int64, int, int) error { return errors.New("sentinel write fault") })
		member := env.member("Judy")
		got := env.say(member, "/birthday 14.03")
		if len(got) != 1 || got[0] != env.canned("birthday_failed", "") || strings.Contains(got[0], "sentinel") {
			t.Fatalf("answer = %q, want birthday_failed", got)
		}
	})

	t.Run("a Staff Group refuses a set and stores nothing", func(t *testing.T) {
		chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: env.chatID} })
		member := env.member("Karl")
		got := env.say(member, "/birthday 14.03")
		if len(got) != 1 || got[0] != env.canned("birthday_unavailable", "") {
			t.Fatalf("answer = %q, want birthday_unavailable", got)
		}
		if _, found := birthdayStored(t, env.chatID, member.Id); found {
			t.Fatalf("a Staff Group stored a birthday")
		}
	})

	t.Run("a private chat is told to use a group", func(t *testing.T) {
		msg := env.commandMessage(asker, "/birthday 14.03", nil)
		msg.Chat = gotgbot.Chat{Id: asker.Id, Type: "private"}
		env.deliver(msg)
		sent := env.sendsTo(asker.Id)
		if len(sent) != 1 || sent[0] != env.canned("birthday_private", "") {
			t.Fatalf("private answer = %q, want birthday_private", sent)
		}
	})

	t.Run("an anonymous admin and a bot get no reply", func(t *testing.T) {
		anonymous := env.commandMessage(&gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group"}, "/birthday 14.03", nil)
		anonymous.SenderChat = &gotgbot.Chat{Id: env.chatID, Type: "supergroup", Title: "Facility 7"}
		before := len(env.sendsTo(env.chatID))
		env.deliver(anonymous)
		bot := env.member("Robot")
		bot.IsBot = true
		env.deliver(env.commandMessage(bot, "/birthday 14.03", nil))
		if got := env.sendsTo(env.chatID)[before:]; len(got) != 0 {
			t.Fatalf("answers = %q, want none", got)
		}
		if _, found := birthdayStored(t, env.chatID, bot.Id); found {
			t.Fatalf("a bot stored a birthday")
		}
	})

	t.Run("a disabled /birthday ends at the check", func(t *testing.T) {
		if err := disabling.DisableCMD(env.chatID, "birthday"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = disabling.EnableCMD(env.chatID, "birthday") })
		member := env.member("Lena")
		if got := env.say(member, "/birthday 14.03"); len(got) != 0 {
			t.Fatalf("a disabled /birthday answered: %q", got)
		}
		if _, found := birthdayStored(t, env.chatID, member.Id); found {
			t.Fatalf("a disabled /birthday stored a row")
		}
	})
}

// TestBirthdayCallback presses the remove button through the real dispatcher: the member's own press deletes the
// row and edits the message, another member's press is the alert and changes nothing, forged data is the invalid
// request before any read, every press is answered once, and another member's or another group's row is never
// touched.
func TestBirthdayCallback(t *testing.T) {
	env := newBirthdayEnv(t, true)
	otherChat := uniqueModuleChatID()
	birthdayCleanup(t, otherChat)
	owner := env.member("Alice")
	other := env.member("Bob")
	ctx := context.Background()

	seed := func() {
		for _, row := range []struct{ chat, user int64 }{{env.chatID, owner.Id}, {env.chatID, other.Id}, {otherChat, owner.Id}} {
			if err := birthdays.Set(ctx, row.chat, row.user, 3, 14); err != nil {
				t.Fatal(err)
			}
		}
	}
	data := func(fields map[string]string) string { return encodeCallbackData(birthdayCallbackNamespace, fields) }
	valid := data(map[string]string{"a": "r", "u": fmt.Sprint(owner.Id)})
	msgID := int64(900)

	t.Run("the member's own press deletes only their row of this group", func(t *testing.T) {
		seed()
		answers, edits := env.press(*owner, env.chatID, msgID, valid)
		if len(answers) != 1 {
			t.Fatalf("answers = %d, want exactly one", len(answers))
		}
		if _, found := birthdayStored(t, env.chatID, owner.Id); found {
			t.Fatalf("the member's row is still stored")
		}
		if _, found := birthdayStored(t, env.chatID, other.Id); !found {
			t.Fatalf("another member's row was deleted")
		}
		if _, found := birthdayStored(t, otherChat, owner.Id); !found {
			t.Fatalf("the member's row in another group was deleted")
		}
		if len(edits) != 1 || fmt.Sprint(edits[0].Params["text"]) != env.canned("birthday_removed", "") {
			t.Fatalf("edits = %+v, want one edit to birthday_removed", edits)
		}
		if rows := staffKeyboardOf(edits[0].Params["reply_markup"]); len(rows) != 0 {
			t.Fatalf("the edit keeps a keyboard: %v", rows)
		}
	})

	t.Run("a second press says there is none", func(t *testing.T) {
		answers, edits := env.press(*owner, env.chatID, msgID, valid)
		if len(answers) != 1 || len(edits) != 1 || fmt.Sprint(edits[0].Params["text"]) != env.canned("birthday_none", "") {
			t.Fatalf("answers = %d edits = %+v, want one answer and birthday_none", len(answers), edits)
		}
	})

	t.Run("another member's press is the alert and changes nothing", func(t *testing.T) {
		seed()
		answers, edits := env.press(*other, env.chatID, msgID, valid)
		if len(answers) != 1 || fmt.Sprint(answers[0].Params["text"]) != env.canned("birthday_not_yours", "") || answers[0].Params["show_alert"] != true {
			t.Fatalf("answers = %+v, want one birthday_not_yours alert", answers)
		}
		if len(edits) != 0 {
			t.Fatalf("a wrong presser edited the message: %+v", edits)
		}
		for _, user := range []int64{owner.Id, other.Id} {
			if _, found := birthdayStored(t, env.chatID, user); !found {
				t.Fatalf("user %d lost a row to a wrong presser", user)
			}
		}
	})

	t.Run("forged data is the invalid request with no read", func(t *testing.T) {
		reads := 0
		realGet, realDelete := birthdayGet, birthdayDelete
		chatSwap(t, &birthdayGet, func(c context.Context, chatID, userID int64) (birthdays.Birthday, bool, error) {
			reads++
			return realGet(c, chatID, userID)
		})
		chatSwap(t, &birthdayDelete, func(c context.Context, chatID, userID int64) (bool, error) {
			reads++
			return realDelete(c, chatID, userID)
		})
		forged := map[string]string{
			"an extra field":       data(map[string]string{"a": "r", "u": fmt.Sprint(owner.Id), "x": "1"}),
			"another action":       data(map[string]string{"a": "x", "u": fmt.Sprint(owner.Id)}),
			"a zero user":          data(map[string]string{"a": "r", "u": "0"}),
			"a user that is no ID": data(map[string]string{"a": "r", "u": "12a"}),
			"a negative user":      data(map[string]string{"a": "r", "u": "-5"}),
			"a user too long":      data(map[string]string{"a": "r", "u": strings.Repeat("9", 20)}),
			"no user":              data(map[string]string{"a": "r"}),
			"no action":            data(map[string]string{"u": fmt.Sprint(owner.Id)}),
		}
		for name, payload := range forged {
			if payload == "" {
				t.Fatalf("%s: the test data did not encode", name)
			}
			answers, edits := env.press(*owner, env.chatID, msgID, payload)
			if len(answers) != 1 || fmt.Sprint(answers[0].Params["text"]) != chatCanned(t, "common_callback_invalid_request") {
				t.Fatalf("%s: answers = %+v, want one invalid request", name, answers)
			}
			if len(edits) != 0 {
				t.Fatalf("%s: edited the message", name)
			}
		}
		if reads != 0 {
			t.Fatalf("forged data caused %d reads or deletes", reads)
		}
		if _, ok := birthdayDecode(encodeCallbackData("mem", map[string]string{"a": "r", "u": "5"})); ok {
			t.Fatalf("another namespace decoded")
		}
	})

	t.Run("a press on a private chat's message is the invalid request", func(t *testing.T) {
		seed()
		e := env
		e.nextUpdate++
		answersBefore := len(e.client.callsFor("answerCallbackQuery"))
		update := &gotgbot.Update{UpdateId: e.nextUpdate, CallbackQuery: &gotgbot.CallbackQuery{
			Id: "birthday-private", From: *owner, Data: valid, ChatInstance: "birthday-test",
			Message: gotgbot.Message{MessageId: msgID, Date: 1, Chat: gotgbot.Chat{Id: owner.Id, Type: "private"}},
		}}
		if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
			t.Fatal(err)
		}
		if got := len(e.client.callsFor("answerCallbackQuery")) - answersBefore; got != 1 {
			t.Fatalf("answers = %d, want one", got)
		}
		if _, found := birthdayStored(t, env.chatID, owner.Id); !found {
			t.Fatalf("a private press deleted a row")
		}
	})

	t.Run("a failed delete is the alert and keeps the message", func(t *testing.T) {
		chatSwap(t, &birthdayDelete, func(context.Context, int64, int64) (bool, error) { return false, errors.New("sentinel delete fault") })
		answers, edits := env.press(*owner, env.chatID, msgID, valid)
		if len(answers) != 1 || fmt.Sprint(answers[0].Params["text"]) != env.canned("birthday_failed", "") || len(edits) != 0 {
			t.Fatalf("answers = %+v edits = %+v, want one birthday_failed alert and no edit", answers, edits)
		}
	})
}

// TestBirthdayCallbackBytes holds the button at 64 bytes for the largest user ID, and the month names in every
// language: each month has a display form and at least one accepted spelling, and no spelling names two months.
func TestBirthdayCallbackBytes(t *testing.T) {
	withRealLocales(t)
	const largest = int64(9223372036854775807)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		t.Run(code, func(t *testing.T) {
			tr := i18n.MustNewTranslator(code)
			markup, ok := birthdayButton(tr, largest)
			if !ok || len(markup.InlineKeyboard) != 1 || len(markup.InlineKeyboard[0]) != 1 {
				t.Fatalf("no button for the largest user ID: %+v ok=%v", markup, ok)
			}
			button := markup.InlineKeyboard[0][0]
			if len(button.CallbackData) > 64 {
				t.Fatalf("callback data is %d bytes, limit 64: %s", len(button.CallbackData), button.CallbackData)
			}
			if owner, decoded := birthdayDecode(button.CallbackData); !decoded || owner != largest {
				t.Fatalf("data %q decodes to %d ok=%v, want %d", button.CallbackData, owner, decoded, largest)
			}
			if strings.TrimSpace(button.Text) == "" {
				t.Fatalf("the button has no label")
			}
			names := birthdayLocalMonthNames(tr)
			owners := map[string]int{}
			for month := 1; month <= 12; month++ {
				if strings.TrimSpace(birthdayMonthDisplay(tr, month)) == "" {
					t.Fatalf("month %d has no display name", month)
				}
				if len(names[month-1]) == 0 {
					t.Fatalf("month %d has no accepted name", month)
				}
				for _, name := range names[month-1] {
					if name != strings.ToLower(name) || name != strings.TrimSpace(name) {
						t.Fatalf("month %d name %q is not trimmed and lower-cased", month, name)
					}
					if previous, shared := owners[name]; shared && previous != month {
						t.Fatalf("name %q is spelled for months %d and %d", name, previous, month)
					}
					owners[name] = month
				}
			}
		})
	}
}

// TestBirthdaySetToday: a date saved on its own day after the greeting's moment is congratulated in the answer,
// once a year; before that moment the daily greeting stays in charge.
func TestBirthdaySetToday(t *testing.T) {
	env := newBirthdayEnv(t, true)
	mreqSwap(t, &chatTimezoneLookup, func(context.Context, int64) (string, error) { return "Europe/Kyiv", nil })
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	var now time.Time
	chatSwap(t, &showsUpNow, func() time.Time { return now })
	slot := func(year int, month time.Month, day int) time.Time {
		return time.Date(year, month, day, presence.DefaultBirthdayHour, showsUpRitualOffset(env.chatID), 0, 0, loc)
	}
	claimedYear := func(userID int64) int {
		row, found := birthdayStored(t, env.chatID, userID)
		if !found {
			t.Fatalf("no row of %d", userID)
		}
		return row.LastGreetedYear
	}
	set := func(who *gotgbot.User, date, key, shown string) string {
		t.Helper()
		got := env.say(who, "/birthday "+date)
		want := env.canned(key, shown)
		if len(got) != 1 || want == "" || !strings.HasPrefix(got[0], want) {
			t.Fatalf("%s: answer = %q, want %s", date, got, key)
		}
		return got[0]
	}

	late := env.member("Alice")
	now = slot(2026, time.December, 30).Add(5 * time.Hour)
	set(late, "30 December", "birthday_set_today", "30 грудня")
	if year := claimedYear(late.Id); year != 2026 {
		t.Errorf("claimed year = %d, want 2026", year)
	}
	set(late, "30 December", "birthday_set_done", "30 грудня")

	early := env.member("Bob")
	now = slot(2026, time.December, 30).Add(-time.Minute)
	set(early, "30 December", "birthday_set_done", "30 грудня")
	if year := claimedYear(early.Id); year != 0 {
		t.Errorf("before the moment the year was claimed: %d", year)
	}

	other := env.member("Carol")
	now = slot(2026, time.December, 30).Add(time.Hour)
	set(other, "31 December", "birthday_set_done", "31 грудня")
	if year := claimedYear(other.Id); year != 0 {
		t.Errorf("another day claimed the year: %d", year)
	}

	leap := env.member("Dora")
	now = slot(2027, time.February, 28)
	got := set(leap, "29 February", "birthday_set_today", "29 лютого")
	if !strings.Contains(got, env.canned("birthday_set_feb29", "")) {
		t.Errorf("29 February: answer = %q, want the 28 February note", got)
	}
}
