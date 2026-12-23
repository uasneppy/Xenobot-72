package modules

import (
	"context"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Protection page (page gd) is the first row of Main: what does not work right now, the seven parts
// of the group's protection with a button to the page of each, and Telegram's own switches that help. It
// exists only in the bot's private chat and is hidden in a Staff Group. What it says is read in
// protection.go; it names neither a Staff Group nor the log channel.

const (
	settingsPageProtection = "gd"

	settingsActProtSet    = "ra" // ask for the recommended set
	settingsActProtSetYes = "ry" // its Yes, with the card's expiry e and the items it listed, one bit each, v

	// settingsProtStartPrefix starts the /start payload that opens this page: protect_<chat id>.
	settingsProtStartPrefix = "protect_"
)

// settingsProtStaffLookup is a variable only so a test can fail it.
var settingsProtStaffLookup = staff.GetStaffGroupFresh

func init() {
	RegisterDeepLinkHandler(settingsProtStartPrefix, settingsProtStartDeepLink)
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
		Actions: map[string]settingsPageAction{
			settingsActProtSet: {
				Right: settingsRightRestrictBotRestrict, Run: settingsProtSetAsk,
				Validate: func(f map[string]string) bool { return f["c"] != "" },
			},
			settingsActProtSetYes: {
				Right: settingsRightRestrictBotRestrict, Run: settingsProtSetYes, Fields: []string{"e", "v"},
				Validate: func(f map[string]string) bool { return f["c"] != "" && settingsCardYesFields("v")(f) },
			},
		},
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
	return settingsProtDraw(p.b, p.view(), p.full, s, notice), nil
}

// settingsProtDraw finds out what does not work and draws the page. full is the group's getChat.
func settingsProtDraw(b *gotgbot.Bot, v settingsView, full *gotgbot.ChatFullInfo, s protectionState, notice string) settingsScreen {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	group := full.ToChat()
	facts := settingsProtFacts{State: s, Hints: protectionHints(full)}
	known := protectionKnownProblems(ctx, b, group.Id, s)
	facts.Problems, facts.Unknown = protectionLiveProblems(context.Background(), b, &group, s)
	facts.Problems = append(facts.Problems, known...)
	return renderSettingsProtection(v, facts, notice)
}

// settingsProtStartDeepLink opens the page in the user's private chat, after every check of
// settingsStartScreen. Main opens instead for a group that has no such page or whose state cannot be read.
func settingsProtStartDeepLink(b *gotgbot.Bot, ctx *ext.Context, user *gotgbot.User, arg string) error {
	return settingsStartScreen(b, ctx, user, strings.TrimPrefix(arg, settingsProtStartPrefix), func(v settingsView, full *gotgbot.ChatFullInfo) settingsScreen {
		readCtx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
		defer cancel()
		group := full.ToChat()
		if !settingsProtHidden(&group) {
			if s, err := protectionRead(readCtx, full.Id); err == nil {
				return settingsProtDraw(b, v, full, s, "")
			}
		}
		return settingsStartMain(b, v, full)
	})
}

// renderSettingsProtection draws the page. It is pure.
func renderSettingsProtection(v settingsView, facts settingsProtFacts, notice string) settingsScreen {
	var body []string
	if len(facts.Problems) > 0 {
		body = append(body, settingsText(v.Tr, "settings_prot_broken"))
	}
	for _, problem := range facts.Problems {
		body = append(body, "🚫 "+settingsText(v.Tr, problem.Key, i18n.TranslationParams{
			"features": botRightFeatureWords(v.Tr, problem.Features),
		}))
	}
	if facts.Unknown {
		body = append(body, settingsUnknownState+" "+settingsText(v.Tr, "settings_prot_unknown"))
	}
	if len(body) > 0 {
		body = append(body, "")
	}

	k := newSettingsKeyboard(v)
	if len(protectionSetOff(facts.State)) > 0 {
		if button, ok := k.button(settingsText(v.Tr, "settings_btn_prot_set"), map[string]string{"a": settingsActProtSet}); ok {
			k.row(button)
		}
	}
	body = append(body, "<b>"+settingsText(v.Tr, "settings_main_state_line", i18n.TranslationParams{
		"icon": "🛡", "page": settingsText(v.Tr, "settings_page_protection"), "state": settingsProtCountText(v.Tr, facts.State),
	})+"</b>")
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

// settingsProtSetRead reads the state and what of the recommended set is off in it now. No items mean the
// press is done: the state could not be read, or everything is on and the page says so.
func settingsProtSetRead(p *settingsPress) (protectionState, []protectionSetItem) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	s, err := protectionRead(ctx, p.group.Id)
	if err != nil {
		p.cannotOpen()
		return s, nil
	}
	off := protectionSetOff(s)
	if len(off) == 0 {
		p.openPage(settingsPages[settingsPageProtection], settingsNoticeOK(settingsText(p.tr, "settings_prot_set_none")))
	}
	return s, off
}

// settingsProtSetAsk draws the card with what would change now. It writes nothing.
func settingsProtSetAsk(p *settingsPress) *settingsScreen {
	s, off := settingsProtSetRead(p)
	if len(off) == 0 {
		return nil
	}
	screen := renderSettingsProtectionCard(p.view(), s)
	return &screen
}

func renderSettingsProtectionCard(v settingsView, s protectionState) settingsScreen {
	body := []string{settingsText(v.Tr, "settings_prot_set_ask")}
	listed := 0
	for i, item := range protectionSet {
		if item.Off(s) {
			body = append(body, "• "+item.Line(v.Tr, s))
			listed |= 1 << i
		}
	}
	body = append(body, "", settingsText(v.Tr, "settings_prot_set_keep"))
	k := newSettingsKeyboard(v)
	settingsCardRows(k, map[string]string{"a": settingsActProtSetYes, "v": strconv.Itoa(listed)}, settingsPageProtection)
	return k.screen(settingsCompose(v, "settings_page_protection", body, "", false))
}

// settingsProtSetYes turns on what the card listed and is still off, item by item, and says by name what
// came of it. What another admin turned off after the card was drawn stays off.
func settingsProtSetYes(p *settingsPress) *settingsScreen {
	page := settingsPages[settingsPageProtection]
	if expired, _ := settingsCardExpired(p.fields); expired {
		p.openPage(page, settingsNoticeWarn(settingsText(p.tr, "settings_card_expired")))
		return nil
	}
	s, off := settingsProtSetRead(p)
	if len(off) == 0 {
		return nil
	}
	p.answer("", false)
	listed, _ := settingsCardNumber(p.fields["v"])
	var items []protectionSetItem
	for i, item := range protectionSet {
		if listed>>i&1 == 1 && item.Off(s) {
			items = append(items, item)
		}
	}
	done, failed := protectionTurnOn(p.b, p.group, p.query.From.Id, items)
	p.openPage(page, settingsProtSetNotice(p.tr, done, failed))
	return nil
}

// settingsProtSetNotice names what was turned on and what could not be.
func settingsProtSetNotice(tr *i18n.Translator, done, failed []protectionSetItem) string {
	names := func(items []protectionSetItem) i18n.TranslationParams {
		words := make([]string, len(items))
		for i, item := range items {
			words[i] = item.Name(tr)
		}
		return i18n.TranslationParams{"names": strings.Join(words, ", ")}
	}
	var lines []string
	if len(done) > 0 {
		lines = append(lines, settingsNoticeOK(settingsText(tr, "settings_prot_set_done", names(done))))
	}
	if len(failed) > 0 {
		lines = append(lines, settingsNoticeWarn(settingsText(tr, "settings_prot_set_failed", names(failed))))
	}
	return strings.Join(lines, "\n")
}
