package modules

import (
	"context"
	"strconv"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/adminguard"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Admin guard page (page ag) is reached from the Protection page, is not on Main, exists only in
// the bot's private chat and is hidden where the Protection page is. It turns the guard on or off and
// lets paused admins back. Both are the group creator's alone, judged on the press's own member
// record, because the guard is what protects the group from its admins.

const (
	settingsPageAdminGuard = "ag"

	settingsAGSwitchKey  = "s"  // the t of the switch
	settingsActAGUnpause = "au" // end one pause; r is the user ID

	// settingsAGListed is how many paused admins the page shows a button for.
	settingsAGListed = 5
	// settingsAGIDDigits bounds r, so the callback data fits.
	settingsAGIDDigits = 17
)

// settingsAGPause is one paused admin as the page shows them.
type settingsAGPause struct {
	UserID int64
	Name   string // empty when the bot does not know it
}

func init() {
	registerSettingsPage(settingsPage{
		Key:            settingsPageAdminGuard,
		Order:          96,
		Icon:           "🚨",
		TitleKey:       "settings_page_adminguard",
		OffMain:        true,
		PrivateOnly:    true,
		PrivateNoteKey: "settings_ag_group_note",
		Hidden:         settingsProtHidden,
		Open:           settingsAGOpen,
		Controls: map[string]settingsControl{
			settingsAGSwitchKey: {
				Right: settingsRightOwner, Set: settingsAGSet,
				Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
			},
		},
		Actions: map[string]settingsPageAction{
			settingsActAGUnpause: {
				Right: settingsRightOwner, Run: settingsAGUnpause, Fields: []string{"r"},
				Validate: func(f map[string]string) bool {
					_, ok := settingsCardNumber(f["r"])
					return f["c"] != "" && ok && len(f["r"]) <= settingsAGIDDigits
				},
			},
		},
	})
}

// settingsAGDraw reads the switch and the pauses fresh and draws the page.
func settingsAGDraw(p *settingsPress, notice string) (settingsScreen, error) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	state, err := adminguard.GetFresh(ctx, p.group.Id)
	if err != nil {
		return settingsScreen{}, err
	}
	pauses, err := adminguard.ListPauses(ctx, p.group.Id)
	if err != nil {
		return settingsScreen{}, err
	}
	v := p.view()
	more := max(len(pauses)-settingsAGListed, 0)
	listed := make([]settingsAGPause, 0, len(pauses)-more)
	ids := make([]int64, 0, len(pauses)-more)
	for _, pause := range pauses[:len(pauses)-more] {
		ids = append(ids, pause.UserID)
	}
	var known map[int64]models.User
	if v.Owner { // nobody else is shown a name
		if known, err = user.FindUsersByIDs(ids); err != nil {
			log.Warnf("[Settings] the paused admins of chat %d could not be named: %s", p.group.Id, escalationErrClass(err))
		}
	}
	for _, id := range ids {
		listed = append(listed, settingsAGPause{UserID: id, Name: plainName(known[id].Name)})
	}
	return renderSettingsAdminGuard(v, state.Enabled, listed, more, notice), nil
}

func settingsAGOpen(p *settingsPress, notice string) (settingsScreen, error) {
	screen, err := settingsAGDraw(p, notice)
	if err == nil {
		p.answer("", false)
	}
	return screen, err
}

// settingsAGRedraw draws the page again after a press.
func settingsAGRedraw(p *settingsPress, notice string) *settingsScreen {
	screen, err := settingsAGDraw(p, notice)
	if err != nil {
		log.Warnf("[Settings] page of chat %d could not be read after a press: %s", p.group.Id, escalationErrClass(err))
		p.cannotOpen()
		return nil
	}
	p.answer("", false)
	return &screen
}

func settingsAGSet(p *settingsPress, value string) *settingsScreen {
	if !p.private {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	notice := ""
	if err := applyAdminGuard(ctx, p.group.Id, value == "1", p.query.From.Id); err != nil {
		log.Warnf("[Settings] the admin guard of chat %d could not be saved: %s", p.group.Id, escalationErrClass(err))
		notice = settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed"))
	}
	return settingsAGRedraw(p, notice)
}

func settingsAGUnpause(p *settingsPress) *settingsScreen {
	userID, _ := settingsCardNumber(p.fields["r"])
	ended, err := guardEndPause(p.group.Id, userID)
	var notice string
	switch {
	case err != nil:
		notice = settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed"))
	case ended:
		notice = settingsNoticeOK(settingsText(p.tr, "settings_ag_unpaused"))
	default:
		notice = settingsNoticeWarn(settingsText(p.tr, "settings_ag_already"))
	}
	return settingsAGRedraw(p, notice)
}

// renderSettingsAdminGuard draws the page: what the guard does and what it cannot, the paused admins
// with a button each; then the switch and Back to Protection. more is the count of pauses not listed.
// Only the owner is shown who is paused; anybody else reads how many. It is pure.
func renderSettingsAdminGuard(v settingsView, on bool, pauses []settingsAGPause, more int, notice string) settingsScreen {
	numbers := i18n.TranslationParams{
		"count": strconv.Itoa(guardRemovals), "minutes": strconv.Itoa(int(guardWindow.Minutes())),
	}
	body := []string{
		settingsText(v.Tr, "settings_main_state_line", i18n.TranslationParams{
			"icon": "🚨", "page": settingsText(v.Tr, "settings_page_adminguard"), "state": settingsStateWord(v.Tr, on),
		}),
		"", settingsText(v.Tr, "settings_ag_intro", numbers),
		"", settingsText(v.Tr, "settings_ag_limits"),
	}
	k := newSettingsKeyboard(v)
	label := settingsText(v.Tr, "settings_btn_ag", i18n.TranslationParams{"state": settingsStateIcon(on)})
	k.row(settingsToggleButton(k, settingsPageAdminGuard, settingsAGSwitchKey, label, on)...)
	if count := len(pauses) + more; count > 0 && !v.Owner {
		body = append(body, "", settingsText(v.Tr, "settings_ag_paused_count", i18n.TranslationParams{"n": strconv.Itoa(count)}))
		pauses, more = nil, 0
	}
	if len(pauses) > 0 {
		body = append(body, "", settingsText(v.Tr, "settings_ag_paused"))
	}
	for _, pause := range pauses {
		name := settingsHubLabel(pause.Name, pause.UserID)
		if button, ok := k.button(settingsText(v.Tr, "settings_btn_ag_unpause", i18n.TranslationParams{"name": name}), map[string]string{
			"a": settingsActAGUnpause, "r": strconv.FormatInt(pause.UserID, 10),
		}); ok {
			k.row(button)
		}
	}
	if more > 0 {
		body = append(body, settingsText(v.Tr, "settings_ag_more", i18n.TranslationParams{"n": strconv.Itoa(more)}))
	}
	k.navRowBack(false, map[string]string{"a": settingsActOpen, "p": settingsPageProtection})
	return k.screen(settingsCompose(v, "settings_page_adminguard", body, notice, false))
}
