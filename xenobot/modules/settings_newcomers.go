package modules

import (
	"context"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
)

// The Newcomers page (page nc) of the settings menu is reached from the Member requirements page,
// is not on Main, exists only in the bot's private chat and is hidden in a Staff Group. It turns on
// the four newcomer rules, AI only when risky (refused while the AI spam filter cannot run), the
// repeat rule and the reaction rule, each through applyNewcomerSettings with the restrict right
// judged on the press's own member record. Every rule deletes, so the page carries the right line
// of the Deletion and Locks pages.

const (
	settingsPageNewcomers = "nc"

	// The t values of the page's controls.
	settingsNCLinksKey    = "l"
	settingsNCForwardsKey = "f"
	settingsNCMediaKey    = "m"
	settingsNCMentionsKey = "n"
	settingsNCAIKey       = "a"
	settingsNCRepeatKey   = "p"
	settingsNCReactionKey = "r"
)

// Variables only so a test can script them.
var (
	settingsNCRead        = newcomers.GetFresh
	settingsNCStaffLookup = staff.GetStaffGroupFresh
)

// settingsNCRule is one switch of the page and the setting it turns.
type settingsNCRule struct {
	control, nameKey string
	field            func(*newcomers.Settings) *bool
}

// settingsNCGrid are the four rules of the grid, in the order they are drawn.
var settingsNCGrid = []settingsNCRule{
	{settingsNCLinksKey, "settings_nc_rule_links", func(s *newcomers.Settings) *bool { return &s.NoLinks }},
	{settingsNCForwardsKey, "settings_nc_rule_forwards", func(s *newcomers.Settings) *bool { return &s.NoForwards }},
	{settingsNCMediaKey, "settings_nc_rule_media", func(s *newcomers.Settings) *bool { return &s.NoMedia }},
	{settingsNCMentionsKey, "settings_nc_rule_mentions", func(s *newcomers.Settings) *bool { return &s.NoMentions }},
}

// settingsNCRepeatWords are the words of the repeat values, by newcomers.Repeat*.
var settingsNCRepeatWords = [...]string{"settings_nc_repeat_off", "settings_nc_repeat_delete", "settings_nc_repeat_mute"}

func init() {
	control := func(set func(*settingsPress, string) *settingsScreen) settingsControl {
		return settingsControl{
			Right: settingsRightRestrict, Set: set,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		}
	}
	controls := map[string]settingsControl{
		settingsNCAIKey:       control(settingsNCSetAI),
		settingsNCReactionKey: control(settingsNCSwitch(func(s *newcomers.Settings) *bool { return &s.ReactionGuard })),
		settingsNCRepeatKey: {
			Right: settingsRightRestrict, Set: settingsNCSetRepeat, Actions: []string{settingsActSet},
			Validate: func(v string) bool { return v == "0" || v == "1" || v == "2" },
		},
	}
	for _, rule := range settingsNCGrid {
		controls[rule.control] = control(settingsNCSwitch(rule.field))
	}
	registerSettingsPage(settingsPage{
		Key:            settingsPageNewcomers,
		Order:          95,
		Icon:           "🌱",
		TitleKey:       "settings_page_newcomers",
		OffMain:        true,
		PrivateOnly:    true,
		PrivateNoteKey: "settings_nc_group_note",
		Hidden:         settingsNCHidden,
		Open:           settingsNCOpen,
		Controls:       controls,
	})
}

// settingsNCHidden reports a Staff Group, or one that cannot be told apart from one.
func settingsNCHidden(group *gotgbot.Chat) bool {
	row, err := settingsNCStaffLookup(group.Id)
	return err != nil || row != nil
}

// settingsNCDraw answers the press, reads the rights the chosen rules need and draws the page.
func settingsNCDraw(p *settingsPress, s newcomers.Settings, notice string) settingsScreen {
	p.answer("", false)
	right := settingsDelReadRight(p)
	if s.RepeatAction == newcomers.RepeatDeleteMute {
		if line := settingsNCMuteRight(p); line != "" {
			right = strings.TrimPrefix(right+"\n"+line, "\n")
		}
	}
	return renderSettingsNewcomers(p.view(), s, right, notice)
}

// settingsNCMuteRight says that the bot cannot mute, "" when it can or that cannot be told.
func settingsNCMuteRight(p *settingsPress) string {
	member, result, err := chat_status.FetchBotMember(p.b, p.group.Id)
	if err != nil || result != chat_status.BotMemberFound || member.Status == gotgbot.ChatMemberStatusCreator ||
		(member.Status == gotgbot.ChatMemberStatusAdministrator && member.CanRestrictMembers) {
		return ""
	}
	return "🚫 " + settingsText(p.tr, "settings_nc_no_restrict")
}

func settingsNCOpen(p *settingsPress, notice string) (settingsScreen, error) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	s, err := settingsNCRead(ctx, p.group.Id)
	if err != nil {
		return settingsScreen{}, err
	}
	return settingsNCDraw(p, s, notice), nil
}

// settingsNCWrite is the one press of the page: it reads the stored row, applies change when it
// alters it and redraws from what was written. A menu in a group is refused before anything is read.
func settingsNCWrite(p *settingsPress, change func(*newcomers.Settings)) *settingsScreen {
	if !p.private {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	s, err := settingsNCRead(ctx, p.group.Id)
	if err != nil {
		log.Warnf("[Settings] page of chat %d could not be read before a press: %s", p.group.Id, escalationErrClass(err))
		p.cannotOpen()
		return nil
	}
	next := s
	change(&next)
	notice := ""
	if next != s {
		written, err := applyNewcomerSettings(ctx, p.group.Id, p.query.From.Id, change)
		if err != nil {
			log.Warnf("[Settings] the newcomer rules of chat %d could not be saved: %s", p.group.Id, escalationErrClass(err))
			notice = settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed"))
		} else {
			s = written
		}
	}
	screen := settingsNCDraw(p, s, notice)
	return &screen
}

// settingsNCSwitch builds the Set of one switch.
func settingsNCSwitch(field func(*newcomers.Settings) *bool) func(*settingsPress, string) *settingsScreen {
	return func(p *settingsPress, value string) *settingsScreen {
		return settingsNCWrite(p, func(s *newcomers.Settings) { *field(s) = value == "1" })
	}
}

// settingsNCSetAI is AI only when risky's Set. It cannot be turned on while the AI spam filter
// cannot run here: that is the press's one answer, an alert, and nothing is written. Off always
// works.
func settingsNCSetAI(p *settingsPress, value string) *settingsScreen {
	on := value == "1"
	if p.private && on && !aispamConfigured() {
		p.answer(settingsText(p.tr, "settings_nc_ai_unavailable"), true)
		return settingsNCWrite(p, func(*newcomers.Settings) {})
	}
	return settingsNCWrite(p, func(s *newcomers.Settings) { s.AIOnlyRisky = on })
}

func settingsNCSetRepeat(p *settingsPress, value string) *settingsScreen {
	return settingsNCWrite(p, func(s *newcomers.Settings) { s.RepeatAction = int(value[0] - '0') })
}

// renderSettingsNewcomers draws the page: what the rules do and whom they reach, what is kept, the
// right lines;
// then the grid of the four rules, the three other rules one to a row, and Back to Requirements.
// It is pure.
func renderSettingsNewcomers(v settingsView, s newcomers.Settings, right, notice string) settingsScreen {
	body := []string{
		settingsText(v.Tr, "settings_nc_intro"),
		settingsText(v.Tr, "settings_nc_who"),
		settingsText(v.Tr, "settings_nc_existing"),
		"", settingsText(v.Tr, "settings_nc_ai"),
		"", settingsText(v.Tr, "settings_nc_repeat"), settingsText(v.Tr, "settings_nc_repeat_advice"),
		"", settingsText(v.Tr, "settings_nc_reaction"),
		"", settingsText(v.Tr, "settings_nc_stored"),
	}
	if right != "" {
		body = append(body, "", right)
	}

	k := newSettingsKeyboard(v)
	cells := make([]settingsToggleCell, 0, len(settingsNCGrid))
	for _, rule := range settingsNCGrid {
		on := *rule.field(&s)
		cells = append(cells, settingsToggleCell{Control: rule.control, Icon: settingsStateIcon(on), Name: settingsText(v.Tr, rule.nameKey), On: on})
	}
	settingsToggleGrid(k, settingsPageNewcomers, cells)
	toggle := func(control, key string, on bool) {
		label := settingsText(v.Tr, key, i18n.TranslationParams{"state": settingsStateIcon(on)})
		k.row(settingsToggleButton(k, settingsPageNewcomers, control, label, on)...)
	}
	toggle(settingsNCAIKey, "settings_btn_nc_ai", s.AIOnlyRisky)
	mode := min(max(s.RepeatAction, newcomers.RepeatOff), newcomers.RepeatDeleteMute)
	label := settingsText(v.Tr, "settings_btn_nc_repeat", i18n.TranslationParams{"mode": settingsText(v.Tr, settingsNCRepeatWords[mode])})
	if button, ok := k.button(label, map[string]string{
		"a": settingsActSet, "p": settingsPageNewcomers, "t": settingsNCRepeatKey,
		"v": strconv.Itoa((mode + 1) % len(settingsNCRepeatWords)),
	}); ok {
		k.row(button)
	}
	toggle(settingsNCReactionKey, "settings_btn_nc_reaction", s.ReactionGuard)
	settingsTrustedOpenRow(k)
	k.navRowBack(false, map[string]string{"a": settingsActOpen, "p": settingsPageMreq})
	return k.screen(settingsCompose(v, "settings_page_newcomers", body, notice, false))
}

// settingsNCOpenRow is the Requirements page's door to the page.
func settingsNCOpenRow(k *settingsKeyboard) {
	if button, ok := k.button(settingsText(k.view.Tr, "settings_btn_mreq_newcomers"), map[string]string{
		"a": settingsActOpen, "p": settingsPageNewcomers,
	}); ok {
		k.row(button)
	}
}
