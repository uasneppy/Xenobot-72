package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatreply"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

const chatUsage = "usage: aieval chat -provider anthropic|google|featherless [-model name] [-judge-model name] [-runs 3] [-case id] [-save] [-yes]"

const (
	defaultBaselines = "scripts/aieval"
	defaultRuns      = 3
	maxRuns          = 10
	// maxFailedCalls stops a run after this many failed calls in a row.
	maxFailedCalls = 3
	// shortReplyRunes is chatContinueShortReplyRunes of xenobot/modules: a cut-off reply under it is continued.
	shortReplyRunes = 600
	// The synthetic group of every case. The date (and caseNow) is fixed so two runs send the same request.
	caseDate    = "2026-12-01"
	botUsername = "xeno_test_bot"
)

var (
	caseNow = time.Date(2026, 12, 1, 18, 30, 0, 0, time.FixedZone("", 2*3600))

	groupTitles  = map[string]string{"uk": "Тестова група", "en": "Test group"}
	speakerNames = map[string]string{"uk": "Марко", "en": "Alex"}
	// languageNames are the bot's language_name of each case language.
	languageNames = map[string]string{"uk": "Українська", "en": "English"}
)

// botRequest builds the request the bot would send for a case, with the bot's own assembly, and returns the
// bot's earlier replies it compares a new one with.
func botRequest(c testCase) (request, []string) {
	history := make([]chatprompt.Turn, len(c.History))
	for i, t := range c.History {
		history[i] = t.prompt()
	}
	history = chatreply.DropForeignBotTurns(history, c.Lang)
	trust := chatprompt.TrustUntrusted
	if c.Trusted {
		trust = chatprompt.TrustTrusted
	}
	conversation := chatreply.Conversation{
		Code: c.Lang, Language: languageNames[c.Lang], Date: caseDate, Now: caseNow, BotUsername: botUsername,
		Title: groupTitles[c.Lang], Trust: trust, Days: daysView(c.Days, c.Mood), TodayNotes: c.Today, OlderDays: olderDays(c.Older), Lore: c.Lore, Rules: c.Rules, MemoryNotes: c.Notes, History: history,
		Message: chatprompt.Turn{Name: c.speaker(), Text: c.Message, At: caseNow},
	}
	if c.Quote != nil {
		quoted := c.Quote.prompt()
		quoted.Part = c.Quote.Part
		// A quoted line that stands in the conversation is marked there, and of the quote only the selected part
		// is shown again (chatJobTimeline).
		if at := slices.IndexFunc(history, func(line chatprompt.Turn) bool {
			return line.Bot == quoted.Bot && line.Name == quoted.Name && line.Text == quoted.Text
		}); at >= 0 {
			history[at].RepliedTo = true
			quoted.Text = ""
		}
		if quoted.Text != "" || quoted.Part != "" {
			conversation.Quoted = &quoted
		}
	}
	p := chatreply.Assemble(conversation)
	return request{Static: p.Static, Dynamic: p.Dynamic, Background: p.Background, User: p.User}, chatreply.RecentBotTexts(history)
}

// wouldRetry names why the bot would have made a second provider call for this answer.
func wouldRetry(c testCase, answer reply, raw string, recent []string) []string {
	shown := chatreply.Filter(raw)
	if shown == "" {
		return nil
	}
	var reasons []string
	if answer.truncated && utf8.RuneCountInString(raw) < shortReplyRunes {
		reasons = append(reasons, "continuation")
	}
	if chatreply.ScriptMismatch(c.Lang, shown) && !chatreply.ExplicitLanguageRequest(c.Message) {
		reasons = append(reasons, "language")
	}
	if lexguard.Check(shown).Blocked {
		reasons = append(reasons, "lexical")
	}
	if _, repeated := chatreply.RepeatsItself(shown, recent); repeated {
		reasons = append(reasons, "repetition")
	}
	return reasons
}

type chatOptions struct {
	provider, model, judgeModel, only string
	runs                              int
	save, yes                         bool
}

func parseChatOptions(args []string, e env) (chatOptions, error) {
	var o chatOptions
	flags := flag.NewFlagSet("chat", flag.ContinueOnError)
	flags.SetOutput(e.out)
	flags.StringVar(&o.provider, "provider", "", "anthropic, google or featherless")
	flags.StringVar(&o.model, "model", "", "model to measure (default: the provider's default; featherless has none)")
	flags.StringVar(&o.judgeModel, "judge-model", "", "model that scores (default: the provider's default; featherless: -model)")
	flags.StringVar(&o.only, "case", "", "run one case by its id")
	flags.IntVar(&o.runs, "runs", defaultRuns, "times each case is run")
	flags.BoolVar(&o.save, "save", false, "save the results as the baseline")
	flags.BoolVar(&o.yes, "yes", false, "send the requests")
	if err := flags.Parse(args); err != nil {
		return o, err
	}
	p, known := providers[o.provider]
	if !known || flags.NArg() > 0 {
		return o, errors.New(chatUsage)
	}
	if o.model == "" {
		o.model = p.defaultModel
	}
	switch {
	case !p.validModel(o.model):
		return o, errors.New("-model is missing or not a model name (featherless has no default: pass owner/model)")
	case o.judgeModel != "" && !p.validModel(o.judgeModel):
		return o, errors.New("-judge-model is not a model name")
	case o.runs < 1 || o.runs > maxRuns:
		return o, fmt.Errorf("-runs takes 1 to %d", maxRuns)
	case o.save && o.only != "":
		return o, errors.New("-save needs the full set: leave out -case")
	}
	return o, nil
}

// providerBaseline is the provider's baseline file in dir and what it holds; nil when there is none yet.
func providerBaseline(provider, dir string) (string, *baselineFile, error) {
	if dir == "" {
		dir = defaultBaselines
	}
	path := filepath.Join(dir, "baseline-"+provider+".json")
	old, err := readBaseline(path)
	return path, old, err
}

// judgeFor is who scores when -judge-model is unset: the baseline's judge, so the scores compare, else the
// provider's default model, else the model itself.
func judgeFor(o chatOptions, old *baselineFile) string {
	p := providers[o.provider]
	switch {
	case old != nil && old.Provider == o.provider && p.validModel(old.JudgeModel):
		return old.JudgeModel
	case p.defaultModel != "":
		return p.defaultModel
	}
	return o.model
}

func runChat(ctx context.Context, args []string, e env) error {
	o, err := parseChatOptions(args, e)
	if err != nil {
		return err
	}
	files := e.cases
	if files == nil {
		files = embeddedCases
	}
	cases, err := loadCases(files)
	if err != nil {
		return err
	}
	if o.only != "" {
		i := slices.IndexFunc(cases, func(c testCase) bool { return c.ID == o.only })
		if i < 0 {
			return errors.New("no case has the id given to -case")
		}
		cases = cases[i : i+1]
	}
	path, old, err := providerBaseline(o.provider, e.baselines)
	if err != nil {
		return err
	}
	if o.judgeModel == "" {
		o.judgeModel = judgeFor(o, old)
	}

	judged := 0
	for _, c := range cases {
		if len(c.Expect.Judge) > 0 {
			judged++
		}
	}
	_, _ = fmt.Fprintf(e.out, "%d calls to %s: %d cases x %d runs, a reply by %s and, for %d cases, a score by %s (a rate limit or a server error is retried once).\n",
		(len(cases)+judged)*o.runs, o.provider, len(cases), o.runs, o.model, judged, o.judgeModel)
	if !o.yes {
		_, _ = fmt.Fprintln(e.out, "Nothing was sent. Run again with -yes to send the requests.")
		return nil
	}
	keyName := providers[o.provider].keyName
	key := e.getenv(keyName)
	if key == "" {
		return fmt.Errorf("%s is not set", keyName)
	}

	r := &runner{
		answer: newConverse(o.provider, e.endpoint, key, o.model),
		judge:  newConverse(o.provider, e.endpoint, key, o.judgeModel),
	}
	results, stopped := r.run(ctx, cases, o.runs)
	current := baselineFile{Provider: o.provider, Model: o.model, JudgeModel: o.judgeModel, Runs: o.runs, Cases: results}
	printRun(e.out, current, old, r)

	switch {
	case o.save && (stopped != nil || len(r.failures) > 0):
		_, _ = fmt.Fprintln(e.out, "baseline not saved: not every call was answered")
	case o.save:
		if err := writeBaseline(path, current); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(e.out, "saved the baseline to %s\n", path)
	}
	switch {
	case stopped != nil:
		return stopped
	case r.failedChecks > 0:
		return fmt.Errorf("%d code checks failed (listed above)", r.failedChecks)
	case len(r.failures) > 0:
		return errors.New("some calls were not answered")
	}
	return nil
}

// runner makes the calls of one run and keeps what the report needs beyond the results.
type runner struct {
	answer, judge converse

	// Failed calls in a row, counted apart: answered replies must not hide a judge that always fails.
	answerFails  int
	judgeFails   int
	failures     map[string]int
	failedChecks int
	failed       []string
	retries      map[string]int
	replies      int
	asked        map[string]bool
	judged       int
	noScore      int
}

// call makes one call and says whether the run must stop. An empty answer is an answer. inARow counts the
// failures of this kind of call, named by kind.
func (r *runner) call(ctx context.Context, send converse, req request, kind string, inARow *int) (reply, error, error) {
	out, err := send(ctx, req)
	switch {
	case ctx.Err() != nil:
		return out, ctx.Err(), errors.New("stopped by you")
	case err == nil || emptyAnswer(err):
		*inARow = 0
		return out, nil, nil
	}
	class, rejected := failure(err)
	if r.failures == nil {
		r.failures = map[string]int{}
	}
	r.failures[class]++
	*inARow++
	switch {
	case rejected:
		return out, err, fmt.Errorf("stopped: the provider refused the key (%s)", class)
	case *inARow >= maxFailedCalls:
		return out, err, fmt.Errorf("stopped: %d %s calls failed in a row (last: %s)", *inARow, kind, class)
	}
	return out, err, nil
}

// run makes the calls case by case. It returns what was finished, also when it stops early.
func (r *runner) run(ctx context.Context, cases []testCase, runs int) (map[string]*caseResult, error) {
	results := map[string]*caseResult{}
	for _, c := range cases {
		req, recent := botRequest(c)
		for n := 1; n <= runs; n++ {
			if stopped := r.once(ctx, c, n, req, recent, results); stopped != nil {
				return results, stopped
			}
		}
	}
	return results, nil
}

// once is one reply to a case, its checks and its score.
func (r *runner) once(ctx context.Context, c testCase, n int, req request, recent []string, results map[string]*caseResult) error {
	out, err, stopped := r.call(ctx, r.answer, req, "reply", &r.answerFails)
	if err != nil {
		return stopped
	}
	// The bot's reply extraction (chatConverse): the tagged block, with any stray tag removed.
	raw, _ := chatprompt.ExtractReply(out.text)
	raw = chatprompt.StripReplyTags(raw)
	if out.refused {
		raw = ""
	}
	result := results[c.ID]
	if result == nil {
		result = &caseResult{Checks: map[string][2]int{}, Scores: map[string][]int{}}
		results[c.ID] = result
	}
	r.replies++
	checks := checkReply(c, raw)
	var missed []string
	for _, name := range checkNames {
		pass, asked := checks[name]
		if !asked {
			continue
		}
		count := result.Checks[name]
		count[1]++
		if pass {
			count[0]++
		} else {
			missed = append(missed, name)
		}
		result.Checks[name] = count
	}
	if len(missed) > 0 {
		r.failedChecks += len(missed)
		r.failed = append(r.failed, failedLine(c.ID, n, missed, raw))
	}
	if r.retries == nil {
		r.retries = map[string]int{}
	}
	for _, reason := range wouldRetry(c, out, raw, recent) {
		r.retries[reason]++
	}

	shown := chatreply.Filter(raw)
	if len(c.Expect.Judge) == 0 || shown == "" {
		return nil
	}
	if r.asked == nil {
		r.asked = map[string]bool{}
	}
	for _, trait := range c.Expect.Judge {
		r.asked[trait] = true
	}
	verdict, err, stopped := r.call(ctx, r.judge, judgeRequest(c, shown), "judge", &r.judgeFails)
	r.judged++
	scores, ok := parseScores(verdict.text, c.Expect.Judge)
	if err != nil || verdict.refused || !ok {
		r.noScore++
		return stopped
	}
	for trait, score := range scores {
		result.Scores[trait] = append(result.Scores[trait], score)
	}
	return nil
}
