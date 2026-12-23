package main

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
)

const (
	// enoughExamples is how many answered examples make a language's rates worth reading.
	enoughExamples = 20
	// enoughOfAKind is how many of them must be spam and how many good before a bar is suggested: of spam alone
	// the lowest bar loses nothing. Chosen by the author, not measured.
	enoughOfAKind = enoughExamples / 2
	// The bars printed, in hundredths.
	firstBar, lastBar, barStep = 30, 95, 5
	// maxListedLines is how many line numbers of wrong answers are printed.
	maxListedLines = 40
)

// tally is what a bar does to a set of examples.
type tally struct{ caught, lost int }

// tallyAt counts what is deleted when each example is held to its bar. The bot deletes at the bar itself, so
// >= here as there.
func tallyAt(examples []scored, bar func(scored) float64) tally {
	var t tally
	for _, s := range examples {
		switch {
		case s.probability < bar(s):
		case s.spam:
			t.caught++
		default:
			t.lost++
		}
	}
	return t
}

func fixedBar(hundredths int) func(scored) float64 {
	return func(scored) float64 { return float64(hundredths) / 100 }
}

// suggestBar is the bar with the fewest good messages lost, then the most spam caught, then the highest.
func suggestBar(examples []scored) (int, tally) {
	best, at := tally{lost: len(examples) + 1}, 0
	for bar := firstBar; bar <= lastBar; bar += barStep {
		t := tallyAt(examples, fixedBar(bar))
		if t.lost < best.lost || t.lost == best.lost && t.caught >= best.caught {
			best, at = t, bar
		}
	}
	return at, best
}

// suggestion is the suggested bar and what it does, or why there is none.
func suggestion(named string, examples []scored) string {
	spam := countSpam(examples)
	good := len(examples) - spam
	if min(spam, good) < enoughOfAKind {
		return fmt.Sprintf("no suggestion: %d spam and %d good, it takes %d of each", spam, good, enoughOfAKind)
	}
	bar, t := suggestBar(examples)
	return fmt.Sprintf("%s %.2f (good lost %s, spam caught %s)", named, float64(bar)/100, rate(t.lost, good), rate(t.caught, spam))
}

func countSpam(examples []scored) int {
	n := 0
	for _, s := range examples {
		if s.spam {
			n++
		}
	}
	return n
}

// report prints, for all examples and then by language, what each bar would delete, and at the end a
// suggestion for the bot's own two bars.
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
		if name != "other" || len(groups[name]) > 0 {
			printTable(out, name, groups[name])
		}
	}
	printMistakes(out, answered)
	printBotBars(out, answered)
}

func printTable(out io.Writer, name string, examples []scored) {
	spam := countSpam(examples)
	good := len(examples) - spam
	enough := len(examples) >= enoughExamples
	_, _ = fmt.Fprintf(out, "\n%s: %d spam, %d good", name, spam, good)
	if !enough {
		_, _ = fmt.Fprintf(out, " (too few examples to rely on: fewer than %d)", enoughExamples)
	}
	_, _ = fmt.Fprintln(out)
	if len(examples) == 0 {
		return
	}
	today := tallyAt(examples, scored.botBar)
	_, _ = fmt.Fprintf(out, "at the bot's bars: right %d of %d, missed %d spam, wrongly deleted %d good\n",
		today.caught+good-today.lost, len(examples), spam-today.caught, today.lost)
	_, _ = fmt.Fprintf(out, "%-8s%-18s%s\n", "bar", "spam caught", "good lost")
	for bar := firstBar; bar <= lastBar; bar += barStep {
		t := tallyAt(examples, fixedBar(bar))
		_, _ = fmt.Fprintf(out, "%-8.2f%-18s%s\n", float64(bar)/100, rate(t.caught, spam), rate(t.lost, good))
	}
	_, _ = fmt.Fprintf(out, "%-10s%-18s%s\n", "bot today", rate(today.caught, spam), rate(today.lost, good))
	if enough {
		_, _ = fmt.Fprintln(out, suggestion("suggested bar:", examples))
	}
}

// printMistakes names what the bot's bars get wrong by line number: the texts can be members' messages.
func printMistakes(out io.Writer, answered []scored) {
	var missed, lost []int
	for _, s := range answered {
		switch deleted := s.probability >= s.botBar(); {
		case s.spam && !deleted:
			missed = append(missed, s.line)
		case !s.spam && deleted:
			lost = append(lost, s.line)
		}
	}
	_, _ = fmt.Fprintf(out, "\nmistakes at the bot's bars\nwrongly deleted, by line: %s\nmissed spam, by line: %s\n", lineList(lost), lineList(missed))
}

func lineList(lines []int) string {
	if len(lines) == 0 {
		return "none"
	}
	more := ""
	if left := len(lines) - maxListedLines; left > 0 {
		lines, more = lines[:maxListedLines], fmt.Sprintf(" and %d more", left)
	}
	numbers := make([]string, len(lines))
	for i, n := range lines {
		numbers[i] = strconv.Itoa(n)
	}
	return strings.Join(numbers, ", ") + more
}

// printBotBars suggests a value for each of the two bars the bot has: the model's own answer about the
// language picks one, so the tables by language above do not say it.
func printBotBars(out io.Writer, answered []scored) {
	_, _ = fmt.Fprintln(out, "\nthe bot's two bars, by the language the model reads")
	for _, group := range []struct {
		name    string
		now     float64
		english bool
	}{{"read as English", jev.BarEnglish, true}, {"everything else", jev.BarOther, false}} {
		examples := slices.DeleteFunc(slices.Clone(answered), func(s scored) bool { return s.english != group.english })
		_, _ = fmt.Fprintf(out, "%-18snow %.2f, %s\n", group.name, group.now, suggestion("suggested", examples))
	}
	_, _ = fmt.Fprintln(out, "A suggestion is the bar with the fewest good messages lost, then the most spam caught, then the higher one.")
}

func rate(part, whole int) string {
	if whole == 0 {
		return "-"
	}
	return fmt.Sprintf("%d/%d %.1f%%", part, whole, 100*float64(part)/float64(whole))
}
