package modules

import (
	"html"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// The bot's own place in a group. botRightsNews (bot_alarm.go) still tells what stops working; this
// post says who changed what.

func init() {
	logWatchers = append(logWatchers, handlers.NewMyChatMember(nil, logOnMyChatMember))
}

// logBotChange is how the bot's status went from old to now; body is empty when nothing worth
// saying changed.
func logBotChange(old, now gotgbot.MergedChatMember) (body string, granted, taken []string) {
	admin := func(m gotgbot.MergedChatMember) func(logRight) bool {
		return func(r logRight) bool { return m.Status == "administrator" && r.Get(m) }
	}
	may := func(m gotgbot.MergedChatMember) func(logRight) bool {
		return func(r logRight) bool { return m.Status != "restricted" || r.Get(m) }
	}
	granted, taken = logRightsDiff(logAdminRights, admin(old), admin(now))
	wasIn, isIn := logInGroup(old), logInGroup(now)
	wasAdmin, isAdmin := old.Status == "administrator", now.Status == "administrator"
	switch {
	case !wasIn && isIn:
		body = "log_w_bot_added"
	case wasIn && !isIn:
		body, granted, taken = "log_w_bot_removed", nil, nil
	case !wasAdmin && isAdmin:
		body = "log_w_bot_admin"
	case wasAdmin && !isAdmin:
		body = "log_w_bot_not_admin"
	case wasAdmin && isAdmin && len(granted)+len(taken) > 0:
		body = "log_w_bot_rights"
	case wasIn && (old.Status == "restricted" || now.Status == "restricted"):
		granted, taken = logRightsDiff(logMemberRights, may(old), may(now))
		switch {
		case old.Status != "restricted":
			body = "log_w_bot_restricted"
		case now.Status != "restricted":
			body = "log_w_bot_unrestricted"
		case len(granted)+len(taken) > 0:
			body = "log_w_bot_rights"
		}
	}
	return body, granted, taken
}

func logOnMyChatMember(b *gotgbot.Bot, ctx *ext.Context) (err error) {
	err = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("logOnMyChatMember", "LogEvents")

	upd := ctx.MyChatMember
	if !logGroupChat(upd.Chat) {
		return err
	}
	body, granted, taken := logBotChange(upd.OldChatMember.MergeChatMember(), upd.NewChatMember.MergeChatMember())
	if body == "" {
		return err
	}
	chat, by := upd.Chat, logActorFrom(upd.From)
	// Read here, before the admin cache is dropped for this update: after a removal nothing can be
	// asked of the group, so only the cache can say the performer is not anonymous.
	known := false
	if by.User != nil && !by.User.IsBot {
		if found, member := cache.GetAdminCacheUser(chat.Id, by.User.Id); found {
			known = true
			if member.IsAnonymous {
				by = logActor{Anonymous: true}
			}
		}
	}
	logEvent(b, &chat, logchannels.CategoryChat, logKindAuthority, func(v logView) logPost {
		shown := by
		if !known {
			shown = logShownActor(b, chat.Id, by)
		}
		p := logPost{
			Icon: "🤖", Tag: "log_t_bot_rights", Body: html.EscapeString(logWord(v.Tr, body, nil)),
			IDs: []int64{shown.id()}, Lines: []logLine{{"log_l_who", shown.html(v)}},
		}
		for _, line := range logRightLines(granted, taken) {
			p.Lines = append(p.Lines, line(v))
		}
		return p
	})
	return err
}
