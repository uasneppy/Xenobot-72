//go:build testtools

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lookalike"
)

// judge answers every request with what verdict says of its message text.
func spamJudge(t *testing.T, verdict func(text string) (probability float64, language string)) (string, *[]string) {
	t.Helper()
	bodies := &[]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		*bodies = append(*bodies, string(raw))
		var req struct {
			State jev.State `json:"state"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Errorf("unreadable request: %v", err)
		}
		probability, language := verdict(req.State.Message.Text)
		_, _ = fmt.Fprintf(w, `{"model":"jev-1.14.0","answers":{"decision":{"probabilities":{"delete":%v}},"language":{"choice":%q}},"usage":{"input_tokens":100,"output_tokens":5}}`,
			probability, language)
	}))
	t.Cleanup(server.Close)
	return server.URL, bodies
}

// The request of a line is the bot's own: the shared assembly, with what the text does not show.
func TestSpamRequestIsTheBots(t *testing.T) {
	url, bodies := spamJudge(t, func(string) (float64, string) { return 0.1, "other" })
	const text = "мoнети тут https://a.example.com/x" // a Latin o
	line, _ := json.Marshal(example{
		Text: text, Label: "spam", Language: "uk",
		Links: []string{"https://b.example.com/hidden"}, Quote: "join https://c.example.com", Forward: true,
	})
	if out, err := runTool(t, url, "spam", "-in", fixture(t, string(line)), "-yes"); err != nil {
		t.Fatalf("run() error = %v\n%s", err, out)
	}
	want, _ := json.Marshal(jev.StateOf(jev.Facts{
		Title: "Тестова група", Language: "uk", FirstSeenDaysAgo: 30, MessagesLastHour: 1,
		Text: text, QuotedExternal: "join https://c.example.com", IsForward: true, HasDisguisedLetters: true,
		LinkDomains: []string{"a.example.com", "c.example.com", "b.example.com"},
	}))
	if len(*bodies) != 1 || !strings.HasPrefix((*bodies)[0], `{"state":`+string(want)+`,"model":`) {
		t.Errorf("request =\n%s\nwant the state\n%s", *bodies, want)
	}
}

// With no file the checked-in samples are measured.
func TestSpamMeasuresTheSamples(t *testing.T) {
	examples, err := parseExamples(strings.NewReader(string(sampleFile)))
	if err != nil {
		t.Fatal(err)
	}
	label := map[string]example{}
	for _, ex := range examples {
		label[ex.Text] = ex
	}
	url, bodies := spamJudge(t, func(text string) (float64, string) {
		language := "other"
		if label[text].Language == "en" {
			language = "english"
		}
		if label[text].Label == "spam" {
			return 0.99, language
		}
		return 0.01, language
	})
	out, err := runTool(t, url, "spam")
	if err != nil || len(*bodies) != 0 || !strings.Contains(out, "120 requests") {
		t.Fatalf("run() without -yes: error = %v after %d requests\n%s", err, len(*bodies), out)
	}
	out, err = runTool(t, url, "spam", "-yes")
	if err != nil || len(*bodies) != 120 {
		t.Fatalf("run() error = %v after %d requests\n%s", err, len(*bodies), out)
	}
	wantContains(t, section(t, out, "all"), "60 spam, 60 good", "right 120 of 120, missed 0 spam, wrongly deleted 0 good")
	for _, language := range []string{"uk", "ru", "en"} {
		wantContains(t, section(t, out, language), "20 spam, 20 good", "right 40 of 40", "suggested bar: 0.95")
	}
	wantContains(t, out, "tokens: 12000 in, 600 out")
}

// The present bars, a suggestion for each language and one for each of the bot's two bars. Fewest good
// messages lost comes first, then the most spam caught, then the higher bar.
func TestSpamSuggestsABar(t *testing.T) {
	url, _ := spamJudge(t, func(text string) (float64, string) {
		var probability float64
		language := "other"
		if strings.Contains(text, "english") {
			language = "english"
		}
		_, _ = fmt.Sscanf(text[strings.Index(text, "p=")+2:], "%f", &probability)
		return probability, language
	})
	var lines []string
	add := func(n int, label, language, text string) {
		for range n {
			lines = append(lines, row(label, language, "SECRETTEXT "+text))
		}
	}
	add(9, "spam", "uk", "p=0.75")
	add(3, "spam", "uk", "p=0.92")
	add(10, "good", "uk", "p=0.55")
	add(10, "spam", "en", "english p=0.90")
	add(1, "good", "en", "english p=0.85") // the one the English bar deletes
	add(10, "good", "en", "english p=0.20")
	add(1, "good", "ru", "p=0.40")
	out, err := runTool(t, url, "spam", "-in", fixture(t, lines...), "-yes")
	if err != nil {
		t.Fatalf("run() error = %v\n%s", err, out)
	}
	uk := section(t, out, "uk")
	wantContains(t, uk, "right 13 of 22, missed 9 spam, wrongly deleted 0 good", "suggested bar: 0.75 (good lost 0/10 0.0%, spam caught 12/12 100.0%)")
	en := section(t, out, "en")
	wantContains(t, en, "right 20 of 21, missed 0 spam, wrongly deleted 1 good", "suggested bar: 0.90 (good lost 0/11 0.0%, spam caught 10/10 100.0%)")
	if ru := section(t, out, "ru"); strings.Contains(ru, "suggested") {
		t.Errorf("one example gives a suggestion:\n%s", ru)
	}
	// Lines are named by their number, never by their text.
	wantContains(t, out, "missed spam, by line: 1, 2, 3, 4, 5, 6, 7, 8, 9\n", "wrongly deleted, by line: 33\n",
		"read as English", "now 0.80, suggested 0.90", "everything else", "now 0.90, suggested 0.75")
}

// A suggestion weighs good messages lost against spam caught, so it needs both kinds: of spam alone the lowest
// bar loses nothing.
func TestSpamSuggestsNothingFromOneKind(t *testing.T) {
	for name, count := range map[string]map[string]int{
		"spam alone": {"spam": 30}, "good alone": {"good": 30}, "hardly any good": {"spam": 30, "good": 2},
	} {
		url, _ := spamJudge(t, func(string) (float64, string) { return 0.35, "other" })
		var lines []string
		for label, n := range count {
			for range n {
				lines = append(lines, row(label, "uk", "SECRETTEXT"))
			}
		}
		out, err := runTool(t, url, "spam", "-in", fixture(t, lines...), "-yes")
		if err != nil {
			t.Fatalf("%s: run() error = %v\n%s", name, err, out)
		}
		if strings.Contains(out, "suggested bar") || strings.Contains(out, "suggested 0.") {
			t.Errorf("%s gives a suggestion:\n%s", name, out)
		}
		wantContains(t, section(t, out, "uk"), "no suggestion")
	}
}

// -limit takes the same share of every language and label, and the file's own line numbers stay.
func TestSpamLimit(t *testing.T) {
	var seen []string
	url, _ := spamJudge(t, func(text string) (float64, string) { seen = append(seen, text); return 0.5, "other" })
	var lines []string
	for _, language := range []string{"uk", "en"} {
		for _, label := range []string{"spam", "good"} {
			for i := range 10 {
				lines = append(lines, row(label, language, fmt.Sprintf("SECRETTEXT %s %s %d", language, label, i)))
			}
		}
	}
	out, err := runTool(t, url, "spam", "-in", fixture(t, lines...), "-limit", "6", "-yes")
	if err != nil {
		t.Fatalf("run() error = %v\n%s", err, out)
	}
	wantContains(t, out, "6 requests", "6 of the 40 examples", "missed spam, by line: 1, 2, 21\n")
	if len(seen) != 6 {
		t.Errorf("sent %v", seen)
	}
	wantContains(t, out, "all: 3 spam, 3 good")
}

// A 403 can be about one message. Failures in a row, whatever they are, stop the run; what was answered is
// still reported.
func TestSpamStopsOnAnOutage(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		if requests != 1 && requests != 3 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = fmt.Fprint(w, `{"model":"jev-1.14.0","answers":{"decision":{"probabilities":{"delete":0.99}}}}`)
	}))
	t.Cleanup(server.Close)
	line := row("spam", "uk", "SECRETTEXT")
	out, err := runTool(t, server.URL, "spam", "-in", fixture(t, line, line, line, line, line, line, line, line), "-yes")
	if err == nil || !strings.Contains(err.Error(), "3 requests failed in a row") || requests != 6 {
		t.Fatalf("run() error = %v after %d requests\n%s", err, requests, out)
	}
	wantContains(t, out, "failed: 4 of 6 (status 403: 4)", "all: 2 spam, 0 good")
}

// The checked-in samples: invented, balanced, and nothing in them that is or could be somebody's.
func TestSpamSamples(t *testing.T) {
	examples, err := parseExamples(strings.NewReader(string(sampleFile)))
	if err != nil {
		t.Fatal(err)
	}
	var kinds []struct{ Kind string }
	for _, line := range strings.Split(strings.TrimSpace(string(sampleFile)), "\n") {
		var k struct{ Kind string }
		if err := json.Unmarshal([]byte(line), &k); err != nil {
			t.Fatal(err)
		}
		kinds = append(kinds, k)
	}
	counts, perKind, texts := map[string]int{}, map[string]int{}, map[string]bool{}
	var (
		contact = regexp.MustCompile(`@|\bt\.me\b|tg://|\+\d|\d[\d ()-]{5,}\d`)
		links   = regexp.MustCompile(`(?i)https?://([^/\s]+)`)
		// Names of real services and companies have no place in invented spam.
		brands = regexp.MustCompile(`(?i)telegram|whatsapp|viber|instagram|facebook|google|binance|bitcoin|usdt|paypal|visa|mastercard|monobank|приват24|приватбанк|монобанк|сбер|тинькофф|iphone|samsung|1xbet|дія|телеграм`)
	)
	for i, ex := range examples {
		kind := kinds[i].Kind
		counts[ex.Language+" "+ex.Label]++
		perKind[ex.Language+" "+ex.Label+" "+kind]++
		if texts[ex.Text] {
			t.Errorf("line %d repeats a text", i+1)
		}
		texts[ex.Text] = true
		all := strings.Join(append([]string{ex.Text, ex.Quote}, ex.Links...), "\n")
		if found := contact.FindString(all); found != "" {
			t.Errorf("line %d holds a handle or a number: %q", i+1, found)
		}
		if found := brands.FindString(all); found != "" {
			t.Errorf("line %d names %q", i+1, found)
		}
		for _, host := range links.FindAllStringSubmatch(all, -1) {
			if host[1] != "example.com" && !strings.HasSuffix(host[1], ".example.com") {
				t.Errorf("line %d links to %s", i+1, host[1])
			}
		}
		if got := lookalike.LooksDisguised(ex.Text); got != (kind == "disguised") {
			t.Errorf("line %d: disguised letters = %v in a line of kind %q", i+1, got, kind)
		}
		if got := jev.TextLanguage(ex.Text, ex.Language == "en", ex.Language); got != ex.Language && kind != "disguised" {
			t.Errorf("line %d: the letters say %s, the line %s", i+1, got, ex.Language)
		}
		if kind == "button" && len(ex.Links) == 0 {
			t.Errorf("line %d has no link under its button", i+1)
		}
	}
	for _, language := range []string{"uk", "ru", "en"} {
		for label, wanted := range map[string][]string{
			"spam": {"job", "crypto", "private", "adult", "giveaway", "disguised", "button"},
			"good": {"sale", "news", "meetup", "joke", "warning", "help"},
		} {
			if n := counts[language+" "+label]; n != 20 {
				t.Errorf("%s has %d %s lines, want 20", language, n, label)
			}
			for _, kind := range wanted {
				if perKind[language+" "+label+" "+kind] < 2 {
					t.Errorf("%s has %d %s lines of kind %s", language, perKind[language+" "+label+" "+kind], label, kind)
				}
			}
		}
	}
	if len(examples) != 120 {
		t.Errorf("%d samples, want 120", len(examples))
	}
}

// A line's replied_to reaches the request as the bot sends it.
func TestSpamRepliedTo(t *testing.T) {
	examples, err := parseExamples(strings.NewReader(
		`{"text":"так, працює","label":"spam","language":"uk","replied_to":"Заробіток щодня, питайте"}` + "\n" +
			`{"text":"yes it works","label":"good","language":"en"}`))
	if err != nil {
		t.Fatal(err)
	}
	if m := stateOf(examples[0]).Message; !m.IsReply || m.RepliedTo != "Заробіток щодня, питайте" {
		t.Errorf("message = %+v", m)
	}
	if m := stateOf(examples[1]).Message; m.IsReply || m.RepliedTo != "" {
		t.Errorf("a line without replied_to = %+v", m)
	}
}

// A line's examples reach the request as the bot sends them, and only keep and delete are labels.
func TestSpamExamples(t *testing.T) {
	examples, err := parseExamples(strings.NewReader(
		`{"text":"hello","label":"good","language":"en","examples":[{"text":"buy now","label":"delete"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	got := stateOf(examples[0]).Chat.Examples
	if len(got) != 1 || got[0].Text != "buy now" || got[0].Label != "delete" {
		t.Errorf("examples = %+v", got)
	}
	if _, err := parseExamples(strings.NewReader(
		`{"text":"hello","label":"good","language":"en","examples":[{"text":"buy now","label":"spam"}]}`)); err == nil {
		t.Error("an example labelled neither keep nor delete was read")
	}
}
