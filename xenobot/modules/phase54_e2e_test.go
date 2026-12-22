//go:build testtools

package modules

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
)

// phase54E2E is one group served by two bot instances over one database and Redis, with only
// Telegram and the AI provider faked. The owner works the private menu with the buttons the bot
// drew.
type phase54E2E struct {
	*settingsEnv
	other   *settingsEnv
	owner   gotgbot.User
	channel int64
	asked   atomic.Int64 // provider calls
}

func newPhase54E2E(t *testing.T) *phase54E2E {
	t.Helper()
	resetAISpamRuntime()
	t.Cleanup(resetAISpamRuntime)
	withAISpamTestConfig(t, "typesafe-test-key", true, 0)
	withFastDeletionPacer(t)
	withFastAISpamNoticePacer(t)
	mreqSwap(t, &raidSettingsLookup, func(context.Context, int64) (*models.ChatRaidDetection, error) {
		return &models.ChatRaidDetection{AIEnabled: false, AIThreshold: 5}, nil
	})
	e := &phase54E2E{settingsEnv: newSettingsEnv(t), channel: uniqueModuleChatID()}
	withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
		e.asked.Add(1)
		_, _ = fmt.Fprint(w, aispamDecisionBody(0.01, "other"))
	})
	client := redis.NewClient(&redis.Options{Addr: e.redis.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	mreqSwap(t, &modRedisClient, func() *redis.Client { return client })
	e.owner = e.newOwner(e.chat)
	e.other = e.otherReplica()
	for _, env := range []*settingsEnv{e.settingsEnv, e.other} {
		LoadBlacklists(env.dispatcher)
		LoadChat(env.dispatcher)
		LoadPresence(env.dispatcher)
		LoadAISpam(env.dispatcher)
		LoadGreetings(env.dispatcher)
		env.fake.setBotMember(e.chat.Id, lockdownBotAdminJSON(true, true, true))
		env.fake.setMember(e.chat.Id, e.owner.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusCreator})
		env.fake.setCreator(e.chat.Id, e.owner.Id)
	}
	if err := logchannels.Set(e.chat.Id, e.chat.Title, e.channel); err != nil {
		t.Fatal(err)
	}
	manualRecordsCleanup(t, e.chat.Id)
	chatID := e.chat.Id
	t.Cleanup(func() {
		waitAISpamChecks()
		chatJobs.wait()
		for _, model := range []any{
			&models.ChatNewcomer{}, &models.ChatNewcomerSettings{}, &models.AISpamSettings{}, &models.LogChannel{},
		} {
			db.DB.Where("chat_id = ?", chatID).Delete(model)
		}
	})
	return e
}

// user makes a plain member of the group that both instances know.
func (e *phase54E2E) user(name string) gotgbot.User {
	user := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: name}
	for _, env := range []*settingsEnv{e.settingsEnv, e.other} {
		env.fake.setMember(e.chat.Id, user.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
	}
	return user
}

// joiner makes a member who joins now.
func (e *phase54E2E) joiner(name string) gotgbot.User {
	e.t.Helper()
	user := e.user(name)
	id := e.updateID()
	update := &gotgbot.Update{UpdateId: id, ChatMember: &gotgbot.ChatMemberUpdated{
		Chat: e.chat, From: user, Date: time.Now().Unix(),
		OldChatMember: gotgbot.ChatMemberLeft{User: user}, NewChatMember: gotgbot.ChatMemberMember{User: user},
	}}
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatalf("join: %v", err)
	}
	return user
}

// say posts text through env and waits for the AI filter.
func (e *phase54E2E) say(env *settingsEnv, from gotgbot.User, text string) int64 {
	e.t.Helper()
	id := e.updateID()
	msg := &gotgbot.Message{MessageId: id, Date: time.Now().Unix(), Chat: e.chat, From: &from, Text: text}
	if err := env.dispatcher.ProcessUpdate(env.bot, &gotgbot.Update{UpdateId: id, Message: msg}, nil); err != nil {
		e.t.Fatalf("say %q: %v", text, err)
	}
	waitAISpamChecks()
	return id
}

// removed reports whether either instance deleted the message.
func (e *phase54E2E) removed(msgID int64) bool {
	for _, env := range []*settingsEnv{e.settingsEnv, e.other} {
		if deletedIn(env, e.chat.Id, msgID) > 0 {
			return true
		}
		for _, call := range callsToChatFake(env, "deleteMessages", e.chat.Id) {
			for _, id := range call.Params["message_ids"].([]int64) {
				if id == msgID {
					return true
				}
			}
		}
	}
	return false
}

// sentBoth counts the group messages of both instances that carry the marker.
func (e *phase54E2E) sentBoth(key string) int {
	n := 0
	for _, env := range []*settingsEnv{e.settingsEnv, e.other} {
		for _, sent := range env.fake.sentTo(e.chat.Id) {
			if strings.Contains(fmt.Sprint(sent.Params["text"]), staffMarker(key)) {
				n++
			}
		}
	}
	return n
}

// logged checks that the step made want records of source and as many posts to the log channel.
func (e *phase54E2E) logged(step, source string, want, postsBefore int) {
	e.t.Helper()
	var rows int64
	err := db.DB.Model(&models.ChatModRecord{}).Where("chat_id = ? AND source = ?", e.chat.Id, source).Count(&rows).Error
	if err != nil {
		e.t.Fatal(err)
	}
	if got := e.logPosts() - postsBefore; rows != int64(want) || got != want {
		e.t.Errorf("%s: records = %d, log posts = %d, want %d of each", step, rows, got, want)
	}
}

func (e *phase54E2E) logPosts() int {
	return len(e.fake.sentTo(e.channel)) + len(e.other.fake.sentTo(e.channel))
}

// press taps, in env's private menu of the owner, the drawn button whose label carries the marker.
func (e *phase54E2E) press(env *settingsEnv, key string) {
	e.t.Helper()
	_, keyboard := env.lastEdit(e.owner.Id, settingsNCMsgID)
	button, ok := settingsButtonByMarker(keyboard, key)
	if !ok {
		e.t.Fatalf("no button %s on %+v", key, keyboard)
	}
	env.pressRaw(settingsPrivateChat(e.owner), e.owner, settingsNCMsgID, button.CallbackData)
}

// open draws the Requirements page in env and presses its Newcomers row.
func (e *phase54E2E) open(env *settingsEnv) {
	e.t.Helper()
	env.pressPrivate(e.owner, settingsNCMsgID, env.privateFields(e.chat.Id, "a", "op", "p", settingsPageMreq))
	e.press(env, "settings_btn_mreq_newcomers")
}

func TestPhase54EndToEnd(t *testing.T) {
	e := newPhase54E2E(t)
	const link = "have a look at https://shop.example/deal"
	old := e.user("Old")

	// The owner turns the rules on with the page's own buttons.
	e.open(e.settingsEnv)
	for _, key := range []string{"settings_nc_rule_links", "settings_btn_nc_repeat", "settings_btn_nc_reaction"} {
		e.press(e.settingsEnv, key)
	}
	want := newcomers.Settings{NoLinks: true, ReactionGuard: true, RepeatAction: newcomers.RepeatDelete}
	if got := settingsNCStored(t, e.chat.Id); got != want {
		t.Fatalf("stored = %+v, want %+v", got, want)
	}

	posts := e.logPosts()

	// Someone who was already there keeps their link; a joiner's goes, with one notice.
	if id := e.say(e.settingsEnv, old, link); e.removed(id) {
		t.Fatal("an existing member's link was removed")
	}
	joiner := e.joiner("Joiner")
	if id := e.say(e.settingsEnv, joiner, link); !e.removed(id) {
		t.Fatal("a newcomer's link stayed")
	}
	if id := e.say(e.other, joiner, link+"?again"); !e.removed(id) {
		t.Fatal("the other instance let a newcomer's link stay")
	}
	if n := e.sentBoth("newcomers_notice_links"); n != 1 {
		t.Fatalf("notices = %d, want 1", n)
	}

	e.logged("newcomer links", modrecords.SourceNewcomer, 2, posts)

	// A day and five messages later the joiner is trusted, and not one message sooner.
	err := db.DB.Model(&models.ChatNewcomer{}).Where("chat_id = ? AND user_id = ?", e.chat.Id, joiner.Id).
		Update("joined_at", time.Now().Add(-25*time.Hour)).Error
	if err != nil {
		t.Fatal(err)
	}
	for i := range newcomers.TrustMessages - 1 {
		e.say(e.settingsEnv, joiner, fmt.Sprintf("hello number %d", i))
	}
	// Each link differs, or the repeat rule would take the third copy.
	if id := e.say(e.other, joiner, link+"?early"); !e.removed(id) {
		t.Fatal("a link stayed before the fifth message")
	}
	e.say(e.settingsEnv, joiner, "the fifth message of mine")
	if id := e.say(e.other, joiner, link+"?late"); e.removed(id) {
		t.Fatal("a trusted member's link was removed")
	}

	posts = e.logPosts()
	// Three accounts post one advertisement, across both instances.
	const ad = "cheap watches for everyone, write to me today"
	var ads []int64
	for i, env := range []*settingsEnv{e.settingsEnv, e.other, e.settingsEnv} {
		ads = append(ads, e.say(env, e.user(fmt.Sprintf("Seller%d", i)), ad))
	}
	for i, id := range ads {
		if !e.removed(id) {
			t.Errorf("copy %d of the advertisement stayed", i)
		}
	}

	e.logged("repeated advertisement", modrecords.SourceRepeat, 3, posts)
	posts = e.logPosts()

	// A newcomer who never wrote and reacts to twenty messages loses the reactions.
	spammer := e.joiner("Reactor")
	for i := range reactionGuardLimit {
		env := []*settingsEnv{e.settingsEnv, e.other}[i%2]
		update := &gotgbot.Update{UpdateId: e.updateID(), MessageReaction: &gotgbot.MessageReactionUpdated{
			Chat: e.chat, MessageId: int64(i + 1), User: &spammer, NewReaction: emojiReactions("👍"),
		}}
		if err := env.dispatcher.ProcessUpdate(env.bot, update, nil); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(e.fake.callsFor("deleteAllMessageReactions")) + len(e.other.fake.callsFor("deleteAllMessageReactions")); n != 1 {
		t.Errorf("reaction removals = %d, want 1", n)
	}

	e.logged("reaction spam", modrecords.SourceReaction, 1, posts)

	// AI only when risky: an existing member's plain text costs nothing, a newcomer's and a risky
	// message are asked once each.
	if err := aispam.SetAISpamEnabled(e.chat.Id, true); err != nil {
		t.Fatal(err)
	}
	e.open(e.settingsEnv)
	e.press(e.settingsEnv, "settings_btn_nc_ai")
	fresh := e.joiner("Fresh")
	for _, c := range []struct {
		name string
		from gotgbot.User
		text string
		want int64
	}{
		{"an existing member's plain text", old, "good morning to all of you here", 0},
		{"a newcomer's plain text", fresh, "nice to meet all of you in this group", 1},
		{"an existing member's link", old, "my page is at https://me.example", 1},
	} {
		before := e.asked.Load()
		e.say(e.other, c.from, c.text)
		if got := e.asked.Load() - before; got != c.want {
			t.Errorf("%s: provider calls = %d, want %d", c.name, got, c.want)
		}
	}

	// A rule turned off on one instance is off on the other at the next message.
	e.open(e.other)
	e.press(e.other, "settings_nc_rule_links")
	if id := e.say(e.settingsEnv, fresh, "a last page: https://last.example"); e.removed(id) {
		t.Error("the link rule still acts after it was turned off")
	}
}
