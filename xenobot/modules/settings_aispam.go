package modules

import (
	"context"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The AI spam page (page sp) of the settings menu is reached from the Switches page, is not on Main
// and exists only in the bot's private chat. It shows the filter's state and last week, sets its
// mode (Off, Practice, On, with the right of /aispam), turns on and off the deletion of new
// members' spam pictures (applyAISpamPictures, with the same right), Help improve the spam filter
// (applyAISpamImprove, the live creator only) and the notice of a deletion (the aispam event's Silent switch through applyEventSilent, with the right
// of the Messages page, so this page opens no weaker door to it).

const (
	// settingsPageAISpam is the p value of the AI spam page.
	settingsPageAISpam = "sp"
	// settingsActASChecked opens What is checked, the sub-page of the pictures, voice and abuse switches.
	settingsActASChecked = "kw"
	// settingsASPicturesKey and settingsASNoticeKey are the t values of the two toggles.
	settingsASPicturesKey = "d"
	// settingsASVoiceKey is the t value of Check voice messages.
	settingsASVoiceKey = "s"
	// settingsASLearnKey is the t value of Learn from corrections.
	settingsASLearnKey   = "l"
	settingsASNoticeKey  = "n"
	settingsASImproveKey = "h"
	settingsASAbuseKey   = "a"
	// settingsASModeKey is the t value of the mode; its v values are the aispam.Mode numbers.
	settingsASModeKey = "m"
)

// settingsASState is what the page shows. ImageAvailable is raidAIImageConfigured() at the time
// the state was read. NoNotice is set in a Staff Group, where event messages are not set (the
// Messages page is hidden there). NoLog says no log channel takes automatic actions, so nobody is asked
// about a doubtful message and practice checks nothing. OperatorLog says aispamMirrorDeletion has a chat.
type settingsASState struct {
	Mode                      aispam.Mode
	Pictures, Notice, Improve bool
	Learn                     bool
	Voice, VoiceAvailable     bool
	ImageAvailable, Available bool
	NoNotice, NoLog           bool
	Abuse                     bool
	OperatorLog               bool
	Week                      modrecords.AISpamCounts
	WeekUnknown               bool
	// Right is the Deletion page's right line, read only while the filter is on and can run.
	Right string
}

// aispamCounts counts the page's last week. A variable only so a test can script it.
var aispamCounts = modrecords.CountAISpam

// settingsASStaffLookup is the page's Staff Group read. A variable only so a test can script it.
var settingsASStaffLookup = staff.GetStaffGroupFresh

func init() {
	registerSettingsPage(settingsPage{
		Key:            settingsPageAISpam,
		Order:          94,
		Icon:           "🧠",
		TitleKey:       "settings_page_aispam",
		OffMain:        true,
		PrivateOnly:    true,
		PrivateNoteKey: "settings_as_group_note",
		Open:           settingsASOpen,
		Controls: map[string]settingsControl{
			settingsASModeKey: {
				Right:    settingsRightRestrict,
				Set:      settingsASModePress,
				Actions:  []string{settingsActSet},
				Validate: func(v string) bool { return v == "0" || v == "1" || v == "2" },
			},
			settingsASImproveKey: {
				Right:    settingsRightOwner,
				Set:      settingsASControl(settingsASApplyImprove, settingsASDraw),
				Actions:  []string{settingsActToggle},
				Validate: settingsEditSwitchValue,
			},
			settingsASPicturesKey: {
				Right:    settingsRightRestrict,
				Set:      settingsASControl(settingsASApplyPictures, settingsASDrawChecked),
				Actions:  []string{settingsActToggle},
				Validate: settingsEditSwitchValue,
			},
			settingsASVoiceKey: {
				Right:    settingsRightRestrict,
				Set:      settingsASControl(settingsASApplyVoice, settingsASDrawChecked),
				Actions:  []string{settingsActToggle},
				Validate: settingsEditSwitchValue,
			},
			settingsASLearnKey: {
				Right:    settingsRightRestrict,
				Set:      settingsASControl(settingsASApplyLearn, settingsASDraw),
				Actions:  []string{settingsActToggle},
				Validate: settingsEditSwitchValue,
			},
			settingsASAbuseKey: {
				Right:    settingsRightRestrict,
				Set:      settingsASControl(settingsASApplyAbuse, settingsASDrawChecked),
				Actions:  []string{settingsActToggle},
				Validate: settingsEditSwitchValue,
			},
			settingsASNoticeKey: {
				Right:    settingsRightChangeInfo,
				Set:      settingsASNoticePress,
				Actions:  []string{settingsActToggle},
				Validate: settingsEditSwitchValue,
			},
		},
		Actions: map[string]settingsPageAction{
			settingsActASChecked: {
				Right:    settingsRightRestrict,
				Validate: func(fields map[string]string) bool { return fields["c"] != "" },
				Run:      settingsASRunChecked,
			},
			settingsActASReview: {
				Fields: []string{"v"}, Right: settingsRightRestrict,
				Validate: func(fields map[string]string) bool {
					page, ok := settingsParseNumber(fields["v"], 4)
					return ok && page > 0 && fields["c"] != ""
				},
				Run: settingsASRunReview,
			},
		},
	})
}

// settingsASStaffGroup reports whether the group is a Staff Group. A read that fails counts as one.
func settingsASStaffGroup(chatID int64) bool {
	row, err := settingsASStaffLookup(chatID)
	return err != nil || row != nil
}

// settingsASReadState reads what the page shows. A read error is returned.
func settingsASReadState(ctx context.Context, chatID int64) (settingsASState, error) {
	switches, err := aispamSettingsRead(ctx, chatID)
	if err != nil {
		return settingsASState{}, err
	}
	state := settingsASState{
		Mode:           switches.Mode(),
		Pictures:       switches.DeleteImages,
		Improve:        switches.Improve,
		Learn:          switches.LearnCorrections,
		Abuse:          switches.AbuseAlerts,
		Voice:          switches.VoiceChecks,
		VoiceAvailable: aispamVoiceConfigured(),
		Available:      aispamConfigured(),
		ImageAvailable: raidAIImageConfigured(),
		NoNotice:       settingsASStaffGroup(chatID),
		NoLog:          !aispamPracticeLog(ctx, chatID),
		OperatorLog:    config.AppConfig.MessageDump != 0,
	}
	// The figures are only shown: without them the page still opens, so the filter can be turned off.
	if state.Week, err = aispamCounts(ctx, chatID, time.Now().Add(-aispamCountsSince)); err != nil {
		log.Warnf("[Settings] AI spam figures of chat %d could not be read: %s", chatID, escalationErrClass(err))
		state.WeekUnknown = true
	}
	if state.NoNotice {
		return state, nil
	}
	msgs, err := settingsMsgRead(ctx, chatID)
	if err != nil {
		return settingsASState{}, err
	}
	state.Notice = !msgs.Resolve(eventmsg.EventAISpam, eventmsg.DestGroup).Silent
	return state, nil
}

func settingsASOpen(p *settingsPress, notice string) (settingsScreen, error) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	state, err := settingsASReadState(ctx, p.group.Id)
	if err != nil {
		return settingsScreen{}, err
	}
	return settingsASDraw(p, state, notice), nil
}

// settingsASDraw draws the page. While the filter is on it answers the press first and then reads the bot's
// right to delete live.
func settingsASDraw(p *settingsPress, state settingsASState, notice string) settingsScreen {
	if state.Mode == aispam.ModeOn && state.Available {
		p.answer("", false)
		state.Right = settingsDelReadRight(p)
	}
	return renderSettingsAISpam(p.view(), state, notice)
}

// settingsASDrawChecked is settingsASDraw for What is checked.
func settingsASDrawChecked(p *settingsPress, state settingsASState, notice string) settingsScreen {
	if state.Mode == aispam.ModeOn && state.Available {
		p.answer("", false)
		state.Right = settingsDelReadRight(p)
	}
	return renderSettingsAIChecked(p.view(), state, notice)
}

// renderSettingsAISpam draws the page: the state lines (no notice line or toggle in a Staff Group) and
// last week, the door to What is checked, what learning and Help improve do and what stands in the way;
// then the mode row, the toggles, the door to the review list and Back to the Switches page. The mode row
// is left out when the filter cannot run on this bot and is off.
func renderSettingsAISpam(v settingsView, s settingsASState, notice string) settingsScreen {
	line := settingsASLine(v)
	body := []string{
		settingsText(v.Tr, "settings_as_line_mode", i18n.TranslationParams{"state": settingsText(v.Tr, settingsSwAIModes[s.Mode].word)}),
		line("settings_as_line_pictures", s.Pictures),
		line("settings_as_line_voice", s.Voice),
		line("settings_as_line_abuse", s.Abuse),
	}
	if !s.NoNotice {
		body = append(body, line("settings_msg_line_notice", s.Notice))
	}
	week := i18n.TranslationParams{"found": s.Week.Found, "right": s.Week.Right, "wrong": s.Week.Wrong, "open": s.Week.Open}
	if s.WeekUnknown {
		for name := range week {
			week[name] = settingsUnknownState
		}
	}
	body = append(body,
		line("settings_as_line_improve", s.Improve),
		line("settings_as_line_learn", s.Learn),
		settingsText(v.Tr, "settings_as_line_week", week))
	switch {
	case !s.NoLog:
		body = append(body, "", settingsText(v.Tr, "aispam_doubt_notice"))
	case s.Mode != aispam.ModePractice: // practice has its own line about the missing log channel, below
		body = append(body, "", settingsText(v.Tr, "settings_as_doubt_no_log"))
	}
	body = append(body, "", settingsText(v.Tr, "settings_as_improve_text"), "", settingsText(v.Tr, "settings_as_learn_text"))
	if s.OperatorLog {
		body = append(body, "", settingsText(v.Tr, "settings_as_operator_log"))
	}
	body = settingsASBlockers(v, s, body)
	if s.NoLog && s.Mode == aispam.ModePractice {
		body = append(body, "", "🚫 "+settingsText(v.Tr, "settings_as_practice_no_log"))
	}

	k := newSettingsKeyboard(v)
	if s.Available || s.Mode != aispam.ModeOff {
		var row []gotgbot.InlineKeyboardButton
		for _, mode := range []aispam.Mode{aispam.ModeOff, aispam.ModePractice, aispam.ModeOn} {
			label := settingsText(v.Tr, settingsSwAIModes[mode].word)
			if mode == s.Mode {
				label = settingsSelectedPrefix + label
			}
			if button, ok := k.button(label, map[string]string{
				"a": settingsActSet, "p": settingsPageAISpam, "t": settingsASModeKey, "v": strconv.Itoa(int(mode)),
			}); ok {
				row = append(row, button)
			}
		}
		k.row(row...)
	}
	if button, ok := k.button(settingsText(v.Tr, "settings_btn_as_checked"), map[string]string{"a": settingsActASChecked}); ok {
		k.row(button)
	}
	toggle := settingsASToggle(v, k)
	if !s.NoNotice {
		toggle(settingsASNoticeKey, "settings_btn_msg_notice", s.Notice)
	}
	toggle(settingsASImproveKey, "settings_btn_as_improve", s.Improve)
	toggle(settingsASLearnKey, "settings_btn_as_learn", s.Learn)
	if button, ok := k.button(settingsText(v.Tr, "settings_btn_as_review"), map[string]string{"a": settingsActASReview, "v": "1"}); ok {
		k.row(button)
	}
	k.navRowBack(false, map[string]string{"a": settingsActOpen, "p": settingsPageSwitches})
	return k.screen(settingsCompose(v, "settings_page_aispam", body, notice, false))
}

// renderSettingsAIChecked draws What is checked: the switches about what the filter looks at, each with
// what it sends and why it may not work, and Back to the AI spam page.
func renderSettingsAIChecked(v settingsView, s settingsASState, notice string) settingsScreen {
	line := settingsASLine(v)
	body := []string{
		line("settings_as_line_pictures", s.Pictures),
		settingsText(v.Tr, "settings_as_hint"),
		"", line("settings_as_line_voice", s.Voice),
		settingsText(v.Tr, "settings_as_voice_text"),
		"", line("settings_as_line_abuse", s.Abuse),
		settingsText(v.Tr, "settings_as_abuse_text"),
		"", settingsText(v.Tr, "settings_as_replied"),
	}
	if s.Abuse && (!s.Available || s.Mode == aispam.ModeOff || s.NoLog) {
		body = append(body, "", "🚫 "+settingsText(v.Tr, "settings_as_abuse_needs"))
	}
	body = settingsASBlockers(v, s, body)
	if !s.ImageAvailable {
		body = append(body, "", "🚫 "+settingsText(v.Tr, "settings_as_no_provider"))
	}
	if !s.VoiceAvailable {
		body = append(body, "", "🚫 "+settingsText(v.Tr, "settings_as_no_voice_key"))
	}

	k := newSettingsKeyboard(v)
	toggle := settingsASToggle(v, k)
	toggle(settingsASPicturesKey, "settings_btn_as_pictures", s.Pictures)
	toggle(settingsASVoiceKey, "settings_btn_as_voice", s.Voice)
	toggle(settingsASAbuseKey, "settings_btn_as_abuse", s.Abuse)
	k.navRowBack(false, map[string]string{"a": settingsActOpen, "p": settingsPageAISpam})
	return k.screen(settingsCompose(v, "settings_as_checked_title", body, notice, false))
}

// settingsASLine words a switch's state line.
func settingsASLine(v settingsView) func(key string, on bool) string {
	return func(key string, on bool) string {
		return settingsText(v.Tr, key, i18n.TranslationParams{"state": settingsStateWord(v.Tr, on)})
	}
}

// settingsASToggle adds one switch's row.
func settingsASToggle(v settingsView, k *settingsKeyboard) func(control, key string, on bool) {
	return func(control, key string, on bool) {
		label := settingsText(v.Tr, key, i18n.TranslationParams{"state": settingsStateIcon(on)})
		k.row(settingsToggleButton(k, settingsPageAISpam, control, label, on)...)
	}
}

// settingsASBlockers adds what stops the filter as a whole.
func settingsASBlockers(v settingsView, s settingsASState, body []string) []string {
	if !s.Available {
		body = append(body, "", "🚫 "+settingsText(v.Tr, "settings_sw_ai_unavailable"))
	}
	if s.Right != "" {
		body = append(body, "", s.Right)
	}
	return body
}

// settingsASModePress sets the mode through the functions /aispam uses. A refusal is the press's one
// answer, an alert, and the page is redrawn from the stored row; a press of the stored mode writes
// nothing.
func settingsASModePress(p *settingsPress, value string) *settingsScreen {
	if !p.private {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	state, err := settingsASReadState(ctx, p.group.Id)
	mode := aispam.Mode(value[0] - '0')
	notice := ""
	if err == nil && mode != state.Mode {
		var result aispamApplyResult
		if mode == aispam.ModePractice {
			result = applyAISpamPractice(ctx, p.group.Id)
		} else {
			result = applyAISpamEnabled(ctx, p.group.Id, mode == aispam.ModeOn)
		}
		switch result.Outcome {
		case aispamApplied:
			state, err = settingsASReadState(ctx, p.group.Id)
		case aispamNoKey, aispamGloballyDisabled:
			p.answer(settingsText(p.tr, "settings_sw_ai_unavailable"), true)
		case aispamNoLogChannel:
			p.answer(settingsText(p.tr, "settings_as_practice_needs_log"), true)
		default:
			notice = settingsNoticeWarn(settingsText(p.tr, result.Key))
		}
	}
	if err != nil {
		log.Warnf("[Settings] page of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	screen := settingsASDraw(p, state, notice)
	return &screen
}

// settingsASRunChecked opens What is checked.
func settingsASRunChecked(p *settingsPress) *settingsScreen {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	state, err := settingsASReadState(ctx, p.group.Id)
	if err != nil {
		log.Warnf("[Settings] page of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	screen := settingsASDrawChecked(p, state, "")
	return &screen
}

// settingsASApplyImprove stores Help improve the spam filter.
func settingsASApplyImprove(ctx context.Context, p *settingsPress, before settingsASState, on bool) settingsToggleResult[settingsASState] {
	result := applyAISpamImprove(ctx, p.group.Id, on)
	if result.Outcome != aispamApplied {
		return settingsToggleResult[settingsASState]{Key: result.Key}
	}
	before.Improve = result.Enabled
	return settingsToggleResult[settingsASState]{State: before, Stored: true}
}

// settingsASApplyLearn stores Learn from corrections.
func settingsASApplyLearn(ctx context.Context, p *settingsPress, before settingsASState, on bool) settingsToggleResult[settingsASState] {
	result := applyAISpamLearn(ctx, p.group.Id, on)
	if result.Outcome != aispamApplied {
		return settingsToggleResult[settingsASState]{Key: result.Key}
	}
	before.Learn = result.Enabled
	return settingsToggleResult[settingsASState]{State: before, Stored: true}
}

// settingsASControl builds the Set of one toggle. A press from a menu in a group is refused before
// anything is read: the page exists only in private.
func settingsASControl(
	apply func(ctx context.Context, p *settingsPress, before settingsASState, on bool) settingsToggleResult[settingsASState],
	draw func(p *settingsPress, state settingsASState, notice string) settingsScreen,
) func(*settingsPress, string) *settingsScreen {
	return func(p *settingsPress, value string) *settingsScreen {
		if !p.private {
			p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
			return nil
		}
		return settingsToggleSet(p, value,
			func(ctx context.Context) (settingsASState, error) { return settingsASReadState(ctx, p.group.Id) },
			func(ctx context.Context, before settingsASState, on bool) settingsToggleResult[settingsASState] {
				return apply(ctx, p, before, on)
			},
			func(state settingsASState, notice string) settingsScreen { return draw(p, state, notice) })
	}
}

// settingsASNoticePress refuses the notice toggle in a Staff Group, where it is not drawn.
func settingsASNoticePress(p *settingsPress, value string) *settingsScreen {
	if settingsASStaffGroup(p.group.Id) {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	return settingsASControl(settingsASApplyNotice, settingsASDraw)(p, value)
}

// settingsASApplyPictures stores the picture switch. Turning it on with no image provider is the
// press's one answer, the alert, and writes nothing.
func settingsASApplyPictures(ctx context.Context, p *settingsPress, before settingsASState, on bool) settingsToggleResult[settingsASState] {
	result := applyAISpamPictures(ctx, p.group.Id, on)
	switch result.Outcome {
	case aispamApplied:
		before.Pictures = result.Enabled
		return settingsToggleResult[settingsASState]{State: before, Stored: true}
	case aispamNoImageProvider:
		p.answer(settingsText(p.tr, result.Key), true)
		return settingsToggleResult[settingsASState]{State: before, Stored: true}
	}
	return settingsToggleResult[settingsASState]{Key: result.Key}
}

// settingsASApplyAbuse stores the abuse alerts switch. Turning it on where the filter cannot ask or tell
// is the press's one answer, the alert, and writes nothing.
func settingsASApplyAbuse(ctx context.Context, p *settingsPress, before settingsASState, on bool) settingsToggleResult[settingsASState] {
	result := applyAISpamAbuse(ctx, p.group.Id, on)
	switch result.Outcome {
	case aispamApplied:
		before.Abuse = result.Enabled
		return settingsToggleResult[settingsASState]{State: before, Stored: true}
	case aispamSaveFailed:
		return settingsToggleResult[settingsASState]{Key: result.Key}
	}
	p.answer(settingsText(p.tr, result.Key), true)
	return settingsToggleResult[settingsASState]{State: before, Stored: true}
}

// settingsASApplyVoice stores Check voice messages. Turning it on with no Gemini key is the press's one
// answer, the alert, and writes nothing.
func settingsASApplyVoice(ctx context.Context, p *settingsPress, before settingsASState, on bool) settingsToggleResult[settingsASState] {
	result := applyAISpamVoice(ctx, p.group.Id, on)
	switch result.Outcome {
	case aispamApplied:
		before.Voice = result.Enabled
		return settingsToggleResult[settingsASState]{State: before, Stored: true}
	case aispamNoVoiceKey:
		p.answer(settingsText(p.tr, result.Key), true)
		return settingsToggleResult[settingsASState]{State: before, Stored: true}
	}
	return settingsToggleResult[settingsASState]{Key: result.Key}
}

// settingsASApplyNotice stores the notice switch: on is the aispam message not Silent.
func settingsASApplyNotice(ctx context.Context, p *settingsPress, before settingsASState, on bool) settingsToggleResult[settingsASState] {
	result := applyEventSilent(ctx, p.group.Id, eventmsg.EventAISpam, !on, p.query.From.Id)
	if result.Outcome != greetingApplied {
		return settingsToggleResult[settingsASState]{Key: "common_settings_save_failed"}
	}
	if result.Row == nil {
		return settingsToggleResult[settingsASState]{}
	}
	before.Notice = !result.Row.Silent
	return settingsToggleResult[settingsASState]{State: before, Stored: true}
}

// settingsASOpenRow is the Switches page's door to the page; it names the filter's mode.
func settingsASOpenRow(k *settingsKeyboard, mode string) {
	label := settingsText(k.view.Tr, "settings_btn_sw_aipage", i18n.TranslationParams{"state": mode})
	if button, ok := k.button(label, map[string]string{
		"a": settingsActOpen, "p": settingsPageAISpam,
	}); ok {
		k.row(button)
	}
}
