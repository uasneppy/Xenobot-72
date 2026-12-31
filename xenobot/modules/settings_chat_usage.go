package modules

import (
	"context"
	"html"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Usage screen (Phase 55) under Access & trust: the AI calls and tokens of a group per feature
// over 7 or 30 UTC days. Like its parent it is the owner's alone and private. It only reads, and
// shows tokens without prices (P55-02).

// settingsActChatUsage opens the screen for the period v, 7 or 30 days.
const settingsActChatUsage = "qa"

var settingsUsagePeriods = map[string]int{"7": 7, "30": 30}

// settingsUsageRead reads the stored counts; a variable only so a test can make it fail.
var settingsUsageRead = aiusage.Sum

// settingsUsageFeatures are the lines of the screen: a feature as its owner knows it and the lanes
// behind it. Every lane of aiusage.Lanes is in exactly one.
var settingsUsageFeatures = []struct {
	key   string
	lanes []string
}{
	{"settings_chat_usage_f_conversations", []string{aiusage.LaneConversation}},
	{"settings_chat_usage_f_briefs", []string{aiusage.LaneBrief}},
	{"settings_chat_usage_f_modlog", []string{aiusage.LaneModlog}},
	{"settings_chat_usage_f_reactions", []string{aiusage.LaneReaction}},
	{"settings_chat_usage_f_toys", []string{aiusage.LaneInspect, aiusage.LaneReferendum, aiusage.LaneTiebreak}},
	{"settings_chat_usage_f_chimes", []string{aiusage.LaneChime}},
	{"settings_chat_usage_f_followups", []string{aiusage.LaneFollowup, aiusage.LanePlan}},
	{"settings_chat_usage_f_translations", []string{aiusage.LaneTranslate}},
	{"settings_chat_usage_f_daily", []string{aiusage.LaneRitual, aiusage.LaneDigest}},
	{"settings_chat_usage_f_memory", []string{aiusage.LaneMemory}},
	{"settings_chat_usage_f_days", []string{aiusage.LaneDays}},
	{"settings_chat_usage_f_summaries", []string{aiusage.LaneSummary}},
	{"settings_chat_usage_f_lore", []string{aiusage.LaneLore}},
	{"settings_chat_usage_f_captions", []string{aiusage.LaneCaption}},
	{"settings_chat_usage_f_recall", []string{aiusage.LaneEmbed}},
	{"settings_chat_usage_f_spam", []string{aiusage.LaneAISpam}},
	{"settings_chat_usage_f_raid", []string{aiusage.LaneRaidText}},
	{"settings_chat_usage_f_pictures", []string{aiusage.LaneRaidImage}},
	{"settings_chat_usage_f_voice", []string{aiusage.LaneVoice}},
	{"settings_chat_usage_f_names", []string{aiusage.LaneNames}},
	{"settings_chat_usage_f_websearch", []string{aiusage.LaneWebSearch}},
}

// settingsUsageSum adds the counts the screen shows.
func settingsUsageSum(a, b aiusage.Row) aiusage.Row {
	a.Calls += b.Calls
	a.Input += b.Input
	a.Output += b.Output
	a.CacheRead += b.CacheRead
	return a
}

// settingsChatRunUsage reads the period's counts and draws the screen; a read error is the
// cannot-open edit.
func settingsChatRunUsage(p *settingsPress) *settingsScreen {
	if settingsChatGroupRefused(p) {
		return nil
	}
	days := settingsUsagePeriods[p.fields["v"]]
	// Today and the days-1 UTC days before it.
	since := time.Now().UTC().AddDate(0, 0, 1-days)
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	rows, err := settingsUsageRead(ctx, p.group.Id, since)
	if err != nil {
		log.Warnf("[Settings] the AI usage of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	screen := renderSettingsChatUsage(p.view(), days, rows)
	return &screen
}

// renderSettingsChatUsage draws the screen. It is pure; a feature without calls is not listed, and
// one whose checks reported no tokens has no token line.
func renderSettingsChatUsage(v settingsView, days int, rows []aiusage.Row) settingsScreen {
	printer := message.NewPrinter(language.Make(v.Tr.LangCode()))
	number := func(n int64) string { return printer.Sprintf("%d", n) }
	tokens := func(sum aiusage.Row) string {
		var cached int64
		if sum.Input > 0 {
			cached = sum.CacheRead * 100 / sum.Input
		}
		return "   " + settingsText(v.Tr, "settings_chat_usage_tokens", i18n.TranslationParams{
			"input": number(sum.Input), "cached": number(cached), "output": number(sum.Output),
		})
	}

	byLane := map[string]aiusage.Row{}
	for _, row := range rows {
		byLane[row.Lane] = settingsUsageSum(byLane[row.Lane], row)
	}
	body := []string{settingsText(v.Tr, "settings_chat_usage_period", i18n.TranslationParams{"days": number(int64(days))}), ""}
	var total aiusage.Row
	unreported := false
	for _, feature := range settingsUsageFeatures {
		var sum aiusage.Row
		for _, lane := range feature.lanes {
			sum = settingsUsageSum(sum, byLane[lane])
		}
		if sum.Calls == 0 {
			continue
		}
		// Searches are counted per search, not per AI call, so they are no part of the total and have no tokens.
		search := feature.lanes[0] == aiusage.LaneWebSearch
		if !search {
			total = settingsUsageSum(total, sum)
		}
		body = append(body, settingsText(v.Tr, "settings_chat_usage_line", i18n.TranslationParams{
			"feature": html.EscapeString(settingsText(v.Tr, feature.key)), "calls": number(sum.Calls),
		}))
		if search {
			continue
		}
		if sum.Input == 0 && sum.Output == 0 {
			unreported = true
		} else {
			body = append(body, tokens(sum))
		}
	}
	if total.Calls == 0 {
		body = append(body, settingsText(v.Tr, "settings_chat_usage_empty"))
	} else {
		body = append(body, "", settingsText(v.Tr, "settings_chat_usage_total", i18n.TranslationParams{"calls": number(total.Calls)}))
		if total.Input != 0 || total.Output != 0 {
			body = append(body, tokens(total))
		}
	}
	// The tally reaches the database about once a minute, so a talk just now may be missing.
	body = append(body, "", settingsText(v.Tr, "settings_chat_usage_delay"))
	if unreported {
		body = append(body, settingsText(v.Tr, "settings_chat_usage_calls_only"))
	}
	body = append(body, settingsText(v.Tr, "settings_chat_usage_price"))

	k := newSettingsKeyboard(v)
	var periods []gotgbot.InlineKeyboardButton
	for _, code := range []string{"7", "30"} {
		label := settingsText(v.Tr, "settings_btn_chat_usage_days", i18n.TranslationParams{"days": code})
		if settingsUsagePeriods[code] == days {
			label = settingsSelectedPrefix + label
		}
		if button, ok := k.button(label, map[string]string{"a": settingsActChatUsage, "v": code}); ok {
			periods = append(periods, button)
		}
	}
	k.row(periods...)
	var nav []gotgbot.InlineKeyboardButton
	if back, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{"a": settingsActChatAuthority}); ok {
		nav = append(nav, back)
	}
	if closeButton, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{"a": settingsActClose}); ok {
		nav = append(nav, closeButton)
	}
	k.row(nav...)
	return k.screen(settingsCompose(v, "settings_page_chat_usage", body, "", false))
}
