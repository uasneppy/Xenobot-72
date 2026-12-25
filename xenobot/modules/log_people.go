package modules

import (
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

// How a log post names people and chats. Every name is stripped of bidirectional controls, cut and
// escaped before it is put into the post.

// logUsernameRe is what may follow https://t.me/ in a link; anything else is never linked.
var logUsernameRe = regexp.MustCompile(`^[A-Za-z0-9_]{4,32}$`)

// logClean is s on one line, without bidirectional controls, at most runes long, a cut one ending "…".
func logClean(s string, runes int) string {
	s = strings.Join(strings.Fields(memberReqStripBidi(s)), " ")
	if r := []rune(s); len(r) > runes && runes > 0 {
		return strings.TrimSpace(string(r[:runes-1])) + "…"
	}
	return s
}

// logText is logClean, escaped.
func logText(s string, runes int) string { return html.EscapeString(logClean(s, runes)) }

func logCode(id int64) string { return "<code>" + strconv.FormatInt(id, 10) + "</code>" }

func logUser(u *gotgbot.User) string {
	if u == nil {
		return ""
	}
	out := logNamed(u.Id, formatting.GetFullName(u.FirstName, u.LastName), u.Username)
	if u.IsBot {
		out += " 🤖"
	}
	return out
}

// logNamed is a person as a link to their profile, then the ID; the ID alone when no name shows.
// A negative ID is a chat that posted as a sender, named as a chat.
func logNamed(id int64, name, username string) string {
	if id < 0 {
		return logChatName(id, name, username)
	}
	if memberReqBlank(logClean(name, memberReqNameCap)) {
		return logCode(id)
	}
	url := "tg://user?id=" + strconv.FormatInt(id, 10)
	if logUsernameRe.MatchString(username) {
		url = "https://t.me/" + username
	}
	return `<a href="` + url + `">` + logText(name, memberReqNameCap) + "</a> [" + logCode(id) + "]"
}

// logChatName is a group or channel by its title, linked when it is public, then the ID.
func logChatName(id int64, title, username string) string {
	if memberReqBlank(logClean(title, memberReqNameCap)) {
		return logCode(id)
	}
	name := logText(title, memberReqNameCap)
	if logUsernameRe.MatchString(username) {
		name = `<a href="https://t.me/` + username + `">` + name + "</a>"
	}
	return name + " [" + logCode(id) + "]"
}

// logActor is who did something. An anonymous admin is never named.
type logActor struct {
	User      *gotgbot.User
	Anonymous bool
	// Unchecked is an account from an update that names an anonymous admin like anybody else: a
	// command in the bot's private chat, or a button. The post passes it through logView.checked.
	Unchecked bool
	// ask finds a button's presser where the post is built; until then the actor names nobody.
	ask func() logActor
}

// logShownIn is the logView.shown of a post about chatID.
func logShownIn(b *gotgbot.Bot, chatID int64) func(logActor) logActor {
	return func(a logActor) logActor { return logShownActor(b, chatID, a) }
}

// logActorOf is the actor of a command or a button press by u: actorIsAnonymous(ctx) or the Group
// Anonymous Bot is an anonymous admin.
func logActorOf(ctx *ext.Context, u *gotgbot.User) logActor {
	if actorIsAnonymous(ctx) || (u != nil && u.Id == lockdownGroupAnonymousBot) {
		return logActor{Anonymous: true}
	}
	return logActor{User: u, Unchecked: updateShowsAccount(ctx)}
}

// updateShowsAccount reads the update's own message: handlers point ctx.EffectiveChat at a
// connected group.
func updateShowsAccount(ctx *ext.Context) bool {
	if ctx == nil || ctx.Update == nil {
		return false
	}
	return ctx.CallbackQuery != nil || ctx.Message != nil && ctx.Message.Chat.Type == "private"
}

// logActorFrom is the actor of an update that names its performer.
func logActorFrom(u gotgbot.User) logActor {
	return logActorOf(nil, &u)
}

func (a logActor) html(v logView) string {
	if a.Anonymous {
		return html.EscapeString(logWord(v.Tr, "eventmsg_admin_anon", nil))
	}
	return logUser(a.User)
}

// id is 0 for an anonymous admin or nobody, so no post can link to their account.
func (a logActor) id() int64 {
	if a.Anonymous || a.User == nil {
		return 0
	}
	return a.User.Id
}
