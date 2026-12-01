// Package chatprompt assembles the three strings of a conversation request:
// the static system text (the persona and archive), the short dynamic system
// text, and the one user text with its labelled sections. It is a leaf (the
// standard library and xenopersona only), so the bot and the chat spike tool
// build exactly the same request.
//
// Nothing here carries a user ID, a username or a chat ID: only first names,
// the group's title and language, the date and the bot's own username.
package chatprompt

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/xenopersona"
)

const (
	// BotName is how the bot's own lines are labelled in the transcript.
	BotName = "Xenobot-72"
	// MaxMessageRunes caps the message being answered.
	MaxMessageRunes = 1500
	// MaxQuotedRunes caps a quoted message and every transcript entry.
	MaxQuotedRunes = 600
	// MaxFileNameRunes caps an attached file's name.
	MaxFileNameRunes = 64
	// MaxFileContentRunes caps an attached text file's body.
	MaxFileContentRunes = 8000
	// MaxNameRunes caps a first name.
	MaxNameRunes = 32
	// MaxTitleRunes caps the group's title.
	MaxTitleRunes = 64
	// NoText stands in for a message with no usable text.
	NoText = "(no text)"
	// DefaultName stands in for an empty first name.
	DefaultName = "resident"
)

// File is one attached UTF-8 text file included in a conversation request as
// untrusted member data.
type File struct {
	Name    string
	Content string
}

// Turn is one line of the conversation: a member's message or one of the
// bot's own replies.
type Turn struct {
	// Name is the member's first name; ignored for the bot's own lines.
	Name string
	Text string
	// Bot marks the bot's own reply.
	Bot bool
}

// Chat is the per-chat context of the dynamic system text.
type Chat struct {
	Title    string
	Language string
	// Date is today's date in the group's zone, already formatted.
	Date string
	// BotUsername is the bot's Telegram username, without the @.
	BotUsername string
	// Tone is the group's tone (see ToneLine); 0 adds nothing.
	Tone int
	// Card is the group's character card as stored (see CardBlock); blank adds nothing.
	Card string
	// Style is the group's style line (see StyleLine, already code-owned text); blank adds nothing.
	Style string
	// ReplyLanguage is the language the reply must be in (see ReplyLanguageName), spelled for the
	// instruction; blank adds no instruction, only the label.
	ReplyLanguage string
}

// Static returns the static system text, the same bytes for every chat.
func Static() string {
	return xenopersona.StaticSystemText()
}

// StaticFor returns the static system text for the group's language code: the Ukrainian variant for
// "uk", the default text otherwise. The code is the group's stored setting, never a guess about a
// message, so each variant is the same bytes for every chat of that language.
func StaticFor(code string) string {
	return xenopersona.StaticSystemTextFor(code)
}

// languageNames is the English name of each language the bot has a locale for, so an instruction
// reads "Reply in Ukrainian" and not "Reply in Українська".
var languageNames = map[string]string{
	"uk": "Ukrainian", "en": "English", "es": "Spanish", "fr": "French",
	"hi": "Hindi", "ru": "Russian", "pt": "Portuguese", "id": "Indonesian",
}

// ReplyLanguageName spells a group's language for an instruction: the English name and, when it
// differs, the language's own name ("Ukrainian (Українська)"). An unknown code uses the own name
// alone, and nothing known at all returns "".
func ReplyLanguageName(code, own string) string {
	own = Clean(own, 40)
	english := languageNames[strings.ToLower(strings.TrimSpace(code))]
	switch {
	case english == "":
		return own
	case own == "" || strings.EqualFold(own, english):
		return english
	}
	return english + " (" + own + ")"
}

// ReplyLanguageLine is the instruction in the dynamic system block: an imperative, not a label.
func ReplyLanguageLine(language string) string {
	language = Clean(language, 60)
	if language == "" {
		return ""
	}
	return "Reply language: reply in " + language + ". Earlier replies of yours in the conversation may be in another language; " +
		"that is no precedent. Use another language only when the member explicitly asks for it in the message you answer."
}

// ReplyLanguageReminder repeats the instruction as the very last line of the user turn, where a model
// weighs it most. It is code-owned text and names no one.
func ReplyLanguageReminder(language string) string {
	language = Clean(language, 60)
	if language == "" {
		return ""
	}
	return "Reply language: " + language + " (unless the member explicitly asks for another language in the last message)."
}

// Dynamic returns the short per-chat system block that follows the static
// text.
func Dynamic(c Chat) string {
	title := Clean(c.Title, MaxTitleRunes)
	if title == "" {
		title = "(untitled)"
	}
	language := Clean(c.Language, 40)
	if language == "" {
		language = "unknown"
	}
	lines := []string{
		"Current group: " + title,
		"Group language: " + language,
		"Today's date: " + Clean(c.Date, 40),
	}
	if line := ReplyLanguageLine(c.ReplyLanguage); line != "" {
		lines = append(lines, line)
	}
	if user := Clean(c.BotUsername, 32); user != "" {
		lines = append(lines, "Your Telegram username: "+user)
	}
	// The code-owned lines come first and the admins' card last, so the card can never sit between
	// them and the end of the block.
	if tone := ToneLine(c.Tone); tone != "" {
		lines = append(lines, tone)
	}
	if style := Clean(c.Style, 400); style != "" {
		lines = append(lines, style)
	}
	if card := CardBlock(c.Card); card != "" {
		lines = append(lines, card)
	}
	return strings.Join(lines, "\n")
}

// User returns the one user text: the recent conversation oldest first, the
// message the speaker replies to when that is someone else's, the message to
// answer, and a closing line that restates that all of it is conversation.
func User(history []Turn, quoted *Turn, message Turn) string {
	return UserWithFiles(history, quoted, message, nil)
}

// UserWithFiles is User with optional attached UTF-8 text files framed as
// untrusted member data before the closing instruction reminder.
func UserWithFiles(history []Turn, quoted *Turn, message Turn, files []File) string {
	return UserWithAmbient(nil, history, quoted, message, files)
}

// CleanFileContent removes control and format characters while preserving line
// breaks and tabs for readability, trims outer whitespace and caps the result
// at max runes.
func CleanFileContent(s string, max int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return cutRunes(NeutralizeReplyTags(strings.TrimSpace(b.String())), max)
}

// line renders one turn as "name: text" on a single line, so no member can
// start a line of their own and forge a section label.
func line(t Turn, max int) string {
	text := Clean(t.Text, max)
	if text == "" {
		text = NoText
	}
	if t.Bot {
		return BotName + ": " + text
	}
	return Name(t.Name) + ": " + text
}

// Name cleans a first name: control and bidirectional characters removed,
// whitespace collapsed, cut to MaxNameRunes, an empty one replaced by
// DefaultName, and a member who calls themselves Xenobot-72 marked as a member
// so their lines cannot pass for the bot's.
func Name(s string) string {
	name := Clean(s, MaxNameRunes)
	if name == "" {
		return DefaultName
	}
	if strings.Contains(strings.ToLower(name), strings.ToLower(BotName)) {
		return name + " (member)"
	}
	return name
}

// Clean removes control characters (newlines included), bidirectional
// controls and other format characters, collapses runs of whitespace to one
// space, defangs reply tags (NeutralizeReplyTags), trims, and cuts the result
// to max runes.
func Clean(s string, max int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			space = true
			continue
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return cutRunes(NeutralizeReplyTags(b.String()), max)
}

func cutRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	n := 0
	for i := range s {
		if n == max {
			return strings.TrimSpace(s[:i])
		}
		n++
	}
	return s
}

// StripMention removes every "@username" of the bot from text, compared
// without regard to case, so the model does not read its own handle as part
// of the message. Telegram usernames are ASCII, so the comparison is made on
// the text's own bytes.
func StripMention(text, username string) string {
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	if username == "" {
		return text
	}
	n := len(username)
	var b strings.Builder
	last := 0
	for i := 0; i < len(text); i++ {
		if text[i] != '@' || i+1+n > len(text) || !strings.EqualFold(text[i+1:i+1+n], username) {
			continue
		}
		end := i + 1 + n
		// Only a whole handle: the next rune must not continue a username.
		if end < len(text) {
			r, _ := utf8.DecodeRuneInString(text[end:])
			if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
				continue
			}
		}
		b.WriteString(text[last:i])
		last = end
		i = end - 1
	}
	b.WriteString(text[last:])
	return strings.TrimSpace(b.String())
}
