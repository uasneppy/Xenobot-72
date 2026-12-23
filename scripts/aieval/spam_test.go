//go:build testtools

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const testKey = "ts-secret-key-0123456789"

// provider answers each request with the probability written at the end of its text
// ("… p=0.85"), and with a 400 for a text holding "boom".
type provider struct {
	server   *httptest.Server
	requests int
	models   []string
}

func newProvider(t *testing.T) *provider {
	t.Helper()
	p := &provider{}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.requests++
		var req struct {
			Model string `json:"model"`
			State struct {
				Message struct {
					Text string `json:"text"`
				} `json:"message"`
			} `json:"state"`
			Questions map[string]any `json:"questions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Questions["decision"] == nil {
			t.Errorf("request without the bot's questions: %v", err)
		}
		p.models = append(p.models, req.Model)
		text := req.State.Message.Text
		if strings.Contains(text, "boom") {
			http.Error(w, text, http.StatusBadRequest)
			return
		}
		_, after, _ := strings.Cut(text, "p=")
		language := "other"
		if strings.Contains(text, "in english") {
			language = "english"
		}
		probability, _, _ := strings.Cut(after, " ")
		_, _ = fmt.Fprintf(w, `{"model":"jev-1.13.0","answers":{"decision":{"probabilities":{"delete":%s}},"language":{"choice":%q}}}`,
			probability, language)
	}))
	t.Cleanup(p.server.Close)
	return p
}

func fixture(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func row(label, language, text string) string {
	b, _ := json.Marshal(map[string]string{"text": text, "label": label, "language": language})
	return string(b)
}

func runTool(t *testing.T, endpoint string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(context.Background(), args, env{
		out:      &out,
		endpoint: endpoint,
		getenv: func(name string) string {
			if name == "TYPESAFE_API_KEY" {
				return testKey
			}
			return ""
		},
	})
	if strings.Contains(out.String(), testKey) || (err != nil && strings.Contains(err.Error(), testKey)) {
		t.Errorf("the key is in the output: %s %v", out.String(), err)
	}
	if strings.Contains(out.String(), "SECRETTEXT") || (err != nil && strings.Contains(err.Error(), "SECRETTEXT")) {
		t.Errorf("a text is in the output: %s %v", out.String(), err)
	}
	return out.String(), err
}

// section returns the lines of one language's table, from its heading to the next blank line.
func section(t *testing.T, out, name string) string {
	t.Helper()
	_, after, ok := strings.Cut("\n"+out, "\n"+name+":")
	if !ok {
		t.Fatalf("no %s section in:\n%s", name, out)
	}
	part, _, _ := strings.Cut(after, "\n\n")
	return part
}

func wantRow(t *testing.T, part, cutoff, caught, lost string) {
	t.Helper()
	for _, line := range strings.Split(part, "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == cutoff {
			if got := strings.Join(f[1:], " "); got != caught+" "+lost {
				t.Errorf("row %s = %q, want %q", cutoff, got, caught+" "+lost)
			}
			return
		}
	}
	t.Errorf("no row %s in:\n%s", cutoff, part)
}

func TestSpamTable(t *testing.T) {
	p := newProvider(t)
	lines := []string{
		row("spam", "uk", "SECRETTEXT p=0.30"),
		row("spam", "RU", "SECRETTEXT p=0.80"),
		row("good", "en", "SECRETTEXT p=0.95"),
		row("good", "de", "SECRETTEXT p=0.10"),
		row("spam", "uk", "SECRETTEXT boom p=0.99"),
	}
	for range 20 {
		lines = append(lines, row("spam", "en", "SECRETTEXT p=0.90"))
	}
	out, err := runTool(t, p.server.URL, "spam", "-in", fixture(t, lines...), "-model", "jev-1.13.0", "-yes")
	if err != nil {
		t.Fatalf("run() error = %v\n%s", err, out)
	}
	if p.requests != 25 || p.models[0] != "jev-1.13.0" {
		t.Fatalf("requests = %d, models = %v", p.requests, p.models)
	}
	for _, want := range []string{"25 requests", "jev-1.13.0", "failed: 1 of 25", "status 400: 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	all := section(t, out, "all")
	// 22 answered spam: 0.30, 0.80 and twenty at 0.90; the failed one is in neither rate.
	wantRow(t, all, "0.30", "22/22 100.0%", "1/2 50.0%")
	wantRow(t, all, "0.35", "21/22 95.5%", "1/2 50.0%")
	wantRow(t, all, "0.80", "21/22 95.5%", "1/2 50.0%")
	wantRow(t, all, "0.85", "20/22 90.9%", "1/2 50.0%")
	wantRow(t, all, "0.95", "0/22 0.0%", "1/2 50.0%")
	if strings.Contains(all, "too few") {
		t.Errorf("24 answered examples are marked too few:\n%s", all)
	}
	if strings.Contains(out, "\n0.25") || strings.Count(all, "\n0.") != 14 {
		t.Errorf("want the 14 cutoffs 0.30 to 0.95:\n%s", all)
	}

	en := section(t, out, "en")
	wantRow(t, en, "0.95", "0/20 0.0%", "1/1 100.0%")
	if strings.Contains(en, "too few") {
		t.Errorf("21 examples are marked too few:\n%s", en)
	}
	wantRow(t, section(t, out, "ru"), "0.80", "1/1 100.0%", "-")
	uk := section(t, out, "uk")
	wantRow(t, uk, "0.30", "1/1 100.0%", "-")
	other := section(t, out, "other")
	wantRow(t, other, "0.30", "-", "0/1 0.0%")
	for name, part := range map[string]string{"uk": uk, "ru": section(t, out, "ru"), "other": other} {
		if !strings.Contains(part, "too few") {
			t.Errorf("%s is not marked too few:\n%s", name, part)
		}
	}
}

func TestSpamNeedsYes(t *testing.T) {
	p := newProvider(t)
	out, err := runTool(t, p.server.URL, "spam", "-in", fixture(t, row("spam", "uk", "SECRETTEXT p=1"), "", row("good", "uk", "SECRETTEXT p=0")))
	if err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if p.requests != 0 {
		t.Errorf("requests = %d without -yes", p.requests)
	}
	if !strings.Contains(out, "2 requests") || !strings.Contains(out, "-yes") || !strings.Contains(out, "jev-latest") {
		t.Errorf("output = %q", out)
	}
}

func TestSpamBadLineIsNamedByNumber(t *testing.T) {
	good := row("spam", "uk", "SECRETTEXT p=1")
	for name, bad := range map[string]string{
		"not json":    `{"text":"SECRETTEXT`,
		"two values":  good + good,
		"no text":     row("spam", "uk", " "),
		"label":       row("SECRETTEXT", "uk", "x"),
		"no language": row("spam", "", "SECRETTEXT"),
		"too long":    row("spam", "uk", strings.Repeat("SECRETTEXT", 200_000)),
	} {
		t.Run(name, func(t *testing.T) {
			p := newProvider(t)
			out, err := runTool(t, p.server.URL, "spam", "-in", fixture(t, good, bad), "-yes")
			if err == nil || !strings.Contains(err.Error(), "line 2") {
				t.Fatalf("run() error = %v, want line 2 named\n%s", err, out)
			}
			if p.requests != 0 {
				t.Errorf("requests = %d for a bad file", p.requests)
			}
		})
	}
}

func TestSpamStopsOnARefusedKey(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(server.Close)
	line := row("spam", "uk", "SECRETTEXT")
	_, err := runTool(t, server.URL, "spam", "-in", fixture(t, line, line, line), "-yes")
	if err == nil || !strings.Contains(err.Error(), "401") || requests != 1 {
		t.Fatalf("run() error = %v after %d requests, want a stop on the first 401", err, requests)
	}
}

func TestSpamRefusals(t *testing.T) {
	p := newProvider(t)
	file := fixture(t, row("spam", "uk", "SECRETTEXT p=1"))
	for name, args := range map[string][]string{
		"no subcommand": {},
		"unknown":       {"ham"},
		"no such file":  {"spam", "-in", file + "x", "-yes"},
		"bad limit":     {"spam", "-in", file, "-limit", "-1", "-yes"},
		"bad model":     {"spam", "-in", file, "-model", "a b", "-yes"},
		"empty file":    {"spam", "-in", fixture(t), "-yes"},
		"stray word":    {"spam", "-in", file, "yes"},
	} {
		if _, err := runTool(t, p.server.URL, args...); err == nil {
			t.Errorf("%s: run() error = nil", name)
		}
	}
	err := run(context.Background(), []string{"spam", "-in", file, "-yes"},
		env{out: io.Discard, endpoint: p.server.URL, getenv: func(string) string { return "" }})
	if err == nil || !strings.Contains(err.Error(), "TYPESAFE_API_KEY") {
		t.Errorf("run() error = %v, want the missing variable named", err)
	}
	if p.requests != 0 {
		t.Errorf("requests = %d", p.requests)
	}
}

// The tool must start no bot and open no database: xenobot/config and xenobot/db connect on import.
func TestImportsOnlyTheLeafPackage(t *testing.T) {
	leaves := map[string]bool{}
	for _, name := range []string{"jev", "lookalike", "chatreply", "chatprompt", "xenopersona", "claude", "gemini", "featherless", "lexguard"} {
		leaves["github.com/uasneppy/Xenobot-72/xenobot/utils/"+name] = true
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range parsed.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			first, _, _ := strings.Cut(path, "/")
			if strings.Contains(first, ".") && !leaves[path] {
				t.Errorf("%s imports %q", name, path)
			}
		}
	}
}

// The bot's own cutoff comes from the language the provider answered, not from the line's: 0.80 for
// English, 0.90 for everything else.
func TestSpamBotToday(t *testing.T) {
	p := newProvider(t)
	out, err := runTool(t, p.server.URL, "spam", "-in", fixture(t,
		row("spam", "uk", "SECRETTEXT p=0.80 in english"),
		row("spam", "en", "SECRETTEXT p=0.89"),
		row("spam", "en", "SECRETTEXT p=0.90"),
		row("good", "en", "SECRETTEXT p=0.85 in english"),
		row("good", "en", "SECRETTEXT p=0.85"),
	), "-yes")
	if err != nil {
		t.Fatalf("run() error = %v\n%s", err, out)
	}
	wantRow(t, section(t, out, "all"), "bot", "today 2/3 66.7%", "1/2 50.0%")
	wantRow(t, section(t, out, "uk"), "bot", "today 1/1 100.0%", "-")
}
