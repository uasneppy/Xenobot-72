//go:build testtools

package i18n

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// liveChecksPages are the two pages of the list a person works through by hand in Telegram.
var liveChecksPages = map[string]string{
	"en": "../../docs/src/content/docs/contributing/live-checks.md",
	"uk": "../../docs/src/content/docs/uk/live-checks.md",
}

var (
	liveChecksBold    = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	liveChecksCommand = regexp.MustCompile("`/([a-z]+)")
	liveChecksFilled  = regexp.MustCompile(`\{[a-z_]+\}|%[sd]`)
)

// liveChecksName is a button or page name without its icon, its state and the signs around it.
func liveChecksName(s string) string {
	return strings.TrimFunc(liveChecksFilled.ReplaceAllString(s, ""), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// liveChecksBlocks cuts a page at its headings, list items and table rows below the first heading, each on one line and
// a step without its title.
func liveChecksBlocks(t *testing.T, path string) (steps, rest []string) {
	t.Helper()
	page, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the page: %v", err)
	}
	_, page2, found := strings.Cut(string(page), "\n## ")
	if !found {
		t.Fatalf("%s has no heading", path)
	}
	for _, block := range strings.Split(page2, "\n\n") {
		text := strings.Join(strings.Fields(block), " ")
		if title, body, ok := strings.Cut(text, "** "); ok && strings.HasPrefix(title, "- [ ] **") {
			steps = append(steps, body)
			continue
		}
		rest = append(rest, text)
	}
	return steps, rest
}

// TestLiveChecksUseTheBotsWords holds the two live-check pages to the bot: a name in bold is a button or a page as the
// locale file has it (a renamed button breaks the page here and not in front of the reader), a command is one the bot's
// texts know, and both pages ask for the same 26 steps with the same commands.
func TestLiveChecksUseTheBotsWords(t *testing.T) {
	const steps = 26
	commands := map[string][][]string{}
	for lang, path := range liveChecksPages {
		names, texts := map[string]bool{}, &strings.Builder{}
		for _, value := range loadStaffLocale(t, lang) {
			if text, ok := value.(string); ok {
				names[liveChecksName(text)] = true
				texts.WriteString(text + "\n")
			}
		}
		list, rest := liveChecksBlocks(t, path)
		if len(list) != steps {
			t.Fatalf("%s has %d steps, want %d", path, len(list), steps)
		}
		for i, block := range slices.Concat(list, rest) {
			// The first words of a preparation item are its heading.
			if strings.HasPrefix(block, "- **") {
				block = regexp.MustCompile(`- \*\*[^*]+\*\* `).ReplaceAllString(block, "")
			}
			for _, m := range liveChecksBold.FindAllStringSubmatch(block, -1) {
				if !names[liveChecksName(m[1])] {
					t.Errorf("%s, block %d: %q is no button or page of the bot", path, i+1, m[1])
				}
			}
			found := map[string]bool{}
			for _, m := range liveChecksCommand.FindAllStringSubmatch(block, -1) {
				found[m[1]] = true
				if !regexp.MustCompile(`/` + m[1] + `\b`).MatchString(texts.String()) {
					t.Errorf("%s, block %d: no text of the bot names /%s", path, i+1, m[1])
				}
			}
			commands[lang] = append(commands[lang], slices.Sorted(maps.Keys(found)))
		}
	}
	for i := range steps {
		if en, uk := commands["en"][i], commands["uk"][i]; !slices.Equal(en, uk) {
			t.Errorf("step %d names the commands %v in English and %v in Ukrainian", i+1, en, uk)
		}
	}
}
