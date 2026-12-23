package modules

import (
	"context"
	"strconv"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Protection page (page gd) is the first row of Main: what does not work right now, the seven parts
// of the group's protection with a button to the page of each, and Telegram's own switches that help. It
// exists only in the bot's private chat and is hidden in a Staff Group. What it says is read in
// protection.go; it names neither a Staff Group nor the log channel.

const settingsPageProtection = "gd"

// settingsProtStaffLookup is a variable only so a test can fail it.
var settingsProtStaffLookup = staff.GetStaffGroupFresh

func init() {
	registerSettingsPage(settingsPage{
		Key:            settingsPageProtection,
		Order:          1,
		Icon:           "🛡",
		TitleKey:       "settings_page_protection",
		First:          true,
		PrivateOnly:    true,
		PrivateNoteKey: "settings_prot_group_note",
		Hidden:         settingsProtHidden,
		MainState:      settingsProtMainState,
		Open:           settingsProtOpen,
	})
}

// settingsProtHidden reports a Staff Group, or one that cannot be told apart from one.
func settingsProtHidden(group *gotgbot.Chat) bool {
	row, err := settingsProtStaffLookup(group.Id)
	return err != nil || row != nil
}

// settingsProtMainState is how many parts are on, or that something does not work when the bot knows it
// without asking Telegram.
func settingsProtMainState(b *gotgbot.Bot, tr *i18n.Translator, group *gotgbot.Chat) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	s, err := protectionRead(ctx, group.Id)
	if err != nil {
		return "", false
	}
	if protectionAIPaused(group.Id, s) || len(protectionKnownProblems(ctx, b, group.Id, s)) > 0 {
		return settingsText(tr, "settings_state_prot_problem"), true
	}
	return settingsProtCountText(tr, s), true
}

func settingsProtCountText(tr *i18n.Translator, s protectionState) string {
	return settingsText(tr, "settings_state_prot_on", i18n.TranslationParams{
		"n": strconv.Itoa(protectionCount(s)), "total": strconv.Itoa(len(protectionParts)),
	})
}

// settingsProtFacts is everything the page draws.
type settingsProtFacts struct {
	State    protectionState
	Problems []protectionProblem
	Unknown  bool     // Telegram gave no answer to a question about the bot
	Hints    []string // locale keys
}

func settingsProtOpen(p *settingsPress, notice string) (settingsScreen, error) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	s, err := protectionRead(ctx, p.group.Id)
	if err != nil {
		return settingsScreen{}, err
	}
	p.answer("", false) // Telegram is asked next, which can take a moment
	facts := settingsProtFacts{State: s, Hints: protectionHints(p.full)}
	known := protectionKnownProblems(ctx, p.b, p.group.Id, s)
	facts.Problems, facts.Unknown = protectionLiveProblems(context.Background(), p.b, p.group, s)
	facts.Problems = append(facts.Problems, known...)
	return renderSettingsProtection(p.view(), facts, notice), nil
}

// renderSettingsProtection draws the page. It is pure.
func renderSettingsProtection(v settingsView, facts settingsProtFacts, notice string) settingsScreen {
	var body []string
	if len(facts.Problems) > 0 || facts.Unknown {
		body = append(body, settingsText(v.Tr, "settings_prot_broken"))
		for _, problem := range facts.Problems {
			body = append(body, "🚫 "+settingsText(v.Tr, problem.Key, i18n.TranslationParams{
				"features": botRightFeatureWords(v.Tr, problem.Features),
			}))
		}
		if facts.Unknown {
			body = append(body, settingsUnknownState+" "+settingsText(v.Tr, "settings_prot_unknown"))
		}
		body = append(body, "")
	}

	k := newSettingsKeyboard(v)
	body = append(body, "<b>"+settingsProtCountText(v.Tr, facts.State)+"</b>")
	var pair []gotgbot.InlineKeyboardButton
	for _, part := range protectionParts {
		name := settingsText(v.Tr, part.NameKey)
		line := settingsStateIcon(part.On(facts.State)) + " " + name
		if part.Page == settingsPageAISpam && facts.State.AI == aispam.ModePractice {
			line += " — " + settingsText(v.Tr, "settings_btn_as_mode_practice")
		}
		body = append(body, line)
		if button, ok := k.button(settingsPages[part.Page].Icon+" "+name, map[string]string{"a": settingsActOpen, "p": part.Page}); ok {
			pair = append(pair, button)
		}
		if len(pair) == 2 {
			k.row(pair...)
			pair = nil
		}
	}
	k.row(pair...)
	k.navRow(false)

	if len(facts.Hints) > 0 {
		body = append(body, "", settingsText(v.Tr, "settings_prot_telegram"))
		for _, key := range facts.Hints {
			body = append(body, "• "+settingsText(v.Tr, key))
		}
	}
	return k.screen(settingsCompose(v, "settings_page_protection", body, notice, false))
}
