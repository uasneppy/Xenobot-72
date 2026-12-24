//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberreq"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// rulesLogLink gives chat an English log channel and returns its ID.
func rulesLogLink(t *testing.T, chat gotgbot.Chat) int64 {
	t.Helper()
	channel := uniqueModuleChatID()
	if err := lang.ChangeGroupLanguage(chat.Id, "en"); err != nil {
		t.Fatal(err)
	}
	setStaffLogChannel(t, chat.Id, channel)
	return channel
}

// rulesLogPosts are the posts with tag among the sends to channel, after the posting goroutines.
func rulesLogPosts(sends []moduleBotCall, channel int64, tag string) []string {
	raidPosts.wait()
	var out []string
	for _, c := range sends {
		if fmt.Sprint(c.Params["chat_id"]) == strconv.FormatInt(channel, 10) {
			if text := fmt.Sprint(c.Params["text"]); strings.Contains(text, "#"+tag) {
				out = append(out, text)
			}
		}
	}
	return out
}

func wantRulesPost(t *testing.T, posts []string, count int, wants ...string) {
	t.Helper()
	if len(posts) != count {
		t.Fatalf("posts = %d, want %d: %q", len(posts), count, posts)
	}
	for _, want := range wants {
		if !strings.Contains(posts[count-1], want) {
			t.Errorf("post lacks %q:\n%s", want, posts[count-1])
		}
	}
}

func userLink(id int64) string { return `href="tg://user?id=` + strconv.FormatInt(id, 10) + `"` }

func TestLogSpamDecisions(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletion(t, 0)
	keyboard := post.Params["reply_markup"]
	decisions := func() []string {
		return rulesLogPosts(e.botSite.client.callsFor("sendMessage"), e.channel, "SPAM_DECISION")
	}

	e.press(t, e.admin, e.logChat(), keyboard, spamData(spamNotSpam, rec.ID))
	wantRulesPost(t, decisions(), 1, "🧠 #SPAM_DECISION", "Action:</b> Not spam", "Who:</b> <a "+userLink(e.admin.Id),
		"Whom:</b>", "Mal&lt;b&gt;", fmt.Sprintf("Record:</b> #%d", rec.ID))
	e.press(t, e.other, e.logChat(), keyboard, spamData(spamNotSpam, rec.ID))
	wantRulesPost(t, decisions(), 1)

	repost := spamData(spamRepost, rec.ID)
	e.client.mu.Lock()
	e.client.fail["sendMessage"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: TOPIC_CLOSED"}
	e.client.mu.Unlock()
	e.press(t, e.admin, e.logChat(), nil, repost)
	e.client.mu.Lock()
	delete(e.client.fail, "sendMessage")
	e.client.mu.Unlock()
	wantRulesPost(t, decisions(), 1)

	// An anonymous admin is never named.
	anon := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Hidden"}
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(anon.Id)] = strings.Replace(lockdownAdminJSON(anon.Id, true, false),
		`"is_anonymous":false`, `"is_anonymous":true`, 1)
	e.client.mu.Unlock()
	e.press(t, anon, e.logChat(), nil, repost)
	wantRulesPost(t, decisions(), 2, "Action:</b> Repost", "an admin")
	if got := decisions()[1]; strings.Contains(got, strconv.FormatInt(anon.Id, 10)) || strings.Contains(got, "Hidden") {
		t.Errorf("the anonymous admin is named:\n%s", got)
	}
}

func TestLogSpamBanPostsNoDecision(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletion(t, 0)
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamBan, rec.ID))
	wantRulesPost(t, rulesLogPosts(e.botSite.client.callsFor("sendMessage"), e.channel, "SPAM_DECISION"), 0)
}

func TestLogLockdownLifted(t *testing.T) {
	sends := func(env *lockdownEnv) []moduleBotCall { return env.fake.callsFor("sendMessage") }

	t.Run("command", func(t *testing.T) {
		env := newLockdownEnv(t)
		withRealLocales(t)
		channel := rulesLogLink(t, env.chat)
		env.lockAsAdmin("raid")
		env.send(env.admin, "/unlockdown")
		posts := rulesLogPosts(sends(env), channel, "LOCKDOWN_LIFTED")
		wantRulesPost(t, posts, 1, "🔓 #LOCKDOWN_LIFTED", "Who:</b> <a "+userLink(env.admin.Id), "Ad&lt;b&gt;min",
			"Duration:</b>", "#id"+strconv.FormatInt(env.admin.Id, 10))
		env.send(env.admin, "/unlockdown")
		wantRulesPost(t, rulesLogPosts(sends(env), channel, "LOCKDOWN_LIFTED"), 1)
	})

	t.Run("an anonymous admin's button", func(t *testing.T) {
		env := newLockdownEnv(t)
		withRealLocales(t)
		channel := rulesLogLink(t, env.chat)
		row := env.lockAsAdmin("raid")
		env.fake.setMemberRaw(env.chat.Id, env.admin.Id, strings.Replace(
			lockdownAdminJSON(env.admin.Id, true, true), `"is_anonymous":false`, `"is_anonymous":true`, 1))
		cache.InvalidateAdminCache(env.chat.Id)
		res := applyLockdownLiftOf(context.Background(), env.bot, env.chat.Id, &env.admin, 0, logActor{User: &env.admin})
		if res.Outcome != liftApplyDone || res.Row.ID != row.ID {
			t.Fatalf("lift = %+v", res)
		}
		posts := rulesLogPosts(sends(env), channel, "LOCKDOWN_LIFTED")
		wantRulesPost(t, posts, 1, "an admin")
		if strings.Contains(posts[0], strconv.FormatInt(env.admin.Id, 10)) {
			t.Errorf("the anonymous admin is named:\n%s", posts[0])
		}
	})
}

func TestLogLinkRevoked(t *testing.T) {
	s := newRevokeScene(t, revokeTestLink)
	tag := staffMarker("log_t_link_revoked")
	posts := func() []string {
		return rulesLogPosts(s.env.fake.callsFor("sendMessage"), s.channel, tag)
	}
	card := s.askAndConfirm(s.asker)
	wantRulesPost(t, posts(), 1, "🔗 #"+tag, "<a "+userLink(s.asker.Id), "V&lt;i&gt;")
	if strings.Contains(posts()[0], revokeTestLink) {
		t.Errorf("the revoked link is posted:\n%s", posts()[0])
	}
	// The same card's Confirm again finds the link already revoked.
	s.press(s.asker, card.MessageID, lockdownButtonData(t, card.Params["reply_markup"], "rc"))
	wantRulesPost(t, posts(), 1)
}

// rulesFedGroup is a group of a new federation with one banned user and a log channel.
func rulesFedGroup(t *testing.T, target int64) (gotgbot.Chat, int64, string) {
	t.Helper()
	owner := uniquePositiveUserID()
	fed, err := federations.CreateFederation(owner, "Fed <X>")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	t.Cleanup(func() { db.DB.Where("user_id IN ?", []int64{owner, target}).Delete(&models.User{}) })
	group := gotgbot.Chat{Id: fedChatWithUsers(t, fed.FedID, target), Type: "supergroup", Title: "Fed Group"}
	channel := rulesLogLink(t, group)
	if _, _, err := federations.Fban(fed.FedID, target, owner, "raid <b>"); err != nil {
		t.Fatal(err)
	}
	return group, channel, fed.FedID
}

func TestLogFederationBans(t *testing.T) {
	withRealLocales(t)

	t.Run("a passive ban posts once", func(t *testing.T) {
		target := uniquePositiveUserID()
		group, channel, _ := rulesFedGroup(t, target)
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		member := gotgbot.User{Id: target, FirstName: "Sp<i>"}
		for _, text := range []string{"hello", "again"} {
			if err := federationsModule.enforceFedBan(bot, newModuleMessageContext(bot, group, member, text)); err != ext.ContinueGroups {
				t.Fatal(err)
			}
		}
		posts := rulesLogPosts(client.callsFor("sendMessage"), channel, "FEDBAN")
		wantRulesPost(t, posts, 1, "🌐 #FEDBAN", "Whom:</b>", "Sp&lt;i&gt;", "Federation:</b> Fed &lt;X&gt;",
			"Reason:</b> raid &lt;b&gt;", "#AUTO")
	})

	t.Run("a refused ban posts nothing", func(t *testing.T) {
		target := uniquePositiveUserID()
		group, channel, _ := rulesFedGroup(t, target)
		client := newModuleBotClient()
		client.errors["banChatMember"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request"}
		bot := newModuleTestBot(client)
		member := gotgbot.User{Id: target, FirstName: "Sp"}
		if err := federationsModule.enforceFedBan(bot, newModuleMessageContext(bot, group, member, "x")); err != ext.ContinueGroups {
			t.Fatal(err)
		}
		wantRulesPost(t, rulesLogPosts(client.callsFor("sendMessage"), channel, "FEDBAN"), 0)
	})

	t.Run("fban and unfban reaching a group", func(t *testing.T) {
		target := uniquePositiveUserID()
		_, channel, fedID := rulesFedGroup(t, target)
		client := newModuleBotClient()
		bot := newModuleTestBot(client)
		fed := federations.GetFedContext(context.Background(), fedID)
		actor := gotgbot.User{Id: fed.OwnerID}
		runFedFanout(bot, fed, actor, "FBAN", target, applyActiveFban, logFedFanout(bot, fed.Name, target, "raid <b>", true))
		wantRulesPost(t, rulesLogPosts(client.callsFor("sendMessage"), channel, "FEDBAN"), 1,
			"Federation:</b> Fed &lt;X&gt;", "Reason:</b> raid &lt;b&gt;")
		if err := federations.Unfban(fedID, target); err != nil {
			t.Fatal(err)
		}
		runFedFanout(bot, fed, actor, "UNFBAN", target, applyActiveUnfban, logFedFanout(bot, fed.Name, target, "", false))
		posts := rulesLogPosts(client.callsFor("sendMessage"), channel, "FEDUNBAN")
		wantRulesPost(t, posts, 1, "🌐 #FEDUNBAN", "Federation:</b>")
		if strings.Contains(posts[0], "Reason:") || strings.Contains(posts[0], strconv.FormatInt(actor.Id, 10)) {
			t.Errorf("post = %s", posts[0])
		}
	})
}

func TestLogLockDeletes(t *testing.T) {
	withRealLocales(t)
	client := newModuleBotClient()
	client.responses["getChatAdministrators"] = []byte(
		`[{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"Xenobot-72"},` +
			`"can_delete_messages":true,"can_restrict_members":true}]`)
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Lock Chat"}
	lockGoldenCleanup(t, chat.Id)
	channel := rulesLogLink(t, chat)
	withMiniredisServer(t)
	for _, kind := range []string{"url", "photo", "bots"} {
		if err := locks.UpdateLock(chat.Id, kind, true); err != nil {
			t.Fatal(err)
		}
	}
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadLocks(dispatcher)
	member := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Mem<b>"}
	next := int64(100)
	process := func(msg *gotgbot.Message) {
		t.Helper()
		next++
		if msg != nil {
			msg.MessageId, msg.Date, msg.Chat, msg.From = next, 1, chat, &member
		}
		if err := dispatcher.ProcessUpdate(bot, &gotgbot.Update{UpdateId: next, Message: msg}, nil); err != nil {
			t.Fatal(err)
		}
	}
	link := func() *gotgbot.Message {
		return &gotgbot.Message{
			Text:     "https://example.com <x>",
			Entities: []gotgbot.MessageEntity{{Type: "url", Offset: 0, Length: 19}},
		}
	}
	posts := func(tag string) []string { return rulesLogPosts(client.callsFor("sendMessage"), channel, tag) }

	process(link())
	wantRulesPost(t, posts("DELETE"), 1, "🗑 #DELETE", "Rule:</b> Lock: ", "Whom:</b> <a "+userLink(member.Id),
		"Mem&lt;b&gt;", "#AUTO")
	if strings.Contains(posts("DELETE")[0], "example.com") {
		t.Errorf("a text is posted while the message texts are off:\n%s", posts("DELETE")[0])
	}

	if err := logchannels.SetCategory(chat.Id, logchannels.CategoryMessages, true); err != nil {
		t.Fatal(err)
	}
	process(link())
	wantRulesPost(t, posts("DELETE"), 2, "<code>https://example.com &lt;x&gt;</code>")

	photo := func() *gotgbot.Message {
		return &gotgbot.Message{MediaGroupId: "g1", Photo: []gotgbot.PhotoSize{{FileId: "f", FileUniqueId: "u"}}}
	}
	process(photo())
	process(photo())
	wantRulesPost(t, posts("DELETE"), 3)

	client.errors["deleteMessage"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message can't be deleted"}
	process(link())
	wantRulesPost(t, posts("DELETE"), 3)

	// The anti-bot lock's ban names who added the bot.
	added := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Robo", IsBot: true}
	update := func() *gotgbot.Update {
		next++
		return &gotgbot.Update{UpdateId: next, ChatMember: &gotgbot.ChatMemberUpdated{
			Chat: chat, From: member, Date: 1,
			OldChatMember: gotgbot.ChatMemberLeft{User: added}, NewChatMember: gotgbot.ChatMemberMember{User: added},
		}}
	}
	client.errors["banChatMember"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request"}
	_ = dispatcher.ProcessUpdate(bot, update(), nil)
	wantRulesPost(t, posts("BAN"), 0)
	delete(client.errors, "banChatMember")
	_ = dispatcher.ProcessUpdate(bot, update(), nil)
	wantRulesPost(t, posts("BAN"), 1, "🚷 #BAN", "Whom:</b> <a "+userLink(added.Id), "🤖",
		"Added by:</b> <a "+userLink(member.Id), "Rule:</b> Lock: ")
}

func TestLogRequirementFixed(t *testing.T) {
	env := newMemberReqEnv(t)
	withRealLocales(t)
	channel := rulesLogLink(t, env.chat)
	member, hold, notice := mreqMutedMember(t, env)
	posts := func() []string {
		return rulesLogPosts(env.fake.callsFor("sendMessage"), channel, "REQUIREMENT_FIXED")
	}

	env.mreqPressFixed(member, notice)
	wantRulesPost(t, posts(), 0)
	env.mreqPressFixed(env.mreqFix(member), notice)
	wantRulesPost(t, posts(), 1, "✅ #REQUIREMENT_FIXED", "Who:</b> <a href=\"https://t.me/alex\">Alex Smith</a>",
		"Rule:</b> "+memberReqRulesText(env.translator(), hold.Rules))
	env.mreqPressFixed(member, notice)
	wantRulesPost(t, posts(), 1)
}

func TestLogRequirementPause(t *testing.T) {
	env := newMemberReqEnv(t)
	withRealLocales(t)
	channel := rulesLogLink(t, env.chat)
	env.mreqRules(map[memberreq.Rule]int{memberreq.RuleLastName: models.RequirementActionMute})
	memberReqPauseChat(context.Background(), env.bot, env.chat.Id)
	memberReqPauseChat(context.Background(), env.bot, env.chat.Id)
	posts := rulesLogPosts(env.fake.callsFor("sendMessage"), channel, "REQUIREMENT_PAUSE")
	wantRulesPost(t, posts, 1, "⏸ #REQUIREMENT_PAUSE", "Count:</b> "+strconv.Itoa(memberReqCapPerMinute), "Duration:</b>")
}
