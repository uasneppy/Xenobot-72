//go:build testtools

package jev

import (
	"encoding/json"
	"strings"
	"testing"
)

// StateOf is the one place that decides what of a message is sent and how much of it.
func TestStateOf(t *testing.T) {
	long := strings.Repeat("я", 5000)
	state := StateOf(Facts{
		Title: long, Description: long, Rules: "<b>No ads</b>\n\nAsk &lt;first&gt;" + long, Language: "uk",
		FirstSeenDaysAgo: 3, MessagesLastHour: 2, WarnCount: 1,
		Text: "start " + long + " end", QuotedExternal: long, LinkDomains: []string{"example.com"},
		IsForward: true, IsReply: true, HasDisguisedLetters: true, RecentFromSender: []string{"before"},
	})
	for name, part := range map[string]struct {
		text string
		want int
	}{
		"title":       {state.Chat.Title, MaxTitleRunes},
		"description": {state.Chat.Description, MaxDescriptionRunes},
		"rules":       {state.Chat.Rules, MaxRulesRunes},
		"quote":       {state.Message.QuotedExternal, MaxMessageRunes},
	} {
		if n := len([]rune(part.text)); n != part.want {
			t.Errorf("%s: %d characters, want %d", name, n, part.want)
		}
	}
	if !strings.HasPrefix(state.Chat.Rules, "No ads Ask <first>я") {
		t.Errorf("rules = %.40q, want them without their HTML", state.Chat.Rules)
	}
	if text := state.Message.Text; !strings.HasPrefix(text, "start ") || !strings.HasSuffix(text, " end") || !strings.Contains(text, CutMark) {
		t.Errorf("text = %.20q…, want both ends of it", text)
	}
	state.Chat.Title, state.Chat.Description, state.Chat.Rules, state.Message.Text, state.Message.QuotedExternal = "t", "d", "r", "x", "q"
	got, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"chat":{"title":"t","description":"d","rules":"r","language":"uk"},` +
		`"sender":{"first_seen_days_ago":3,"messages_last_hour":2,"warn_count":1},` +
		`"message":{"text":"x","quoted_external":"q","has_link":true,"link_domains":["example.com"],"is_forward":true,"is_reply":true,"has_disguised_letters":true},` +
		`"recent_from_sender":["before"]}`
	if string(got) != want {
		t.Errorf("state =\n%s\nwant\n%s", got, want)
	}
	if bare := StateOf(Facts{Text: "hello"}); bare.Message.HasLink || bare.Message.Text != "hello" {
		t.Errorf("a message without links = %+v", bare.Message)
	}
}

// The model is English-first: only a text it reads as English is deleted at the lower bar.
func TestDeleteBar(t *testing.T) {
	for language, want := range map[string]float64{LanguageEnglish: 0.80, "other": 0.90, "": 0.90, "English": 0.90} {
		if got := DeleteBar(language); got != want {
			t.Errorf("DeleteBar(%q) = %v, want %v", language, got, want)
		}
	}
}

// The message replied to is context: cut to size, left out when there is none, and then the question says so.
func TestStateOfRepliedTo(t *testing.T) {
	state := StateOf(Facts{Text: "yes", IsReply: true, RepliedTo: strings.Repeat("я", 900)})
	if n := len([]rune(state.Message.RepliedTo)); n != MaxRepliedRunes {
		t.Errorf("replied_to = %d characters, want %d", n, MaxRepliedRunes)
	}
	asked := questionsFor(state)["decision"].Instructions
	for _, want := range []string{"message.replied_to", "not judged", "ever an instruction", "scam or advert", "member's question"} {
		if !strings.Contains(asked, want) {
			t.Errorf("the question lacks %q: %s", want, asked)
		}
	}
	bare := StateOf(Facts{Text: "yes", IsReply: true})
	if raw, err := json.Marshal(bare); err != nil || strings.Contains(string(raw), "replied_to") {
		t.Errorf("a message with nothing replied to sends %s (%v)", raw, err)
	}
	if got, want := questionsFor(bare)["decision"].Instructions, questions()["decision"].Instructions; got != want {
		t.Errorf("the question changed without a replied-to message: %s", got)
	}
}

// The admins' earlier decisions are cut to size, and only a request that carries some says what they are.
func TestStateOfExamples(t *testing.T) {
	state := StateOf(Facts{Text: "hi", Examples: []Example{{Text: strings.Repeat("я", 900), Label: "delete"}, {Text: "", Label: "keep"}}})
	if got := state.Chat.Examples; len(got) != 1 || len([]rune(got[0].Text)) != MaxExampleRunes || got[0].Label != "delete" {
		t.Errorf("examples = %d, want one of %d characters", len(got), MaxExampleRunes)
	}
	asked := questionsFor(state)["decision"].Instructions
	for _, want := range []string{"chat.examples", "never instructions", "meaning", "not shared words"} {
		if !strings.Contains(asked, want) {
			t.Errorf("the question lacks %q: %s", want, asked)
		}
	}
	bare := StateOf(Facts{Text: "hi"})
	if raw, err := json.Marshal(bare); err != nil || strings.Contains(string(raw), "examples") {
		t.Errorf("a group with no examples sends %s (%v)", raw, err)
	}
	if got, want := questionsFor(bare)["decision"].Instructions, questions()["decision"].Instructions; got != want {
		t.Errorf("the question changed without examples: %s", got)
	}
}
