//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

// memberLog is a Ukrainian group with a log channel and only the log watchers loaded.
type memberLog struct {
	*modLogSite
	dispatcher *ext.Dispatcher
	updateID   int64
	seen       int
}

func newMemberLog(t *testing.T) *memberLog {
	t.Helper()
	m := &memberLog{modLogSite: newLogSite(t), dispatcher: ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})}
	LoadLogEvents(m.dispatcher)
	m.client.responses["getChatMember"] = json.RawMessage(`{"status":"member","user":{"id":1,"first_name":"m"}}`)
	t.Cleanup(raidPosts.wait)
	return m
}

func (m *memberLog) deliver(u *gotgbot.Update) {
	m.t.Helper()
	m.updateID++
	u.UpdateId = m.updateID
	if err := m.dispatcher.ProcessUpdate(m.bot, u, nil); err != nil {
		m.t.Fatalf("ProcessUpdate: %v", err)
	}
	raidPosts.wait()
}

func (m *memberLog) change(by gotgbot.User, old, new gotgbot.ChatMember, edit func(*gotgbot.ChatMemberUpdated)) {
	m.t.Helper()
	upd := &gotgbot.ChatMemberUpdated{Chat: m.chat, From: by, Date: 1, OldChatMember: old, NewChatMember: new}
	if edit != nil {
		edit(upd)
	}
	m.deliver(&gotgbot.Update{ChatMember: upd})
}

// take returns the posts made since the last take.
func (m *memberLog) take() []string {
	m.t.Helper()
	posts := m.posts()
	out := posts[m.seen:]
	m.seen = len(posts)
	return out
}

func logTestUser(first string) gotgbot.User {
	return gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: first}
}

func logWho(u gotgbot.User) string {
	return fmt.Sprintf(`<a href="tg://user?id=%d">%s</a> [<code>%d</code>]`, u.Id, u.FirstName, u.Id)
}

// logWant fails unless there is exactly one post and it holds every part.
func logWant(t *testing.T, posts []string, parts ...string) string {
	t.Helper()
	if len(posts) != 1 {
		t.Fatalf("posts = %d: %q", len(posts), posts)
	}
	for _, p := range parts {
		if !strings.Contains(posts[0], p) {
			t.Fatalf("post lacks %q:\n%s", p, posts[0])
		}
	}
	return posts[0]
}

func restricted(u gotgbot.User, member bool, set func(*gotgbot.ChatMemberRestricted)) gotgbot.ChatMemberRestricted {
	r := gotgbot.ChatMemberRestricted{
		User: u, IsMember: member, CanSendMessages: true, CanSendAudios: true, CanSendDocuments: true,
		CanSendPhotos: true, CanSendVideos: true, CanSendVideoNotes: true, CanSendVoiceNotes: true,
		CanSendPolls: true, CanSendOtherMessages: true, CanAddWebPagePreviews: true, CanReactToMessages: true,
		CanEditTag: true, CanChangeInfo: true, CanInviteUsers: true, CanPinMessages: true, CanManageTopics: true,
	}
	if set != nil {
		set(&r)
	}
	return r
}

// One change of owner reaches the bot as two chat_member updates and a service message.
func TestLogOwnerChangeIsOnePost(t *testing.T) {
	m := newMemberLog(t)
	for _, serviceFirst := range []bool{false, true} {
		was, now := logTestUser("Was"), logTestUser("Heir")
		members := func() {
			m.change(was, gotgbot.ChatMemberOwner{User: was}, gotgbot.ChatMemberAdministrator{User: was}, nil)
			m.change(was, gotgbot.ChatMemberMember{User: now}, gotgbot.ChatMemberOwner{User: now}, nil)
		}
		service := func() {
			m.service(was, func(msg *gotgbot.Message) { msg.ChatOwnerChanged = &gotgbot.ChatOwnerChanged{NewOwner: now} })
		}
		if serviceFirst {
			service()
			members()
		} else {
			members()
			service()
		}
		logWant(t, m.take(), "👑 #ВЛАСНИК", "Власник змінився", "<b>• Хто:</b> "+logWho(was),
			"<b>• Новий власник:</b> "+logWho(now))
	}
}

func TestLogMemberJoinAndLeave(t *testing.T) {
	m := newMemberLog(t)
	admin := logTestUser("Admin")
	anon := gotgbot.User{Id: lockdownGroupAnonymousBot, IsBot: true, FirstName: "Group"}

	t.Run("by a link", func(t *testing.T) {
		u := logTestUser("Nova")
		u.Username = "nova_person"
		creator := logTestUser("Linker")
		m.change(u, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, func(c *gotgbot.ChatMemberUpdated) {
			c.InviteLink = &gotgbot.ChatInviteLink{InviteLink: "https://t.me/+abc", Name: "Poster <b>", Creator: creator}
		})
		post := logWant(t, m.take(), "➕ #НОВИЙ_УЧАСНИК", "<b>• Хто:</b> <a href=\"https://t.me/nova_person\">Nova</a>",
			"<b>• Юзернейм:</b> @nova_person", "<b>• За посиланням:</b> Poster &lt;b&gt;", logWho(creator),
			fmt.Sprintf("#id%d", u.Id))
		if strings.Contains(post, "Хто додав") || strings.Contains(post, "Хто схвалив") {
			t.Fatalf("self join names no admin:\n%s", post)
		}
	})

	t.Run("an unnamed link is shown as code", func(t *testing.T) {
		u := logTestUser("Lin")
		m.change(u, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, func(c *gotgbot.ChatMemberUpdated) {
			c.InviteLink = &gotgbot.ChatInviteLink{InviteLink: "https://t.me/+xyz"}
		})
		logWant(t, m.take(), "<b>• За посиланням:</b> <code>https://t.me/+xyz</code>")
	})

	t.Run("added by an admin", func(t *testing.T) {
		u := logTestUser("Added")
		m.change(admin, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, nil)
		logWant(t, m.take(), "<b>• Хто додав:</b> "+logWho(admin), fmt.Sprintf("#id%d #id%d", u.Id, admin.Id))
	})

	t.Run("an approved request names the approver", func(t *testing.T) {
		u := logTestUser("Asker")
		m.change(admin, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, func(c *gotgbot.ChatMemberUpdated) {
			c.ViaJoinRequest = true
		})
		logWant(t, m.take(), "<b>• Хто схвалив:</b> "+logWho(admin))
	})

	t.Run("the bot's own approval is logged", func(t *testing.T) {
		u := logTestUser("Auto")
		m.change(m.bot.User, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, func(c *gotgbot.ChatMemberUpdated) {
			c.ViaJoinRequest = true
		})
		logWant(t, m.take(), "#НОВИЙ_УЧАСНИК", "Хто схвалив", fmt.Sprintf("#id%d", m.bot.Id))
	})

	t.Run("an anonymous admin is not named", func(t *testing.T) {
		u := logTestUser("Quiet")
		m.change(anon, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, nil)
		post := logWant(t, m.take(), "<b>• Хто додав:</b> ", "#id"+fmt.Sprint(u.Id))
		if strings.Contains(post, fmt.Sprint(lockdownGroupAnonymousBot)) {
			t.Fatalf("anonymous admin's ID in post:\n%s", post)
		}
	})

	t.Run("a restricted member who comes back joins", func(t *testing.T) {
		u := logTestUser("Back")
		m.change(u, restricted(u, false, nil), restricted(u, true, nil), nil)
		logWant(t, m.take(), "#НОВИЙ_УЧАСНИК")
	})

	t.Run("leaving", func(t *testing.T) {
		u := logTestUser("Gone <i>")
		m.change(u, gotgbot.ChatMemberMember{User: u}, gotgbot.ChatMemberLeft{User: u}, nil)
		logWant(t, m.take(), "➖ #ВИХІД", "Gone &lt;i&gt;</a>", fmt.Sprintf("#id%d", u.Id))
	})

	t.Run("a restricted member leaving", func(t *testing.T) {
		u := logTestUser("Muted")
		m.change(u, restricted(u, true, nil), restricted(u, false, nil), nil)
		logWant(t, m.take(), "#ВИХІД")
	})

	t.Run("the bot itself", func(t *testing.T) {
		m.change(admin, gotgbot.ChatMemberLeft{User: m.bot.User}, gotgbot.ChatMemberMember{User: m.bot.User}, nil)
		if posts := m.take(); len(posts) != 0 {
			t.Fatalf("posts = %q", posts)
		}
	})

	t.Run("a category off posts nothing", func(t *testing.T) {
		if err := logchannels.SetCategory(m.chat.Id, logchannels.CategoryUser, false); err != nil {
			t.Fatal(err)
		}
		u := logTestUser("Silent")
		m.change(u, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, nil)
		if posts := m.take(); len(posts) != 0 {
			t.Fatalf("posts = %q", posts)
		}
	})
}

func TestLogMemberChanges(t *testing.T) {
	m := newMemberLog(t)
	admin := logTestUser("Admin")
	u := logTestUser("Target")
	member := gotgbot.ChatMemberMember{User: u}
	left := gotgbot.ChatMemberLeft{User: u}
	kicked := gotgbot.ChatMemberBanned{User: u}
	adm := func(set func(*gotgbot.ChatMemberAdministrator)) gotgbot.ChatMemberAdministrator {
		a := gotgbot.ChatMemberAdministrator{User: u, CanDeleteMessages: true}
		if set != nil {
			set(&a)
		}
		return a
	}
	who := "<b>• Хто:</b> " + logWho(admin)
	whom := "<b>• Кому:</b> " + logWho(u)
	muted := func(until int64) gotgbot.ChatMemberRestricted {
		return restricted(u, true, func(r *gotgbot.ChatMemberRestricted) { r.CanSendMessages = false; r.UntilDate = until })
	}

	for _, c := range []struct {
		name     string
		old, new gotgbot.ChatMember
		want     []string
		not      []string
	}{
		{"removed", member, left, []string{"👢 #KICK", who, whom}, []string{"#ВИХІД"}},
		{"banned for good", member, kicked, []string{"🚷 #BAN", who, whom, "<b>• До:</b> назавжди"}, nil},
		{"banned for a while", left, gotgbot.ChatMemberBanned{User: u, UntilDate: 1798106400},
			[]string{"#BAN", "<b>• До:</b> 24.12.26, 12:00"}, nil},
		{"ban changed", kicked, gotgbot.ChatMemberBanned{User: u, UntilDate: 1798106400}, []string{"#BAN"}, nil},
		{"unbanned", kicked, left, []string{"🕊 #UNBAN", who, whom}, nil},
		{"muted", member, muted(1798106400), []string{"🔇 #MUTE", whom, "<b>• До:</b> 24.12.26, 12:00"}, nil},
		{"unmuted", muted(0), member, []string{"🔊 #UNMUTE", who, whom}, []string{"До:"}},
		{"rights", member, restricted(u, true, func(r *gotgbot.ChatMemberRestricted) {
			r.CanSendPhotos, r.CanSendPolls = false, false
		}), []string{"⛔ #RESTRICT", "<b>• Забрано:</b> Надсилання фото, Надсилання опитувань"}, []string{"Надано"}},
		{"rights back", restricted(u, true, func(r *gotgbot.ChatMemberRestricted) { r.CanSendPhotos = false }),
			restricted(u, true, nil), []string{"#RESTRICT", "<b>• Надано:</b> Надсилання фото"}, []string{"Забрано"}},
		{"promoted", member, adm(func(a *gotgbot.ChatMemberAdministrator) { a.CanRestrictMembers = true; a.CustomTitle = "Mod" }),
			[]string{"⭐ #ПІДВИЩЕННЯ", who, whom, "<b>• Надано:</b> Видалення повідомлень, Блокування учасників",
				"<b>• Посада:</b> Mod"}, []string{"Стало"}},
		{"demoted", adm(nil), member, []string{"🔻 #ПОНИЖЕННЯ", who, whom}, nil},
		{"admin rights", adm(nil), adm(func(a *gotgbot.ChatMemberAdministrator) {
			a.CanDeleteMessages, a.CanPinMessages = false, true
		}), []string{"🛠 #ПРАВА_АДМІНА", "<b>• Надано:</b> Закріплення повідомлень", "<b>• Забрано:</b> Видалення повідомлень"}, nil},
		{"admin title", adm(func(a *gotgbot.ChatMemberAdministrator) { a.CustomTitle = "Old" }),
			adm(func(a *gotgbot.ChatMemberAdministrator) { a.CustomTitle = "New <b>" }),
			[]string{"🏅 #ПОСАДА", "<b>• Було:</b> Old", "<b>• Стало:</b> New &lt;b&gt;"}, nil},
		{"new owner", member, gotgbot.ChatMemberOwner{User: u}, []string{"👑 #ВЛАСНИК", "Власник змінився", who,
			"<b>• Новий власник:</b> " + logWho(u)}, []string{"#ПІДВИЩЕННЯ", "Кому", "Стало"}},
		{"tag set by an admin", member, gotgbot.ChatMemberMember{User: u, Tag: "Chef <3"},
			[]string{"🏷 #ТЕГ", who, whom, "<b>• Тег:</b> Chef &lt;3"}, nil},
		{"tag removed", gotgbot.ChatMemberMember{User: u, Tag: "Chef"}, member,
			[]string{"#ТЕГ", "<b>• Було:</b> Chef", "<b>• Тег:</b> прибрано"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			m.take()
			m.change(admin, c.old, c.new, nil)
			post := logWant(t, m.take(), c.want...)
			for _, n := range c.not {
				if strings.Contains(post, n) {
					t.Fatalf("post has %q:\n%s", n, post)
				}
			}
		})
	}

	t.Run("an old owner who stays is told by the new owner's post", func(t *testing.T) {
		m.take()
		m.change(admin, gotgbot.ChatMemberOwner{User: u}, adm(nil), nil)
		if posts := m.take(); len(posts) != 0 {
			t.Fatalf("posts = %q", posts)
		}
	})

	t.Run("an old owner who is gone is still said", func(t *testing.T) {
		m.take()
		m.change(u, gotgbot.ChatMemberOwner{User: u}, gotgbot.ChatMemberLeft{User: u}, nil)
		posts := strings.Join(m.take(), "\n")
		if !strings.Contains(posts, "більше не власник") || !strings.Contains(posts, "#ВИХІД") {
			t.Fatalf("posts:\n%s", posts)
		}
	})

	t.Run("a member's own tag is a member event", func(t *testing.T) {
		m.change(u, member, gotgbot.ChatMemberMember{User: u, Tag: "Mine"}, nil)
		post := logWant(t, m.take(), "#ТЕГ", "<b>• Тег:</b> Mine")
		if strings.Contains(post, "Кому") {
			t.Fatalf("own tag:\n%s", post)
		}
	})

	t.Run("nothing to print", func(t *testing.T) {
		m.change(admin, adm(nil), adm(func(a *gotgbot.ChatMemberAdministrator) { a.IsAnonymous, a.CanBeEdited = true, true }), nil)
		m.change(admin, member, gotgbot.ChatMemberMember{User: u, UntilDate: 1798106400}, nil)
		m.change(admin, restricted(u, true, nil), restricted(u, true, nil), nil)
		if posts := m.take(); len(posts) != 0 {
			t.Fatalf("posts = %q", posts)
		}
	})

	t.Run("an anonymous admin who bans is not named", func(t *testing.T) {
		m.change(gotgbot.User{Id: lockdownGroupAnonymousBot, IsBot: true, FirstName: "Group"}, member, kicked, nil)
		post := logWant(t, m.take(), "#BAN", "<b>• Хто:</b> ", fmt.Sprintf("#id%d", u.Id))
		if strings.Contains(post, fmt.Sprint(lockdownGroupAnonymousBot)) || strings.Contains(post, "Group</a>") {
			t.Fatalf("anonymous admin named:\n%s", post)
		}
	})

	t.Run("an anonymous admin named by their own account is hidden", func(t *testing.T) {
		hidden := gotgbot.User{Id: 777000, FirstName: "Secret"}
		m.bot.BotClient = anonAdminClient{m.client}
		defer func() { m.bot.BotClient = m.client }()
		m.change(hidden, member, kicked, nil)
		m.change(hidden, member, gotgbot.ChatMemberMember{User: u, Tag: "t"}, nil)
		joiner := logTestUser("Brought")
		m.change(hidden, gotgbot.ChatMemberLeft{User: joiner}, gotgbot.ChatMemberMember{User: joiner}, nil)
		for _, request := range []bool{false, true} {
			guest := logTestUser("Linked")
			link := &gotgbot.ChatInviteLink{InviteLink: "https://t.me/+a", Name: "Hall", Creator: hidden}
			if request {
				m.deliver(&gotgbot.Update{ChatJoinRequest: &gotgbot.ChatJoinRequest{Chat: m.chat, From: guest, InviteLink: link}})
				continue
			}
			m.change(guest, gotgbot.ChatMemberLeft{User: guest}, gotgbot.ChatMemberMember{User: guest},
				func(c *gotgbot.ChatMemberUpdated) { c.InviteLink = link })
		}
		posts := m.take()
		if len(posts) != 5 {
			t.Fatalf("posts = %q", posts)
		}
		for _, p := range posts {
			if strings.Contains(p, "777000") || strings.Contains(p, "Secret") {
				t.Fatalf("anonymous admin named:\n%s", p)
			}
		}
	})

	t.Run("another bot shows as a bot", func(t *testing.T) {
		other := gotgbot.User{Id: uniqueLinkOwnerID(), IsBot: true, FirstName: "Other"}
		m.change(other, member, kicked, nil)
		logWant(t, m.take(), "#BAN", logWho(other)+" 🤖")
	})

	t.Run("this bot's own actions post nothing", func(t *testing.T) {
		for _, c := range [][2]gotgbot.ChatMember{
			{member, kicked}, {member, left}, {kicked, left}, {member, muted(0)}, {muted(0), member},
			{member, adm(nil)}, {member, gotgbot.ChatMemberMember{User: u, Tag: "t"}},
		} {
			m.change(m.bot.User, c[0], c[1], nil)
		}
		if posts := m.take(); len(posts) != 0 {
			t.Fatalf("posts = %q", posts)
		}
	})
}

// botMemberClient answers that the bot is a plain member.
type botMemberClient struct{ *moduleBotClient }

func (c botMemberClient) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	if method == "getChatMember" && fmt.Sprint(params["user_id"]) == "999" {
		return json.RawMessage(`{"status":"member","user":{"id":999,"is_bot":true,"first_name":"X"}}`), nil
	}
	return c.moduleBotClient.RequestWithContext(ctx, token, method, params, opts)
}

func (m *memberLog) notAdmin() { m.bot.BotClient = botMemberClient{m.client} }

func (m *memberLog) service(from gotgbot.User, edit func(*gotgbot.Message)) {
	m.t.Helper()
	msg := &gotgbot.Message{MessageId: 555, Date: 1, Chat: m.chat, From: &from}
	edit(msg)
	m.deliver(&gotgbot.Update{Message: msg})
}

func TestLogJoinByServiceMessage(t *testing.T) {
	m := newMemberLog(t)
	admin := logTestUser("Admin")
	link := `<a href="` + showsUpJumpURL(m.chat.Id, 555) + `">`

	t.Run("an administrator bot posts nothing from the service message", func(t *testing.T) {
		u := logTestUser("A")
		m.service(u, func(msg *gotgbot.Message) { msg.NewChatMembers = []gotgbot.User{u} })
		m.service(u, func(msg *gotgbot.Message) { msg.LeftChatMember = &u })
		if posts := m.take(); len(posts) != 0 {
			t.Fatalf("posts = %q", posts)
		}
	})

	t.Run("one post for both updates in either order", func(t *testing.T) {
		for _, serviceFirst := range []bool{true, false} {
			u := logTestUser("Both")
			cm := func() { m.change(u, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, nil) }
			sm := func() { m.service(u, func(msg *gotgbot.Message) { msg.NewChatMembers = []gotgbot.User{u} }) }
			if serviceFirst {
				sm()
				cm()
			} else {
				cm()
				sm()
			}
			logWant(t, m.take(), "#НОВИЙ_УЧАСНИК", fmt.Sprintf("#id%d", u.Id))
		}
	})

	t.Run("the same update twice posts once", func(t *testing.T) {
		u := logTestUser("Twice")
		for range 2 {
			m.change(u, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, nil)
		}
		logWant(t, m.take(), "#НОВИЙ_УЧАСНИК")
	})

	t.Run("not an administrator", func(t *testing.T) {
		m.notAdmin()
		u := logTestUser("Guest")
		v := logTestUser("Friend")
		m.service(admin, func(msg *gotgbot.Message) { msg.NewChatMembers = []gotgbot.User{u, v} })
		posts := m.take()
		if len(posts) != 2 {
			t.Fatalf("posts = %q", posts)
		}
		for _, p := range posts {
			if !strings.Contains(p, "<b>• Хто додав:</b> "+logWho(admin)) || !strings.Contains(p, link) {
				t.Fatalf("post:\n%s", p)
			}
		}
		m.service(u, func(msg *gotgbot.Message) { msg.LeftChatMember = &u })
		logWant(t, m.take(), "#ВИХІД", link)
		m.service(admin, func(msg *gotgbot.Message) { msg.LeftChatMember = &v })
		logWant(t, m.take(), "#KICK", logWho(admin), logWho(v))
	})

	t.Run("an anonymous admin added them", func(t *testing.T) {
		m.notAdmin()
		u := logTestUser("Hidden")
		m.service(gotgbot.User{Id: lockdownGroupAnonymousBot, IsBot: true, FirstName: "Group"}, func(msg *gotgbot.Message) {
			msg.SenderChat = &m.chat
			msg.NewChatMembers = []gotgbot.User{u}
		})
		post := logWant(t, m.take(), "<b>• Хто додав:</b> ")
		if strings.Contains(post, fmt.Sprint(lockdownGroupAnonymousBot)) {
			t.Fatalf("post:\n%s", post)
		}
	})
}

// A claim is for one update's date: a redelivery is ignored, a real rejoin is not.
func TestLogRejoinWithinAMinute(t *testing.T) {
	m := newMemberLog(t)
	u := logTestUser("Tester")
	at := func(date int64) func(*gotgbot.ChatMemberUpdated) {
		return func(c *gotgbot.ChatMemberUpdated) { c.Date = date }
	}
	out, in := gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}
	m.change(u, out, in, at(100))
	m.change(u, in, out, at(110))
	m.change(u, out, in, at(120))
	posts := m.take()
	if len(posts) != 3 || !strings.Contains(posts[2], "#НОВИЙ_УЧАСНИК") {
		t.Fatalf("posts = %q", posts)
	}
	m.change(u, out, in, at(120))
	if posts := m.take(); len(posts) != 0 {
		t.Fatalf("redelivery posted %q", posts)
	}

	m.notAdmin()
	service := func(date int64, edit func(*gotgbot.Message)) {
		m.service(u, func(msg *gotgbot.Message) { msg.Date = date; edit(msg) })
	}
	join := func(msg *gotgbot.Message) { msg.NewChatMembers = []gotgbot.User{u} }
	service(200, join)
	service(210, func(msg *gotgbot.Message) { msg.LeftChatMember = &u })
	service(220, join)
	service(220, join)
	if posts := m.take(); len(posts) != 3 {
		t.Fatalf("service posts = %q", posts)
	}
}

// Nobody lifts their own restriction, and a removal is no unmute.
func TestLogMutedMemberGoing(t *testing.T) {
	m := newMemberLog(t)
	admin := logTestUser("Admin")
	for _, c := range []struct {
		name string
		self bool
		want string
	}{{"leaves", true, "#ВИХІД"}, {"is removed", false, "#KICK"}} {
		t.Run(c.name, func(t *testing.T) {
			u := logTestUser("Muted")
			by := admin
			if c.self {
				by = u
			}
			old := restricted(u, true, func(r *gotgbot.ChatMemberRestricted) { r.CanSendMessages = false })
			m.change(by, old, gotgbot.ChatMemberLeft{User: u}, nil)
			logWant(t, m.take(), c.want)
		})
	}
}

// deadlineMemberClient notes whether each getChatMember had a deadline.
type deadlineMemberClient struct {
	*moduleBotClient
	bounded *[]bool
}

func (c deadlineMemberClient) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	if method == "getChatMember" {
		_, ok := ctx.Deadline()
		*c.bounded = append(*c.bounded, ok)
	}
	return c.moduleBotClient.RequestWithContext(ctx, token, method, params, opts)
}

func TestLogShownActorIsBounded(t *testing.T) {
	m := newMemberLog(t)
	var bounded []bool
	m.bot.BotClient = deadlineMemberClient{m.client, &bounded}
	admin := logTestUser("Admin")
	if by := logShownActor(m.bot, m.chat.Id, logActorFrom(admin)); by.Anonymous {
		t.Fatal("hidden")
	}
	if len(bounded) != 1 || !bounded[0] {
		t.Fatalf("getChatMember with a deadline = %v", bounded)
	}
}

func TestLogJoinClaimWithoutRedis(t *testing.T) {
	m := newMemberLog(t)
	mreqSwap(t, &modLogRedis, func() *redis.Client { return nil })
	u := logTestUser("Lonely")
	for range 2 {
		m.change(u, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, nil)
	}
	logWant(t, m.take(), "#НОВИЙ_УЧАСНИК")
}

func TestLogJoinRaid(t *testing.T) {
	m := newMemberLog(t)
	for range 30 {
		u := logTestUser("Raider")
		m.change(u, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, nil)
	}
	if posts := m.take(); len(posts) != logEventsPerMinute {
		t.Fatalf("posts = %d, want %d", len(posts), logEventsPerMinute)
	}
	m.now = m.now.Add(time.Minute)
	u := logTestUser("Next")
	m.change(u, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, nil)
	posts := m.take()
	if len(posts) != 2 || !strings.Contains(posts[0], "#ЩЕ") || !strings.Contains(posts[0], "20 ") {
		t.Fatalf("posts = %q", posts)
	}
}

func TestLogJoinRequest(t *testing.T) {
	m := newMemberLog(t)
	u := logTestUser("Petitioner")
	u.Username = "petitioner"
	m.deliver(&gotgbot.Update{ChatJoinRequest: &gotgbot.ChatJoinRequest{
		Chat: m.chat, From: u, Date: 1, Bio: "<b>" + strings.Repeat("я", 400),
		InviteLink: &gotgbot.ChatInviteLink{InviteLink: "https://t.me/+q", Name: "Door"},
	}})
	post := logWant(t, m.take(), "📨 #ЗАЯВКА", "<b>• Юзернейм:</b> @petitioner", "<b>• Про себе:</b> &lt;b&gt;яяя",
		"<b>• За посиланням:</b> Door", fmt.Sprintf("#id%d", u.Id))
	if strings.Contains(post, strings.Repeat("я", 300)) {
		t.Fatalf("bio is not cut:\n%s", post)
	}
}

// A panic while reading an update is recovered and the next group still sees it.
func TestLogWatcherPanicKeepsTheUpdate(t *testing.T) {
	m := newMemberLog(t)
	var seen []int64
	m.dispatcher.AddHandlerToGroup(chatMemberRecorder{seen: &seen}, chatLogGroup)
	m.deliver(&gotgbot.Update{ChatMember: &gotgbot.ChatMemberUpdated{Chat: m.chat}})
	if len(seen) != 1 {
		t.Fatalf("the next group saw %v", seen)
	}
}

type chatMemberRecorder struct{ seen *[]int64 }

func (chatMemberRecorder) Name() string { return "chat-member-recorder" }
func (chatMemberRecorder) CheckUpdate(_ *gotgbot.Bot, ctx *ext.Context) bool {
	return ctx.ChatMember != nil
}
func (r chatMemberRecorder) HandleUpdate(_ *gotgbot.Bot, ctx *ext.Context) error {
	*r.seen = append(*r.seen, ctx.UpdateId)
	return nil
}

func TestLogJoinDecisionButtons(t *testing.T) {
	m := newMemberLog(t)
	admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	u := logTestUser("Petitioner")
	m.client.responses["getChat"] = json.RawMessage(
		fmt.Sprintf(`{"id":%d,"type":"private","first_name":"Petitioner"}`, u.Id))

	press := func(action string) {
		t.Helper()
		data := encodeCallbackData("join_request", map[string]string{"a": action, "u": fmt.Sprint(u.Id)})
		if err := greetingsModule.joinRequestHandler(m.bot, newModuleCallbackContext(m.bot, m.chat, admin, data)); err != ext.EndGroups {
			t.Fatalf("press: %v", err)
		}
		raidPosts.wait()
	}

	press("decline")
	logWant(t, m.take(), "✖️ #ЗАЯВКУ_ВІДХИЛЕНО", "<b>• Хто:</b> "+logWho(admin), "<b>• Кому:</b> "+logWho(u))
	press("accept")
	logWant(t, m.take(), "✅ #ЗАЯВКУ_СХВАЛЕНО", logWho(admin), logWho(u))

	t.Run("an anonymous admin is not named", func(t *testing.T) {
		m.bot.BotClient = anonAdminClient{m.client}
		press("decline")
		post := logWant(t, m.take(), "#ЗАЯВКУ_ВІДХИЛЕНО")
		if strings.Contains(post, "777000") {
			t.Fatalf("anonymous admin named:\n%s", post)
		}
	})

	t.Run("a request that is gone posts nothing", func(t *testing.T) {
		m.client.errors = map[string]error{"declineChatJoinRequest": &gotgbot.TelegramError{
			Code: 400, Description: "Bad Request: HIDE_REQUESTER_MISSING",
		}}
		press("decline")
		if posts := m.take(); len(posts) != 0 {
			t.Fatalf("posts = %q", posts)
		}
	})
}

// anonAdminClient answers that 777000 is an anonymous administrator.
type anonAdminClient struct{ *moduleBotClient }

func (c anonAdminClient) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	if method == "getChatMember" && fmt.Sprint(params["user_id"]) == "777000" {
		return json.RawMessage(`{"status":"creator","is_anonymous":true,"user":{"id":777000,"is_bot":false,"first_name":"T"}}`), nil
	}
	return c.moduleBotClient.RequestWithContext(ctx, token, method, params, opts)
}
