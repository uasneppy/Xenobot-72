//go:build testtools

package modules

import (
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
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

// logWorstPosts is every log post built by a pure function, each with the longest names, reason and
// text it can carry.
func logWorstPosts(t *testing.T, v logView) map[string]logPost {
	t.Helper()
	reason := strings.Repeat(`"`, 2000)
	posts := map[string]logPost{}
	for _, action := range []string{
		modrecords.ActionBan, modrecords.ActionUnban, modrecords.ActionKick, modrecords.ActionMute, modrecords.ActionUnmute,
		modrecords.ActionWarn, modrecords.ActionUnwarn, modrecords.ActionResetWarns, modrecords.ActionDelete,
	} {
		e := logWorstEntry(strings.Repeat("a", spamBlockUnits))
		e.Action, e.Reason, e.Command, e.Seconds, e.ReplyDeleted = action, reason, "sban", 366*24*3600, true
		e.Until = logTestAt.Unix()
		e.Details = []logLine{{"log_l_warns", "1000 / 1000"}, {"log_l_held", "1000000"}}
		posts["record "+action] = modLogPostOf(v, e, 9999999999)
	}
	for _, source := range []string{modrecords.SourceReaction, modrecords.SourceReactionKept, modrecords.SourceBlacklist} {
		e := logWorstEntry("")
		e.Source, e.Evidence, e.ActorKind = source, nil, modrecords.ActorRule
		posts["record "+source] = modLogPostOf(v, e, 9999999999)
	}
	reporter := &gotgbot.User{Id: 9999999999999, FirstName: logWorstName}
	posts["report"] = reportLogPost(reporter, reporter, reason, "https://t.me/c/1/2")

	by := logActor{User: reporter}
	names := make([]string, 0, len(settingsLogCategories))
	for _, category := range settingsLogCategories {
		names = append(names, category.Name)
	}
	section := settingsAuditSection(v, settingsPageLog)
	posts["categories"] = settingsLogPost(v, by, append([]logLine{section}, logCategoryLines(v, names, true)...)...)
	posts["linked"] = settingsLogPost(v, by, append([]logLine{section}, logStateLine(v, "log_l_logchannel", "log_w_linked")...)...)

	card := &staffActionCard{
		Issuer: 9999999999999, IssuerName: logWorstName, StaffChat: -1001112223334, Target: 8888888888888,
		TargetName: logWorstName, Reason: reason, DurationSec: 366 * 24 * 3600, DurationAmount: 366, DurationUnit: "d",
	}
	for kind := range staffLogLooks {
		card.Kind = kind
		posts["staff "+string(kind)] = composeStaffActionLog(v, card, logTestAt.Unix(), false)
		posts["undo "+string(kind)] = composeStaffUndoLog(v, card, logWorstName, logTestAt.Unix(), false)
	}
	counts := map[string]int{}
	for _, kind := range logEventKinds {
		counts[kind] = 1_000_000
	}
	posts["summary"] = logMorePost(v, counts, func(kind string) string { return "log_n_" + kind })
	return posts
}

// Every post fits one message in every language, with no placeholder left, names escaped and no
// Staff Group.
func TestLogPostsFitEveryLanguage(t *testing.T) {
	withRealLocales(t)
	unfilled := regexp.MustCompile(`\{[a-z_]+\}|%[sd]`)
	clean := func(what, got string) {
		t.Helper()
		visible := logPost{}.visibleUnits(got)
		switch {
		case visible > modLogMaxUnits:
			t.Errorf("%s: %d units", what, visible)
		case unfilled.MatchString(got):
			t.Errorf("%s: a placeholder is left in %q", what, got)
		case strings.Contains(got, `"""`):
			t.Errorf("%s: a name is not escaped in %q", what, got)
		case strings.Contains(got, "1001112223334"):
			t.Errorf("%s: the Staff Group is named in %q", what, got)
		case strings.Contains(got, "#\n") || strings.Contains(got, "<b>• :</b>"):
			t.Errorf("%s: a word is missing in %q", what, got)
		}
	}
	for _, code := range logWorstLanguages {
		v := logTestView(t, code)
		for name, post := range logWorstPosts(t, v) {
			clean(code+" "+name, post.html(v, &logWorstChat, logTestAt))
		}
		clean(code+" pm copy", pmCopyLogText(v, eventPMOffer{
			Chat: logWorstChat, Event: eventmsg.EventReqMute, UserID: 8888888888888, TargetName: logWorstName,
		}, pmCopyUnknown))
		ld := &models.ChatLockdown{ChatID: logWorstChat.Id, ChatTitle: logWorstName}
		for _, kind := range []string{models.AlertKindAlert, models.AlertKindReminder} {
			slot := &models.ChatLockdownAlert{Kind: kind, Dest: models.AlertDestLog, ChatID: ld.ChatID}
			clean(code+" lockdown "+kind, lockdownLogHead(v.Tr, slot, ld))
		}
	}
}
