//go:build testtools

package modules

import (
	"html"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
)

var logWorstLanguages = []string{"en", "es", "fr", "hi", "id", "pt", "ru", "uk"}

// logWorstName is as long as a name or title is shown and grows as much as escaping can make it.
var logWorstName = strings.Repeat(`"`, 200)

var logWorstChat = gotgbot.Chat{Id: -1009999999999999, Type: "supergroup", Title: logWorstName, Username: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}

// A newcomer deletion names the rule in the log's language; the keys are built from the rule's kind.
func TestLogNewcomerRuleWords(t *testing.T) {
	withRealLocales(t)
	kinds := []string{newcomerKindLinks, newcomerKindForwards, newcomerKindMedia, newcomerKindMentions}
	for _, code := range logWorstLanguages {
		v := logTestView(t, code)
		for _, kind := range kinds {
			e := logWorstEntry("x")
			e.Source, e.Details = modrecords.SourceNewcomer, []logLine{{"log_l_blocked", "log_w_newc_" + kind}}
			word := logWord(v.Tr, "log_w_newc_"+kind, nil)
			got := modLogPostOf(v, e, 1).html(v, e.Chat, logTestAt)
			if word == "" || !strings.Contains(got, ":</b> "+html.EscapeString(word)+"\n") {
				t.Errorf("%s %s: post lacks %q", code, kind, word)
			}
		}
	}
}

// logWorstEntry is the entry of an AI deletion with everything a post of it can carry.
func logWorstEntry(block string) modEntry {
	admin := &gotgbot.User{Id: 9999999999999, FirstName: logWorstName, LastName: logWorstName, Username: logWorstChat.Username}
	return modEntry{
		Chat: &logWorstChat, TargetID: 8888888888888, TargetName: logWorstName, targetUsername: logWorstChat.Username,
		Actor: admin, ActorKind: modrecords.ActorAdmin, Action: modrecords.ActionDelete, Source: modrecords.SourceAISpam,
		Category: modrecords.CategoryRepetition, Certainty: modrecords.CertaintyVery,
		Evidence: &modevidence.Evidence{Text: block},
	}
}

// A block the bot calls shown whole (spamShownWhole) is posted whole, whatever stands above it.
func TestLogPostShowsAWholeText(t *testing.T) {
	withRealLocales(t)
	block := strings.Repeat("a", spamBlockUnits)
	if !spamShownWhole(block) || spamShownWhole(block+"a") {
		t.Fatal("the block is not the longest one shown whole")
	}
	for _, code := range logWorstLanguages {
		v := logTestView(t, code)
		for name, e := range map[string]modEntry{
			"deletion": logWorstEntry(block),
			"practice": func() modEntry {
				e := logWorstEntry(block)
				e.Practice, e.ActorKind, e.Actor = true, modrecords.ActorAI, nil
				return e
			}(),
			"doubt": func() modEntry {
				e := logWorstEntry(block)
				e.Practice, e.Source, e.ActorKind, e.Actor = true, modrecords.SourceAIDoubt, modrecords.ActorAI, nil
				return e
			}(),
		} {
			got := modLogPostOf(v, e, 9999999999).html(v, e.Chat, logTestAt)
			if !strings.Contains(got, "<code>"+html.EscapeString(block)+"</code>") {
				t.Errorf("%s %s: the text is cut in a post of %d units", code, name, utf16Units(got))
			}
			if n := utf16Units(got); n > modLogMaxUnits {
				t.Errorf("%s %s: %d units", code, name, n)
			}
		}
	}
}
