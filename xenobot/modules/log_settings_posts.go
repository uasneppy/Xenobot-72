package modules

import (
	"html"
	"slices"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

// The settings posts of what has no page of its own audit: the log channel, the archive and the
// ritual topic. A command and a page button make the same post.

// logSettingsPost posts lines as a settings change under the page's section. to and had are the
// target resolved before the change, so a change that removes the link or the settings category is
// still told; without one the target is resolved now.
func logSettingsPost(
	b *gotgbot.Bot, chat *gotgbot.Chat, by logActor, page string, to logTarget, had bool, lines func(logView) []logLine,
) {
	build := func(v logView) logPost { return settingsSectionPost(v, by, page, lines(v)...) }
	if had {
		logActionTo(b, to, build)
		return
	}
	logAction(b, chat, logchannels.CategorySettings, build)
}

// settingsSectionPost is a settings post under the icon and title of page.
func settingsSectionPost(v logView, by logActor, page string, lines ...logLine) logPost {
	var section logLine
	if pg, ok := settingsPageByKey(page); ok {
		section = logLine{"log_l_section", pg.Icon + " " + html.EscapeString(logWord(v.Tr, pg.TitleKey, nil))}
	}
	return settingsLogPost(v, by, append([]logLine{section}, lines...)...)
}

// logCategoryLines names each category turned on or off as the page does, once.
func logCategoryLines(v logView, names []string, on bool) []logLine {
	var lines []logLine
	for _, cat := range settingsLogCategories {
		if slices.Contains(names, cat.Name) {
			lines = append(lines, logLine{
				settingsAuditLabel(logWord(v.Tr, cat.NameKey, nil)), html.EscapeString(v.onOff(on)),
			})
		}
	}
	return lines
}

// logStateLine is a line of one of the log_w_ words.
func logStateLine(v logView, label, word string) []logLine {
	return []logLine{{label, html.EscapeString(logWord(v.Tr, word, nil))}}
}
