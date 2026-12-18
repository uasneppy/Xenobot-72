package content

import (
	"strings"
	"unicode"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// commandArgs is the words after the command of msg's text or, for a command sent as a media caption, its
// caption. A message with no text and no caption has no arguments.
func commandArgs(msg *gotgbot.Message) []string {
	fields := strings.Fields(msg.GetText())
	if len(fields) < 2 {
		return nil
	}
	return fields[1:]
}

// CommandText is what follows the command word of s, a command message's text or its MarkdownV2 form:
// everything after the first run of white space of any kind (a space, a line break, a tab), which is
// where commandArgs and ctx.Args() end the command word too, with the white space inside it kept. It is
// "" when nothing follows. Cutting at the first space alone took the first words of a text that starts
// on a new line as part of the command and dropped them.
func CommandText(s string) string {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	end := strings.IndexFunc(s, unicode.IsSpace)
	if end < 0 {
		return ""
	}
	return strings.TrimLeftFunc(s[end:], unicode.IsSpace)
}
