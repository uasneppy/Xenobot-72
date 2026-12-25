//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
)

// Another bot's changes to members are events, capped and summarised; a person's are never.
func TestLogMemberChangesByABotAreCapped(t *testing.T) {
	m := newMemberLog(t)
	ban := func(by gotgbot.User) {
		u := logTestUser("Target")
		m.change(by, gotgbot.ChatMemberMember{User: u}, gotgbot.ChatMemberBanned{User: u}, nil)
	}
	guard := logTestUser("Guard")
	guard.IsBot = true
	for range logEventsPerMinute + 2 {
		ban(guard)
	}
	if posts := m.take(); len(posts) != logEventsPerMinute {
		t.Fatalf("posts for a bot's bans = %d, want %d", len(posts), logEventsPerMinute)
	}
	admin := logTestUser("Admin")
	for range logEventsPerMinute + 2 {
		ban(admin)
	}
	if posts := m.take(); len(posts) != logEventsPerMinute+2 {
		t.Fatalf("posts for an admin's bans = %d, want all", len(posts))
	}
	m.now = m.now.Add(time.Minute)
	ban(guard)
	posts := m.take()
	if len(posts) != 2 || !strings.Contains(posts[0], "#ЩЕ") || !strings.Contains(posts[0], "змін учасників: 2") {
		t.Fatalf("posts = %q", posts)
	}
}

func TestLogRedeliveredMemberChange(t *testing.T) {
	m := newMemberLog(t)
	admin, u := logTestUser("Admin"), logTestUser("Target")
	member := gotgbot.ChatMemberMember{User: u}
	promoted := func(title string) gotgbot.ChatMemberAdministrator {
		return gotgbot.ChatMemberAdministrator{User: u, CustomTitle: title}
	}
	guard := logTestUser("Guard")
	guard.IsBot = true
	for _, c := range []struct {
		name     string
		by       gotgbot.User
		old, new gotgbot.ChatMember
	}{
		{"ban", admin, member, gotgbot.ChatMemberBanned{User: u}},
		{"ban by a bot", guard, member, gotgbot.ChatMemberBanned{User: u, UntilDate: 1798106400}},
		{"mute", admin, member, restricted(u, true, func(r *gotgbot.ChatMemberRestricted) { r.CanSendMessages = false })},
		{"promotion", admin, member, promoted("")},
		{"title", admin, promoted("Old"), promoted("New")},
		{"tag", admin, member, gotgbot.ChatMemberMember{User: u, Tag: "Chef"}},
	} {
		m.change(c.by, c.old, c.new, nil)
		m.change(c.by, c.old, c.new, nil)
		if posts := m.take(); len(posts) != 1 {
			t.Fatalf("%s delivered twice: posts = %q", c.name, posts)
		}
	}
	// Two changes within one second are still two posts.
	m.change(admin, promoted("New"), promoted("A"), nil)
	m.change(admin, promoted("A"), promoted("B"), nil)
	if posts := m.take(); len(posts) != 2 {
		t.Fatalf("two title changes: posts = %q", posts)
	}
}

func TestLogPromotedWhileRestricted(t *testing.T) {
	m := newMemberLog(t)
	admin, u := logTestUser("Admin"), logTestUser("Target")
	muted := restricted(u, true, func(r *gotgbot.ChatMemberRestricted) { r.CanSendMessages = false })
	limited := restricted(u, true, func(r *gotgbot.ChatMemberRestricted) { r.CanSendPolls = false })
	for _, old := range []gotgbot.ChatMember{muted, limited} {
		m.change(admin, old, gotgbot.ChatMemberAdministrator{User: u}, nil)
		logWant(t, m.take(), "#ПІДВИЩЕННЯ")
	}
}

// Past the posts in flight, a join or a leave told by two updates is counted once.
func TestLogOverflowCountsAJoinOnce(t *testing.T) {
	m := newMemberLog(t)
	u := logTestUser("Late")
	m.client.responses["getChatMember"] = []byte(`{"status":"member","user":{"id":1,"first_name":"m"}}`)
	full := func(update *gotgbot.Update) {
		for range logInFlightMax {
			raidPosts.start()
		}
		m.updateID++
		update.UpdateId = m.updateID
		err := m.dispatcher.ProcessUpdate(m.bot, update, nil)
		for range logInFlightMax {
			raidPosts.finish()
		}
		if err != nil {
			t.Fatal(err)
		}
		raidPosts.wait()
	}
	full(&gotgbot.Update{ChatMember: &gotgbot.ChatMemberUpdated{
		Chat: m.chat, From: u, Date: 77, OldChatMember: gotgbot.ChatMemberLeft{User: u}, NewChatMember: gotgbot.ChatMemberMember{User: u},
	}})
	full(&gotgbot.Update{Message: &gotgbot.Message{
		MessageId: 5, Date: 77, Chat: m.chat, From: &u, NewChatMembers: []gotgbot.User{u},
	}})
	full(&gotgbot.Update{ChatMember: &gotgbot.ChatMemberUpdated{
		Chat: m.chat, From: u, Date: 78, OldChatMember: gotgbot.ChatMemberMember{User: u}, NewChatMember: gotgbot.ChatMemberLeft{User: u},
	}})
	full(&gotgbot.Update{Message: &gotgbot.Message{MessageId: 6, Date: 78, Chat: m.chat, From: &u, LeftChatMember: &u}})
	modFlushLogSummaries(context.Background(), m.bot)
	raidPosts.wait()
	posts := m.take()
	if len(posts) != 1 || !strings.Contains(posts[0], "Ще подій: 2 — ") ||
		!strings.Contains(posts[0], "приєднань: 1") || !strings.Contains(posts[0], "виходів: 1") {
		t.Fatalf("posts = %q", posts)
	}
}

// A passive ban and the /fban fan-out tell one group of one ban once; a new ban is told again.
func TestLogOneFedBanIsOnePost(t *testing.T) {
	withRealLocales(t)
	for name, passiveFirst := range map[string]bool{"passive first": true, "fan-out first": false} {
		t.Run(name, func(t *testing.T) {
			withChatRedis(t)
			target := uniquePositiveUserID()
			group, channel, fedID := rulesFedGroup(t, target)
			client := newModuleBotClient()
			bot := newModuleTestBot(client)
			fed := federations.GetFedContext(context.Background(), fedID)
			member := gotgbot.User{Id: target, FirstName: "Sp"}
			passive := func() {
				if err := federationsModule.enforceFedBan(bot, newModuleMessageContext(bot, group, member, "x")); err != ext.ContinueGroups {
					t.Fatal(err)
				}
				raidPosts.wait()
			}
			fanout := func(reason string) {
				runFedFanout(bot, fed, gotgbot.User{Id: fed.OwnerID}, "FBAN", target, applyActiveFban,
					logFedFanout(bot, fed, target, reason, true))
				raidPosts.wait()
			}
			posts := func(want int, step string) {
				t.Helper()
				if got := rulesLogPosts(client.callsFor("sendMessage"), channel, "FEDBAN"); len(got) != want {
					t.Fatalf("%s: %d posts, want %d: %q", step, len(got), want, got)
				}
			}
			if passiveFirst {
				passive()
				fanout("raid <b>")
			} else {
				fanout("raid <b>")
				passive()
			}
			posts(1, "one ban")

			if err := federations.Unfban(fedID, target); err != nil {
				t.Fatal(err)
			}
			if _, _, err := federations.Fban(fedID, target, fed.OwnerID, "raid <b>"); err != nil {
				t.Fatal(err)
			}
			fanout("raid <b>")
			passive()
			posts(2, "banned again")

			if _, _, err := federations.Fban(fedID, target, fed.OwnerID, "another"); err != nil {
				t.Fatal(err)
			}
			fanout("another")
			posts(3, "a new reason")
		})
	}
}

func TestLogRenameStoresTheTitle(t *testing.T) {
	m := newMemberLog(t)
	admin := logTestUser("Admin")
	for _, title := range []string{"Second title", "Third title"} {
		m.service(admin, func(msg *gotgbot.Message) { msg.NewChatTitle = title })
	}
	posts := m.take()
	if len(posts) != 2 || !strings.Contains(strings.Join(posts, "\n"), "<b>• Було:</b> Second title\n<b>• Стало:</b> Third title") {
		t.Fatalf("posts = %q", posts)
	}
}
