//go:build testtools

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// put writes a file named name into dir.
func put(t *testing.T, dir, name, text string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func converted(t *testing.T, path string) []example {
	t.Helper()
	examples, err := readExamples(path)
	if err != nil {
		t.Fatal(err)
	}
	return examples
}

// Plain text and /exportspam files become one file: the label comes from the file's name, the language from
// the letters. runTool fails when a text (SECRETTEXT) reaches the output.
func TestConvert(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "new", "all.jsonl")
	spam := put(t, dir, "spam-samples.txt", "\ufeffЗаробіток, їдьмо SECRETTEXT\r\n\r\nLatin SECRETTEXT\nПривет, это же SECRETTEXT\nпогода\nLatin   SECRETTEXT\nboth\n")
	good := put(t, dir, "ham_samples.txt", "зустріч о сьомій, SECRETTEXT\nboth\n")
	exported := put(t, dir, "spam-labelled.jsonl",
		row("good", "en", "a line of the bot's export SECRETTEXT")+"\n"+
			`{"text":"look","label":"spam","language":"uk","links":["https://a.example.com"],"forward":true}`+"\n")
	said, err := runTool(t, "", "convert", "-out", out, "-lang", "ru", spam, good, exported)
	if err != nil {
		t.Fatalf("run() error = %v\n%s", err, said)
	}
	got := map[string]string{}
	for _, ex := range converted(t, out) {
		got[ex.Text] = ex.Label + " " + ex.Language
	}
	for text, want := range map[string]string{
		"Заробіток, їдьмо SECRETTEXT":           "spam uk",
		"Latin SECRETTEXT":                      "spam other",
		"Привет, это же SECRETTEXT":             "spam ru",
		"погода":                                "spam ru", // its letters do not say: -lang does
		"зустріч о сьомій, SECRETTEXT":          "good uk",
		"a line of the bot's export SECRETTEXT": "good en",
		"look":                                  "spam uk",
	} {
		if got[text] != want {
			t.Errorf("%.12s…: %q, want %q", text, got[text], want)
		}
	}
	if len(got) != 7 {
		t.Errorf("%d texts, want 7", len(got))
	}
	if last := converted(t, out)[6]; !last.Forward || len(last.Links) != 1 {
		t.Errorf("the export's own fields are lost: %+v", last)
	}
	wantContains(t, said, "7 examples", "5 spam", "2 good", "1 repeated", "1 with both labels")
	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file: %v, %v", info.Mode(), err)
	}
	// The result is what spam takes.
	if said, err = runTool(t, "", "spam", "-in", out); err != nil || !strings.Contains(said, "7 requests") {
		t.Errorf("spam -in: %v\n%s", err, said)
	}
	// A file that is there is never written over.
	if _, err = runTool(t, "", "convert", "-out", out, spam); err == nil {
		t.Error("an existing file was written over")
	}
}

// With -split blank a message may hold line breaks.
func TestConvertBlankLines(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "all.jsonl")
	in := put(t, dir, "texts.txt", "\nfirst line\nsecond line\n\n \t\n\nanother\n")
	if said, err := runTool(t, "", "convert", "-out", out, "-label", "good", "-lang", "en", "-split", "blank", in); err != nil {
		t.Fatalf("run() error = %v\n%s", err, said)
	}
	got := converted(t, out)
	if len(got) != 2 || got[0].Text != "first line\nsecond line" || got[1].Text != "another" || got[0].Label != "good" || got[0].Language != "en" {
		t.Errorf("examples = %+v", got)
	}
}

func TestConvertRefusals(t *testing.T) {
	dir := t.TempDir()
	spam := put(t, dir, "spam.txt", "one\n")
	for name, args := range map[string][]string{
		"no file":          {},
		"no label":         {put(t, dir, "texts.txt", "SECRETTEXT\n")},
		"two labels":       {put(t, dir, "spam-or-good.txt", "SECRETTEXT\n")},
		"a denied label":   {put(t, dir, "not-spam.txt", "SECRETTEXT\n")},
		"part of a word":   {put(t, dir, "spammers.txt", "SECRETTEXT\n")},
		"bad label":        {"-label", "ham", spam},
		"bad split":        {"-split", "page", spam},
		"bad language":     {"-lang", "de", spam},
		"nothing in it":    {put(t, dir, "good-empty.txt", " \n\n")},
		"a broken export":  {put(t, dir, "x.jsonl", `{"text":"SECRETTEXT`)},
		"not a text file":  {put(t, dir, "spam.bin", "\x00\xff\xfe SECRETTEXT")},
		"a missing file":   {filepath.Join(dir, "spam-nope.txt")},
		"only both labels": {spam, put(t, dir, "good.txt", "one\n")},
	} {
		out := filepath.Join(dir, "out.jsonl")
		if said, err := runTool(t, "", append([]string{"convert", "-out", out}, args...)...); err == nil {
			t.Errorf("%s: run() error = nil\n%s", name, said)
		}
		if _, err := os.Stat(out); err == nil {
			t.Fatalf("%s left a file", name)
		}
	}
}
