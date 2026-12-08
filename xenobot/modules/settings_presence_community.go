package modules

import (
	"context"
	"fmt"
	"strconv"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Community & Birthdays sub-page (page pr, sub-page cb, Phase 47, MIL-01/MIL-02, P47-08, P47-09) holds the
// admins' three Phase 47 switches: Birthdays with its greeting hour (6..12), Milestones and Welcome-backs. It is
// reached from Room & catch-up (pc), is private-only and hidden in Staff Groups like every Presence sub-page, and
// needs no Owner Conversations switch because nothing here sends member text to a provider. A write needs
// can_change_info on a fresh member record; turning a switch Off deletes that switch's stored rows through the
// apply helpers, and the page's notice says what is stored.

const (
	// settingsActPresenceCommunity opens the Community & Birthdays sub-page on pr (private only).
	settingsActPresenceCommunity = "cb"

	// Control codes for Community & Birthdays (registered on prPage.Controls).
	settingsPresenceControlBirthdays    = "bd"
	settingsPresenceControlBirthdayHour = "bh"
	settingsPresenceControlMilestones   = "ms"
	settingsPresenceControlWelcomeBack  = "wb"
)

// settingsPresenceValidBirthdayHour accepts only a canonical base-10 hour of 6..12.
func settingsPresenceValidBirthdayHour(v string) bool {
	n, ok := settingsParseNumber(v, 2)
	return ok && strconv.Itoa(n) == v && presence.ValidBirthdayHour(n)
}

// settingsPresenceNextBirthdayHour is the absolute value the hour stepper sends: the next hour, 12 wrapping to 6;
// an invalid current reads as the default hour.
func settingsPresenceNextBirthdayHour(current int) int {
	if !presence.ValidBirthdayHour(current) {
		current = presence.DefaultBirthdayHour
	}
	if current >= presence.MaxBirthdayHour {
		return presence.MinBirthdayHour
	}
	return current + 1
}

// settingsPresenceCommunityActions are the page actions registered on prPage for Community & Birthdays.
func settingsPresenceCommunityActions() map[string]settingsPageAction {
	private := func(f map[string]string) bool { return f["c"] != "" }
	return map[string]settingsPageAction{
		settingsActPresenceCommunity: {
			Right: settingsRightAdmin, Validate: private, Run: settingsPresenceRunCommunity,
		},
	}
}

// settingsPresenceCommunityControls are the toggles and the hour stepper registered on prPage.
func settingsPresenceCommunityControls() map[string]settingsControl {
	toggle := func(set func(*settingsPress, string) *settingsScreen) settingsControl {
		return settingsControl{
			Right: settingsRightChangeInfo, Set: set,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		}
	}
	return map[string]settingsControl{
		settingsPresenceControlBirthdays: toggle(settingsPresenceSetBirthdays),
		settingsPresenceControlBirthdayHour: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetBirthdayHour,
			Actions: []string{settingsActSet}, Validate: settingsPresenceValidBirthdayHour,
		},
		settingsPresenceControlMilestones:  toggle(settingsPresenceSetMilestones),
		settingsPresenceControlWelcomeBack: toggle(settingsPresenceSetWelcomeBack),
	}
}

// renderSettingsPresenceCommunity draws the Community & Birthdays sub-page purely from stored settings.
func renderSettingsPresenceCommunity(v settingsView, stored presence.Settings, notice string) settingsScreen {
	hour := stored.BirthdayHour
	if !presence.ValidBirthdayHour(hour) {
		hour = presence.DefaultBirthdayHour
	}
	hourText := fmt.Sprintf("%02d", hour)
	milestonesState := settingsStateWord(v.Tr, stored.MilestonesEnabled)
	welcomeState := settingsStateWord(v.Tr, stored.WelcomeBackEnabled)

	body := []string{
		settingsText(v.Tr, "settings_cb_intro"),
		"",
		settingsText(v.Tr, "settings_cb_birthdays_line", i18n.TranslationParams{
			"state": settingsStateWord(v.Tr, stored.BirthdaysEnabled), "hour": hourText,
		}),
		settingsText(v.Tr, "settings_cb_milestones_line", i18n.TranslationParams{"state": milestonesState}),
		settingsText(v.Tr, "settings_cb_welcomeback_line", i18n.TranslationParams{"state": welcomeState}),
		"",
		settingsText(v.Tr, "settings_cb_notice"),
		"",
		settingsText(v.Tr, "settings_cb_hint"),
	}

	k := newSettingsKeyboard(v)
	var row1 []gotgbot.InlineKeyboardButton
	target := "1"
	if stored.BirthdaysEnabled {
		target = "0"
	}
	if btn, ok := k.button(settingsText(v.Tr, "settings_btn_cb_birthdays", i18n.TranslationParams{
		"state": settingsStateIcon(stored.BirthdaysEnabled),
	}), map[string]string{
		"a": settingsActToggle, "p": settingsPagePresence, "t": settingsPresenceControlBirthdays, "v": target,
	}); ok {
		row1 = append(row1, btn)
	}
	if btn, ok := k.button(settingsText(v.Tr, "settings_btn_cb_birthday_hour", i18n.TranslationParams{"hour": hourText}), map[string]string{
		"a": settingsActSet, "p": settingsPagePresence, "t": settingsPresenceControlBirthdayHour,
		"v": strconv.Itoa(settingsPresenceNextBirthdayHour(hour)),
	}); ok {
		row1 = append(row1, btn)
	}
	k.row(row1...)

	milestonesLabel := settingsText(v.Tr, "settings_btn_cb_milestones", i18n.TranslationParams{"state": milestonesState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlMilestones, milestonesLabel, stored.MilestonesEnabled)...)
	welcomeLabel := settingsText(v.Tr, "settings_btn_cb_welcomeback", i18n.TranslationParams{"state": welcomeState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlWelcomeBack, welcomeLabel, stored.WelcomeBackEnabled)...)

	var nav []gotgbot.InlineKeyboardButton
	if backBtn, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{"a": settingsActPresenceRoom}); ok {
		nav = append(nav, backBtn)
	}
	if closeBtn, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{"a": settingsActClose}); ok {
		nav = append(nav, closeBtn)
	}
	k.row(nav...)

	return k.screen(settingsCompose(v, "settings_cb_title", body, notice, false))
}

func settingsPresenceCommunityRedraw(p *settingsPress, notice string) *settingsScreen {
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	screen := renderSettingsPresenceCommunity(p.view(), stored, notice)
	return &screen
}

func settingsPresenceCommunityFromResult(p *settingsPress, result presenceApplyResult) *settingsScreen {
	if result.Outcome != presenceApplied {
		return settingsPresenceCommunityRedraw(p, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	if result.Settings == nil {
		return settingsPresenceCommunityRedraw(p, "")
	}
	screen := renderSettingsPresenceCommunity(p.view(), *result.Settings, "")
	return &screen
}

func settingsPresenceRunCommunity(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	return settingsPresenceCommunityRedraw(p, "")
}

// settingsPresenceCommunitySet is the one write path of the page: a group menu and a Staff Group are refused
// before any read, the stored settings are read fresh, a press of the stored value writes nothing, and anything
// else is applied through its apply helper and redrawn from the read-back. No Owner gate (P47-08).
func settingsPresenceCommunitySet(
	p *settingsPress,
	same func(presence.Settings) bool,
	apply func(context.Context) presenceApplyResult,
) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	if same(stored) {
		screen := renderSettingsPresenceCommunity(p.view(), stored, "")
		return &screen
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	return settingsPresenceCommunityFromResult(p, apply(ctx))
}

// settingsPresenceCommunityToggle runs one switch with the absolute target value.
func settingsPresenceCommunityToggle(
	p *settingsPress,
	value string,
	current func(presence.Settings) bool,
	apply func(context.Context, int64, bool, int64) presenceApplyResult,
) *settingsScreen {
	on := value == "1"
	return settingsPresenceCommunitySet(
		p,
		func(s presence.Settings) bool { return current(s) == on },
		func(ctx context.Context) presenceApplyResult { return apply(ctx, p.group.Id, on, p.query.From.Id) },
	)
}

func settingsPresenceSetBirthdays(p *settingsPress, value string) *settingsScreen {
	return settingsPresenceCommunityToggle(p, value, func(s presence.Settings) bool { return s.BirthdaysEnabled }, applyPresenceBirthdaysEnabled)
}

func settingsPresenceSetMilestones(p *settingsPress, value string) *settingsScreen {
	return settingsPresenceCommunityToggle(p, value, func(s presence.Settings) bool { return s.MilestonesEnabled }, applyPresenceMilestonesEnabled)
}

func settingsPresenceSetWelcomeBack(p *settingsPress, value string) *settingsScreen {
	return settingsPresenceCommunityToggle(p, value, func(s presence.Settings) bool { return s.WelcomeBackEnabled }, applyPresenceWelcomeBackEnabled)
}

func settingsPresenceSetBirthdayHour(p *settingsPress, value string) *settingsScreen {
	if !settingsPresenceValidBirthdayHour(value) {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	hour, _ := strconv.Atoi(value)
	return settingsPresenceCommunitySet(
		p,
		func(s presence.Settings) bool { return s.BirthdayHour == hour },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceBirthdayHour(ctx, p.group.Id, hour, p.query.From.Id)
		},
	)
}
