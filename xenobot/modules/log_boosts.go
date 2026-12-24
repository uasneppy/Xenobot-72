package modules

import (
	"html"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// Boosts, which gotgbot has no handler type for. Telegram sends them only to an administrator bot;
// otherwise the BoostAdded service message is all there is (log_group.go).

type logBoostHandler struct{}

func (logBoostHandler) CheckUpdate(_ *gotgbot.Bot, ctx *ext.Context) bool {
	return ctx.ChatBoost != nil || ctx.RemovedChatBoost != nil
}

func (logBoostHandler) Name() string { return "log_boosts" }

func (logBoostHandler) HandleUpdate(b *gotgbot.Bot, ctx *ext.Context) (err error) {
	err = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("logBoostHandler", "LogEvents")

	if up := ctx.ChatBoost; up != nil {
		logBoost(b, up.Chat, "🚀", "log_t_boost", up.Boost.Source.MergeChatBoostSource(), up.Boost.ExpirationDate)
		return err
	}
	removed := ctx.RemovedChatBoost
	logBoost(b, removed.Chat, "📉", "log_t_boost_removed", removed.Source.MergeChatBoostSource(), 0)
	return err
}

var logBoostSources = map[string]string{
	"premium":   "log_w_source_premium",
	"gift_code": "log_w_source_gift_code",
	"giveaway":  "log_w_source_giveaway",
}

func logBoost(
	b *gotgbot.Bot, chat gotgbot.Chat, icon, tag string, source gotgbot.MergedChatBoostSource, until int64,
) {
	if !logGroupChat(chat) {
		return
	}
	var user *gotgbot.User
	if source.User != nil && source.User.Id != 0 {
		copied := *source.User
		user = &copied
	}
	kind := logBoostSources[source.Source]
	logEvent(b, &chat, logchannels.CategoryChat, logKindChat, func(v logView) logPost {
		p := logPost{Icon: icon, Tag: tag, Lines: []logLine{{"log_l_who", logUser(user)}}}
		if user != nil {
			p.IDs = []int64{user.Id}
		}
		if kind != "" {
			p.Lines = append(p.Lines, logLine{"log_l_source", html.EscapeString(logWord(v.Tr, kind, nil))})
		}
		if until > 0 {
			p.Lines = append(p.Lines, logLine{"log_l_until", v.time(time.Unix(until, 0))})
		}
		return p
	})
}

func init() {
	logWatchers = append(logWatchers, logBoostHandler{})
}
