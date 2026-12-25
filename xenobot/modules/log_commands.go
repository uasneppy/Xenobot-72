package modules

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/db/disabling"
	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reports"
	"github.com/uasneppy/Xenobot-72/xenobot/db/rules"
)

// The log posts of the commands and group buttons that change a setting or a list. A change to what a
// settings page shows is posted from the page's snapshots, so it reads as the page's press would;
// the rest is read before and after the write, or said in one line.

// commandActor is who ran a command; an anonymous admin, proven or not, is never named.
func commandActor(ctx *ext.Context) logActor {
	var u *gotgbot.User
	if ctx.EffectiveSender != nil {
		u = ctx.EffectiveSender.User
	}
	return logActorOf(ctx, u)
}

// commandAudit begins the log of a command that changes what the page of key shows.
func commandAudit(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, key string) *settingsAudit {
	return settingsAuditBegin(b, chat, commandActor(ctx), key)
}

// commandLogs reports whether chat posts settings changes. A group that does not is asked nothing
// more, so a command reads an old value only for a post.
func commandLogs(chat *gotgbot.Chat) bool {
	_, ok := logTargetOf(chat, logchannels.CategorySettings)
	return ok
}

// pressActorOf is who pressed a button in chat, looked up only when a post is made.
func pressActorOf(b *gotgbot.Bot, chat *gotgbot.Chat, user gotgbot.User) func() logActor {
	return func() logActor { return logPresserLater(b, chat, user) }
}

// actorOfCommand is commandActor for a helper that asks only when it posts.
func actorOfCommand(ctx *ext.Context) func() logActor {
	return func() logActor { return commandActor(ctx) }
}

// pressAudit is commandAudit for a button press.
func pressAudit(b *gotgbot.Bot, chat *gotgbot.Chat, user gotgbot.User, key string) *settingsAudit {
	if !commandLogs(chat) {
		return nil
	}
	return settingsAuditBegin(b, chat, logPresserLater(b, chat, user), key)
}

// commandSetting reads a value no page shows, before its write. The returned func, deferred, reads it
// again and posts the change, if any. key names the setting; read gives plain text.
func commandSetting(b *gotgbot.Bot, chat *gotgbot.Chat, by func() logActor, key string, read func(logView) string) func() {
	if !commandLogs(chat) {
		return func() {}
	}
	view := logViewOf(context.Background(), chat.Id)
	was := read(view)
	return func() {
		now := read(view)
		if now == was {
			return
		}
		logSetting(b, chat, by(),
			func(v logView) string { return logWord(v.Tr, key, nil) },
			func(logView) string { return was },
			func(logView) string { return now })
	}
}

// commandEntry posts one line of what no snapshot can say: key's word and value, HTML. ids are the
// people the line names, tagged before the actor.
func commandEntry(b *gotgbot.Bot, chat *gotgbot.Chat, by func() logActor, key, value string, ids ...int64) {
	if !commandLogs(chat) {
		return
	}
	actor := by()
	logAction(b, chat, logchannels.CategorySettings, func(v logView) logPost {
		post := settingsLogPost(v, actor, logLine{key, value})
		post.IDs = append(append([]int64{}, ids...), post.IDs...)
		return post
	})
}

// logChatOf is the chat a button press changed: the pressed one, or for a card pressed in private the
// group it names.
func logChatOf(press *gotgbot.Chat, chatID int64) *gotgbot.Chat {
	if press != nil && press.Id == chatID {
		return press
	}
	return modRecordChat(chatID)
}

// commandCount is commandSetting's read of the size of a list that a command empties.
func commandCount(size func() int) func(logView) string {
	return func(logView) string { return strconv.Itoa(size()) }
}

// rulesButtonRead is the custom name of a group's rules button for commandSetting.
func rulesButtonRead(chatID int64) func(logView) string {
	return func(v logView) string {
		if name := rules.GetChatRulesInfo(chatID).RulesBtn; name != "" {
			return name
		}
		return logWord(v.Tr, "log_w_none", nil)
	}
}

// captchaAttemptsRead is the CAPTCHA's allowed attempts for commandSetting.
func captchaAttemptsRead(chatID int64) func(logView) string {
	return func(logView) string {
		settings, err := captcha.GetCaptchaSettingsContext(context.Background(), chatID)
		if err != nil {
			return ""
		}
		return strconv.Itoa(settings.MaxAttempts)
	}
}

// commandReportBlock is taken before /reports block or unblock writes; the returned func, deferred,
// posts whether u can report now, when that changed.
func commandReportBlock(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, u *gotgbot.User) func() {
	if !commandLogs(chat) {
		return func() {}
	}
	blocked := func() bool { return slices.Contains(reports.GetChatReportSettings(chat.Id).BlockedList, u.Id) }
	was := blocked()
	return func() {
		now := blocked()
		if now == was {
			return
		}
		key := "log_w_report_unblocked"
		if now {
			key = "log_w_report_blocked"
		}
		commandEntry(b, chat, actorOfCommand(ctx), key, logUser(u), u.Id)
	}
}

// commandDisabled is taken before /disable or /enable writes; the returned func, deferred, posts the
// commands that were turned off and those turned back on.
func commandDisabled(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat) func() {
	if !commandLogs(chat) {
		return func() {}
	}
	was := slices.Clone(disabling.GetChatDisabledCMDs(chat.Id))
	return func() {
		now := disabling.GetChatDisabledCMDs(chat.Id)
		post := func(key string, in, without []string) {
			var names []string
			for _, cmd := range in {
				if !slices.Contains(without, cmd) {
					names = append(names, "/"+cmd)
				}
			}
			if len(names) == 0 {
				return
			}
			slices.Sort(names)
			commandEntry(b, chat, actorOfCommand(ctx), key, logText(strings.Join(names, ", "), 600))
		}
		post("log_w_commands_off", now, was)
		post("log_w_commands_on", was, now)
	}
}

// chatFedName is the name of the federation chat is in, read only for a post.
func chatFedName(ctx context.Context, chat *gotgbot.Chat) string {
	if !commandLogs(chat) {
		return ""
	}
	if membership := federations.GetChatFedContext(ctx, chat.Id); membership != nil {
		if fed := federations.GetFedContext(ctx, membership.FedID); fed != nil {
			return fed.Name
		}
	}
	return ""
}

// commandQuiet is commandSetting for the companion's quiet time.
func commandQuiet(b *gotgbot.Bot, chat *gotgbot.Chat, by func() logActor) func() {
	return commandSetting(b, chat, by, "log_w_quiet", func(v logView) string {
		if end, err := chatQuietEnd(context.Background(), chat.Id); err == nil && end.After(chatQuietNow()) {
			return v.time(end)
		}
		return v.onOff(false)
	})
}
