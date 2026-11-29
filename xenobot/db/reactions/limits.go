package reactions

import "strings"

const (
	// MaxPerChat is the most reactions one chat can have (the commands' and the Reactions page's soft cap,
	// and the backup import's hard cap).
	MaxPerChat = 100
	// MaxKeywordRunes is the longest keyword, in code points, the Reactions page and the backup import accept.
	MaxKeywordRunes = 100
)

// SupportedEmoji are the standard emoji Telegram takes as a reaction, each without U+FE0F. It is shared by
// xenobot/modules (the commands, the page and the presence features) and the backup import, which cannot
// import xenobot/modules. Callers must not change it.
var SupportedEmoji = []string{
	"❤", "👍", "👎", "🔥", "🥰", "👏", "😁", "🤔", "🤯", "😱", "🤬", "😢",
	"🎉", "🤩", "🤮", "💩", "🙏", "👌", "🕊", "🤡", "🥱", "🥴", "😍", "🐳",
	"❤‍🔥", "🌚", "🌭", "💯", "🤣", "⚡", "🍌", "🏆", "💔", "🤨", "😐", "🍓",
	"🍾", "💋", "🖕", "😈", "😴", "😭", "🤓", "👻", "👨‍💻", "👀", "🎃", "🙈",
	"😇", "😨", "🤝", "✍", "🤗", "🫡", "🎅", "🎄", "☃", "💅", "🤪", "🗿",
	"🆒", "💘", "🙉", "🦄", "😘", "💊", "🙊", "😎", "👾", "🤷‍♂", "🤷",
	"🤷‍♀", "😡",
}

// NormaliseEmoji is the emoji as a reaction is stored: trimmed, with every U+FE0F stripped.
func NormaliseEmoji(raw string) string {
	return strings.ReplaceAll(strings.TrimSpace(raw), "️", "")
}
