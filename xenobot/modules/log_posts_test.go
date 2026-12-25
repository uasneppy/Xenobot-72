//go:build testtools

package modules

import (
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

var logWorstLanguages = []string{"en", "es", "fr", "hi", "id", "pt", "ru", "uk"}

// logWorstName is as long as a name or title is shown and grows as much as escaping can make it.
var logWorstName = strings.Repeat(`"&<`, 70)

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

// The tag of a reaction post already says what happened, so no body says it again.
func TestLogReactionPostHasNoBody(t *testing.T) {
	withRealLocales(t)
	for _, code := range logWorstLanguages {
		v := logTestView(t, code)
		for _, source := range []string{modrecords.SourceReaction, modrecords.SourceReactionKept} {
			e := logWorstEntry("")
			e.Source, e.Evidence, e.ActorKind = source, nil, modrecords.ActorRule
			lines := strings.Split(modLogPostOf(v, e, 1).html(v, e.Chat, logTestAt), "\n")
			if !strings.HasPrefix(lines[1], "<b>• ") {
				t.Errorf("%s %s: a body %q under %q", code, source, lines[1], lines[0])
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
	reason := strings.Repeat(`"&<`, 700)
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
		posts["undo "+string(kind)] = composeStaffUndoLog(v, card, logWorstName, "", logTestAt.Unix(), false)
	}
	posts["self kick"] = selfLogPost(v, *reporter, "kickme")
	posts["self ban"] = selfLogPost(v, *reporter, "banme")
	posts["lockdown bans"] = lockdownBanPost(v, by, 1_000_000, 1_000_000, 1_000_000)
	group := lockdownGroupLabel(&models.ChatLockdown{ChatID: logWorstChat.Id, ChatTitle: lockdownCapRunes(logWorstName, lockdownTitleMaxRunes)})
	for _, key := range []string{
		"lockdown_auto_cant_lock_rights", "lockdown_auto_cant_lock_basic", "lockdown_auto_cant_lock_refused",
	} {
		for _, kind := range models.LockdownTriggerKinds() {
			trig := raidTrigger{Kind: kind, Count: 1_000_000, Window: 1_000_000, Percent: 100}
			posts["raid "+key+" "+kind] = raidWarnLogPost(v, raidCannotLockText(v.Tr, key, group, trig))
		}
	}
	posts["outage"] = aispamOutageLogPost(v, "⏸", "log_t_ai_paused", "aispam_outage_log")
	posts["budget used up"] = aispamOutageLogPost(v, "⏸", "log_t_ai_paused", "aispam_budget_log")
	posts["outage over"] = aispamOutageLogPost(v, "▶️", "log_t_ai_back", "aispam_outage_back")
	features := make([]string, 0, len(botRightFeatures))
	for _, feature := range botRightFeatures {
		features = append(features, settingsText(v.Tr, feature.NameKey))
	}
	for _, key := range []string{
		"bot_alarm_lost_admin", "bot_alarm_lost_delete", "bot_alarm_lost_restrict", "bot_alarm_lost_both",
		"bot_alarm_back_delete", "bot_alarm_back_restrict", "bot_alarm_back_both", "bot_alarm_captcha", "bot_alarm_aispam",
	} {
		posts[key] = botAlarmLogPost(v, settingsText(v.Tr, key, i18n.TranslationParams{"features": strings.Join(features, ", ")}))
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
	twice := regexp.MustCompile(`&amp;(amp|lt|gt|quot|#\d+);`)
	clean := func(what, got string) {
		t.Helper()
		visible := logPost{}.visibleUnits(got)
		switch {
		case visible > modLogMaxUnits:
			t.Errorf("%s: %d units", what, visible)
		case unfilled.MatchString(got):
			t.Errorf("%s: a placeholder is left in %q", what, got)
		case strings.Contains(got, `"&<`):
			t.Errorf("%s: a name is not escaped in %q", what, got)
		case twice.MatchString(got):
			t.Errorf("%s: a name is escaped twice in %q", what, got)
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
