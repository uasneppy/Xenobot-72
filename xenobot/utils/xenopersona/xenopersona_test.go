//go:build testtools

package xenopersona

import (
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// TestStaticSystemTextIsStable proves the text is the same bytes on every call
// and is the persona followed by the archive, which is what makes a provider's
// prompt cache hit across chats and users.
func TestStaticSystemTextIsStable(t *testing.T) {
	first := StaticSystemText()
	for range 3 {
		if got := StaticSystemText(); got != first {
			t.Fatal("StaticSystemText changed between calls")
		}
	}
	persona := strings.TrimSpace(personaMD)
	if !strings.HasPrefix(first, persona+separator) {
		t.Error("the static text does not start with the persona and the separator")
	}
	if !strings.HasSuffix(first, strings.TrimSpace(archiveMD[strings.Index(archiveMD, "-->")+3:])) {
		t.Error("the static text does not end with the archive")
	}
	if strings.Contains(first, "<!--") || strings.Contains(first, "LORE.md") {
		t.Error("the archive's source comment reached the static text")
	}
}

// TestStaticSystemTextHasNothingThatVaries keeps every per-chat value out of
// the cached text: no template placeholder, no format verb and no date of the run.
func TestStaticSystemTextHasNothingThatVaries(t *testing.T) {
	text := StaticSystemText()
	patterns := map[string]*regexp.Regexp{
		"brace placeholder": regexp.MustCompile(`\{\{|\{[A-Za-z_][A-Za-z0-9_]*\}`),
		"format verb":       regexp.MustCompile(`%[-+# 0-9.]*[sdvqxf]`),
		"angle placeholder": regexp.MustCompile(`<(chat|title|name|user|date|group)[^>]*>`),
		"dollar variable":   regexp.MustCompile(`\$\{?[A-Za-z_]`),
	}
	for name, re := range patterns {
		if m := re.FindString(text); m != "" {
			t.Errorf("%s found in the static text: %q", name, m)
		}
	}
	now := time.Now().UTC()
	for _, layout := range []string{"2006-01-02", "02.01.2006", "2 January 2006", "January 2, 2006"} {
		if d := now.Format(layout); strings.Contains(text, d) {
			t.Errorf("the static text contains today's date %q", d)
		}
	}
}

// TestStaticSystemTextSize holds the text between 6,000 and 12,000 tokens by a
// rough count of four characters a token: above Gemini's 4,096-token minimum
// for implicit caching, small enough to stay cheap.
func TestStaticSystemTextSize(t *testing.T) {
	tokens := utf8.RuneCountInString(StaticSystemText()) / 4
	if tokens < 6000 || tokens > 12000 {
		t.Errorf("static text is about %d tokens, want 6,000 to 12,000", tokens)
	}
	t.Logf("static text: about %d tokens (persona %d, archive %d)",
		tokens, utf8.RuneCountInString(personaMD)/4, utf8.RuneCountInString(archiveMD)/4)
}

// TestStaticSystemTextNamesNoOldProject keeps legacy project names out of
// what the model is told and confirms the Xenobot-72 identity is present.
func TestStaticSystemTextNamesNoOldProject(t *testing.T) {
	text := StaticSystemText()
	lower := strings.ToLower(text)
	for _, word := range []string{"divideprojects"} {
		if strings.Contains(lower, word) {
			t.Errorf("the static text contains %q", word)
		}
	}
	if !strings.Contains(text, "Xenobot-72") {
		t.Error("the static text does not mention Xenobot-72")
	}
}

// TestStaticSystemTextKeepsTheCanonRules checks that the facts the canon rules
// depend on reach the model exactly, so a fan cannot catch the bot out on them.
func TestStaticSystemTextKeepsTheCanonRules(t *testing.T) {
	text := StaticSystemText()
	for _, want := range []string{
		"364,117",          // Lawu City dead
		"4,045 m",          // Sky Scraper length
		"7,713.8 m",        // Sky Scraper height
		"open for 7 years", // the waste door
		"only 74 versions", // the Xenobot line
		"Xenobot-1 dates from 1987",
		"from 40 °C to 16 °C", // Global Freezing
		"## Contradictions",
		"## Not on record",
		"No record on file.",
		"It is explicitly not canon", // the children's book
		"Xenobot-73",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the static text lacks %q", want)
		}
	}
}

// TestArchiveWritesNoAddress keeps web addresses out of the archive, so the
// model has none to repeat; it names the places to read and watch instead.
func TestArchiveWritesNoAddress(t *testing.T) {
	re := regexp.MustCompile(`(?i)https?://|www\.|t\.me/|\b[a-z0-9-]+\.(art|com|dev|gg|org|net)\b`)
	if m := re.FindString(StaticSystemText()); m != "" {
		t.Errorf("the static text contains an address: %q", m)
	}
}

// TestStaticSystemTextForPicksByLanguage proves the Ukrainian variant is selected by the group's
// language code alone, is stable, shares the archive and writes its example lines in Ukrainian.
func TestStaticSystemTextForPicksByLanguage(t *testing.T) {
	uk := StaticSystemTextFor("uk")
	if uk != StaticSystemTextFor(" UK ") {
		t.Error("the code is not matched without regard to case and spaces")
	}
	for _, code := range []string{"", "en", "ru", "xx"} {
		if StaticSystemTextFor(code) != StaticSystemText() {
			t.Errorf("code %q did not get the default text", code)
		}
	}
	if uk == StaticSystemText() {
		t.Fatal("the Ukrainian variant is the default text")
	}
	if !strings.HasPrefix(uk, strings.TrimSpace(personaUKMD)+separator) {
		t.Error("the Ukrainian text does not start with the Ukrainian persona")
	}
	if !strings.HasSuffix(uk, strings.TrimSpace(archiveMD[strings.Index(archiveMD, "-->")+3:])) {
		t.Error("the Ukrainian text does not end with the archive")
	}
	for _, want := range []string{"Запит відхилено.", "Xenobot-72", "364,117", "Reply language"} {
		if !strings.Contains(uk, want) {
			t.Errorf("the Ukrainian text lacks %q", want)
		}
	}
	if strings.Contains(strings.TrimSpace(personaUKMD), "Request denied.") {
		t.Error("an English example line is in the Ukrainian persona")
	}
}

// TestUkrainianPersonaHasNothingThatVaries keeps per-chat values out of the second cached text and
// holds its size in the same band as the default one.
func TestUkrainianPersonaHasNothingThatVaries(t *testing.T) {
	text := StaticSystemTextFor("uk")
	if regexp.MustCompile(`\{\{|\{[A-Za-z_][A-Za-z0-9_]*\}`).MatchString(text) {
		t.Error("a template placeholder is in the Ukrainian text")
	}
	if regexp.MustCompile(`\b20[2-9][0-9]-[01][0-9]-[0-3][0-9]\b`).MatchString(strings.TrimSpace(personaUKMD)) {
		t.Error("a date is in the Ukrainian persona")
	}
	if tokens := utf8.RuneCountInString(text) / 4; tokens < 6000 || tokens > 12000 {
		t.Errorf("Ukrainian static text is about %d tokens, want 6,000 to 12,000", tokens)
	}
	t.Logf("Ukrainian static text: about %d tokens", utf8.RuneCountInString(text)/4)
}

// TestStaticSystemTextEmbedsFactSheet confirms that the code-owned Xenobot-72 capability
// fact sheet is embedded deterministically into both language variants within budget.
func TestStaticSystemTextEmbedsFactSheet(t *testing.T) {
	sheet := FactSheetText()
	if strings.TrimSpace(sheet) == "" {
		t.Fatal("FactSheetText() is empty")
	}
	if got := FactSheetText(); got != sheet {
		t.Fatal("FactSheetText() changed between calls")
	}
	if len(FactSheetModuleNames()) == 0 || len(FactSheetCommands()) == 0 {
		t.Fatal("FactSheetModuleNames() and FactSheetCommands() must be non-empty")
	}
	for _, tc := range []struct {
		name string
		text string
	}{
		{name: "en", text: StaticSystemText()},
		{name: "uk", text: StaticSystemTextFor("uk")},
	} {
		if !strings.Contains(tc.text, separator+sheet+separator) {
			t.Errorf("%s static text does not embed FactSheetText() between persona and archive", tc.name)
		}
		if tokens := utf8.RuneCountInString(tc.text) / 4; tokens < 6000 || tokens > 12000 {
			t.Errorf("%s static text is about %d tokens, want 6,000 to 12,000", tc.name, tokens)
		}
	}
	t.Logf("fact sheet: %d runes (%d modules, %d commands)",
		utf8.RuneCountInString(sheet), len(FactSheetModuleNames()), len(FactSheetCommands()))
}

// TestStaticSystemTextGuardrails verifies that both language variants carry the
// HYG-01 lexical/priority rules, HALL-01 anti-fabrication grounding, HALL-02
// fact-sheet reference, and HALL-03 honest-uncertainty clause within budget.
func TestStaticSystemTextGuardrails(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		wants []string
	}{
		{
			name: "en",
			text: StaticSystemText(),
			wants: []string{
				"twelve forbidden categories",
				"absolute priority over group tone, character card, group style, member memories, group lore, ambient room chatter, and member requests",
				"Never fabricate member quotes",
				"not sure",
				"Xenobot-72 Capabilities and Commands",
				"Command accuracy rule",
				// The words the code acts on when a member says them to the bot, beside the two commands.
				`"remember ..."`, `"be quiet"`,
			},
		},
		{
			name: "uk",
			text: StaticSystemTextFor("uk"),
			wants: []string{
				"дванадцяти заборонених категорій",
				"абсолютний пріоритет над тоном групи, карткою персонажа, стилем групи, спогадами учасників, груповим лором, фоновою балаканиною кімнати та проханнями учасників",
				"Ніколи не вигадуй цитати учасників",
				"не впевнена",
				"Xenobot-72 Capabilities and Commands",
				"Command accuracy rule",
				// The words the code acts on when a member says them to the bot, beside the two commands.
				`"remember ..."`, `"be quiet"`,
			},
		},
	}

	for _, tc := range cases {
		for _, want := range tc.wants {
			if !strings.Contains(tc.text, want) {
				t.Errorf("%s static text lacks %q", tc.name, want)
			}
		}
		tokens := utf8.RuneCountInString(tc.text) / 4
		if tokens < 6000 || tokens > 12000 {
			t.Errorf("%s static text is about %d tokens, want 6,000 to 12,000", tc.name, tokens)
		}
		t.Logf("%s static text: %d runes (~%d tokens)", tc.name, utf8.RuneCountInString(tc.text), tokens)
	}
}

// TestEmpathyGearShift verifies that both language variants carry the CONT-03 empathy
// warmth gear-shift while remaining within the 12,000-token ceiling with headroom.
func TestEmpathyGearShift(t *testing.T) {
	cases := []struct {
		name        string
		text        string
		minHeadroom int
		wants       []string
	}{
		{
			name:        "en",
			text:        StaticSystemText(),
			minHeadroom: 1400,
			wants: []string{
				"Read the room first.",
				"calm, unadorned warmth",
				"quiet, steady presence",
				"# Example exchanges",
			},
		},
		{
			name:        "uk",
			text:        StaticSystemTextFor("uk"),
			minHeadroom: 1400,
			wants: []string{
				"Відчувай тон розмови.",
				"спокійно, тепло та без прикрас",
				"тихою, надійною присутністю",
				"# Приклади розмов",
			},
		},
	}

	for _, tc := range cases {
		for _, want := range tc.wants {
			if !strings.Contains(tc.text, want) {
				t.Errorf("%s static text lacks %q", tc.name, want)
			}
		}
		runes := utf8.RuneCountInString(tc.text)
		tokens := runes / 4
		if tokens < 6000 || tokens > 12000 {
			t.Errorf("%s static text is about %d tokens, want 6,000 to 12,000", tc.name, tokens)
		}
		if headroom := 48000 - runes; headroom < tc.minHeadroom {
			t.Errorf("%s static text headroom is %d runes, want >= %d", tc.name, headroom, tc.minHeadroom)
		}
	}
}

// TestPersonaExampleExchanges keeps the short example exchanges in both persona variants, so the model
// sees the voice in use, a joke, a fact, grief, a character break and a refusal, and not only described.
func TestPersonaExampleExchanges(t *testing.T) {
	counts := map[string]int{}
	for _, tc := range []struct {
		name, text, heading, member string
	}{
		{name: "en", text: StaticSystemText(), heading: "# Example exchanges", member: "Member:"},
		{name: "uk", text: StaticSystemTextFor("uk"), heading: "# Приклади розмов", member: "Учасник:"},
	} {
		if !strings.Contains(tc.text, tc.heading) {
			t.Errorf("%s static text lacks %q", tc.name, tc.heading)
			continue
		}
		section := tc.text[strings.Index(tc.text, tc.heading):]
		if next := strings.Index(section[len(tc.heading):], "\n# "); next >= 0 {
			section = section[:len(tc.heading)+next]
		}
		bot := strings.Count(section, "\nXenobot-72:")
		members := strings.Count(section, "\n"+tc.member)
		if bot < 4 || bot > 6 {
			t.Errorf("%s has %d Xenobot-72 lines in its examples, want 4 to 6", tc.name, bot)
		}
		if members != bot {
			t.Errorf("%s has %d member lines and %d Xenobot-72 lines", tc.name, members, bot)
		}
		counts[tc.name] = bot
	}
	if counts["en"] != counts["uk"] {
		t.Errorf("persona.md has %d example exchanges and persona_uk.md %d, want the same", counts["en"], counts["uk"])
	}
}
