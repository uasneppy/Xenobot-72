package modules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html"
	"slices"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// What the log says about a group's members: joins, leaves, join requests and everything an admin
// does to one of them in Telegram itself. The bot's own actions are logged where it makes them, so
// an update this bot caused is dropped, except a join it approved. An update never says that a
// performer or a member is anonymous.

const (
	logBioRunes   = 300
	logTitleRunes = 64
	logLinkRunes  = 128
)

func init() {
	logWatchers = append(logWatchers,
		handlers.NewChatMember(nil, logOnChatMember),
		handlers.NewChatJoinRequest(nil, logOnJoinRequest),
		handlers.NewMessage(logMembershipMessage, logOnMembershipMessage).SetAllowBot(true),
	)
}

// logShownActor is by, unnamed when the group's records say they are an anonymous admin: an update
// or a button press can name one by their own account. An answer that cannot be had hides them too.
// It may ask Telegram, so it runs only where a post is built.
func logShownActor(b *gotgbot.Bot, chatID int64, by logActor) logActor {
	if by.User == nil || by.User.IsBot {
		return by
	}
	found, member := cache.GetAdminCacheUser(chatID, by.User.Id)
	if !found {
		ctx, cancel := context.WithTimeout(context.Background(), logStepTimeout)
		defer cancel()
		live, err := b.GetChatMemberWithContext(ctx, chatID, by.User.Id, nil)
		if err != nil {
			return logActor{Anonymous: true}
		}
		member = live.MergeChatMember()
	}
	if member.IsAnonymous {
		return logActor{Anonymous: true}
	}
	return by
}

// logMemberChange is one chat_member update, copied out of it.
type logMemberChange struct {
	bot      *gotgbot.Bot
	chat     gotgbot.Chat
	old, now gotgbot.MergedChatMember
	by       logActor
	date     int64
	// self is true when the member did it themselves; ours when this bot did.
	self, ours bool
}

func logInGroup(m gotgbot.MergedChatMember) bool {
	switch m.Status {
	case "creator", "administrator", "member":
		return true
	case "restricted":
		return m.IsMember
	}
	return false
}

func logOnChatMember(b *gotgbot.Bot, ctx *ext.Context) (err error) {
	err = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("logOnChatMember", "LogEvents")

	upd := ctx.ChatMember
	if !logGroupChat(upd.Chat) {
		return err
	}
	c := logMemberChange{
		bot: b, chat: upd.Chat, by: logActorFrom(upd.From), ours: upd.From.Id == b.Id, date: upd.Date,
		old: upd.OldChatMember.MergeChatMember(), now: upd.NewChatMember.MergeChatMember(),
	}
	c.self = upd.From.Id == c.now.User.Id
	// The bot's own place in a group is the group's news, not a member's.
	if c.now.User.Id == b.Id {
		return err
	}
	joined := !logInGroup(c.old) && logInGroup(c.now)
	if joined {
		c.join(upd)
	}
	if c.ours {
		return err
	}
	c.removal()
	// Nobody restricts or unrestricts themself, and a removal lifts nothing.
	// A new administrator's post says it all: a promotion lifts what restricted them.
	promoted := c.now.Status == "administrator" || c.now.Status == "creator"
	if !c.self && !promoted && (c.now.Status != "left" || !logInGroup(c.old)) {
		c.restriction()
	}
	c.role()
	c.tag()
	return err
}

// send posts one thing an update says was done to the member, once however often it is delivered. A
// person's act is never capped; another bot's is an event, so a raid it answers cannot fill the channel.
func (c logMemberChange) send(tag string, build func(logView) logPost) {
	// Two changes of one second differ in what they say, so both are posted.
	data, _ := json.Marshal([]any{c.old, c.now, c.by.id()})
	sum := sha256.Sum256(data)
	what := "member:" + tag + ":" + hex.EncodeToString(sum[:8])
	chat, userID, date := c.chat, c.now.User.Id, c.date
	first := func(ctx context.Context) bool { return logClaim(ctx, what, chat.Id, userID, date) }
	if c.by.User == nil || !c.by.User.IsBot {
		logActionIf(c.bot, &chat, logchannels.CategoryAdmin, first, build)
		return
	}
	logLater(chat, logchannels.CategoryAdmin, logKindMember, func(ctx context.Context) {
		if first(ctx) {
			logEvent(c.bot, &chat, logchannels.CategoryAdmin, logKindMember, build)
		}
	})
}

// post is an admin's action on the member.
func (c logMemberChange) post(icon, tag string, lines ...func(logView) logLine) {
	user, by := c.now.User, c.by
	c.send(tag, func(v logView) logPost {
		return c.postOf(v, icon, tag, logShownActor(c.bot, c.chat.Id, by), user, lines)
	})
}

func (c logMemberChange) postOf(
	v logView, icon, tag string, by logActor, user gotgbot.User, lines []func(logView) logLine,
) logPost {
	p := logPost{Icon: icon, Tag: tag, IDs: []int64{user.Id, by.id()}, Lines: []logLine{
		{"log_l_who", by.html(v)}, {"log_l_whom", logUser(&user)},
	}}
	for _, line := range lines {
		p.Lines = append(p.Lines, line(v))
	}
	return p
}

// removal is a ban, a removal, a leave or an unban.
func (c logMemberChange) removal() {
	old, now := c.old, c.now
	switch {
	case now.Status == "kicked":
		if old.Status != "kicked" || old.UntilDate != now.UntilDate {
			c.post("🚷", "BAN", logUntilLine(now.UntilDate))
		}
	case logInGroup(old) && !logInGroup(now):
		if c.self {
			logLeave(c.bot, c.chat, now.User, c.date, "", nil)
			return
		}
		c.post("👢", "KICK")
	case old.Status == "kicked" && !logInGroup(now):
		c.post("🕊", "UNBAN")
	}
}

func logUntilLine(until int64) func(logView) logLine {
	return func(v logView) logLine {
		if until == 0 {
			return logLine{"log_l_until", html.EscapeString(logWord(v.Tr, "log_w_forever", nil))}
		}
		return logLine{"log_l_until", v.time(time.Unix(until, 0))}
	}
}

// restriction is a change of what a member may do: a mute, an unmute or other rights.
func (c logMemberChange) restriction() {
	old, now := c.old, c.now
	if now.Status == "kicked" || (old.Status != "restricted" && now.Status != "restricted") {
		return
	}
	// Anyone who is not restricted may do everything a restriction can take.
	may := func(m gotgbot.MergedChatMember) func(logRight) bool {
		return func(r logRight) bool { return m.Status != "restricted" || r.Get(m) }
	}
	granted, taken := logRightsDiff(logMemberRights, may(old), may(now))
	var until []func(logView) logLine
	if now.Status == "restricted" {
		until = append(until, logUntilLine(now.UntilDate))
	}
	couldSend, canSend := may(old)(logMemberRights[0]), may(now)(logMemberRights[0])
	untilChanged := old.Status == "restricted" && now.Status == "restricted" && old.UntilDate != now.UntilDate
	switch {
	case couldSend && !canSend, !canSend && untilChanged:
		c.post("🔇", "MUTE", logUntilLine(now.UntilDate))
	case !couldSend && canSend:
		c.post("🔊", "UNMUTE")
	case len(granted)+len(taken) > 0:
		c.post("⛔", "RESTRICT", append(logRightLines(granted, taken), until...)...)
	case untilChanged:
		c.post("⛔", "RESTRICT", until...)
	}
}

// role is a promotion, a demotion, a change of an admin's rights or title, or a change of owner.
func (c logMemberChange) role() {
	old, now := c.old, c.now
	wasAdmin, isAdmin := old.Status == "administrator", now.Status == "administrator"
	switch {
	case (old.Status == "creator") != (now.Status == "creator"):
		// An old owner who stays is told by the new owner's post.
		switch {
		case now.Status == "creator":
			c.newOwner()
		case !logInGroup(now):
			c.post("👑", "log_t_owner", func(v logView) logLine {
				return logLine{"log_l_now", html.EscapeString(logWord(v.Tr, "log_w_not_owner", nil))}
			})
		}
	case !wasAdmin && isAdmin:
		c.post("⭐", "log_t_promoted", c.adminLines()...)
	case wasAdmin && !isAdmin:
		// A demoted admin who is out of the group is a removal or a leave.
		if logInGroup(now) {
			c.post("🔻", "log_t_demoted")
		}
	case wasAdmin && isAdmin:
		c.adminRights()
		c.adminTitle()
	case old.Status == "creator":
		c.adminTitle()
	}
}

// newOwner posts what the service message of a change of owner says, unless that one was first.
func (c logMemberChange) newOwner() {
	note, by := logOwnerNote("log_w_owner_changed", &c.now.User), c.by
	logOwnerOnce(c.chat, logchannels.CategoryAdmin, note.newOwner, func() {
		logAction(c.bot, &c.chat, logchannels.CategoryAdmin, func(v logView) logPost {
			shown := logShownActor(c.bot, c.chat.Id, by)
			return note.post(v, "", func(logView) (string, int64) { return shown.html(v), shown.id() })
		})
	})
}

// logOwnerOnce runs post once for a new owner, whose change is told by a chat_member update and by
// a service message.
func logOwnerOnce(chat gotgbot.Chat, category string, owner int64, post func()) {
	logLater(chat, category, logKindAuthority, func(ctx context.Context) {
		if logClaim(ctx, "owner", chat.Id, owner, 0) {
			post()
		}
	})
}

// logRightLines are the rights given and the rights taken; a list with none is left out.
func logRightLines(granted, taken []string) []func(logView) logLine {
	return []func(logView) logLine{
		func(v logView) logLine { return logLine{"log_l_right_on", logRightsList(v, granted)} },
		func(v logView) logLine { return logLine{"log_l_right_off", logRightsList(v, taken)} },
	}
}

// adminLines are the rights granted to a new admin and their title.
func (c logMemberChange) adminLines() []func(logView) logLine {
	now := c.now
	granted, _ := logRightsDiff(logAdminRights,
		func(logRight) bool { return false }, func(r logRight) bool { return r.Get(now) })
	return append(logRightLines(granted, nil),
		func(logView) logLine { return logLine{"log_l_admin_title", logText(now.CustomTitle, logTitleRunes)} })
}

func (c logMemberChange) adminRights() {
	old, now := c.old, c.now
	granted, taken := logRightsDiff(logAdminRights,
		func(r logRight) bool { return r.Get(old) }, func(r logRight) bool { return r.Get(now) })
	if len(granted)+len(taken) == 0 {
		return
	}
	c.post("🛠", "log_t_admin_rights", logRightLines(granted, taken)...)
}

func (c logMemberChange) adminTitle() {
	was, now := c.old.CustomTitle, c.now.CustomTitle
	if was == now {
		return
	}
	c.post("🏅", "log_t_admin_title",
		func(logView) logLine { return logLine{"log_l_was", logText(was, logTitleRunes)} },
		func(v logView) logLine {
			value := logText(now, logTitleRunes)
			if value == "" {
				value = html.EscapeString(logWord(v.Tr, "log_w_none", nil))
			}
			return logLine{"log_l_now", value}
		})
}

// tag is a change of a member's tag, their own or one an admin set.
func (c logMemberChange) tag() {
	tagged := func(m gotgbot.MergedChatMember) bool { return m.Status == "member" || m.Status == "restricted" }
	old, now := c.old, c.now
	if old.Tag == now.Tag || !tagged(old) || !tagged(now) || !logInGroup(old) || !logInGroup(now) {
		return
	}
	lines := func(v logView) []logLine {
		value := logText(now.Tag, logTitleRunes)
		if value == "" {
			value = html.EscapeString(logWord(v.Tr, "log_w_removed_tag", nil))
		}
		return []logLine{{"log_l_tag", value}, {"log_l_was", logText(old.Tag, logTitleRunes)}}
	}
	user := now.User
	if !c.self {
		by := c.by
		c.send("log_t_tag", func(v logView) logPost {
			p := c.postOf(v, "🏷", "log_t_tag", logShownActor(c.bot, c.chat.Id, by), user, nil)
			p.Lines = append(p.Lines, lines(v)...)
			return p
		})
		return
	}
	logEvent(c.bot, &c.chat, logchannels.CategoryUser, logKindName, func(v logView) logPost {
		return logPost{
			Icon: "🏷", Tag: "log_t_tag", IDs: []int64{user.Id},
			Lines: append([]logLine{{"log_l_who", logUser(&user)}}, lines(v)...),
		}
	})
}

// logJoinDetails is what an update says about how somebody joined.
type logJoinDetails struct {
	user     gotgbot.User
	by       logActor
	self     bool
	approved bool
	link     *gotgbot.ChatInviteLink
	folder   bool
	url      string
	date     int64
}

func (c logMemberChange) join(upd *gotgbot.ChatMemberUpdated) {
	d := logJoinDetails{
		user: c.now.User, by: c.by, self: c.self, folder: upd.ViaChatFolderInviteLink, date: upd.Date,
		approved: upd.ViaJoinRequest || (upd.InviteLink != nil && upd.InviteLink.CreatesJoinRequest),
	}
	if upd.InviteLink != nil {
		link := *upd.InviteLink
		d.link = &link
	}
	logJoin(c.bot, c.chat, d, nil)
}

// logJoin posts one join, once for all the updates and replicas that report it. ready runs first
// and may refuse the post.
func logJoin(b *gotgbot.Bot, chat gotgbot.Chat, d logJoinDetails, ready func() bool) {
	first := func(ctx context.Context) bool { return logClaim(ctx, "join", chat.Id, d.user.Id, d.date) }
	logLaterOnce(chat, logchannels.CategoryUser, logKindJoin, first, func(ctx context.Context) {
		if (ready != nil && !ready()) || !first(ctx) {
			return
		}
		if _, err := logForgetJoinPost(ctx, chat.Id, d.user.Id); err != nil {
			log.Debugf("[LogChannel] the join post of chat %d was not forgotten: %s", chat.Id, escalationErrClass(err))
		}
		build := func(v logView) logPost {
			shown := d
			if !d.self {
				shown.by = logShownActor(b, chat.Id, d.by)
			}
			return shown.post(v, logLinkValue(v, b, chat.Id, d.link, d.folder))
		}
		logEventSent(b, &chat, logchannels.CategoryUser, logKindJoin, build,
			func(ctx context.Context, sent *gotgbot.Message, text string) {
				logStoreJoinPost(ctx, b, chat.Id, d.user.Id, sent, text)
			})
	})
}

func (d logJoinDetails) post(v logView, link string) logPost {
	p := logPost{Icon: "➕", Tag: "log_t_join", IDs: []int64{d.user.Id}, Link: d.url, Lines: logPersonLines(d.user)}
	if !d.self {
		label := "log_l_added_by"
		if d.approved {
			label = "log_l_approved_by"
		}
		p.Lines = append(p.Lines, logLine{label, d.by.html(v)})
		p.IDs = append(p.IDs, d.by.id())
	}
	p.Lines = append(p.Lines, logLine{"log_l_by_link", link})
	return p
}

// logPersonLines are who a person is: their link and, with one, their username.
func logPersonLines(u gotgbot.User) []logLine {
	lines := []logLine{{"log_l_who", logUser(&u)}}
	if u.Username != "" {
		lines = append(lines, logLine{"log_l_username", "@" + logText(u.Username, 32)})
	}
	return lines
}

// logLinkValue is the invite link a person came by: its name, or the link, and who made it.
func logLinkValue(
	v logView, b *gotgbot.Bot, chatID int64, link *gotgbot.ChatInviteLink, folder bool,
) string {
	if link == nil {
		if folder {
			return html.EscapeString(logWord(v.Tr, "log_w_folder_link", nil))
		}
		return ""
	}
	out := logText(link.Name, logTitleRunes)
	if out == "" {
		out = "<code>" + logText(link.InviteLink, logLinkRunes) + "</code>"
	}
	if link.Creator.Id != 0 {
		out += " · " + logShownActor(b, chatID, logActorFrom(link.Creator)).html(v)
	}
	return out
}

// logLeave posts one leave, once per update date; ready as in logJoin.
func logLeave(b *gotgbot.Bot, chat gotgbot.Chat, user gotgbot.User, date int64, url string, ready func() bool) {
	first := func(ctx context.Context) bool { return logClaim(ctx, "leave", chat.Id, user.Id, date) }
	logLaterOnce(chat, logchannels.CategoryUser, logKindLeave, first, func(ctx context.Context) {
		if (ready != nil && !ready()) || !first(ctx) {
			return
		}
		logEvent(b, &chat, logchannels.CategoryUser, logKindLeave, func(logView) logPost {
			return logPost{Icon: "➖", Tag: "log_t_leave", IDs: []int64{user.Id}, Link: url, Lines: logPersonLines(user)}
		})
	})
}

func logOnJoinRequest(b *gotgbot.Bot, ctx *ext.Context) (err error) {
	err = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("logOnJoinRequest", "LogEvents")

	req := ctx.ChatJoinRequest
	if !logGroupChat(req.Chat) {
		return err
	}
	user, bio := req.From, req.Bio
	var link *gotgbot.ChatInviteLink
	if req.InviteLink != nil {
		copied := *req.InviteLink
		link = &copied
	}
	chatID := req.Chat.Id
	logEvent(b, &req.Chat, logchannels.CategoryUser, logKindRequest, func(v logView) logPost {
		return logPost{
			Icon: "📨", Tag: "log_t_request", IDs: []int64{user.Id},
			Lines: append(logPersonLines(user),
				logLine{"log_l_bio", logText(bio, logBioRunes)},
				logLine{"log_l_by_link", logLinkValue(v, b, chatID, link, false)}),
		}
	})
	return err
}

// logJoinDecision posts that an admin answered a join request with the bot's button.
func logJoinDecision(b *gotgbot.Bot, chat gotgbot.Chat, presser, user gotgbot.User, approved bool) {
	icon, tag := "✖️", "log_t_request_declined"
	if approved {
		icon, tag = "✅", "log_t_request_approved"
	}
	logAction(b, &chat, logchannels.CategoryAdmin, func(v logView) logPost {
		by := logShownActor(b, chat.Id, logActorFrom(presser))
		return logPost{Icon: icon, Tag: tag, IDs: []int64{user.Id, by.id()}, Lines: []logLine{
			{"log_l_who", by.html(v)}, {"log_l_whom", logUser(&user)},
		}}
	})
}

// A group where the bot is no administrator gets no chat_member updates; there the service messages
// are the only word of a join or a leave.

func logMembershipMessage(msg *gotgbot.Message) bool {
	return len(msg.NewChatMembers) > 0 || msg.LeftChatMember != nil
}

func logOnMembershipMessage(b *gotgbot.Bot, ctx *ext.Context) (err error) {
	err = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("logOnMembershipMessage", "LogEvents")

	msg := ctx.EffectiveMessage
	if !logGroupChat(msg.Chat) || msg.From == nil {
		return err
	}
	chat, from := msg.Chat, *msg.From
	by := logActorFrom(from)
	if msg.SenderChat != nil && msg.SenderChat.Id == chat.Id {
		by = logActor{Anonymous: true}
	}
	url := logMessageURL(&chat, msg.MessageId)
	notAdmin := func() bool { return !chat_status.IsBotAdmin(b, nil, &chat) }
	// The lockdown guard cuts this list in place, so it is copied here.
	for _, user := range slices.Clone(msg.NewChatMembers) {
		if user.Id != b.Id {
			logJoin(b, chat, logJoinDetails{user: user, by: by, self: from.Id == user.Id, url: url, date: msg.Date}, notAdmin)
		}
	}
	if left := msg.LeftChatMember; left != nil && left.Id != b.Id && from.Id != b.Id {
		logServiceLeave(b, chat, from, by, *left, msg.Date, url, notAdmin)
	}
	return err
}

// logServiceLeave is a leave, or a removal when somebody else did it.
func logServiceLeave(
	b *gotgbot.Bot, chat gotgbot.Chat, from gotgbot.User, by logActor, left gotgbot.User,
	date int64, url string, ready func() bool,
) {
	if from.Id == left.Id {
		logLeave(b, chat, left, date, url, ready)
		return
	}
	logLater(chat, logchannels.CategoryAdmin, logKindLeave, func(ctx context.Context) {
		if !ready() || !logClaim(ctx, "leave", chat.Id, left.Id, date) {
			return
		}
		build := func(v logView) logPost {
			by := logShownActor(b, chat.Id, by)
			return logPost{Icon: "👢", Tag: "KICK", IDs: []int64{left.Id, by.id()}, Link: url, Lines: []logLine{
				{"log_l_who", by.html(v)}, {"log_l_whom", logUser(&left)},
			}}
		}
		if from.IsBot && !by.Anonymous {
			logEvent(b, &chat, logchannels.CategoryAdmin, logKindMember, build)
			return
		}
		logAction(b, &chat, logchannels.CategoryAdmin, build)
	})
}

// logMessageURL is the link to a message of a group, empty for a basic group.
func logMessageURL(chat *gotgbot.Chat, messageID int64) string {
	if showsUpJumpURL(chat.Id, messageID) == "" {
		return ""
	}
	if chat.Username != "" {
		return "https://t.me/" + chat.Username + "/" + strconv.FormatInt(messageID, 10)
	}
	return showsUpJumpURL(chat.Id, messageID)
}
