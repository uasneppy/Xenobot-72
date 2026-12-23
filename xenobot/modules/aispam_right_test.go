//go:build testtools

package modules

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

const rightAlarm = "The AI spam filter cannot delete spam in this group"

// rightEnv is the review environment with a clock the pause reads.
type rightEnv struct {
	*reviewEnv
	advance func(time.Duration)
}

func newRightEnv(t *testing.T) *rightEnv {
	t.Helper()
	e := &rightEnv{reviewEnv: newReviewEnv(t)}
	clock := movableClock(t)
	e.advance = func(d time.Duration) {
		clock(d)
		e.redis.FastForward(d)
	}
	e.botMay(true)
	return e
}

// botMay sets whether the bot has the right to delete messages, and with it whether a deletion works.
func (e *rightEnv) botMay(del bool) {
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(e.bot.Id)] = lockdownBotAdminJSON(true, del, false)
	e.client.mu.Unlock()
	if del {
		e.failMethod("deleteMessage", nil)
	} else {
		e.failMethod("deleteMessage", &gotgbot.TelegramError{Method: "deleteMessage", Code: 400, Description: "Bad Request: message can't be deleted"})
	}
}

// write has the member post one message and reports whether the provider was asked about it.
func (e *rightEnv) write(t *testing.T, text string) bool {
	t.Helper()
	before := e.asked.Load()
	e.post(t, gotgbot.Message{Text: text + fmt.Sprint(" ", e.nextID)}, false)
	raidPosts.wait()
	return e.asked.Load() != before
}

func (e *rightEnv) alarms() (n int) {
	for _, text := range e.logTexts() {
		if strings.Contains(text, rightAlarm) {
			n++
		}
	}
	return n
}

// TestAISpamWithoutTheDeleteRight: a refused deletion of a bot without the right is told once a day and
// pauses the group's AI checks; the right is looked at again every ten minutes at most, and the checks go on
// once it is back.
func TestAISpamWithoutTheDeleteRight(t *testing.T) {
	e := newRightEnv(t)
	e.botMay(false)
	if !e.write(t, "easy money for all, write me") || e.alarms() != 1 {
		t.Fatalf("alarms = %d after the refused deletion, want 1", e.alarms())
	}
	if rows := e.records(t); len(rows) != 0 {
		t.Errorf("a deletion that did not happen is recorded: %+v", rows)
	}
	looks := func() int { return len(e.botLooks()) }
	seen := looks()
	for range 3 {
		if e.write(t, "easy money for all, write me") {
			t.Error("the provider was asked while nothing can be deleted")
		}
	}
	if looks() != seen {
		t.Errorf("the right was read %d times within ten minutes", looks()-seen)
	}
	e.advance(aispamRightEvery + time.Second)
	for range 3 {
		if e.write(t, "easy money for all, write me") {
			t.Error("the provider was asked without the right")
		}
	}
	if looks() != seen+1 {
		t.Errorf("the right was read %d times after ten minutes, want once", looks()-seen)
	}

	// Practice deletes nothing, so it needs no right.
	e.mode(t, aispam.ModePractice)
	if !e.write(t, "easy money for all, write me") {
		t.Error("a practice stopped too")
	}
	e.mode(t, aispam.ModeOn)

	e.botMay(true)
	e.advance(aispamRightEvery + time.Second)
	e.write(t, "easy money for all, write me") // the message that has the right looked at
	if !e.write(t, "easy money for all, write me") || len(e.records(t)) != 1 {
		t.Errorf("records = %d, want the checks back", len(e.records(t)))
	}

	// Lost again on the same day: paused, and not told a second time.
	e.botMay(false)
	e.write(t, "easy money for all, write me")
	if e.write(t, "easy money for all, write me") || e.alarms() != 1 {
		t.Errorf("alarms = %d, want still 1 and the checks paused", e.alarms())
	}
	// The bot's own update brings them back at once.
	e.botMay(true)
	botRightsNews(e.bot, &gotgbot.ChatMemberUpdated{
		Chat: e.chat, From: e.admin, OldChatMember: alarmBotAdmin(e.bot, false, true), NewChatMember: alarmBotAdmin(e.bot, true, true),
	})
	if !e.write(t, "easy money for all, write me") {
		t.Error("the checks did not start again when the right came back")
	}
	e.advance(24 * time.Hour)
	e.botMay(false)
	e.write(t, "easy money for all, write me")
	if e.alarms() != 2 {
		t.Errorf("alarms = %d a day later, want 2", e.alarms())
	}
}

// botLooks are the reads of the bot's own member record.
func (e *correctEnv) botLooks() (out []moduleBotCall) {
	for _, call := range e.callsTo("getChatMember", e.chat.Id) {
		if fmt.Sprint(call.Params["user_id"]) == fmt.Sprint(e.bot.Id) {
			out = append(out, call)
		}
	}
	return out
}

// TestAISpamRefusedDeleteIsNotAlwaysTheRight: a deletion Telegram refuses for another reason, or that has no
// answer, and a message already gone pause nothing.
func TestAISpamRefusedDeleteIsNotAlwaysTheRight(t *testing.T) {
	e := newRightEnv(t)
	bad := func(description string) error {
		return &gotgbot.TelegramError{Method: "deleteMessage", Code: 400, Description: "Bad Request: " + description}
	}
	for name, err := range map[string]error{
		"the message of another admin": bad("message can't be deleted"),
		"gone":                         bad("message to delete not found"),
		"a rate limit":                 &gotgbot.TelegramError{Method: "deleteMessage", Code: 429},
		"no answer":                    errors.New("connection reset"),
	} {
		e.failMethod("deleteMessage", err)
		e.write(t, "easy money for all, write me")
		if !e.write(t, "easy money for all, write me") || e.alarms() != 0 {
			t.Errorf("%s: the checks are paused, or an alarm was raised", name)
		}
	}
	// A text an admin marked goes without the filter, so its refused deletion says nothing about the filter.
	e.mode(t, aispam.ModeOff)
	e.botMay(false)
	e.markBad(t, "a text that was marked by an admin before")
	e.post(t, gotgbot.Message{Text: "a text that was marked by an admin before"}, false)
	raidPosts.wait()
	if e.alarms() != 0 {
		t.Error("an alarm about a filter that is off")
	}
}

// TestAISpamPictureWithoutTheDeleteRight: the picture check stops too, and a raid check that shares its
// request goes on without the deletion.
func TestAISpamPictureWithoutTheDeleteRight(t *testing.T) {
	env := newPictureEnv(t)
	resetAISpamRuntime()
	t.Cleanup(resetAISpamRuntime)
	raidAIOff(t, env.chat.Id)
	pictureSwitches(t, env.chat.Id, true, true)
	env.answerProbability(0.97)
	env.fake.setBotMember(env.chat.Id, lockdownBotAdminJSON(true, false, false))
	refused := &gotgbot.TelegramError{Method: "deleteMessage", Code: 400, Description: "Bad Request: message can't be deleted"}
	env.fake.script("deleteMessage", env.chat.Id, refused, refused, refused)
	member := env.newMembers(1, time.Hour)[0]
	for i := range 3 {
		env.deliverPicture(member, gotgbot.Message{Photo: photoNamed(fmt.Sprintf("nr%d", i))}, false)
		env.settleAI()
		raidPosts.wait()
	}
	if got := env.claudeRequests(); got != 1 {
		t.Errorf("provider requests = %d, want the first alone", got)
	}
}

// TestAISpamOnSaysTheRightIsMissing: turning the filter on answers that nothing can be deleted, and so does its
// status; practice, which deletes nothing, does not.
func TestAISpamOnSaysTheRightIsMissing(t *testing.T) {
	const line = "I cannot delete messages here, so spam will stay."
	e := newRightEnv(t)
	e.botSite.client.responses["getChatAdministrators"] = []byte(`[` + lockdownAdminJSON(e.admin.Id, true, false) + `]`)
	say := func(text string) string {
		t.Helper()
		before := len(e.callsTo("sendMessage", e.chat.Id))
		e.post(t, gotgbot.Message{From: &e.admin, Text: text, Entities: []gotgbot.MessageEntity{{Type: "bot_command", Length: 7}}}, false)
		sends := e.callsTo("sendMessage", e.chat.Id)[before:]
		if len(sends) != 1 {
			t.Fatalf("%s: %d answers", text, len(sends))
		}
		return fmt.Sprint(sends[0].Params["text"])
	}
	if got := say("/aispam on"); strings.Contains(got, line) {
		t.Errorf("with the right: %q", got)
	}
	e.botMay(false)
	if got := say("/aispam on"); !strings.Contains(got, "is now <b>on</b>") || !strings.Contains(got, line) {
		t.Errorf("without the right: %q", got)
	}
	for _, text := range []string{"/aispam practice", "/aispam off"} {
		if got := say(text); strings.Contains(got, line) {
			t.Errorf("%s: %q", text, got)
		}
	}
	if got := say("/aispam"); strings.Contains(got, line) {
		t.Errorf("a status while the filter is off: %q", got)
	}

	// The status says it too, and that the checks are paused once a deletion was refused.
	const paused = "The AI spam filter is paused, because I had no right to delete messages."
	say("/aispam on")
	if got := say("/aispam"); !strings.Contains(got, "The AI spam filter is <b>on</b>") || !strings.Contains(got, line) || strings.Contains(got, paused) {
		t.Errorf("status without the right: %q", got)
	}
	e.write(t, "easy money for all, write me")
	if got := say("/aispam"); !strings.Contains(got, paused) || strings.Contains(got, line) {
		t.Errorf("status while the checks are paused: %q", got)
	}
	e.failMethod("getChatMember", errors.New("connection reset"))
	if got := say("/aispam"); !strings.Contains(got, paused) {
		t.Errorf("paused, and the right cannot be read: %q", got)
	}
	e.failMethod("getChatMember", nil)
	e.botMay(true)
	if got := say("/aispam"); strings.Contains(got, paused) || strings.Contains(got, line) {
		t.Errorf("status with the right back: %q", got)
	}
	if !e.write(t, "easy money for all, write me") {
		t.Error("the status says the filter is on while its checks are paused")
	}
	e.failMethod("getChatMember", errors.New("connection reset"))
	if got := say("/aispam on"); strings.Contains(got, line) {
		t.Errorf("a right that cannot be read: %q", got)
	}
}

// TestSettingsAISpamRightLine: the page says the same while the filter is on.
func TestSettingsAISpamRightLine(t *testing.T) {
	env := newSettingsASEnv(t)
	owner := env.newOwner(env.chat)
	settingsASLogChannel(t, env.chat)
	if err := logchannels.SetCategory(env.chat.Id, logchannels.CategoryAutomated, true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode aispam.Mode
		may  bool
		want bool
	}{{aispam.ModeOn, true, false}, {aispam.ModeOn, false, true}, {aispam.ModePractice, false, false}, {aispam.ModeOff, false, false}} {
		env.fake.setBotMember(env.chat.Id, lockdownBotAdminJSON(true, tc.may, false))
		settingsASMode(env, owner, tc.mode)
		settingsASPress(env, owner, "a", "op", "p", settingsPageAISpam)
		text, _ := env.lastEdit(owner.Id, settingsASMsgID)
		if got := strings.Contains(text, staffMarker("settings_del_no_right")); got != tc.want {
			t.Errorf("mode %v, right %v: said %v, want %v", tc.mode, tc.may, got, tc.want)
		}
	}
}
