//go:build testtools

package formatting

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var (
	// Telegram shows these as written, so a marker or a command inside them is meant.
	helpCodeRe = regexp.MustCompile(`(?s)<(?:code|pre)(?:\s[^>]*)?>.*?</(?:code|pre)>`)
	helpTagRe  = regexp.MustCompile(`<[^>]*>`)
	// *bold*, `code`, _italic_ and [text](link) left in what is sent.
	helpMarkdownRe = regexp.MustCompile("[*`]|(?:^|[\\s(])_[^_\\n]+_(?:$|[\\s).,;:!?])|\\]\\(")
)

// A help page that has HTML tags is not converted from Markdown, so a page must be all one or the
// other: what /help sends shows no Markdown marker.
func TestHelpPagesSendNoMarkdown(t *testing.T) {
	for _, lang := range []string{"en", "es", "fr", "hi", "id", "pt", "ru", "uk"} {
		raw, err := os.ReadFile("../../../locales/" + lang + ".yml")
		if err != nil {
			t.Fatal(err)
		}
		var data map[string]any
		if err := yaml.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		pages := 0
		for key, value := range data {
			help, ok := value.(string)
			if !ok || !strings.HasSuffix(key, "_help_msg") {
				continue
			}
			pages++
			shown := helpTagRe.ReplaceAllString(helpCodeRe.ReplaceAllString(ToTelegramHTML(help), ""), "")
			if found := helpMarkdownRe.FindString(shown); found != "" {
				at := strings.Index(shown, found)
				t.Errorf("%s: %s shows Markdown: %q", lang, key, shown[max(at-30, 0):min(at+50, len(shown))])
			}
		}
		if pages == 0 {
			t.Errorf("%s: no help page was found", lang)
		}
	}
}
