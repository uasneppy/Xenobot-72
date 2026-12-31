package modules

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/greetings"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reports"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Switches page (page t) turns Reports and Auto-approve of join requests on or off, sets how
// many reports mention the admins and shows the AI spam filter's mode, with the row to its page. Each control writes through the apply function its
// command uses and each is read through an error-returning reader that creates nothing, so a
// press leaves the same row and cache the command leaves and a first read leaves no row behind.

const (
	// settingsPageSwitches is the p value of the Switches page.
	settingsPageSwitches = "t"
	// settingsSwReportsKey, settingsSwAIKey and settingsSwApproveKey are the t values of the
	// three toggles.
	settingsSwReportsKey = "r"
	settingsSwAIKey      = "a"
	settingsSwApproveKey = "j"
	// settingsSwPingKey is the t value of the report threshold; its v is 1 to 5.
	settingsSwPingKey = "n"
)

// The page's readers are variables only so a test can make one fail. Reports and the AI filter
// read the command's own getters' tables through their error-returning readers; Auto-approve
// reads the greetings row the way the editor pages do, with no row created.
var (
	settingsSwReportsRead = reports.LoadChatStatusContext
	settingsSwPingRead    = reports.PingAfter
	settingsSwAIRead      = func(ctx context.Context, chatID int64) (aispam.Mode, error) {
		settings, err := aispam.LoadSettings(ctx, chatID)
		return settings.Mode(), err
	}
	settingsSwApproveRead = func(ctx context.Context, chatID int64) (bool, error) {
		settings, err := greetings.LoadSettingsContext(ctx, chatID)
		if err != nil {
			return false, err
		}
		return settings.ShouldAutoApprove, nil
	}
)

// settingsSwState is what the page shows: the stored value of each of the three switches, and
// whether the AI spam filter can run on this bot (config only, never stored).
type settingsSwState struct {
	Reports bool
	// Ping is how many people must report a message before the admins are mentioned.
	Ping    int
	AI      aispam.Mode
	Approve bool
	// AIAvailable is aispamConfigured() at the time the state was read.
	AIAvailable bool
	// Pictures is aispamPicturesOn: new members' pictures leave the server.
	Pictures bool
	// Voice is aispamVoiceOn: new members' clips leave the server.
	Voice bool
}

// count is how many of the three switches are on.
func (s settingsSwState) count() int {
	n := 0
	for _, on := range []bool{s.Reports, s.AI == aispam.ModeOn, s.Approve} {
		if on {
			n++
		}
	}
	return n
}

func init() {
	registerSettingsPage(settingsPage{
		Key:       settingsPageSwitches,
		Order:     86,
		Icon:      "🔘",
		TitleKey:  "settings_page_switches",
		MainState: settingsSwMainState,
		Open:      settingsSwOpen,
		Controls: map[string]settingsControl{
			settingsSwReportsKey: {
				Right:    settingsRightRestrictConnectedBot,
				Set:      settingsSwControl(settingsSwApplyReports),
				Actions:  []string{settingsActToggle},
				Validate: settingsEditSwitchValue,
			},
			// The same right as the Reports switch, as /reports ping.
			settingsSwPingKey: {
				Right:    settingsRightRestrictConnectedBot,
				Set:      settingsSwSetPing,
				Actions:  []string{settingsActSet},
				Validate: settingsSwPingValue,
			},
			// The AI toggle moved to the AI spam page. A menu drawn before still sends its press,
			// which redraws the page and writes nothing.
			settingsSwAIKey: {
				Right:    settingsRightAdmin,
				Set:      settingsSwStaleAI,
				Actions:  []string{settingsActToggle},
				Validate: settingsEditSwitchValue,
			},
			// /autoapprove asks for the bot as an administrator first, then can_change_info.
			settingsSwApproveKey: {
				Right:    settingsRightChangeInfoBotAdmin,
				Set:      settingsSwControl(settingsSwApplyApprove),
				Actions:  []string{settingsActToggle},
				Validate: settingsEditSwitchValue,
			},
		},
	})
}

// settingsSwReadState reads the three switches. Any read error is returned, never a guess.
func settingsSwReadState(ctx context.Context, chatID int64) (settingsSwState, error) {
	s := settingsSwState{AIAvailable: aispamConfigured()}
	var err error
	if s.Reports, err = settingsSwReportsRead(ctx, chatID); err != nil {
		return settingsSwState{}, err
	}
	if s.Ping, err = settingsSwPingRead(ctx, chatID); err != nil {
		return settingsSwState{}, err
	}
	if s.AI, err = settingsSwAIRead(ctx, chatID); err != nil {
		return settingsSwState{}, err
	}
	if s.Approve, err = settingsSwApproveRead(ctx, chatID); err != nil {
		return settingsSwState{}, err
	}
	s.Pictures = aispamPicturesOn(ctx, chatID)
	s.Voice = aispamVoiceOn(ctx, chatID)
	return s, nil
}

// settingsSwMainState is the Switches line of the Main page: how many of the three are on, or
// Off when none is. A failed read answers unknown.
func settingsSwMainState(_ *gotgbot.Bot, tr *i18n.Translator, group *gotgbot.Chat) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	state, err := settingsSwReadState(ctx, group.Id)
	if err != nil {
		return "", false
	}
	if n := state.count(); n > 0 {
		return settingsText(tr, "settings_state_sw_on", i18n.TranslationParams{"n": n}), true
	}
	return settingsText(tr, "settings_state_off_plain"), true
}

// settingsSwOpen reads the switches and draws the page. A read error is returned, which the
// dispatcher turns into the cannot-open edit.
func settingsSwOpen(p *settingsPress, notice string) (settingsScreen, error) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	state, err := settingsSwReadState(ctx, p.group.Id)
	if err != nil {
		return settingsScreen{}, err
	}
	return renderSettingsSwitches(p.view(), state, notice), nil
}

// settingsSwToggleRow is the full-width toggle of one switch: its label with the state icon and
// word, sending the absolute target.
func settingsSwToggleRow(k *settingsKeyboard, control, labelKey string, on bool) {
	label := settingsText(k.view.Tr, labelKey, i18n.TranslationParams{"state": settingsStateWord(k.view.Tr, on)})
	k.row(settingsToggleButton(k, settingsPageSwitches, control, label, on)...)
}

// settingsSwAIModes are the sentence and the word of each mode of the AI spam filter.
var settingsSwAIModes = map[aispam.Mode]struct{ sentence, word string }{
	aispam.ModeOff:      {"settings_sw_ai_off", "settings_btn_as_mode_off"},
	aispam.ModePractice: {"settings_sw_ai_practice", "settings_btn_as_mode_practice"},
	aispam.ModeOn:       {"aispam_status_enabled", "settings_btn_as_mode_on"},
}

// settingsSwAIBlock is the AI block of the page: the sentence of the mode, then the data notice while
// the filter can run on this bot, else the unavailable line (a code-side 🚫 and the key, which
// names no cause) in the notice's place, whatever the stored mode is.
func settingsSwAIBlock(v settingsView, s settingsSwState) []string {
	block := []string{settingsText(v.Tr, settingsSwAIModes[s.AI].sentence)}
	if s.AIAvailable {
		block = append(block, strings.TrimRight(settingsText(v.Tr, "aispam_data_notice"), "\n"),
			settingsText(v.Tr, "settings_as_replied"))
	} else {
		block = append(block, "🚫 "+settingsText(v.Tr, "settings_sw_ai_unavailable"))
	}
	if s.Pictures {
		block = append(block, settingsText(v.Tr, "aispam_pictures_notice"))
	}
	if s.Voice {
		block = append(block, settingsText(v.Tr, "aispam_voice_notice"))
	}
	return block
}

// renderSettingsSwitches draws the Switches page: one state block per switch, a full-width toggle for
// Reports and Auto-approve, between them the row that shows the AI spam filter's mode and opens its
// page, then the navigation row.
func renderSettingsSwitches(v settingsView, s settingsSwState, notice string) settingsScreen {
	reportsKey := "reports_status_disabled_group"
	if s.Reports {
		reportsKey = "reports_status_enabled_group"
	}
	approveKey := "greetings_auto_approve_disabled"
	if s.Approve {
		approveKey = "greetings_auto_approve_enabled"
	}
	body := []string{settingsText(v.Tr, reportsKey), settingsText(v.Tr, "settings_sw_ping", i18n.TranslationParams{"n": s.Ping}), ""}
	body = append(body, settingsSwAIBlock(v, s)...)
	body = append(body, "", settingsText(v.Tr, approveKey))

	k := newSettingsKeyboard(v)
	settingsSwToggleRow(k, settingsSwReportsKey, "settings_btn_sw_reports", s.Reports)
	k.row(settingsChoiceRow(k, settingsPageSwitches, settingsSwPingKey, settingsSwPingOptions, strconv.Itoa(s.Ping))...)
	settingsASOpenRow(k, settingsText(v.Tr, settingsSwAIModes[s.AI].word))
	settingsSwToggleRow(k, settingsSwApproveKey, "settings_btn_sw_approve", s.Approve)
	k.navRow(false)
	return k.screen(settingsCompose(v, "settings_page_switches", body, notice, false))
}

// settingsSwPingOptions are the choices of the report threshold.
var settingsSwPingOptions = []settingsOption{{"1", "1"}, {"2", "2"}, {"3", "3"}, {"4", "4"}, {"5", "5"}}

// settingsSwPingValue is the report threshold's Validate: one of the five choices.
func settingsSwPingValue(value string) bool {
	return slices.ContainsFunc(settingsSwPingOptions, func(o settingsOption) bool { return o.Value == value })
}

// settingsSwSetPing stores the threshold through applyReportsPingAfter, the function /reports ping
// calls, and redraws the page from what is stored.
func settingsSwSetPing(p *settingsPress, value string) *settingsScreen {
	n, _ := strconv.Atoi(value) // Validate has refused anything but 1 to 5
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	notice := ""
	if result := applyReportsPingAfter(ctx, p.group.Id, n); result.Outcome != reportsApplied {
		notice = settingsNoticeWarn(settingsText(p.tr, result.Key))
	}
	screen, err := settingsSwOpen(p, notice)
	if err != nil {
		log.Warnf("[Settings] page of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	return &screen
}

// settingsSwControl builds the Set of one toggle of the page: the shared boolean press with the
// page's read and draw and the control's own apply step.
func settingsSwControl(
	apply func(ctx context.Context, p *settingsPress, before settingsSwState, on bool) settingsToggleResult[settingsSwState],
) func(*settingsPress, string) *settingsScreen {
	return func(p *settingsPress, value string) *settingsScreen {
		return settingsToggleSet(p, value,
			func(ctx context.Context) (settingsSwState, error) { return settingsSwReadState(ctx, p.group.Id) },
			func(ctx context.Context, before settingsSwState, on bool) settingsToggleResult[settingsSwState] {
				return apply(ctx, p, before, on)
			},
			func(state settingsSwState, notice string) settingsScreen {
				return renderSettingsSwitches(p.view(), state, notice)
			})
	}
}

// settingsSwApplyReports stores Reports through applyReportsEnabled, the function /reports
// calls for a group.
func settingsSwApplyReports(ctx context.Context, p *settingsPress, before settingsSwState, on bool) settingsToggleResult[settingsSwState] {
	result := applyReportsEnabled(ctx, p.group.Id, on)
	if result.Outcome != reportsApplied {
		return settingsToggleResult[settingsSwState]{Key: result.Key}
	}
	before.Reports = result.Status
	return settingsToggleResult[settingsSwState]{State: before, Stored: true}
}

// settingsSwStaleAI answers a press of the AI toggle this page no longer draws.
func settingsSwStaleAI(p *settingsPress, _ string) *settingsScreen {
	screen, err := settingsSwOpen(p, "")
	if err != nil {
		log.Warnf("[Settings] page of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	return &screen
}

// settingsSwApplyApprove stores Auto-approve of join requests through applyAutoApprove, the
// function /autoapprove calls.
func settingsSwApplyApprove(ctx context.Context, p *settingsPress, before settingsSwState, on bool) settingsToggleResult[settingsSwState] {
	result := applyAutoApprove(ctx, p.group.Id, on)
	if result.Outcome != greetingApplied {
		return settingsToggleResult[settingsSwState]{Key: "common_settings_save_failed"}
	}
	if result.Settings == nil {
		// The write went through and the read-back failed: the helper reads the page again.
		return settingsToggleResult[settingsSwState]{}
	}
	before.Approve = result.Settings.ShouldAutoApprove
	return settingsToggleResult[settingsSwState]{State: before, Stored: true}
}
