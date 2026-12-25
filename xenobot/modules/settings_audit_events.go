package modules

import (
	"html"
	"slices"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/backup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

// The explicit posts of what no snapshot sees: settings copied from another group, and a backup
// exported, imported or reset. Both the Backup page and the commands post through these.

// logPressActor is who pressed a button in chat. An anonymous admin is one of the chat's live
// members who says so; when that cannot be read, the presser is not named.
func logPressActor(b *gotgbot.Bot, chat *gotgbot.Chat, user gotgbot.User) logActor {
	member, err := lockdownLiveMember(b, chat.Id, user.Id)
	if err != nil {
		return logActor{Anonymous: true}
	}
	return settingsAuditActor(user, member)
}

// logPresserLater is logPressActor for a press that must not wait for it: the post asks.
func logPresserLater(b *gotgbot.Bot, chat *gotgbot.Chat, user gotgbot.User) logActor {
	c := *chat
	return logActor{Anonymous: true, ask: func() logActor { return logPressActor(b, &c, user) }}
}

// settingsAuditSection is the post's page line.
func settingsAuditSection(v logView, page string) logLine {
	pg, ok := settingsPageByKey(page)
	if !ok {
		return logLine{}
	}
	return logLine{"log_l_section", pg.Icon + " " + html.EscapeString(logWord(v.Tr, pg.TitleKey, nil))}
}

// logSettingsCopied posts, in the target group only, that its settings were copied from another
// group; the other group is never named.
func logSettingsCopied(b *gotgbot.Bot, target *gotgbot.Chat, user gotgbot.User) {
	to, ok := logTargetOf(target, logchannels.CategorySettings)
	if !ok {
		return
	}
	by := logPresserLater(b, target, user)
	logActionTo(b, to, func(v logView) logPost {
		return settingsLogPost(v, by, settingsAuditSection(v, settingsPageCopy),
			logLine{"", html.EscapeString(logWord(v.Tr, "log_w_copied", nil))})
	})
}

// logBackupTarget is where a backup event of chat is posted, resolved before the change, which can
// remove the link.
type logBackupTarget struct {
	to logTarget
	ok bool
}

func logBackupTargetOf(chat *gotgbot.Chat) logBackupTarget {
	to, ok := logTargetOf(chat, logchannels.CategorySettings)
	return logBackupTarget{to, ok}
}

// logModuleNames names modules as the Backup page does, or says "all" when none is left out.
func logModuleNames(v logView, modules []string) string {
	left := slices.DeleteFunc(backup.AllExportableModules(), func(m string) bool { return slices.Contains(modules, m) })
	if len(left) == 0 {
		return logWord(v.Tr, "log_w_all", nil)
	}
	names := make([]string, len(modules))
	for i, m := range modules {
		names[i] = settingsBackupModuleLabel(v.Tr, m)
	}
	return strings.Join(names, ", ")
}

// post posts word (a log_w_ key) about the modules of a backup, every exportable one when none is
// named, and for an import the number of entries it left out.
func (t logBackupTarget) post(b *gotgbot.Bot, by logActor, word string, modules []string, skipped int) {
	if !t.ok {
		return
	}
	if len(modules) == 0 {
		modules = backup.AllExportableModules()
	}
	logActionTo(b, t.to, func(v logView) logPost {
		lines := []logLine{
			settingsAuditSection(v, settingsPageBackup),
			{"", html.EscapeString(logWord(v.Tr, word, nil))},
			{"log_l_modules", logText(logModuleNames(v, modules), 600)},
		}
		if skipped > 0 {
			lines = append(lines, logLine{"log_l_skipped", strconv.Itoa(skipped)})
		}
		return settingsLogPost(v, by, lines...)
	})
}
