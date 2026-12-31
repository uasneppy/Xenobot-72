package modules

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Rituals & Digest sub-page (page pr, sub-page pi, Phase 45, RIT-01/RIT-02) configures the
// group's daily morning and night ritual switches and hours (5..12 and 18..23), Weekly Facility
// Digest switch, weekday (0..6) and hour ({9, 12, 18, 20, 21}), and unlinking a bound forum topic
// (/setritual / /unsetritual). Like the other Presence sub-pages it is private-only and hidden in
// Staff Groups.
//
// Turning morning or night rituals ON requires Owner-enabled Conversations; turning Weekly Digest
// ON requires both Conversations and Message log. Turning any switch OFF, stepping hours/weekday,
// or unlinking the topic works anytime for admins with CanChangeInfo.

const (
	// settingsActPresenceRituals opens the Rituals & Digest sub-page on pr (private only).
	settingsActPresenceRituals = "pi"
	// settingsActPresenceRitualUnlink clears RitualThreadID back to 0 (private only).
	settingsActPresenceRitualUnlink = "po"

	// Control codes for Rituals & Digest (registered on prPage.Controls).
	settingsPresenceControlMorning       = "rn"
	settingsPresenceControlMorningHour   = "rh"
	settingsPresenceControlNight         = "rg"
	settingsPresenceControlNightHour     = "nh"
	settingsPresenceControlWeeklyDigest  = "wd"
	settingsPresenceControlDigestWeekday = "wy"
	settingsPresenceControlDigestHour    = "wh"
)

var settingsPresenceDigestDayKeys = [7]string{
	"settings_pi_day_0",
	"settings_pi_day_1",
	"settings_pi_day_2",
	"settings_pi_day_3",
	"settings_pi_day_4",
	"settings_pi_day_5",
	"settings_pi_day_6",
}

func settingsPresenceDigestDayKey(weekday int) string {
	if !presence.ValidDigestWeekday(weekday) {
		weekday = presence.DefaultDigestWeekday
	}
	return settingsPresenceDigestDayKeys[weekday]
}

func settingsPresenceValidMorningHour(v string) bool {
	n, ok := settingsParseNumber(v, 2)
	return ok && strconv.Itoa(n) == v && presence.ValidRitualMorningHour(n)
}

func settingsPresenceValidNightHour(v string) bool {
	n, ok := settingsParseNumber(v, 2)
	return ok && strconv.Itoa(n) == v && presence.ValidRitualNightHour(n)
}

func settingsPresenceValidDigestWeekday(v string) bool {
	n, ok := settingsParseNumber(v, 1)
	return ok && strconv.Itoa(n) == v && presence.ValidDigestWeekday(n)
}

func settingsPresenceValidDigestHour(v string) bool {
	n, ok := settingsParseNumber(v, 2)
	return ok && strconv.Itoa(n) == v && presence.IsValidDigestHour(n)
}

func settingsPresenceNextMorningHour(current int) int {
	if !presence.ValidRitualMorningHour(current) {
		return presence.DefaultRitualMorningHour
	}
	if current >= presence.MaxRitualMorningHour {
		return presence.MinRitualMorningHour
	}
	return current + 1
}

func settingsPresenceNextNightHour(current int) int {
	if !presence.ValidRitualNightHour(current) {
		return presence.DefaultRitualNightHour
	}
	if current >= presence.MaxRitualNightHour {
		return presence.MinRitualNightHour
	}
	return current + 1
}

func settingsPresenceNextDigestWeekday(current int) int {
	if !presence.ValidDigestWeekday(current) {
		return presence.DefaultDigestWeekday
	}
	return (current + 1) % 7
}

func settingsPresenceNextDigestHour(current int) int {
	idx := slices.Index(presence.ValidDigestHours, current)
	if idx < 0 {
		return presence.DefaultDigestHour
	}
	return presence.ValidDigestHours[(idx+1)%len(presence.ValidDigestHours)]
}

// settingsPresenceRitualsActions are the page actions registered on prPage for Rituals & Digest.
func settingsPresenceRitualsActions() map[string]settingsPageAction {
	private := func(f map[string]string) bool { return f["c"] != "" }
	return map[string]settingsPageAction{
		settingsActPresenceRituals: {
			Right: settingsRightAdmin, Validate: private, Run: settingsPresenceRunRituals,
		},
		settingsActPresenceRitualUnlink: {
			Right: settingsRightChangeInfo, Validate: private, Run: settingsPresenceRunRitualUnlink,
		},
	}
}

// settingsPresenceRitualsControls are the toggles and steppers registered on prPage for Rituals & Digest.
func settingsPresenceRitualsControls() map[string]settingsControl {
	return map[string]settingsControl{
		settingsPresenceControlMorning: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetMorning,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
		settingsPresenceControlMorningHour: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetMorningHour,
			Actions: []string{settingsActSet}, Validate: settingsPresenceValidMorningHour,
		},
		settingsPresenceControlNight: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetNight,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
		settingsPresenceControlNightHour: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetNightHour,
			Actions: []string{settingsActSet}, Validate: settingsPresenceValidNightHour,
		},
		settingsPresenceControlWeeklyDigest: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetWeeklyDigest,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
		settingsPresenceControlDigestWeekday: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetDigestWeekday,
			Actions: []string{settingsActSet}, Validate: settingsPresenceValidDigestWeekday,
		},
		settingsPresenceControlDigestHour: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetDigestHour,
			Actions: []string{settingsActSet}, Validate: settingsPresenceValidDigestHour,
		},
	}
}

// renderSettingsPresenceRituals draws the Rituals & Digest sub-page purely from stored settings.
func renderSettingsPresenceRituals(v settingsView, stored presence.Settings, convUnlocked, logUnlocked bool, notice string) settingsScreen {
	mHour, nHour := showsUpRitualNormalizeHours(stored.RitualMorningHour, stored.RitualNightHour)
	dWeekday := stored.DigestWeekday
	if !presence.ValidDigestWeekday(dWeekday) {
		dWeekday = presence.DefaultDigestWeekday
	}
	dHour := stored.DigestHour
	if !presence.IsValidDigestHour(dHour) {
		dHour = presence.DefaultDigestHour
	}

	morningState := settingsStateWord(v.Tr, stored.RitualMorning)
	nightState := settingsStateWord(v.Tr, stored.RitualNight)
	digestState := settingsStateWord(v.Tr, stored.WeeklyDigest)
	dayName := settingsText(v.Tr, settingsPresenceDigestDayKey(dWeekday))

	topicLine := settingsText(v.Tr, "settings_pi_topic_general")
	if stored.RitualThreadID > 0 {
		topicLine = settingsText(v.Tr, "settings_pi_topic_set", i18n.TranslationParams{
			"thread": strconv.FormatInt(stored.RitualThreadID, 10),
		})
	}

	body := []string{
		settingsText(v.Tr, "settings_pi_intro"),
		"",
		settingsText(v.Tr, "settings_pi_morning_line", i18n.TranslationParams{
			"state": morningState, "hour": fmt.Sprintf("%02d", mHour),
		}),
		settingsText(v.Tr, "settings_pi_night_line", i18n.TranslationParams{
			"state": nightState, "hour": fmt.Sprintf("%02d", nHour),
		}),
		settingsText(v.Tr, "settings_pi_digest_line", i18n.TranslationParams{
			"state": digestState, "day": dayName, "hour": fmt.Sprintf("%02d", dHour),
		}),
		topicLine,
	}
	if !convUnlocked || !logUnlocked {
		body = append(body, "", settingsText(v.Tr, "settings_pi_inactive_note"))
	}
	body = append(body, "", settingsText(v.Tr, "settings_pi_hint"))

	k := newSettingsKeyboard(v)
	toggleCell := func(control, key string, on bool) (gotgbot.InlineKeyboardButton, bool) {
		target := "1"
		if on {
			target = "0"
		}
		label := settingsText(v.Tr, key, i18n.TranslationParams{"state": settingsStateIcon(on)})
		return k.button(label, map[string]string{
			"a": settingsActToggle, "p": settingsPagePresence, "t": control, "v": target,
		})
	}

	var row1 []gotgbot.InlineKeyboardButton
	if btn, ok := toggleCell(settingsPresenceControlMorning, "settings_btn_pa_morning", stored.RitualMorning); ok {
		row1 = append(row1, btn)
	}
	if btn, ok := k.button(settingsText(v.Tr, "settings_btn_pi_morning_hour", i18n.TranslationParams{
		"hour": fmt.Sprintf("%02d", mHour),
	}), map[string]string{
		"a": settingsActSet, "p": settingsPagePresence, "t": settingsPresenceControlMorningHour,
		"v": strconv.Itoa(settingsPresenceNextMorningHour(mHour)),
	}); ok {
		row1 = append(row1, btn)
	}
	k.row(row1...)

	var row2 []gotgbot.InlineKeyboardButton
	if btn, ok := toggleCell(settingsPresenceControlNight, "settings_btn_pa_night", stored.RitualNight); ok {
		row2 = append(row2, btn)
	}
	if btn, ok := k.button(settingsText(v.Tr, "settings_btn_pi_night_hour", i18n.TranslationParams{
		"hour": fmt.Sprintf("%02d", nHour),
	}), map[string]string{
		"a": settingsActSet, "p": settingsPagePresence, "t": settingsPresenceControlNightHour,
		"v": strconv.Itoa(settingsPresenceNextNightHour(nHour)),
	}); ok {
		row2 = append(row2, btn)
	}
	k.row(row2...)

	digestLabel := settingsText(v.Tr, "settings_btn_pi_digest", i18n.TranslationParams{"state": digestState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlWeeklyDigest, digestLabel, stored.WeeklyDigest)...)

	var row4 []gotgbot.InlineKeyboardButton
	if btn, ok := k.button(settingsText(v.Tr, "settings_btn_pi_digest_day", i18n.TranslationParams{
		"day": dayName,
	}), map[string]string{
		"a": settingsActSet, "p": settingsPagePresence, "t": settingsPresenceControlDigestWeekday,
		"v": strconv.Itoa(settingsPresenceNextDigestWeekday(dWeekday)),
	}); ok {
		row4 = append(row4, btn)
	}
	if btn, ok := k.button(settingsText(v.Tr, "settings_btn_pi_digest_hour", i18n.TranslationParams{
		"hour": fmt.Sprintf("%02d", dHour),
	}), map[string]string{
		"a": settingsActSet, "p": settingsPagePresence, "t": settingsPresenceControlDigestHour,
		"v": strconv.Itoa(settingsPresenceNextDigestHour(dHour)),
	}); ok {
		row4 = append(row4, btn)
	}
	k.row(row4...)

	if stored.RitualThreadID > 0 {
		if unlinkBtn, ok := k.button(settingsText(v.Tr, "settings_btn_pi_unlink"), map[string]string{
			"a": settingsActPresenceRitualUnlink,
		}); ok {
			k.row(unlinkBtn)
		}
	}

	if holidaysBtn, ok := k.button(settingsText(v.Tr, "settings_btn_pi_holidays"), map[string]string{
		"a": settingsActPresenceHolidays,
	}); ok {
		k.row(holidaysBtn)
	}

	var nav []gotgbot.InlineKeyboardButton
	if backBtn, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{
		"a": settingsActPresenceGestures,
	}); ok {
		nav = append(nav, backBtn)
	}
	if closeBtn, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{
		"a": settingsActClose,
	}); ok {
		nav = append(nav, closeBtn)
	}
	k.row(nav...)

	return k.screen(settingsCompose(v, "settings_pi_title", body, notice, false))
}

func settingsPresenceRitualsRedraw(p *settingsPress, notice string) *settingsScreen {
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	convUnlocked, logUnlocked := settingsPresenceChatLocksForView(p.group.Id)
	screen := renderSettingsPresenceRituals(p.view(), stored, convUnlocked, logUnlocked, notice)
	return &screen
}

func settingsPresenceRitualsFromResult(p *settingsPress, result presenceApplyResult, okNotice string) *settingsScreen {
	if result.Outcome != presenceApplied {
		return settingsPresenceRitualsRedraw(p, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	if result.Settings == nil {
		return settingsPresenceRitualsRedraw(p, okNotice)
	}
	convUnlocked, logUnlocked := settingsPresenceChatLocksForView(p.group.Id)
	screen := renderSettingsPresenceRituals(p.view(), *result.Settings, convUnlocked, logUnlocked, okNotice)
	return &screen
}

func settingsPresenceRunRituals(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	return settingsPresenceRitualsRedraw(p, "")
}

type settingsRitualGate int

const (
	settingsRitualGateNone settingsRitualGate = iota
	settingsRitualGateConv
	settingsRitualGateConvLog
)

func settingsPresenceRitualGateOpen(p *settingsPress, gate settingsRitualGate) bool {
	switch gate {
	case settingsRitualGateNone:
		return true
	case settingsRitualGateConv:
		unlocked, err := settingsPresenceConvUnlocked(p.group.Id)
		if err != nil {
			log.WithField("chat_id", p.group.Id).Warn("[Settings] conversation lookup failed when enabling a ritual")
			p.cannotOpen()
			return false
		}
		if !unlocked {
			p.answer(settingsText(p.tr, "settings_ps_need_owner"), true)
			return false
		}
		return true
	case settingsRitualGateConvLog:
		return settingsPresenceSpeakingUnlocked(p)
	default:
		return false
	}
}

func settingsPresenceRitualsSet(
	p *settingsPress,
	gate settingsRitualGate,
	same func(presence.Settings) bool,
	apply func(context.Context) presenceApplyResult,
	okNotice string,
) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	if !settingsPresenceRitualGateOpen(p, gate) {
		return nil
	}
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	if same(stored) {
		convUnlocked, logUnlocked := settingsPresenceChatLocksForView(p.group.Id)
		screen := renderSettingsPresenceRituals(p.view(), stored, convUnlocked, logUnlocked, "")
		return &screen
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	return settingsPresenceRitualsFromResult(p, apply(ctx), okNotice)
}

func settingsPresenceSetMorning(p *settingsPress, value string) *settingsScreen {
	on := value == "1"
	gate := settingsRitualGateNone
	if on {
		gate = settingsRitualGateConv
	}
	return settingsPresenceRitualsSet(
		p, gate,
		func(s presence.Settings) bool { return s.RitualMorning == on },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceRitualMorning(ctx, p.group.Id, on, p.query.From.Id)
		},
		"",
	)
}

func settingsPresenceSetNight(p *settingsPress, value string) *settingsScreen {
	on := value == "1"
	gate := settingsRitualGateNone
	if on {
		gate = settingsRitualGateConv
	}
	return settingsPresenceRitualsSet(
		p, gate,
		func(s presence.Settings) bool { return s.RitualNight == on },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceRitualNight(ctx, p.group.Id, on, p.query.From.Id)
		},
		"",
	)
}

func settingsPresenceSetWeeklyDigest(p *settingsPress, value string) *settingsScreen {
	on := value == "1"
	gate := settingsRitualGateNone
	if on {
		gate = settingsRitualGateConvLog
	}
	return settingsPresenceRitualsSet(
		p, gate,
		func(s presence.Settings) bool { return s.WeeklyDigest == on },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceWeeklyDigest(ctx, p.group.Id, on, p.query.From.Id)
		},
		"",
	)
}

func settingsPresenceSetMorningHour(p *settingsPress, value string) *settingsScreen {
	if !settingsPresenceValidMorningHour(value) {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	hour, _ := strconv.Atoi(value)
	return settingsPresenceRitualsSet(
		p, settingsRitualGateNone,
		func(s presence.Settings) bool { return s.RitualMorningHour == hour },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceRitualMorningHour(ctx, p.group.Id, hour, p.query.From.Id)
		},
		"",
	)
}

func settingsPresenceSetNightHour(p *settingsPress, value string) *settingsScreen {
	if !settingsPresenceValidNightHour(value) {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	hour, _ := strconv.Atoi(value)
	return settingsPresenceRitualsSet(
		p, settingsRitualGateNone,
		func(s presence.Settings) bool { return s.RitualNightHour == hour },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceRitualNightHour(ctx, p.group.Id, hour, p.query.From.Id)
		},
		"",
	)
}

func settingsPresenceSetDigestWeekday(p *settingsPress, value string) *settingsScreen {
	if !settingsPresenceValidDigestWeekday(value) {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	day, _ := strconv.Atoi(value)
	return settingsPresenceRitualsSet(
		p, settingsRitualGateNone,
		func(s presence.Settings) bool { return s.DigestWeekday == day },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceDigestWeekday(ctx, p.group.Id, day, p.query.From.Id)
		},
		"",
	)
}

func settingsPresenceSetDigestHour(p *settingsPress, value string) *settingsScreen {
	if !settingsPresenceValidDigestHour(value) {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	hour, _ := strconv.Atoi(value)
	return settingsPresenceRitualsSet(
		p, settingsRitualGateNone,
		func(s presence.Settings) bool { return s.DigestHour == hour },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceDigestHour(ctx, p.group.Id, hour, p.query.From.Id)
		},
		"",
	)
}

func settingsPresenceRunRitualUnlink(p *settingsPress) *settingsScreen {
	return settingsPresenceRitualsSet(
		p, settingsRitualGateNone,
		func(s presence.Settings) bool { return s.RitualThreadID == 0 },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceRitualThreadID(ctx, p.group.Id, 0, p.query.From.Id)
		},
		settingsNoticeOK(settingsText(p.tr, "ritual_unset_done")),
	)
}
