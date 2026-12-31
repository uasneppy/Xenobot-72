package modules

import (
	"context"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/holidays"
)

// The Holidays sub-page (page pr, sub-page yo) is reached from Rituals & Digest, private-only and hidden in Staff
// Groups like it. It holds the group's holiday greetings switch and its country. Turning the switch On needs the
// owner's Conversations (the greeting is written by AI) and a chosen country; Off always works.

const (
	// settingsActPresenceHolidays opens the Holidays sub-page on pr (private only).
	settingsActPresenceHolidays = "yo"

	// Control codes for Holidays (registered on prPage.Controls).
	settingsPresenceControlHolidays       = "yh"
	settingsPresenceControlHolidayCountry = "yc"
)

// settingsHolidayCountryName is the localized name, with flag, of a country code; "not chosen" for none.
func settingsHolidayCountryName(tr *i18n.Translator, code string) string {
	if !holidays.Valid(code) {
		return settingsText(tr, "settings_hd_no_country")
	}
	return settingsText(tr, "settings_hd_country_"+code)
}

// settingsPresenceHolidaysActions are the page actions registered on prPage for Holidays.
func settingsPresenceHolidaysActions() map[string]settingsPageAction {
	return map[string]settingsPageAction{
		settingsActPresenceHolidays: {
			Right: settingsRightAdmin, Run: settingsPresenceRunHolidays,
			Validate: func(f map[string]string) bool { return f["c"] != "" },
		},
	}
}

// settingsPresenceHolidaysControls are the toggle and the country choice registered on prPage.
func settingsPresenceHolidaysControls() map[string]settingsControl {
	return map[string]settingsControl{
		settingsPresenceControlHolidays: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetHolidays,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
		settingsPresenceControlHolidayCountry: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetHolidayCountry,
			Actions: []string{settingsActSet}, Validate: holidays.Valid,
		},
	}
}

// renderSettingsPresenceHolidays draws the Holidays sub-page purely from stored settings.
func renderSettingsPresenceHolidays(v settingsView, stored presence.Settings, convUnlocked bool, notice string) settingsScreen {
	state := settingsStateWord(v.Tr, stored.HolidaysEnabled)
	body := []string{
		settingsText(v.Tr, "settings_hd_intro"),
		"",
		settingsText(v.Tr, "settings_hd_state_line", i18n.TranslationParams{"state": state}),
		settingsText(v.Tr, "settings_hd_country_line", i18n.TranslationParams{
			"country": settingsHolidayCountryName(v.Tr, stored.HolidayCountry),
		}),
	}
	if !convUnlocked {
		body = append(body, "", settingsText(v.Tr, "settings_hd_inactive_note"))
	}
	body = append(body, "", settingsText(v.Tr, "settings_hd_notice"), "", settingsText(v.Tr, "settings_hd_hint"))

	k := newSettingsKeyboard(v)
	label := settingsText(v.Tr, "settings_btn_hd_toggle", i18n.TranslationParams{"state": state})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlHolidays, label, stored.HolidaysEnabled)...)

	var row []gotgbot.InlineKeyboardButton
	for _, code := range holidays.Countries {
		name := settingsHolidayCountryName(v.Tr, code)
		if code == stored.HolidayCountry {
			name = "✅ " + name
		}
		if btn, ok := k.button(name, map[string]string{
			"a": settingsActSet, "p": settingsPagePresence, "t": settingsPresenceControlHolidayCountry, "v": code,
		}); ok {
			row = append(row, btn)
		}
		if len(row) == 2 {
			k.row(row...)
			row = nil
		}
	}
	k.row(row...)

	var nav []gotgbot.InlineKeyboardButton
	if backBtn, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{"a": settingsActPresenceRituals}); ok {
		nav = append(nav, backBtn)
	}
	if closeBtn, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{"a": settingsActClose}); ok {
		nav = append(nav, closeBtn)
	}
	k.row(nav...)

	return k.screen(settingsCompose(v, "settings_hd_title", body, notice, false))
}

func settingsPresenceHolidaysScreen(p *settingsPress, stored presence.Settings, notice string) *settingsScreen {
	convUnlocked, _ := settingsPresenceChatLocksForView(p.group.Id)
	screen := renderSettingsPresenceHolidays(p.view(), stored, convUnlocked, notice)
	return &screen
}

func settingsPresenceHolidaysRedraw(p *settingsPress, notice string) *settingsScreen {
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	return settingsPresenceHolidaysScreen(p, stored, notice)
}

func settingsPresenceHolidaysFromResult(p *settingsPress, result presenceApplyResult) *settingsScreen {
	if result.Outcome != presenceApplied {
		return settingsPresenceHolidaysRedraw(p, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	if result.Settings == nil {
		return settingsPresenceHolidaysRedraw(p, "")
	}
	return settingsPresenceHolidaysScreen(p, *result.Settings, "")
}

func settingsPresenceRunHolidays(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	return settingsPresenceHolidaysRedraw(p, "")
}

// settingsPresenceSetHolidays turns greetings On (needs Conversations and a country) or Off (always).
func settingsPresenceSetHolidays(p *settingsPress, value string) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	on := value == "1"
	if on && !settingsPresenceRitualGateOpen(p, settingsRitualGateConv) {
		return nil
	}
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	if stored.HolidaysEnabled == on {
		return settingsPresenceHolidaysScreen(p, stored, "")
	}
	if on && !holidays.Valid(stored.HolidayCountry) {
		p.answer(settingsText(p.tr, "settings_hd_need_country"), true)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	return settingsPresenceHolidaysFromResult(p, applyPresenceHolidaysEnabled(ctx, p.group.Id, on, p.query.From.Id))
}

func settingsPresenceSetHolidayCountry(p *settingsPress, value string) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	if !holidays.Valid(value) {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	if stored.HolidayCountry == value {
		return settingsPresenceHolidaysScreen(p, stored, "")
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	return settingsPresenceHolidaysFromResult(p, applyPresenceHolidayCountry(ctx, p.group.Id, value, p.query.From.Id))
}
