//go:build testtools

package modules

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// The watchers come before the lockdown guard and the greetings, which may end an update. Loaded
// with the rest they see it, and change nothing of what those do.

func logLinkFor(t *testing.T, chat gotgbot.Chat) int64 {
	t.Helper()
	channel := uniqueModuleChatID()
	if err := logchannels.Set(chat.Id, chat.Title, channel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chat.Id).Delete(&models.LogChannel{}) })
	return channel
}

func TestLogWatchersInEveryModule(t *testing.T) {
	withRealLocales(t)
	withFreshHelpRegistry(t)
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadAllModules(dispatcher)
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Facility"}
	user := logTestUser("Arrival")
	memberReqCleanup(t, []int64{chat.Id}, []int64{user.Id})
	channel := logLinkFor(t, chat)

	err := dispatcher.ProcessUpdate(bot, &gotgbot.Update{UpdateId: 900, ChatMember: &gotgbot.ChatMemberUpdated{
		Chat: chat, From: user, Date: 1,
		OldChatMember: gotgbot.ChatMemberLeft{User: user}, NewChatMember: gotgbot.ChatMemberMember{User: user},
	}}, nil)
	if err != nil {
		t.Fatalf("ProcessUpdate: %v", err)
	}
	raidPosts.wait()
	var posts []string
	for _, c := range client.callsFor("sendMessage") {
		if fmt.Sprint(c.Params["chat_id"]) == fmt.Sprint(channel) {
			posts = append(posts, fmt.Sprint(c.Params["text"]))
		}
	}
	if len(posts) != 1 || !strings.Contains(posts[0], fmt.Sprintf("#id%d", user.Id)) {
		t.Fatalf("posts = %q", posts)
	}
}

func TestLogWatchersBesideALockdown(t *testing.T) {
	env := newLockdownEnv(t)
	env.loadJoinModules()
	LoadLogEvents(env.dispatcher)
	channel := logLinkFor(t, env.chat)
	env.lockAsAdmin("raid")
	raider := env.newJoiner("Raider")

	env.join(raider, raider, "")
	raidPosts.wait()

	var row models.LockdownJoiner
	if err := db.DB.Where("chat_id = ? AND user_id = ?", env.chat.Id, raider.Id).First(&row).Error; err != nil {
		t.Fatalf("the lockdown guard recorded no joiner: %v", err)
	}
	joins := 0
	for _, m := range env.fake.sentTo(channel) {
		if strings.Contains(fmt.Sprint(m.Params["text"]), "#id"+fmt.Sprint(raider.Id)) {
			joins++
		}
	}
	if joins != 1 {
		t.Fatalf("join posts = %d: %v", joins, env.fake.sentTo(channel))
	}
}

func TestLogWatchersBesideACaptcha(t *testing.T) {
	e := newScreeningMessagesE2E(t, true)
	LoadLogEvents(e.dispatcher)
	channel := e.linkLogChannel()
	e.captchaOn()
	member := e.joiner("Newcomer", "", "")

	attempt := e.joinCaptcha(member)
	raidPosts.wait()
	posts := func() []staffSentMessage { return e.fake.sentTo(channel) }
	if len(posts()) != 1 {
		t.Fatalf("join posts = %v", posts())
	}
	if got, err := captcha.GetCaptchaAttempt(member.Id, e.chat.Id); err != nil || got == nil || got.ID != attempt.ID {
		t.Fatalf("the captcha did not run: %v", err)
	}

	// A member whose captcha is pending leaves: the hold does not hide it.
	update := &gotgbot.Update{UpdateId: 9001, ChatMember: &gotgbot.ChatMemberUpdated{
		Chat: e.chat, From: member, Date: 1,
		OldChatMember: gotgbot.ChatMemberMember{User: member}, NewChatMember: gotgbot.ChatMemberLeft{User: member},
	}}
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		t.Fatalf("ProcessUpdate: %v", err)
	}
	raidPosts.wait()
	if len(posts()) != 2 || !strings.Contains(fmt.Sprint(posts()[1].Params["text"]), "#id"+fmt.Sprint(member.Id)) {
		t.Fatalf("posts = %v", posts())
	}
}
