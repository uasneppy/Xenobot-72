package modules

import (
	"strings"
	"testing"
)

func TestNormalizeRulesForHTML(t *testing.T) {
	t.Parallel()

	t.Run("empty string returns empty", func(t *testing.T) {
		t.Parallel()
		if got := normalizeRulesForHTML(""); got != "" {
			t.Fatalf("normalizeRulesForHTML(%q) = %q, want %q", "", got, "")
		}
	})

	t.Run("whitespace only returns empty", func(t *testing.T) {
		t.Parallel()
		if got := normalizeRulesForHTML("   "); got != "" {
			t.Fatalf("normalizeRulesForHTML(%q) = %q, want %q", "   ", got, "")
		}
	})

	htmlPassthroughCases := []struct {
		name  string
		input string
	}{
		{name: "bold tag", input: "<b>Rule 1</b>"},
		{name: "self-closing tag", input: "<br/>"},
		{name: "mixed text with HTML tag", input: "some text <b>bold</b> more"},
	}
	for _, tc := range htmlPassthroughCases {

		t.Run(tc.name+" passthrough", func(t *testing.T) {
			t.Parallel()
			got := normalizeRulesForHTML(tc.input)
			if got != tc.input {
				t.Fatalf("normalizeRulesForHTML(%q) = %q, want unchanged %q", tc.input, got, tc.input)
			}
		})
	}

	// Review B6: every writer stores HTML (the output of MD2HTMLV2), so a stored text with no tag is sent as
	// it is. Converting it again showed members "&amp;" for "&" and read a literal * or _ as formatting.
	storedHTMLCases := []struct {
		name  string
		input string
	}{
		{name: "escaped ampersand", input: "Be nice &amp; respectful"},
		{name: "escaped angle brackets", input: "1 &lt; 2 &gt; 0"},
		{name: "literal asterisks", input: "2 * 3 = 6 and *stars*"},
		{name: "literal underscores", input: "snake_case_name and _this_"},
		{name: "literal backticks and brackets", input: "`code` and [text](https://example.com)"},
		{name: "escaped tag next to a real one", input: "<b>Rule 1</b>: no &lt;script&gt;"},
	}
	for _, tc := range storedHTMLCases {

		t.Run(tc.name+" stays as stored", func(t *testing.T) {
			t.Parallel()
			if got := normalizeRulesForHTML(tc.input); got != tc.input {
				t.Fatalf("normalizeRulesForHTML(%q) = %q, want unchanged", tc.input, got)
			}
		})
	}

	// A "<" outside a tag is the one thing no writer stores. A row with one and no tag is raw text, which
	// Telegram would refuse as HTML, so it is still converted and its "<" escaped.
	t.Run("raw angle bracket with no tag is escaped", func(t *testing.T) {
		t.Parallel()
		input := "1 < 2 > 0"
		got := normalizeRulesForHTML(input)
		if strings.Contains(got, "<") || !strings.Contains(got, "&lt;") {
			t.Fatalf("normalizeRulesForHTML(%q) = %q, want the bracket escaped", input, got)
		}
	})
}
