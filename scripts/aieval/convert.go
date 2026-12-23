package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
)

const (
	convertUsage = "usage: aieval convert [-out file.jsonl] [-label spam|good] [-lang uk] [-split line|blank] <file> [more files]"
	// defaultConverted lies in the folder git ignores: the texts can be members' messages.
	defaultConverted = "aieval-data/examples.jsonl"
)

// convertLanguages are the languages a group can have.
var convertLanguages = []string{"uk", "ru", "en", "es", "fr", "hi", "pt", "id"}

// labelOfName reads a file's label from the whole words of its name: "spam", or "good" and "ham". It is ""
// when the name says neither, both, or denies one ("not-spam").
func labelOfName(path string) string {
	words := strings.FieldsFunc(strings.ToLower(filepath.Base(path)), func(r rune) bool { return !unicode.IsLetter(r) })
	has := func(names ...string) bool {
		return slices.ContainsFunc(names, func(name string) bool { return slices.Contains(words, name) })
	}
	switch spam, good := has("spam"), has("good", "ham"); {
	case spam == good, has("not", "no", "non"):
		return ""
	case spam:
		return "spam"
	}
	return "good"
}

// convertOptions say how a plain text file is read.
type convertOptions struct {
	label, language string
	blank           bool
}

// plainExamples reads messages from a plain text file, one per line or, with blank, separated by blank lines.
func plainExamples(data []byte, label string, o convertOptions) []example {
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n"), "\n")
	var examples []example
	var message []string
	end := func() {
		if len(message) > 0 {
			text := strings.Join(message, "\n")
			examples = append(examples, example{Text: text, Label: label, Language: jev.TextLanguage(text, false, o.language)})
			message = nil
		}
	}
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			message = append(message, line)
		}
		if line == "" || !o.blank {
			end()
		}
	}
	end()
	return examples
}

// convertFile reads one input: the bot's /exportspam format by its .jsonl name, plain text otherwise. No error
// holds a text.
func convertFile(path string, o convertOptions) ([]example, error) {
	name := filepath.Base(path)
	if strings.EqualFold(filepath.Ext(path), ".jsonl") {
		examples, err := readExamples(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		return examples, nil
	}
	label := o.label
	if label == "" {
		label = labelOfName(path)
	}
	if label == "" {
		return nil, fmt.Errorf(`%s: its name does not say "spam" or "good": pass -label`, name)
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the developer names the file on the command line
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, fmt.Errorf("%s is not a UTF-8 text file", name)
	}
	examples := plainExamples(data, label, o)
	if len(examples) == 0 {
		return nil, fmt.Errorf("%s holds no text", name)
	}
	return examples, nil
}

// uniqueExamples keeps the first of each text and leaves out a text that has both labels.
func uniqueExamples(examples []example) (kept []example, repeated, both int) {
	key := func(ex example) string { return strings.Join(strings.Fields(ex.Text), " ") }
	labels := map[string]map[string]bool{}
	for _, ex := range examples {
		if labels[key(ex)] == nil {
			labels[key(ex)] = map[string]bool{}
		}
		labels[key(ex)][ex.Label] = true
	}
	seen := map[string]bool{}
	for _, ex := range examples {
		switch k := key(ex); {
		case seen[k]:
			if len(labels[k]) == 1 {
				repeated++
			}
		default:
			seen[k] = true
			if len(labels[k]) > 1 {
				both++
				continue
			}
			kept = append(kept, ex)
		}
	}
	return kept, repeated, both
}

// writeExamples writes a new file only its owner can read.
func writeExamples(path string, examples []example) error {
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	for _, ex := range examples {
		if err := encoder.Encode(ex); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- named on the command line
	if err != nil {
		return err
	}
	_, err = file.Write(data.Bytes())
	return errors.Join(err, file.Close())
}

// runConvert makes one file for "aieval spam" out of the files named. It sends nothing and prints counts only.
func runConvert(_ context.Context, args []string, e env) error {
	flags := flag.NewFlagSet("convert", flag.ContinueOnError)
	flags.SetOutput(e.out)
	var o convertOptions
	out := flags.String("out", defaultConverted, "new file to write")
	flags.StringVar(&o.label, "label", "", "spam or good, for plain text files whose name does not say it")
	flags.StringVar(&o.language, "lang", "", "language of a text whose letters do not tell: "+strings.Join(convertLanguages, ", "))
	split := flags.String("split", "line", "a message is one line, or everything up to a blank one")
	if err := flags.Parse(args); err != nil {
		return err
	}
	o.blank = *split == "blank"
	switch {
	case flags.NArg() == 0,
		o.label != "" && o.label != "spam" && o.label != "good",
		o.language != "" && !slices.Contains(convertLanguages, o.language),
		*split != "line" && !o.blank:
		return errors.New(convertUsage)
	}
	var all []example
	for _, path := range flags.Args() {
		examples, err := convertFile(path, o)
		if err != nil {
			return err
		}
		all = append(all, examples...)
	}
	kept, repeated, both := uniqueExamples(all)
	if len(kept) == 0 {
		return errors.New("nothing to write: every text has both labels")
	}
	if err := writeExamples(*out, kept); err != nil {
		return err
	}

	counts := map[string]map[string]int{"spam": {}, "good": {}}
	for _, ex := range kept {
		counts[ex.Label][ex.Language]++
	}
	_, _ = fmt.Fprintf(e.out, "wrote %d examples to %s\n", len(kept), *out)
	for _, label := range []string{"spam", "good"} {
		total := 0
		var parts []string
		for _, language := range slices.Sorted(maps.Keys(counts[label])) {
			total += counts[label][language]
			parts = append(parts, fmt.Sprintf("%s %d", language, counts[label][language]))
		}
		_, _ = fmt.Fprintf(e.out, "%d %s (%s)\n", total, label, cmp.Or(strings.Join(parts, ", "), "none"))
	}
	if repeated+both > 0 {
		_, _ = fmt.Fprintf(e.out, "left out: %d repeated, %d with both labels\n", repeated, both)
	}
	return nil
}
