package modules

import (
	"context"

	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The AI spam page (page sp) of the settings menu is reached from the Switches page, is not on Main
// and exists only in the bot's private chat. It shows the filter's state and turns on and off the
// deletion of new members' spam pictures (applyAISpamPictures, with the right of /aispam) and the
// notice of a deletion (the aispam event's Silent switch through applyEventSilent, with the right
// of the Messages page, so this page opens no weaker door to it).

const (
	// settingsPageAISpam is the p value of the AI spam page.
	settingsPageAISpam = "sp"
	// settingsASPicturesKey and settingsASNoticeKey are the t values of the two toggles.
	settingsASPicturesKey = "d"
	settingsASNoticeKey   = "n"
)

// settingsASState is what the page shows. ImageAvailable is raidAIImageConfigured() at the time
// the state was read. NoNotice is set in a Staff Group, where event messages are not set (the
// Messages page is hidden there).
type settingsASState struct {
	Filter, Pictures, Notice bool
	ImageAvailable           bool
	NoNotice                 bool
}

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
			settingsASPicturesKey: {
				Right:    settingsRightAdmin,
				Set:      settingsASControl(settingsASApplyPictures),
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
	})
}

// settingsASStaffGroup reports whether the group is a Staff Group. A read that fails counts as one.
func settingsASStaffGroup(chatID int64) bool {
	row, err := settingsASStaffLookup(chatID)
	return err != nil || row != nil
}

// settingsASReadState reads the two switches and the notice flag. A read error is returned.
func settingsASReadState(ctx context.Context, chatID int64) (settingsASState, error) {
	switches, err := aispamSettingsRead(ctx, chatID)
	if err != nil {
		return settingsASState{}, err
	}
	state := settingsASState{
		Filter:         switches.Enabled,
		Pictures:       switches.DeleteImages,
		ImageAvailable: raidAIImageConfigured(),
		NoNotice:       settingsASStaffGroup(chatID),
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
	return renderSettingsAISpam(p.view(), state, notice), nil
}

// renderSettingsAISpam draws the page: the state lines (no notice line or toggle in a Staff Group), what the picture switch does and, with
// no image provider, the line saying so; then the two toggles and Back to the Switches page.
func renderSettingsAISpam(v settingsView, s settingsASState, notice string) settingsScreen {
	line := func(key string, on bool) string {
		return settingsText(v.Tr, key, i18n.TranslationParams{"state": settingsStateWord(v.Tr, on)})
	}
	body := []string{
		line("settings_as_line_filter", s.Filter),
		line("settings_as_line_pictures", s.Pictures),
	}
	if !s.NoNotice {
		body = append(body, line("settings_msg_line_notice", s.Notice))
	}
	body = append(body, "", settingsText(v.Tr, "settings_as_hint"))
	if !s.ImageAvailable {
		body = append(body, "", "🚫 "+settingsText(v.Tr, "settings_as_no_provider"))
	}

	k := newSettingsKeyboard(v)
	toggle := func(control, key string, on bool) {
		label := settingsText(v.Tr, key, i18n.TranslationParams{"state": settingsStateIcon(on)})
		k.row(settingsToggleButton(k, settingsPageAISpam, control, label, on)...)
	}
	toggle(settingsASPicturesKey, "settings_btn_as_pictures", s.Pictures)
	if !s.NoNotice {
		toggle(settingsASNoticeKey, "settings_btn_msg_notice", s.Notice)
	}
	k.navRowBack(false, map[string]string{"a": settingsActOpen, "p": settingsPageSwitches})
	return k.screen(settingsCompose(v, "settings_page_aispam", body, notice, false))
}

// settingsASControl builds the Set of one toggle. A press from a menu in a group is refused before
// anything is read: the page exists only in private.
func settingsASControl(
	apply func(ctx context.Context, p *settingsPress, before settingsASState, on bool) settingsToggleResult[settingsASState],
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
			func(state settingsASState, notice string) settingsScreen {
				return renderSettingsAISpam(p.view(), state, notice)
			})
	}
}

// settingsASNoticePress refuses the notice toggle in a Staff Group, where it is not drawn.
func settingsASNoticePress(p *settingsPress, value string) *settingsScreen {
	if settingsASStaffGroup(p.group.Id) {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	return settingsASControl(settingsASApplyNotice)(p, value)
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

// settingsASOpenRow is the Switches page's door to the page.
func settingsASOpenRow(k *settingsKeyboard) {
	if button, ok := k.button(settingsText(k.view.Tr, "settings_btn_sw_aipage"), map[string]string{
		"a": settingsActOpen, "p": settingsPageAISpam,
	}); ok {
		k.row(button)
	}
}
