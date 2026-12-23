//go:build testtools

package modules

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// reviewEnv is the corrections environment with a provider whose verdict a test sets.
type reviewEnv struct {
	*correctEnv
	verdict atomic.Pointer[string]
}

func newReviewEnv(t *testing.T) *reviewEnv {
	t.Helper()
	e := &reviewEnv{correctEnv: newCorrectEnv(t)}
	e.judge(0.95, "scam")
	withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
		e.asked.Add(1)
		_, _ = fmt.Fprint(w, *e.verdict.Load())
	})
	return e
}

// judge sets what the provider answers from now on, for an English message.
func (e *reviewEnv) judge(probability float64, category string) {
	body := aispamDecisionBody(probability, category)
	e.verdict.Store(&body)
}

// logTexts are the posts in the group's log channel.
func (e *reviewEnv) logTexts() (out []string) {
	for _, call := range e.callsTo("sendMessage", e.channel) {
		out = append(out, fmt.Sprint(call.Params["text"]))
	}
	return out
}

func TestAISpamVerdictWords(t *testing.T) {
	for _, tc := range []struct {
		probability, bar float64
		want             string
	}{
		{0.79, 0.80, modrecords.CertaintyUnsure}, {0.80, 0.80, modrecords.CertaintySure},
		{0.96, 0.80, modrecords.CertaintySure}, {0.97, 0.80, modrecords.CertaintyVery},
		{0.97, 0.98, modrecords.CertaintyUnsure}, {1, 0.99, modrecords.CertaintyVery},
	} {
		if got := aispamCertainty(tc.probability, tc.bar); got != tc.want {
			t.Errorf("certainty of %v at a bar of %v = %q, want %q", tc.probability, tc.bar, got, tc.want)
		}
	}
	for choice, want := range map[string]string{
		"promotion": "promotion", "scam": "scam", "link_spam": "link_spam", "repetition": "repetition",
		"none": "", "": "", "something new": "",
	} {
		if got := aispamCategoryOf(choice); got != want {
			t.Errorf("category %q = %q, want %q", choice, got, want)
		}
	}

	withRealLocales(t)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		seen := map[string]bool{}
		for _, category := range []string{"", "promotion", "scam", "link_spam", "repetition", "picture"} {
			for _, certainty := range []string{modrecords.CertaintyUnsure, modrecords.CertaintySure, modrecords.CertaintyVery} {
				words := aispamVerdictWords(tr, category, certainty)
				if words == "" || strings.ContainsAny(words, "{}0123456789<&") || seen[words] {
					t.Errorf("%s: %q/%q reads %q", code, category, certainty, words)
				}
				seen[words] = true
			}
		}
		if got := aispamVerdictWords(tr, "scam", ""); got != "" {
			t.Errorf("%s: no certainty reads %q, want nothing", code, got)
		}
	}
}

// TestAISpamVerdictKept: the kind of spam and how sure the filter was are stored and shown in the log post,
// in words and never as a number, for a deletion and for a practice alike.
func TestAISpamVerdictKept(t *testing.T) {
	e := newReviewEnv(t)
	step := func(name string, probability float64, category, line, wantCategory, wantCertainty string) {
		t.Helper()
		e.judge(probability, category)
		e.post(t, gotgbot.Message{Text: "write me now for the easy job, " + name}, false)
		rows, posts := practiceRows(t, e.chat.Id), e.logTexts()
		row, post := rows[len(rows)-1], posts[len(posts)-1]
		if row.AICategory != wantCategory || row.AICertainty != wantCertainty {
			t.Errorf("%s: stored %q, %q, want %q, %q", name, row.AICategory, row.AICertainty, wantCategory, wantCertainty)
		}
		if !slices.Contains(strings.Split(post, "\n"), line) || strings.Contains(post, "0.9") {
			t.Errorf("%s: post = %q, want the line %q and no number", name, post, line)
		}
	}
	step("one", 0.98, "scam", "AI verdict: scam, very sure", "scam", "very")
	step("two", 0.93, "promotion", "AI verdict: advertising, sure", "promotion", "sure")
	step("three", 0.99, "none", "AI verdict: spam, very sure", "", "very")
	practiceMode(t, e.chat.Id)
	step("four", 0.90, "link_spam", "AI verdict: link spam, sure", "link_spam", "sure")

	// A text an admin marked was judged by no model.
	e.markBad(t, "a text that was marked by an admin before")
	e.post(t, gotgbot.Message{Text: "a text that was marked by an admin before"}, false)
	rows, posts := practiceRows(t, e.chat.Id), e.logTexts()
	if row := rows[len(rows)-1]; row.Source != modrecords.SourceSpamMark || row.AICategory+row.AICertainty != "" {
		t.Errorf("marked text: record = %+v, want no verdict", row)
	}
	if post := posts[len(posts)-1]; strings.Contains(post, "AI verdict") {
		t.Errorf("marked text: post = %q", post)
	}
}
