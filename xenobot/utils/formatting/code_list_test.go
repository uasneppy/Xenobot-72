package formatting

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// codeListBrokenEntity finds an ampersand that does not start one of the entities html.EscapeString writes.
var codeListBrokenEntity = regexp.MustCompile(`&(amp;|lt;|gt;|#34;|#39;)?`)

// TestCodeListMessages is the unit half of the regression test of review B27: a list that fits one message
// is the same text the list commands always sent, and a longer one is cut between two names only.
func TestCodeListMessages(t *testing.T) {
	t.Parallel()

	const header = "Filters active in this chat:"

	if got := CodeListMessages(header, nil); len(got) != 1 || got[0] != header {
		t.Errorf("no names = %#v, want the header alone", got)
	}
	short := CodeListMessages(header, []string{"hello", "a<b>&c"})
	if want := header + "\n - <code>hello</code>\n - <code>a&lt;b&gt;&amp;c</code>"; len(short) != 1 || short[0] != want {
		t.Errorf("short list = %#v, want one message %q", short, want)
	}

	// 200 names of markup characters, an emoji and a line break, then one name that is too long for a
	// message by itself, one of emoji only and a short one.
	names := make([]string, 0, 203)
	for i := range 200 {
		names = append(names, fmt.Sprintf("kw%03d", i)+strings.Repeat(`&<>"'`, 15)+"😀\nx")
	}
	names = append(names, strings.Repeat("<", 5000), strings.Repeat("😀", 3000), "last")

	parts := CodeListMessages(header, names)
	if len(parts) < 3 {
		t.Fatalf("long list = %d message(s), want it cut into several", len(parts))
	}
	lines := 0
	for i, part := range parts {
		if n := utf16Len(part); n > MaxMessageLength {
			t.Errorf("message %d is %d UTF-16 units, over %d", i, n, MaxMessageLength)
		}
		if !utf8.ValidString(part) {
			t.Errorf("message %d cuts a character", i)
		}
		if !strings.HasPrefix(part, header+"\n - <code>") || !strings.HasSuffix(part, "</code>") {
			t.Errorf("message %d does not start with the header and end with a whole line", i)
		}
		opened, closed := strings.Count(part, "<code>"), strings.Count(part, "</code>")
		if opened != closed {
			t.Errorf("message %d has %d <code> and %d </code>", i, opened, closed)
		}
		lines += opened
		for _, entity := range codeListBrokenEntity.FindAllString(part, -1) {
			if entity == "&" {
				t.Errorf("message %d cuts an entity", i)
				break
			}
		}
	}
	if lines != len(names) {
		t.Errorf("the messages hold %d names, want %d", lines, len(names))
	}

	all := strings.Join(parts, "")
	for _, name := range names[:200] {
		if line := "\n - <code>" + html.EscapeString(name) + "</code>"; strings.Count(all, line) != 1 {
			t.Errorf("name %q is not in the messages exactly once", name[:5])
		}
	}
	if !strings.Contains(all, "\n - <code>"+strings.Repeat("&lt;", 100)) || !strings.Contains(all, "&lt;…</code>") {
		t.Error("the name that is too long was not shortened to a start and an ellipsis")
	}
	if !strings.HasSuffix(parts[len(parts)-1], "\n - <code>last</code>") {
		t.Errorf("the last message ends %q, want the last name", parts[len(parts)-1][len(parts[len(parts)-1])-30:])
	}
}
