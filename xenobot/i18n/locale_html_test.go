//go:build testtools

package i18n

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The locale HTML test holds every text of every language to what Telegram's HTML parse mode takes, because
// replies are sent as HTML and Telegram refuses the whole message for one bad tag: "/log <category>" written
// raw is an unsupported start tag, so the member sees no reply at all. Help pages (keys ending in _help_msg)
// are left out: they go through formatting.ToTelegramHTML, which escapes such placeholders itself.

var (
	// localeHTMLTag matches one tag at the start of its input: an optional slash, a name, optional attributes.
	localeHTMLTag = regexp.MustCompile(`^<(/?)([a-zA-Z][a-zA-Z0-9-]*)(?:\s[^<>]*)?>`)
	// localeHTMLEntity matches an entity-shaped sequence at the start of its input.
	localeHTMLEntity = regexp.MustCompile(`^&(#[0-9]+|#[xX][0-9a-fA-F]+|[a-zA-Z][a-zA-Z0-9]*);`)
	// localeHTMLTelegramTags are the tags Telegram's HTML parse mode takes.
	localeHTMLTelegramTags = []string{
		"b", "strong", "i", "em", "u", "ins", "s", "strike", "del", "code", "pre", "a", "blockquote",
		"tg-spoiler", "span", "tg-emoji",
	}
	// localeHTMLNamedEntities are the named entities Telegram decodes; it also decodes every numeric one.
	localeHTMLNamedEntities = []string{"lt", "gt", "amp", "quot"}
)

// localeHTMLProblem reports the first thing in text that Telegram's HTML parse mode refuses or shows raw: a
// `<` that does not open or close a supported tag, tags that are not balanced, or an entity Telegram does not
// decode. A bare `&` and a bare `>` pass: Telegram takes both as text, and a button label, which is never
// parsed, has to keep them unescaped.
func localeHTMLProblem(text string) string {
	var stack []string
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '<':
			m := localeHTMLTag.FindStringSubmatch(text[i:])
			if m == nil {
				return fmt.Sprintf("a raw < at byte %d (write &lt;)", i)
			}
			name := strings.ToLower(m[2])
			if !slices.Contains(localeHTMLTelegramTags, name) {
				return "the tag <" + name + "> (write a placeholder as &lt;" + name + "&gt;)"
			}
			if m[1] == "" {
				stack = append(stack, name)
			} else {
				if len(stack) == 0 || stack[len(stack)-1] != name {
					return "unbalanced tags"
				}
				stack = stack[:len(stack)-1]
			}
			i += len(m[0]) - 1
		case '&':
			m := localeHTMLEntity.FindStringSubmatch(text[i:])
			if m != nil && !strings.HasPrefix(m[1], "#") && !slices.Contains(localeHTMLNamedEntities, m[1]) {
				return "the entity " + m[0] + " (Telegram decodes only &lt; &gt; &amp; &quot; and numeric entities)"
			}
		}
	}
	if len(stack) > 0 {
		return "unbalanced tags"
	}
	return ""
}

// localeHTMLTexts returns the texts of one locale value: the string itself, or the strings of a list.
func localeHTMLTexts(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []any:
		var texts []string
		for _, item := range v {
			if text, ok := item.(string); ok {
				texts = append(texts, text)
			}
		}
		return texts
	}
	return nil
}

func TestLocaleTextsAreTelegramHTML(t *testing.T) {
	var failures []string
	for _, lang := range staffLocales {
		checked := 0
		for key, value := range loadStaffLocale(t, lang) {
			if strings.HasSuffix(key, "_help_msg") {
				continue
			}
			for _, text := range localeHTMLTexts(value) {
				checked++
				if problem := localeHTMLProblem(text); problem != "" {
					failures = append(failures, fmt.Sprintf("%s:%s: %s", lang, key, problem))
				}
			}
		}
		if checked == 0 {
			t.Errorf("%s: no text was checked", lang)
		}
	}
	sort.Strings(failures)
	for _, failure := range failures {
		t.Error(failure)
	}
}

func TestLocaleHTMLProblem(t *testing.T) {
	for _, tc := range []struct {
		text string
		bad  bool
	}{
		{"Plain text.", false},
		{"<b>Bold</b> and <code>/log &lt;category&gt;</code>", false},
		{"<a href='%s'>link</a> <tg-spoiler>x</tg-spoiler> <strike>y</strike>", false},
		{"<blockquote expandable>quote</blockquote>", false},
		{"Rituals & Digest", false},
		{"2 > 1 and &#96;code&#96; and &amp; and &quot;", false},
		{"Usage: /log <category> or /nolog <category>", true},
		{"Usage: /addreaction <ключевое_слово> <эмодзи>", true},
		{"Usage: /github <user/repo>", true},
		{"<code><yes/on/no/off></code>", true},
		{"a < b", true},
		{"<b>open", true},
		{"<b><i>crossed</b></i>", true},
		{"closed</b>", true},
		{"line<br>break", true},
		{"a&nbsp;b", true},
	} {
		if got := localeHTMLProblem(tc.text); (got != "") != tc.bad {
			t.Errorf("localeHTMLProblem(%q) = %q, want a problem: %v", tc.text, got, tc.bad)
		}
	}
}
