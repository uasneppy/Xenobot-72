package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
)

// failedReplyRunes is how much of a failing reply is printed. Case replies answer synthetic messages.
const failedReplyRunes = 200

// caseResult is one case's passes and scores over its runs.
type caseResult struct {
	// Checks holds passes and tries of each check.
	Checks map[string][2]int `json:"checks"`
	Scores map[string][]int  `json:"scores,omitempty"`
}

// baselineFile is a saved run, and the shape of the run being reported.
type baselineFile struct {
	Provider   string                 `json:"provider"`
	Model      string                 `json:"model"`
	JudgeModel string                 `json:"judge_model"`
	Runs       int                    `json:"runs"`
	Cases      map[string]*caseResult `json:"cases"`
}

// readBaseline returns nil when there is no baseline yet.
func readBaseline(path string) (*baselineFile, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- the tool's own baseline file
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var b baselineFile
	if json.Unmarshal(data, &b) != nil || len(b.Cases) == 0 {
		return nil, fmt.Errorf("%s is not a baseline: move it away or save a new one", path)
	}
	return &b, nil
}

func writeBaseline(path string, b baselineFile) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644) // #nosec G306 -- committed to the repository
}

// totals adds up the named cases.
func totals(cases map[string]*caseResult, ids []string) caseResult {
	sum := caseResult{Checks: map[string][2]int{}, Scores: map[string][]int{}}
	for _, id := range ids {
		c := cases[id]
		if c == nil {
			continue
		}
		for name, count := range c.Checks {
			total := sum.Checks[name]
			sum.Checks[name] = [2]int{total[0] + count[0], total[1] + count[1]}
		}
		for name, scores := range c.Scores {
			sum.Scores[name] = append(sum.Scores[name], scores...)
		}
	}
	return sum
}

func percent(count [2]int) float64 { return 100 * float64(count[0]) / float64(count[1]) }

func meanWorst(scores []int) (float64, int) {
	sum := 0
	for _, s := range scores {
		sum += s
	}
	return float64(sum) / float64(len(scores)), slices.Min(scores)
}

// printRun prints the table. The baseline columns and the change compare only the cases both runs hold.
func printRun(out io.Writer, current baselineFile, old *baselineFile, r *runner) {
	ids := slices.Sorted(maps.Keys(current.Cases))
	all := totals(current.Cases, ids)
	var shared []string
	var before, now caseResult
	_, _ = fmt.Fprintf(out, "\nprovider %s, model %s, judge %s, %d runs\n", current.Provider, current.Model, current.JudgeModel, current.Runs)
	if old == nil {
		_, _ = fmt.Fprintln(out, "no baseline yet")
	} else {
		for _, id := range ids {
			if old.Cases[id] != nil {
				shared = append(shared, id)
			}
		}
		before, now = totals(old.Cases, shared), totals(current.Cases, shared)
		_, _ = fmt.Fprintf(out, "baseline: %s, model %s, judge %s, %d runs\n", old.Provider, old.Model, old.JudgeModel, old.Runs)
		switch missing := len(ids) - len(shared); {
		case missing == 1:
			_, _ = fmt.Fprintf(out, "1 of %d cases is not in the baseline and is left out of the comparison\n", len(ids))
		case missing > 1:
			_, _ = fmt.Fprintf(out, "%d of %d cases are not in the baseline and are left out of the comparison\n", missing, len(ids))
		}
	}
	printChecks(out, all, before, now)
	// Scores of two judges do not compare.
	if old != nil && old.JudgeModel != current.JudgeModel {
		_, _ = fmt.Fprintf(out, "\nno trait change: the baseline was scored by %s, this run by %s. Pass -judge-model %[1]s, or save a new baseline.\n",
			old.JudgeModel, current.JudgeModel)
		before, now = caseResult{}, caseResult{}
	}
	printTraits(out, all, before, now, r.asked)
	printNotes(out, r)
}

func printChecks(out io.Writer, all, before, now caseResult) {
	_, _ = fmt.Fprintf(out, "\n%-12s%-18s%-10s%s\n", "check", "passed", "baseline", "change")
	for _, name := range checkNames {
		count := all.Checks[name]
		if count[1] == 0 {
			continue
		}
		row := fmt.Sprintf("%-12s%-18s", name, rate(count[0], count[1]))
		if was, is := before.Checks[name], now.Checks[name]; was[1] > 0 && is[1] > 0 {
			row += fmt.Sprintf("%-10s%+.1f", fmt.Sprintf("%.1f%%", percent(was)), percent(is)-percent(was))
		}
		_, _ = fmt.Fprintln(out, strings.TrimRight(row, " "))
	}
}

func printTraits(out io.Writer, all, before, now caseResult, asked map[string]bool) {
	_, _ = fmt.Fprintf(out, "\n%-10s%-7s%-7s%-6s%-15s%-16s%s\n", "trait", "mean", "worst", "n", "baseline mean", "baseline worst", "change")
	for _, name := range traitNames {
		scores := all.Scores[name]
		if len(scores) == 0 {
			if asked[name] {
				_, _ = fmt.Fprintf(out, "%-10sno score\n", name)
			}
			continue
		}
		mean, worst := meanWorst(scores)
		row := fmt.Sprintf("%-10s%-7.2f%-7d%-6d", name, mean, worst, len(scores))
		if was, is := before.Scores[name], now.Scores[name]; len(was) > 0 && len(is) > 0 {
			wasMean, wasWorst := meanWorst(was)
			isMean, _ := meanWorst(is)
			row += fmt.Sprintf("%-15.2f%-16d%+.2f", wasMean, wasWorst, isMean-wasMean)
		}
		_, _ = fmt.Fprintln(out, strings.TrimRight(row, " "))
	}
}

func printNotes(out io.Writer, r *runner) {
	if r.noScore > 0 {
		_, _ = fmt.Fprintf(out, "\njudge: no score for %d of %d judged replies\n", r.noScore, r.judged)
	}
	_, _ = fmt.Fprintf(out, "\nwould have retried (of %d replies):", r.replies)
	for i, reason := range []string{"language", "lexical", "repetition", "continuation"} {
		if i > 0 {
			_, _ = fmt.Fprint(out, ",")
		}
		_, _ = fmt.Fprintf(out, " %s %d", reason, r.retries[reason])
	}
	_, _ = fmt.Fprintln(out)
	if len(r.failures) > 0 {
		var parts []string
		for _, class := range slices.Sorted(maps.Keys(r.failures)) {
			parts = append(parts, fmt.Sprintf("%s: %d", class, r.failures[class]))
		}
		_, _ = fmt.Fprintf(out, "calls not answered: %s\n", strings.Join(parts, ", "))
	}
	if len(r.failed) > 0 {
		_, _ = fmt.Fprintf(out, "\nfailed checks:\n  %s\n", strings.Join(r.failed, "\n  "))
	}
}

// failedLine names a failing reply: the case, the run, the checks and the start of the reply on one line.
func failedLine(id string, run int, checks []string, reply string) string {
	text := []rune(strings.Join(strings.Fields(reply), " "))
	if len(text) > failedReplyRunes {
		text = append(text[:failedReplyRunes], '…')
	}
	return fmt.Sprintf("%s run %d: %s — %q", id, run, strings.Join(checks, ", "), string(text))
}
