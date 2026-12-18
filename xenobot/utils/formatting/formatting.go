package formatting

import (
	"fmt"
	"github.com/PaulSonOfLars/gotgbot/v2"
	"html"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	tgmd2html "github.com/PaulSonOfLars/gotg_md2html"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/rules"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

const (
	HTML                 = "HTML"
	MaxMessageLength int = 4096
)

var (
	linkRegex        = regexp.MustCompile(`<a href="(.*?)">(.*?)</a>`)
	rulesBtnRegex    = regexp.MustCompile(`(?s){rules(:(same|up))?}`)
	htmlToMdReplacer = strings.NewReplacer(
		"<b>", "*",
		"</b>", "*",
		"<i>", "_",
		"</i>", "_",
		"<u>", "__",
		"</u>", "__",
		"<s>", "~",
		"</s>", "~",
		"<code>", "`",
		"</code>", "`",
		"<pre>", "```",
		"</pre>", "```",
	)
	formatPlaceholderTokens = [...]string{
		"{first}", "{last}", "{fullname}", "{username}", "{mention}", "{count}", "{chatname}", "{id}",
	}
)

type memberCountEntry struct {
	count int
	at    time.Time
}

const defaultMemberCountCacheTTL = 60 * time.Second

var (
	memberCountCache    sync.Map
	memberCountCacheTTL = defaultMemberCountCacheTTL
)

func cachedMemberCount(b *gotgbot.Bot, chat *gotgbot.Chat) string {
	if v, ok := memberCountCache.Load(chat.Id); ok {
		if e, ok := v.(memberCountEntry); ok && time.Since(e.at) < memberCountCacheTTL {
			return strconv.Itoa(e.count)
		}
		memberCountCache.Delete(chat.Id)
	}
	count, err := chat.GetMemberCount(b, nil)
	if err != nil {
		return "0"
	}
	entry := memberCountEntry{count: int(count), at: time.Now()}
	memberCountCache.Store(chat.Id, entry)
	expireMemberCount(chat.Id, entry)
	return strconv.Itoa(int(count))
}

func expireMemberCount(chatID int64, entry memberCountEntry) {
	time.AfterFunc(memberCountCacheTTL, func() {
		memberCountCache.CompareAndDelete(chatID, entry)
	})
}

func Shtml() *gotgbot.SendMessageOpts {
	return &gotgbot.SendMessageOpts{
		ParseMode: HTML,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{
			IsDisabled: true,
		},
		ReplyParameters: &gotgbot.ReplyParameters{
			AllowSendingWithoutReply: true,
		},
	}
}

// SplitMessage cuts msg into parts that each fit Telegram's message limit of
// MaxMessageLength UTF-16 code units (an emoji or any other astral character
// counts twice), at line breaks where it can and inside a line that is too long
// on its own, never inside a character.
func SplitMessage(msg string) []string {
	total := utf16Len(msg)
	if total <= MaxMessageLength {
		return []string{msg}
	}

	lines := strings.Split(msg, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	result := make([]string, 0, total/MaxMessageLength+1)

	smallMsg := ""
	smallMsgUnits := 0

	for _, line := range lines {
		lineUnits := utf16Len(line)
		potentialUnits := smallMsgUnits + lineUnits + 1

		if potentialUnits <= MaxMessageLength {
			smallMsg += line + "\n"
			smallMsgUnits = potentialUnits
			continue
		}

		if lineUnits > MaxMessageLength {
			if smallMsg != "" {
				result = append(result, smallMsg)
				smallMsg = ""
				smallMsgUnits = 0
			}
			result = append(result, splitUTF16(line, MaxMessageLength)...)
		} else {
			if smallMsg != "" {
				result = append(result, smallMsg)
			}
			smallMsg = line + "\n"
			smallMsgUnits = lineUnits + 1
		}
	}

	if smallMsg != "" {
		result = append(result, smallMsg)
	}

	return result
}

// utf16Len is the length of s in UTF-16 code units, the unit Telegram counts.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// splitUTF16 cuts s into pieces of at most limit UTF-16 code units, never inside
// a character.
func splitUTF16(s string, limit int) []string {
	var parts []string
	start, units := 0, 0
	for i, r := range s {
		w := utf16.RuneLen(r)
		if units+w > limit {
			parts = append(parts, s[start:i])
			start, units = i, 0
		}
		units += w
	}
	if start < len(s) {
		parts = append(parts, s[start:])
	}
	return parts
}

// CodeListMessages renders header and, under it, one " - <code>name</code>" line for each name, escaped for
// HTML, and cuts the result into messages of at most MaxMessageLength UTF-16 code units each. SplitMessage
// cuts at any line break and inside a line that is too long, which can fall inside a tag or an entity; this
// cuts only between two names, also when a stored name holds a line break. Every message starts with header.
// A name whose line does not fit one message is shortened before it is escaped and ends with an ellipsis.
// A list that fits one message comes back as that one message, and no names give header alone.
func CodeListMessages(header string, names []string) []string {
	const (
		before = "\n - <code>"
		after  = "</code>"
	)
	headerUnits := utf16Len(header)
	room := MaxMessageLength - headerUnits - utf16Len(before) - utf16Len(after)

	parts := make([]string, 0, 1)
	var current strings.Builder
	current.WriteString(header)
	units, lines := headerUnits, 0
	for _, name := range names {
		line := before + escapeToFit(name, room) + after
		lineUnits := utf16Len(line)
		if lines > 0 && units+lineUnits > MaxMessageLength {
			parts = append(parts, current.String())
			current.Reset()
			current.WriteString(header)
			units, lines = headerUnits, 0
		}
		current.WriteString(line)
		units += lineUnits
		lines++
	}
	return append(parts, current.String())
}

// escapeToFit is name escaped for HTML when that takes at most room UTF-16 code units, and otherwise the
// longest start of name whose escaped form, with an ellipsis after it, takes at most room. The cut is made
// in the name and not in its escaped form, so it never falls inside an entity.
func escapeToFit(name string, room int) string {
	escaped := html.EscapeString(name)
	if utf16Len(escaped) <= room {
		return escaped
	}
	const ellipsis = "…"
	var b strings.Builder
	units := utf16Len(ellipsis)
	for _, r := range name {
		piece := html.EscapeString(string(r))
		pieceUnits := utf16Len(piece)
		if units+pieceUnits > room {
			break
		}
		b.WriteString(piece)
		units += pieceUnits
	}
	return b.String() + ellipsis
}

func MentionHtml(userId int64, name string) string {
	return MentionUrl(fmt.Sprintf("tg://user?id=%d", userId), name)
}

func MentionUrl(url, name string) string {
	return fmt.Sprintf("<a href=\"%s\">%s</a>", html.EscapeString(url), html.EscapeString(name))
}

func HtmlEscape(s string) string {
	return html.EscapeString(s)
}

func ReverseHTML2MD(text string) string {
	if linkRegex.MatchString(text) {
		matches := linkRegex.FindAllStringSubmatch(text, -1)
		for _, match := range matches {
			if len(match) >= 3 {
				oldLink := match[0]
				newLink := fmt.Sprintf("[%s](%s)", match[2], match[1])
				text = strings.Replace(text, oldLink, newLink, 1)
			}
		}
	}

	return htmlToMdReplacer.Replace(text)
}

// replaceFormatPlaceholders substitutes formatPlaceholderTokens with values in a
// single left-to-right pass; inserted values are never rescanned, matching the
// strings.Replacer semantics it replaces.
func replaceFormatPlaceholders(s string, values [len(formatPlaceholderTokens)]string) string {
	var b strings.Builder
	b.Grow(len(s))

	for {
		i := strings.IndexByte(s, '{')
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		s = s[i:]

		matched := false
		for j := range len(formatPlaceholderTokens) {
			token := formatPlaceholderTokens[j]
			if strings.HasPrefix(s, token) {
				b.WriteString(values[j])
				s = s[len(token):]
				matched = true
				break
			}
		}
		if !matched {
			b.WriteByte('{')
			s = s[1:]
		}
	}
}

// FillPlaceholders fills {first} {last} {fullname} {username} {mention} {id} {count} {chatname} in one
// left-to-right pass, escapes every substituted value for HTML and strips {rules}, {rules:same} and {rules:up}
// (the rules button is the caller's business). The member count comes in as an argument. It makes no Telegram
// call and no database read, so the settings editor's dry run fills a message exactly as a real join does
// without side effects; FormattingReplacer builds its text through it. A text with no '{' is returned as is.
func FillPlaceholders(oldMsg string, user *gotgbot.User, chatTitle, memberCount string) string {
	const language = "uk"

	if strings.IndexByte(oldMsg, '{') < 0 {
		// No '{' means no placeholder can match: the body is returned untouched.
		return oldMsg
	}

	var (
		firstName string
		lastName  string
		fullName  string
		username  string
		userId    int64
	)

	if user == nil {
		tr := i18n.MustNewTranslator(language)
		personNoName, _ := tr.GetString("helpers_person_no_name")
		if personNoName == "" {
			personNoName = "PersonWithNoName"
		}
		firstName = personNoName
		fullName = personNoName
		username = personNoName
		userId = 0
	} else {
		firstName = user.FirstName
		if len(user.FirstName) <= 0 {
			tr := i18n.MustNewTranslator(language)
			personNoName, _ := tr.GetString("helpers_person_no_name")
			if personNoName == "" {
				personNoName = "PersonWithNoName"
			}
			firstName = personNoName
		}

		lastName = user.LastName
		fullName = GetFullName(firstName, user.LastName)
		mention := MentionHtml(user.Id, firstName)

		if user.Username != "" {
			username = "@" + html.EscapeString(user.Username)
		} else {
			username = mention
		}
		userId = user.Id
	}

	values := [len(formatPlaceholderTokens)]string{
		html.EscapeString(firstName),
		html.EscapeString(lastName),
		html.EscapeString(fullName),
		username,
		username,
		memberCount,
		html.EscapeString(chatTitle),
		strconv.Itoa(int(userId)),
	}

	return replaceFormatPlaceholders(rulesBtnRegex.ReplaceAllString(oldMsg, ""), values)
}

// VisibleLength is the length, in UTF-16 code units, of the text a member sees for a stored HTML message: tags
// are dropped and entities decoded, and an emoji outside the basic plane counts as two units, the way Telegram
// counts message length. The editor uses it to hold a dry-run result to Telegram's limits.
func VisibleLength(markup string) int {
	return len(utf16.Encode([]rune(tgmd2html.StripHTMLV2(markup))))
}

func FormattingReplacer(b *gotgbot.Bot, chat *gotgbot.Chat, user *gotgbot.User, oldMsg string, buttons []db.Button) (res string, btns []db.Button) {
	const language = "uk"

	if strings.IndexByte(oldMsg, '{') < 0 {
		// No '{' means no placeholder can match: the body is returned untouched.
		return oldMsg, buttons
	}

	countStr := "0"
	if strings.Contains(oldMsg, "{count}") {
		countStr = cachedMemberCount(b, chat)
	}

	res = FillPlaceholders(oldMsg, user, chat.Title, countStr)

	response := rulesBtnRegex.FindStringSubmatch(oldMsg)
	if response == nil {
		return res, buttons
	}

	btns = append([]db.Button(nil), buttons...)

	rulesDb := rules.GetChatRulesInfo(chat.Id)
	if !rulesDb.HasContent() {
		return res, btns
	}

	rulesBtnText := rulesDb.RulesBtn
	if rulesBtnText == "" {
		tr := i18n.MustNewTranslator(language)
		defaultRulesText, _ := tr.GetString("button_rules_default")
		if defaultRulesText == "" {
			defaultRulesText = "Rules"
		}
		rulesBtnText = defaultRulesText
	}

	sameline := response[2] == "same"
	rulesButton := db.Button{
		Name:     rulesBtnText,
		Url:      fmt.Sprintf("https://t.me/%s?start=rules_%d", b.Username, chat.Id),
		SameLine: sameline,
	}

	if response[2] == "up" {
		btns = append([]db.Button{rulesButton}, buttons...)
	} else {
		btns = append(btns, rulesButton)
	}

	return res, btns
}

func GetFullName(firstName, lastName string) string {
	if lastName != "" {
		return firstName + " " + lastName
	}
	return firstName
}
