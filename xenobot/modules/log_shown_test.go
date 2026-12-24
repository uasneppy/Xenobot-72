//go:build testtools

package modules

import (
	"strconv"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/connections"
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
