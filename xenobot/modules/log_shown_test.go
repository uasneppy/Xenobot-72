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

	"github.com/uasneppy/Xenobot-72/xenobot/db/connections"
	"github.com/uasneppy/Xenobot-72/xenobot/db/timezone"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// A command sent in private through a connection, and a button, carry the real account of an admin
// who is anonymous in the group: the post must not name them.
func TestLogNamesNoAnonymousAdminInPrivate(t *testing.T) {
	e := newCommandEnv(t)
	LoadApprovals(e.dispatcher)
	LoadBans(e.dispatcher)
	if err := connections.ConnectId(e.owner.Id, e.chat.Id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connections.DisconnectId(e.owner.Id) })
	id := strconv.FormatInt(e.owner.Id, 10)
	member := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Mia"}
	target := strconv.FormatInt(member.Id, 10)
	setOwner := func(anonymous bool) {
		e.fake.setMember(e.chat.Id, e.owner.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusCreator, Anonymous: anonymous})
		e.fake.setAnonymous(e.owner.Id, anonymous)
		cache.InvalidateAdminCache(e.chat.Id)
	}

	setOwner(true)
	for _, command := range []string{
		"/setflood 8", "/addblacklist spoiler", "/lock sticker", "/approve " + target,
	} {
		t.Run(command, func(t *testing.T) {
			e.t = t
			post := e.onePost(t, func() { e.sendPrivate(e.owner, command) })
			if strings.Contains(post, id) || !strings.Contains(post, "an admin") {
				t.Errorf("post names an anonymous admin:\n%s", post)
			}
		})
	}

	t.Run("a button in the group", func(t *testing.T) {
		e.t = t
		e.sendIn(e.chat, e.admin, "/warn "+target)
		e.posts()
		post := e.onePost(t, e.tap("rmWarn"))
		if strings.Contains(post, id) || !strings.Contains(post, "an admin") {
			t.Errorf("post names an anonymous admin:\n%s", post)
		}
	})

	t.Run("an admin who is not anonymous is named", func(t *testing.T) {
		e.t = t
		setOwner(false)
		post := e.onePost(t, func() { e.sendPrivate(e.owner, "/setflood 7") })
		if !strings.Contains(post, "tg://user?id="+id) || !strings.Contains(post, "#id"+id) {
			t.Errorf("post does not name the admin:\n%s", post)
		}
	})
}

// holdMember keeps getChatMember of one user waiting.
type holdMember struct {
	gotgbot.BotClient
	user    int64
	release chan struct{}
	// answered gets every callback answer; callsFor would wait for the held post.
	answered chan struct{}
}

func (h holdMember) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	if method == "getChatMember" && fmt.Sprint(params["user_id"]) == strconv.FormatInt(h.user, 10) {
		<-h.release
	}
	if method == "answerCallbackQuery" {
		h.answered <- struct{}{}
	}
	return h.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// The live read that names a presser is made with the post: the button does not wait for it.
func TestLogReadsThePresserAfterTheAnswer(t *testing.T) {
	e := newCommandEnv(t)
	e.say("/filter hi one")()
	e.say("/save n1 one")()
	for _, c := range []struct {
		name, card string
		press      func()
	}{
		{"filter overwrite", "/filter hi two", e.tap("filters_overwrite")},
		{"note overwrite", "/save n1 two", e.tap("notes.overwrite")},
		{"language", "", func() {
			e.pressRaw(e.chat, e.owner, e.msgID, encodeCallbackData("change_language", map[string]string{"l": "uk"}))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e.t = t
			if c.card != "" {
				e.say(c.card)()
			}
			cache.LoadAdminCache(e.bot, e.chat.Id)
			before := len(e.posts())
			client, release := e.bot.BotClient, make(chan struct{})
			answered := make(chan struct{}, 8)
			e.bot.BotClient = holdMember{BotClient: client, user: e.owner.Id, release: release, answered: answered}
			done := make(chan struct{})
			go func() {
				defer close(done)
				c.press()
			}()
			select {
			case <-answered:
			case <-time.After(5 * time.Second):
				t.Error("the answer waited for the member read")
			}
			close(release)
			<-done
			raidPosts.wait() // the post reads the bot's client
			e.bot.BotClient = client
			if posts := e.posts()[before:]; len(posts) != 1 || !strings.Contains(posts[0], "tg://user?id="+strconv.FormatInt(e.owner.Id, 10)) {
				t.Errorf("posts = %q", posts)
			}
		})
	}
}

// onSend runs hook before the first message to chat is sent.
type onSend struct {
	gotgbot.BotClient
	chat int64
	hook func()
	once *sync.Once
}

func (o onSend) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	if method == "sendMessage" && fmt.Sprint(params["chat_id"]) == strconv.FormatInt(o.chat, 10) {
		o.once.Do(o.hook)
	}
	return o.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// Another admin's change made while the saved page is being sent is not in this admin's post.
func TestLogTypedReplyIsReadAtTheWrite(t *testing.T) {
	e := newListAuditEnv(t)
	for _, c := range []struct {
		name, reply, want, other string
		add                      []string
		change                   func()
	}{
		{"a value", "+3", "UTC+03:00", "UTC+05:00", []string{"a", "zo"}, func() {
			if err := timezone.Set(context.Background(), e.chat.Id, "UTC+05:00", e.admin.Id); err != nil {
				t.Error(err)
			}
		}},
		{"a list", "mine", "mine", "theirs", []string{"a", "bn"}, func() {
			settingsListSeedBlacklist(t, e.chat.Id, "theirs")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e.t = t
			e.press(c.add...)
			client := e.bot.BotClient
			defer func() { e.bot.BotClient = client }()
			e.bot.BotClient = onSend{BotClient: client, chat: e.owner.Id, hook: c.change, once: &sync.Once{}}
			post := e.onePost(t, func() { sendPrivateMessage(e.settingsEnv, e.owner, gotgbot.Message{Text: c.reply}) })
			if !strings.Contains(post, c.want) || strings.Contains(post, c.other) {
				t.Errorf("post:\n%s", post)
			}
		})
	}
}
