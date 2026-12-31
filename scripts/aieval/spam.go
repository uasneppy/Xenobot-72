package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	_ "embed" // the checked-in samples
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lookalike"
)

const spamUsage = "usage: aieval spam [-in file.jsonl] [-limit n] [-model name] [-yes]"

// maxLineBytes bounds one line of an input file.
const maxLineBytes = 1 << 20

// sampleFile holds the checked-in invented examples, measured when no file is named.
//
//go:embed samples/spam.jsonl
var sampleFile []byte

// spamGroupTitles name the synthetic group of an example; any other language gets the English one.
var spamGroupTitles = map[string]string{"uk": "Тестова група", "ru": "Тестовая группа"}

// example is one labelled line of an input file.
type example struct {
	Text     string `json:"text"`
	Label    string `json:"label"`
	Language string `json:"language"`
	// Links are the targets of links the text does not show, behind a word or a button; Quote is what the
	// message quotes from another chat; Forward marks a forwarded message.
	Links   []string `json:"links,omitempty"`
	Quote   string   `json:"quote,omitempty"`
	Forward bool     `json:"forward,omitempty"`
	// RepliedTo is the text of the message this one replies to in the same group.
	RepliedTo string `json:"replied_to,omitempty"`
	// Examples are earlier decisions of the group's admins: a text and "keep" or "delete".
	Examples []jev.Example `json:"examples,omitempty"`

	line int
}

// scored is an example the provider answered.
type scored struct {
	spam        bool
	language    string
	probability float64
	// english says the model read the text as English, which picks the bot's bar.
	english bool
	line    int
}

// botBar is the bar the bot holds the answer to.
func (s scored) botBar() float64 {
	if s.english {
		return jev.BarEnglish
	}
	return jev.BarOther
}

// parseExamples reads one JSON object per line. An error names a bad line by its number only: the lines
// hold members' messages.
func parseExamples(file io.Reader) ([]example, error) {
	var examples []example
	scanner := bufio.NewScanner(file)
	scanner.Buffer(nil, maxLineBytes)
	number := 0
	for scanner.Scan() {
		number++
		line := bytes.TrimSpace(scanner.Bytes())
		if number == 1 {
			line = bytes.TrimPrefix(line, []byte("\ufeff"))
		}
		if len(line) == 0 {
			continue
		}
		ex := example{line: number}
		if json.Unmarshal(line, &ex) != nil || strings.TrimSpace(ex.Text) == "" ||
			(ex.Label != "spam" && ex.Label != "good") || ex.Language == "" ||
			slices.ContainsFunc(ex.Examples, func(e jev.Example) bool { return e.Label != "keep" && e.Label != "delete" }) {
			return nil, fmt.Errorf(`line %d is not {"text":"…","label":"spam|good","language":"…"}`, number)
		}
		ex.Language = strings.ToLower(ex.Language)
		examples = append(examples, ex)
	}
	if errors.Is(scanner.Err(), bufio.ErrTooLong) {
		return nil, fmt.Errorf("line %d is longer than %d bytes", number+1, maxLineBytes)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(examples) == 0 {
		return nil, errors.New("the file holds no examples")
	}
	return examples, nil
}

func readExamples(path string) ([]example, error) {
	if path == "" {
		return parseExamples(bytes.NewReader(sampleFile))
	}
	file, err := os.Open(path) // #nosec G304 -- the developer names the file on the command line
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return parseExamples(file)
}

// takeExamples picks at most limit examples, the same share of every language and label, in the file's
// order. 0 takes all.
func takeExamples(examples []example, limit int) []example {
	if limit <= 0 || limit >= len(examples) {
		return examples
	}
	nth := map[string]int{}
	order := make([]int, len(examples))
	for i, ex := range examples {
		group := ex.Language + " " + ex.Label
		order[i] = nth[group]
		nth[group]++
	}
	picked := make([]int, len(examples))
	for i := range picked {
		picked[i] = i
	}
	slices.SortStableFunc(picked, func(a, b int) int { return cmp.Compare(order[a], order[b]) })
	picked = picked[:limit]
	slices.Sort(picked)
	taken := make([]example, limit)
	for i, at := range picked {
		taken[i] = examples[at]
	}
	return taken
}

// stateOf is what the bot sends for this message, built by the bot's own assembly: from a member first seen
// 30 days ago with no warns and nothing written lately, in a group that has a title, the line's language and
// neither a description nor rules.
func stateOf(ex example) jev.State {
	links := jev.URLPattern.FindAllString(ex.Text, -1)
	links = append(links, jev.URLPattern.FindAllString(ex.Quote, -1)...)
	links = append(links, ex.Links...)
	return jev.StateOf(jev.Facts{
		Title:            cmp.Or(spamGroupTitles[ex.Language], groupTitles["en"]),
		Language:         ex.Language,
		FirstSeenDaysAgo: 30,
		MessagesLastHour: 1,
		Text:             ex.Text,
		QuotedExternal:   ex.Quote,
		LinkDomains:      jev.LinkDomains(links),
		IsForward:        ex.Forward,
		IsReply:          ex.RepliedTo != "",
		RepliedTo:        ex.RepliedTo,
		Examples:         ex.Examples,
		HasDisguisedLetters: lookalike.LooksDisguised(
			strings.Join(slices.Concat([]string{ex.Text, ex.Quote}, ex.Links), "\n")),
	})
}

func runSpam(ctx context.Context, args []string, e env) error {
	flags := flag.NewFlagSet("spam", flag.ContinueOnError)
	flags.SetOutput(e.out)
	in := flags.String("in", "", "file of labelled examples, one JSON object per line (default: the checked-in samples)")
	limit := flags.Int("limit", 0, "send at most this many examples, the same share of every language and label (0: all)")
	model := flags.String("model", jev.DefaultModel, "model version to measure")
	yes := flags.Bool("yes", false, "send the requests")
	if err := flags.Parse(args); err != nil {
		return err
	}
	switch {
	case flags.NArg() > 0 || *limit < 0:
		return errors.New(spamUsage)
	case !jev.ValidModel(*model):
		return errors.New("-model must be 1 to 64 characters of A-Z a-z 0-9 . _ -")
	}
	all, err := readExamples(*in)
	if err != nil {
		return err
	}
	examples := takeExamples(all, *limit)

	_, _ = fmt.Fprintf(e.out, "%d requests to TypeSafe, one per example, model %s (a rate limit or a server error is retried once).\n",
		len(examples), *model)
	if len(examples) < len(all) {
		_, _ = fmt.Fprintf(e.out, "%d of the %d examples are taken, the same share of every language and label.\n", len(examples), len(all))
	}
	if !*yes {
		_, _ = fmt.Fprintln(e.out, "Nothing was sent. Run again with -yes to send the texts.")
		return nil
	}
	key := e.getenv("TYPESAFE_API_KEY")
	if key == "" {
		return errors.New("TYPESAFE_API_KEY is not set")
	}

	answered, err := ask(ctx, jev.Client{Endpoint: e.endpoint, Key: key, Model: *model}, examples, e.out)
	if len(answered) > 0 {
		report(e.out, answered)
	}
	return err
}

// ask sends the examples one at a time. A failed request is counted and its example left out; a refused key
// and maxFailedCalls failures in a row stop the run. What was answered is returned in every case.
func ask(ctx context.Context, client jev.Client, examples []example, out io.Writer) ([]scored, error) {
	var (
		answered     []scored
		models       = map[string]bool{}
		failures     = map[string]int{}
		inARow, sent int
		input, wrote int
		stopped      error
	)
	for _, ex := range examples {
		verdict, err := client.Decide(ctx, stateOf(ex))
		if ctx.Err() != nil {
			stopped = fmt.Errorf("stopped by you after %d requests", sent)
			break
		}
		sent++
		if err != nil {
			class, rejected := "no readable answer", false
			var httpErr *jev.HTTPError
			if errors.As(err, &httpErr) {
				class, rejected = fmt.Sprintf("status %d", httpErr.Status), httpErr.KeyRejected()
			}
			failures[class]++
			inARow++
			if rejected {
				stopped = fmt.Errorf("TypeSafe refused the key (%s), stopped after %d requests", class, sent)
				break
			}
			if inARow == maxFailedCalls {
				stopped = fmt.Errorf("stopped: %d requests failed in a row (last: %s)", inARow, class)
				break
			}
			continue
		}
		inARow = 0
		models[fmt.Sprintf("%.64q", verdict.Model)] = true
		input, wrote = input+verdict.InputTokens, wrote+verdict.OutputTokens
		answered = append(answered, scored{
			spam:        ex.Label == "spam",
			language:    ex.Language,
			probability: verdict.DeleteProbability,
			english:     jev.DeleteBar(verdict.Language) == jev.BarEnglish,
			line:        ex.line,
		})
	}

	if failed := sent - len(answered); failed > 0 {
		var reasons []string
		for _, reason := range slices.Sorted(maps.Keys(failures)) {
			reasons = append(reasons, fmt.Sprintf("%s: %d", reason, failures[reason]))
		}
		_, _ = fmt.Fprintf(out, "failed: %d of %d (%s), left out of the rates\n", failed, sent, strings.Join(reasons, ", "))
	}
	if len(answered) == 0 {
		return nil, cmp.Or(stopped, errors.New("no request was answered"))
	}
	_, _ = fmt.Fprintf(out, "answered by: %s\n", strings.Join(slices.Sorted(maps.Keys(models)), ", "))
	if input+wrote > 0 {
		_, _ = fmt.Fprintf(out, "tokens: %d in, %d out\n", input, wrote)
	}
	return answered, stopped
}
