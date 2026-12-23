package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lookalike"
)

const (
	// maxLineBytes bounds one line of the input file.
	maxLineBytes = 1 << 20
	// enoughExamples is how many answered examples make a language's rates worth reading.
	enoughExamples = 20
	// The cutoffs printed, in hundredths.
	firstCutoff, lastCutoff, cutoffStep = 30, 95, 5
	// The bot's own cutoffs (aispamBar in xenobot/modules): the language TypeSafe answers picks one.
	botCutoffEnglish, botCutoffOther = 0.80, 0.90
)

// example is one labelled line of the input file.
type example struct {
	Text     string `json:"text"`
	Label    string `json:"label"`
	Language string `json:"language"`
}

// scored is an example the provider answered.
type scored struct {
	spam        bool
	language    string
	probability float64
	// bar is the cutoff the bot would use for this answer.
	bar float64
}

// readExamples reads one JSON object per line. An error names a bad line by its number
// only: the lines hold members' messages.
func readExamples(path string) ([]example, error) {
	file, err := os.Open(path) // #nosec G304 -- the developer names the file on the command line
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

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
		var ex example
		if json.Unmarshal(line, &ex) != nil || strings.TrimSpace(ex.Text) == "" ||
			(ex.Label != "spam" && ex.Label != "good") || ex.Language == "" {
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

// stateOf is what the bot would send for this text from an ordinary member of a group it
// knows nothing else about: no title, rules or earlier messages.
func stateOf(ex example) jev.State {
	domains := jev.LinkDomains(jev.URLPattern.FindAllString(ex.Text, -1))
	return jev.State{
		Chat:   jev.ChatState{Language: ex.Language},
		Sender: jev.SenderState{FirstSeenDaysAgo: 30, MessagesLastHour: 1},
		Message: jev.MessageState{
			Text:        jev.MessageText(ex.Text),
			HasLink:     len(domains) > 0,
			LinkDomains: domains,

			HasDisguisedLetters: lookalike.Fold(ex.Text).HasDisguise(),
		},
	}
}

func runSpam(ctx context.Context, args []string, e env) error {
	flags := flag.NewFlagSet("spam", flag.ContinueOnError)
	flags.SetOutput(e.out)
	in := flags.String("in", "", "file of labelled examples, one JSON object per line")
	model := flags.String("model", jev.DefaultModel, "model version to measure")
	yes := flags.Bool("yes", false, "send the requests")
	if err := flags.Parse(args); err != nil {
		return err
	}
	switch {
	case *in == "" || flags.NArg() > 0:
		return errors.New("usage: aieval spam -in file.jsonl [-model name] [-yes]")
	case !jev.ValidModel(*model):
		return errors.New("-model must be 1 to 64 characters of A-Z a-z 0-9 . _ -")
	}
	examples, err := readExamples(*in)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintf(e.out, "%d requests to TypeSafe, one per example, model %s (a rate limit or a server error is retried once).\n",
		len(examples), *model)
	if !*yes {
		_, _ = fmt.Fprintln(e.out, "Nothing was sent. Run again with -yes to send the texts.")
		return nil
	}
	key := e.getenv("TYPESAFE_API_KEY")
	if key == "" {
		return errors.New("TYPESAFE_API_KEY is not set")
	}

	answered, err := ask(ctx, jev.Client{Endpoint: e.endpoint, Key: key, Model: *model}, examples, e.out)
	if err != nil {
		return err
	}
	report(e.out, answered)
	return nil
}

// ask sends the examples one at a time. A failed request is counted and its example left
// out; a refused key stops the run.
func ask(ctx context.Context, client jev.Client, examples []example, out io.Writer) ([]scored, error) {
	var (
		answered []scored
		models   = map[string]bool{}
		failures = map[string]int{}
	)
	for i, ex := range examples {
		verdict, err := client.Decide(ctx, stateOf(ex))
		if ctx.Err() != nil {
			return nil, fmt.Errorf("stopped after %d requests", i)
		}
		if err != nil {
			var httpErr *jev.HTTPError
			switch {
			case !errors.As(err, &httpErr):
				failures["no readable answer"]++
			case httpErr.Status == http.StatusUnauthorized || httpErr.Status == http.StatusForbidden:
				return nil, fmt.Errorf("TypeSafe refused the key with status %d, stopped after %d requests", httpErr.Status, i+1)
			default:
				failures[fmt.Sprintf("status %d", httpErr.Status)]++
			}
			continue
		}
		models[fmt.Sprintf("%.64q", verdict.Model)] = true
		bar := botCutoffOther
		if verdict.Language == "english" {
			bar = botCutoffEnglish
		}
		answered = append(answered, scored{
			spam:        ex.Label == "spam",
			language:    ex.Language,
			probability: verdict.DeleteProbability,
			bar:         bar,
		})
	}

	if failed := len(examples) - len(answered); failed > 0 {
		var reasons []string
		for _, reason := range slices.Sorted(maps.Keys(failures)) {
			reasons = append(reasons, fmt.Sprintf("%s: %d", reason, failures[reason]))
		}
		_, _ = fmt.Fprintf(out, "failed: %d of %d (%s), left out of the rates\n", failed, len(examples), strings.Join(reasons, ", "))
	}
	if len(answered) == 0 {
		return nil, errors.New("no request was answered")
	}
	_, _ = fmt.Fprintf(out, "answered by: %s\n", strings.Join(slices.Sorted(maps.Keys(models)), ", "))
	return answered, nil
}

// report prints, for all examples and then by language, what each cutoff would delete.
func report(out io.Writer, answered []scored) {
	groups := map[string][]scored{}
	for _, s := range answered {
		language := s.language
		if language != "uk" && language != "ru" && language != "en" {
			language = "other"
		}
		groups["all"] = append(groups["all"], s)
		groups[language] = append(groups[language], s)
	}
	for _, name := range []string{"all", "uk", "ru", "en", "other"} {
		printTable(out, name, groups[name])
	}
}

func printTable(out io.Writer, name string, examples []scored) {
	spam := 0
	for _, s := range examples {
		if s.spam {
			spam++
		}
	}
	good := len(examples) - spam
	_, _ = fmt.Fprintf(out, "\n%s: %d spam, %d good", name, spam, good)
	if len(examples) < enoughExamples {
		_, _ = fmt.Fprintf(out, " (too few examples to rely on: fewer than %d)", enoughExamples)
	}
	_, _ = fmt.Fprintln(out)
	if len(examples) == 0 {
		return
	}
	_, _ = fmt.Fprintf(out, "%-8s%-18s%s\n", "cutoff", "spam caught", "good lost")
	for hundredths := firstCutoff; hundredths <= lastCutoff; hundredths += cutoffStep {
		// The bot deletes at the cutoff itself, so >= here as there.
		cutoff := float64(hundredths) / 100
		caught, lost := 0, 0
		for _, s := range examples {
			switch {
			case s.probability < cutoff:
			case s.spam:
				caught++
			default:
				lost++
			}
		}
		_, _ = fmt.Fprintf(out, "%-8.2f%-18s%s\n", cutoff, rate(caught, spam), rate(lost, good))
	}
	caught, lost := 0, 0
	for _, s := range examples {
		switch {
		case s.probability < s.bar:
		case s.spam:
			caught++
		default:
			lost++
		}
	}
	_, _ = fmt.Fprintf(out, "%-10s%-18s%s\n", "bot today", rate(caught, spam), rate(lost, good))
}

func rate(part, whole int) string {
	if whole == 0 {
		return "-"
	}
	return fmt.Sprintf("%d/%d %.1f%%", part, whole, 100*float64(part)/float64(whole))
}
