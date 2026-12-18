//go:build testtools

package i18n

import (
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode/utf16"
)

// The help page length test holds every module help page (a key ending in _help_msg) of every language to
// one Telegram message, with the header that /help puts above a page that has no title of its own. /help
// sends a page as one message and never splits it, so a longer page fails to send in that language.

const (
	// helpPageTelegramLimit is Telegram's message limit in UTF-16 code units, counted after the tags are
	// parsed away.
	helpPageTelegramLimit = 4096
	// helpPageIconAllowance covers the module icon that /help puts before the module's name in the header
	// (helpModuleIcons in xenobot/modules, at most 3 UTF-16 units) and the space after it.
	helpPageIconAllowance = 4
)

var (
	// helpPageTelegramTag matches the tags formatting.ToTelegramHTML keeps as markup (the closed list of
	// telegramHTMLTagRe). Anything else in angle brackets is a placeholder such as <reply>: it is shown
	// as text, so it counts.
	helpPageTelegramTag = regexp.MustCompile(`(?i)</?(?:b|strong|i|em|u|ins|s|strike|del|code|pre|blockquote|tg-spoiler|span|tg-emoji|a)(?:\s[^>]*)?>`)
	// helpPageEntity matches the entities Telegram decodes to one character.
	helpPageEntity = regexp.MustCompile(`&(?:lt|gt|amp|quot|#[0-9]+|#[xX][0-9a-fA-F]+);`)
)

// helpPageVisibleLength counts a help text the way Telegram counts a message: Telegram's tags removed,
// entities decoded, UTF-16 code units. A page still written in Markdown keeps its markers in this count
// although formatting.ToTelegramHTML turns them into tags, so the count never comes out below what is sent.
func helpPageVisibleLength(text string) int {
	text = helpPageTelegramTag.ReplaceAllString(text, "")
	text = helpPageEntity.ReplaceAllStringFunc(text, html.UnescapeString)
	return len(utf16.Encode([]rune(text)))
}

// helpPageHasOwnTitle mirrors helpHasOwnTitle of xenobot/modules: a page that opens with one bold line and
// a blank line gets no header.
func helpPageHasOwnTitle(help string) bool {
	first, rest, found := strings.Cut(help, "\n")
	return found && strings.HasPrefix(first, "<b>") && strings.HasSuffix(first, "</b>") &&
		strings.Count(first, "<b>") == 1 && strings.HasPrefix(rest, "\n")
}

// helpPageLength is the length of the message /help sends for the page key: the page, and for a page
// without its own title the header line with the module's name and icon and the blank line after it
// (renderModuleHelp of xenobot/modules).
func helpPageLength(data map[string]any, key, help string) int {
	total := helpPageVisibleLength(help)
	if helpPageHasOwnTitle(help) {
		return total
	}
	module := strings.TrimSuffix(key, "_help_msg")
	label, _ := data["help_module_name_"+module].(string)
	if strings.TrimSpace(label) == "" {
		label = module
	}
	header, _ := data["helpers_module_help_header"].(string)
	header = strings.TrimRight(strings.ReplaceAll(header, "%s", label), "\n")
	return total + helpPageVisibleLength(header) + len("\n\n") + helpPageIconAllowance
}

func TestHelpPagesFitOneMessage(t *testing.T) {
	var failures []string
	for _, lang := range staffLocales {
		data := loadStaffLocale(t, lang)
		if header, _ := data["helpers_module_help_header"].(string); !strings.Contains(header, "%s") {
			failures = append(failures, fmt.Sprintf("%s: helpers_module_help_header is missing or has no %%s", lang))
		}
		pages := 0
		for key, value := range data {
			help, ok := value.(string)
			if !ok || !strings.HasSuffix(key, "_help_msg") {
				continue
			}
			pages++
			if total := helpPageLength(data, key, help); total > helpPageTelegramLimit {
				failures = append(failures, fmt.Sprintf("%s:%s is %d UTF-16 units with its header, over Telegram's %d: shorten it", lang, key, total, helpPageTelegramLimit))
			}
		}
		if pages == 0 {
			failures = append(failures, fmt.Sprintf("%s: no help page was found", lang))
		}
	}
	sort.Strings(failures)
	for _, failure := range failures {
		t.Error(failure)
	}
}

func TestHelpPageLength(t *testing.T) {
	data := map[string]any{
		"helpers_module_help_header": "Help for the module *%s*:\n\n",
		"help_module_name_staff":     "Staff Group",
	}
	// "Help for the module *Staff Group*:" is 34 units, then the blank line (2) and the icon allowance.
	header := 34 + 2 + helpPageIconAllowance
	for _, tc := range []struct {
		key, help string
		want      int
	}{
		{"staff_help_msg", "<b>👥 Staff Group</b>\n\nText.", 21},
		{"staff_help_msg", "Text.", 5 + header},
		{"staff_help_msg", "<b>Bold</b> and <code>/ban &lt;user&gt;</code>", 20 + header},
		{"staff_help_msg", "/ban <reply/username> 🔒", 24 + header},
		{"staff_help_msg", "<b>Title</b>\nNo blank line.", 20 + header},
		// No help_module_name_ key: the header carries the internal name, "Help for the module *other*:".
		{"other_help_msg", "Text.", 5 + 28 + 2 + helpPageIconAllowance},
	} {
		if got := helpPageLength(data, tc.key, tc.help); got != tc.want {
			t.Errorf("helpPageLength(%q, %q) = %d, want %d", tc.key, tc.help, got, tc.want)
		}
	}
}
