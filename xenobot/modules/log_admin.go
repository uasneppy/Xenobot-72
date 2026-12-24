package modules

import (
	"html"
	"strconv"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// The posts of what an admin does through the bot and no record covers: approvals, rights, purges,
// pins and the group's profile.

// logBy says who acted. It runs where the post is built, so a button's live member read delays
// nothing.
type logBy func() logActor

// logKnown is an actor already known from a command's update.
func logKnown(a logActor) logBy { return func() logActor { return a } }

// logSubject is whom an action was about: the ID for its tag and the value of its line.
type logSubject func(logView) (int64, string)

// logSubjectID names a person from the users the bot has seen.
func logSubjectID(id int64) logSubject {
	return func(logView) (int64, string) {
		username, name, _ := extraction.GetUserInfo(id)
		return id, logNamed(id, name, username)
	}
}

// logSubjectSender is who sent msg. The group itself sending is an anonymous admin.
func logSubjectSender(msg *gotgbot.Message) logSubject {
	if msg == nil {
		return nil
	}
	if sc := msg.SenderChat; sc != nil {
		id, title, username, anonymous := sc.Id, sc.Title, sc.Username, sc.Id == msg.Chat.Id
		return func(v logView) (int64, string) {
			if anonymous {
				return 0, logActor{Anonymous: true}.html(v)
			}
			return id, logChatName(id, title, username)
		}
	}
	if msg.From == nil {
		return nil
	}
	user := *msg.From
	return func(v logView) (int64, string) {
		by := logActorFrom(user)
		if by.Anonymous {
			return 0, by.html(v)
		}
		return user.Id, logUser(&user)
	}
}

// logAdminDid posts an admin's action: who, whom when there is someone, then what more adds.
func logAdminDid(
	b *gotgbot.Bot, chat *gotgbot.Chat, category string, by logBy, icon, tag string,
	whom logSubject, more func(logView, *logPost),
) {
	logAction(b, chat, category, func(v logView) logPost {
		actor := v.checked(by())
		p := logPost{Icon: icon, Tag: tag, Lines: []logLine{{"log_l_who", actor.html(v)}}}
		if whom != nil {
			id, value := whom(v)
			p.Lines = append(p.Lines, logLine{"log_l_whom", value})
			p.IDs = append(p.IDs, id)
		}
		p.IDs = append(p.IDs, actor.id())
		if more != nil {
			more(v, &p)
		}
		return p
	})
}

// logAdminAction is logAdminDid in the admin category.
func logAdminAction(
	b *gotgbot.Bot, chat *gotgbot.Chat, by logBy, icon, tag string, whom logSubject, more func(logView, *logPost),
) {
	logAdminDid(b, chat, logchannels.CategoryAdmin, by, icon, tag, whom, more)
}

// logCounted adds how many and the command that did it.
func logCounted(n int, command string) func(logView, *logPost) {
	return func(_ logView, p *logPost) {
		p.Lines = append(p.Lines,
			logLine{"log_l_count", strconv.Itoa(n)},
			logLine{"log_l_command", "<code>/" + command + "</code>"})
	}
}

// logGroupProfile posts a change of the group's picture or description, neither of which is shown.
func logGroupProfile(c *helpers.CommandContext, icon, tag, body string) {
	logAdminAction(c.Bot, c.Chat, logKnown(logActorOf(c.Ctx, c.User)), icon, tag, nil, func(v logView, p *logPost) {
		p.Body = html.EscapeString(logWord(v.Tr, body, nil))
	})
}

// logTold posts what an admin had the bot say.
func logTold(b *gotgbot.Bot, ctx *ext.Context, sent *gotgbot.Message, text string) {
	chat := ctx.EffectiveMessage.Chat
	var link string
	if sent != nil {
		link = logMessageURL(&chat, sent.MessageId)
	}
	logAdminAction(b, &chat, logKnown(logActorOf(ctx, ctx.EffectiveMessage.From)), "🗣", "log_t_tell", nil,
		func(_ logView, p *logPost) {
			p.Link = link
			p.Lines = append(p.Lines, logLine{"log_l_text", logText(text, 300)})
		})
}

// logPurged posts a purge that removed gone of total messages.
func logPurged(b *gotgbot.Bot, chat *gotgbot.Chat, by logActor, gone int, total int64, reason string) {
	if gone == 0 {
		return
	}
	logAdminAction(b, chat, logKnown(by), "🧹", "log_t_purge", nil, func(_ logView, p *logPost) {
		p.Lines = append(p.Lines,
			logLine{"log_l_deleted", strconv.Itoa(gone) + " / " + strconv.FormatInt(total, 10)},
			logLine{"log_l_reason", logText(reason, 300)})
	})
}

// logPromoted posts a promotion by the bot: the rights it gave and the title, "" when none was set.
func logPromoted(
	b *gotgbot.Bot, chat *gotgbot.Chat, by logActor, user gotgbot.User, opts *gotgbot.PromoteChatMemberOpts, title string,
) {
	given := gotgbot.MergedChatMember{
		CanManageChat: opts.CanManageChat, CanDeleteMessages: opts.CanDeleteMessages,
		CanManageVideoChats: opts.CanManageVideoChats, CanRestrictMembers: opts.CanRestrictMembers != nil && *opts.CanRestrictMembers,
		CanPromoteMembers: opts.CanPromoteMembers, CanChangeInfo: opts.CanChangeInfo, CanInviteUsers: opts.CanInviteUsers,
		CanPostMessages: opts.CanPostMessages, CanPinMessages: opts.CanPinMessages, CanManageTopics: opts.CanManageTopics,
	}
	granted, _ := logRightsDiff(logAdminRights,
		func(logRight) bool { return false }, func(r logRight) bool { return r.Get(given) })
	// A bot with nothing to give promotes nobody.
	if len(granted) == 0 {
		return
	}
	logAdminAction(b, chat, logKnown(by), "⭐", "log_t_promoted",
		func(logView) (int64, string) { return user.Id, logUser(&user) },
		func(v logView, p *logPost) {
			p.Lines = append(p.Lines,
				logLine{"log_l_right_on", logRightsList(v, granted)},
				logLine{"log_l_admin_title", logText(title, logTitleRunes)})
		})
}

// logAsAuthor words the subject's line as a pinned message's author, as the pins made by hand do.
func logAsAuthor(p *logPost, author logSubject) {
	if author != nil {
		p.Lines[1].Key = "log_l_author"
	}
}

// logPinned posts a pin of message id by a command: replied is the message /pin pinned, and command
// names one that sends the message too.
func logPinned(
	b *gotgbot.Bot, chat *gotgbot.Chat, by logActor, replied *gotgbot.Message, id int64, command string, notify bool,
) {
	whom := logSubjectSender(replied)
	link := logMessageURL(chat, id)
	logAdminAction(b, chat, logKnown(by), "📌", "log_t_pin", whom, func(v logView, p *logPost) {
		logAsAuthor(p, whom)
		p.Link = link
		if replied != nil {
			p.Lines = append(p.Lines, logPinnedText(replied))
		}
		if command != "" {
			p.Lines = append(p.Lines, logLine{"log_l_command", "<code>/" + command + "</code>"})
			return
		}
		p.Lines = append(p.Lines, logLine{"log_l_notify", html.EscapeString(v.onOff(notify))})
	})
}

// logUnpinned posts an unpin: of the replied message, or of the latest one with none.
func logUnpinned(b *gotgbot.Bot, chat *gotgbot.Chat, by logActor, replied *gotgbot.Message) {
	var link string
	if replied != nil {
		link = logMessageURL(chat, replied.MessageId)
	}
	author := logSubjectSender(replied)
	logAdminAction(b, chat, logKnown(by), "📍", "log_t_unpinned", author, func(v logView, p *logPost) {
		logAsAuthor(p, author)
		p.Link = link
		if replied == nil {
			p.Body = html.EscapeString(logWord(v.Tr, "log_w_last_pinned", nil))
		}
	})
}

// logReportClosed posts that an admin closed a report as resolved; reporters is nil when not known.
func logReportClosed(
	b *gotgbot.Bot, chat *gotgbot.Chat, by logBy, targetID, messageID int64, reporters []int64,
) {
	link := logMessageURL(chat, messageID)
	logAdminDid(b, chat, logchannels.CategoryReports, by, "☑️", "log_t_report_closed", logSubjectID(targetID),
		func(v logView, p *logPost) {
			p.Link = link
			if len(reporters) == 0 {
				return
			}
			_, first := logSubjectID(reporters[0])(v)
			p.Lines = append(p.Lines,
				logLine{"log_l_reports", strconv.Itoa(len(reporters))},
				logLine{"log_l_first_reporter", first})
		})
}
