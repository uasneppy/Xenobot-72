//go:build testtools

package modules

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
)

// The recommended set, turned on with the page's own buttons, really protects: each part is met by the
// message or the join it is for, through the real dispatcher.
func TestProtectionSetEndToEnd(t *testing.T) {
	e := newPhase54E2E(t)
	protectionCleanup(t, e.chat.Id)
	if err := blacklists.AddBlacklistTimedContext(context.Background(), e.chat.Id, "casino", "none", 0); err != nil {
		t.Fatal(err)
	}
	member := e.user("Member")
	disguised := "best c\u0430sino in town" // the first a is Cyrillic
	if id := e.say(e.settingsEnv, member, disguised); e.removed(id) {
		t.Fatal("a disguised word was removed before anything was turned on")
	}

	e.pressPrivate(e.owner, settingsNCMsgID, e.privateFields(e.chat.Id, "a", settingsActOpen, "p", settingsPageProtection))
	e.press(e.settingsEnv, "settings_btn_prot_set")
	e.press(e.settingsEnv, "settings_btn_yes")

	// Captcha: a joiner meets a challenge and is muted until it is solved.
	joiner := e.joiner("Joiner")
	if attempt, err := captcha.GetCaptchaAttempt(joiner.Id, e.chat.Id); err != nil || attempt == nil {
		t.Errorf("the joiner met no captcha: %v, %v", attempt, err)
	}
	if n := len(callsToChatFake(e.settingsEnv, "restrictChatMember", e.chat.Id)); n != 1 {
		t.Errorf("the joiner was muted %d times, want once", n)
	}
	// The rest is about messages, which a member with an open captcha cannot send.
	if err := applyCaptchaEnabled(e.bot, e.chat.Id, false).Err; err != nil {
		t.Fatal(err)
	}

	newcomer := e.joiner("Newcomer")
	if id := e.say(e.settingsEnv, newcomer, "see https://shop.example/deal"); !e.removed(id) {
		t.Error("a newcomer's link stayed")
	}
	id := e.updateID()
	forward := &gotgbot.Message{
		MessageId: id, Date: time.Now().Unix(), Chat: e.chat, From: &newcomer, Text: "read this",
		ForwardOrigin: gotgbot.MessageOriginHiddenUser{SenderUserName: "someone", Date: time.Now().Unix()},
	}
	if err := e.dispatcher.ProcessUpdate(e.bot, &gotgbot.Update{UpdateId: id, Message: forward}, nil); err != nil || !e.removed(id) {
		t.Errorf("a newcomer's forward stayed (%v)", err)
	}
	if id := e.say(e.other, member, "see https://shop.example/deal"); e.removed(id) {
		t.Error("the link of someone who was already there was removed")
	}

	if id := e.say(e.other, member, disguised+" today"); !e.removed(id) {
		t.Error("a disguised word stayed")
	}

	var copies []int64
	for i := range 3 {
		copies = append(copies, e.say(e.settingsEnv, e.user(fmt.Sprintf("Seller%d", i)), "cheap watches for everyone, write to me today"))
	}
	for i, id := range copies {
		if !e.removed(id) {
			t.Errorf("copy %d of a repeated message stayed", i)
		}
	}

	before := len(callsToChatFake(e.settingsEnv, "restrictChatMember", e.chat.Id))
	flooder := e.user("Flooder")
	for i := range protectionFloodLimit + 1 {
		e.say(e.settingsEnv, flooder, fmt.Sprintf("message number %d", i))
	}
	mutes := callsToChatFake(e.settingsEnv, "restrictChatMember", e.chat.Id)[before:]
	if len(mutes) != 1 || staffParamInt(mutes[0].Params, "user_id") != flooder.Id {
		t.Fatalf("a flood of %d messages was answered with %+v, want one mute", protectionFloodLimit+1, mutes)
	}
	if left := time.Until(time.Unix(staffParamInt(mutes[0].Params, "until_date"), 0)); left < 50*time.Minute || left > time.Hour {
		t.Errorf("the mute lasts %v, want an hour", left)
	}
}
