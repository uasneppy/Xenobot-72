package modules

import (
	"context"
	"errors"
	"strconv"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/adminguard"
	"github.com/uasneppy/Xenobot-72/xenobot/db/advthresholds"
	"github.com/uasneppy/Xenobot-72/xenobot/db/escalation"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The audit functions of the pages whose state is a handful of switches and values. Each one reads
// its page through the page's own reader, creates nothing and calls no Telegram.

// settingsAuditNever are the pages the settings log never takes a snapshot of, with the reason. A
// guard holds every page of settingsPages to this map or settingsAudits.
var settingsAuditNever = map[string]string{
	settingsPageStaff:    "names the Staff Group and its links",
	settingsPageFwdBlock: "lists other chats by ID and title, and only a Staff Group has it",
	settingsPageAccess:   "the owner switch is announced nowhere (D-11)",
	settingsPageLog:      "posts its own change",
	settingsPageCopy:     "posts an explicit entry in the target group",
	settingsPageBackup:   "posts explicit entries for export, import and reset",
}

func init() {
	for page, read := range map[string]settingsAuditFunc{
		settingsPageCaptcha:     settingsAuditCaptcha,
		settingsPageAntiflood:   settingsAuditAntiflood,
		settingsPageWarns:       settingsAuditWarns,
		settingsPageLockdown:    settingsAuditLockdown,
		settingsPageEscalation:  settingsAuditEscalation,
		settingsPageLocks:       settingsAuditLocks,
		settingsPageLang:        settingsAuditLang,
		settingsPageTimezone:    settingsAuditTimezone,
		settingsPageAnon:        settingsAuditAnon,
		settingsPageSwitches:    settingsAuditSwitches,
		settingsPageModDefaults: settingsAuditModDefaults,
		settingsPageNewcomers:   settingsAuditNewcomers,
		settingsPageAdminGuard:  settingsAuditAdminGuard,
		settingsPageAdvanced:    settingsAuditAdvanced,
	} {
		settingsAudits[page] = read
	}
}

var errSettingsAuditNoRow = errors.New("settings audit: no settings to read")

func settingsAuditCaptcha(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	s, err := settingsCaptchaRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errSettingsAuditNoRow
	}
	mode, _ := settingsCaptchaModeWords(v.Tr, s.CaptchaMode)
	return []settingsAuditLine{
		settingsAuditSwitch(v, "on", "settings_captcha_status", s.Enabled),
		settingsAuditRow(v, "mode", "settings_captcha_mode", "mode", mode, i18n.TranslationParams{"desc": ""}).trimValue(" ()"),
		settingsAuditRow(v, "time", "settings_captcha_time", "n", strconv.Itoa(s.Timeout)),
		settingsAuditRow(v, "action", "settings_captcha_action", "action", settingsCaptchaActionWord(v.Tr, s.FailureAction)),
	}, nil
}

func settingsAuditAntiflood(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	s, err := settingsFloodRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errSettingsAuditNoRow
	}
	limit := strconv.Itoa(s.Limit)
	if s.Limit == 0 {
		limit = settingsAuditText(v, "settings_state_off_plain")
	}
	return []settingsAuditLine{
		settingsAuditRow(v, "limit", "settings_antiflood_limit", "n", limit),
		settingsAuditRow(v, "action", "settings_antiflood_action", "action", settingsFloodPageActionWord(v.Tr, s)),
		settingsAuditSwitch(v, "delete", "settings_antiflood_delete", s.DeleteAntifloodMessage),
	}, nil
}

func settingsAuditWarns(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	s, err := settingsWarnsRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errSettingsAuditNoRow
	}
	return []settingsAuditLine{
		settingsAuditRow(v, "limit", "settings_warns_limit", "n", strconv.Itoa(s.WarnLimit)),
		settingsAuditRow(v, "action", "settings_warns_action", "action",
			settingsWarnsActionWord(v.Tr, s.WarnMode, s.WarnModeSecs)),
		settingsAuditRow(v, "expiry", "settings_warns_expiry_line", "state", settingsWarnsExpiryLabel(v.Tr, s.ExpiryDays)),
	}, nil
}

// settingsAuditLockdown is the three automatic triggers; a basic group has none. The state of a
// lockdown is not here: its lift is announced as a lockdown event.
func settingsAuditLockdown(_ context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	if chat.Type != "supergroup" {
		return nil, nil
	}
	s, err := autolockdownReadSettings(chat.Id)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errSettingsAuditNoRow
	}
	line := func(id, key string, on bool, threshold int) settingsAuditLine {
		return settingsAuditRow(v, id, key, "state", v.onOff(on), i18n.TranslationParams{"threshold": threshold})
	}
	return []settingsAuditLine{
		line("joins", "settings_trigger_joins", s.JoinEnabled, s.JoinThreshold),
		line("flood", "settings_trigger_flood", s.FloodEnabled, s.FloodThreshold),
		line("ai", "settings_trigger_ai", s.AIEnabled, s.AIThreshold),
	}, nil
}

func settingsAuditEscalation(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	ladder, err := settingsEscRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	if ladder == nil {
		d := escalation.Defaults()
		ladder = &d
	}
	lines := []settingsAuditLine{
		settingsAuditRow(v, "on", "settings_esc_state", "state", v.onOff(ladder.Enabled)),
		settingsAuditRow(v, "forget", "settings_esc_forget_line", "days", v.span(int64(ladder.ForgetDays)*86400)),
	}
	for i, step := range ladder.Steps {
		lines = append(lines, settingsAuditNamed(v, "step"+strconv.Itoa(i+1), "log_w_step",
			settingsEscActionWord(v.Tr, step), i18n.TranslationParams{"n": i + 1}))
	}
	return lines, nil
}

func settingsAuditLocks(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	locked, err := settingsLocksRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	lines := make([]settingsAuditLine, 0, len(settingsLockRows))
	for _, row := range settingsLockRows {
		word := "settings_locks_state_off"
		if locked[row.Kind] {
			word = "settings_locks_state_on"
		}
		lines = append(lines, settingsAuditNamed(v, row.Kind, row.NameKey, settingsText(v.Tr, word)))
	}
	return lines, nil
}

func settingsAuditLang(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	code, err := settingsLangRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	name, _ := settingsLangNameFlag(code)
	return []settingsAuditLine{settingsAuditRow(v, "lang", "settings_lang_current", "lang", name)}, nil
}

// settingsAuditTimezone names the stored zone, never the time there.
func settingsAuditTimezone(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	stored, err := settingsTimezoneRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	line := settingsAuditRow(v, "zone", "settings_tz_current", "zone", "", i18n.TranslationParams{"label": ""})
	line.Value = stored
	if stored == "" {
		line.Value = settingsTimezoneLocation(stored).String()
	}
	return []settingsAuditLine{line}, nil
}

func settingsAuditAnon(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	on, err := settingsAnonRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	return []settingsAuditLine{settingsAuditSwitch(v, "on", "settings_btn_anon_toggle", on)}, nil
}

// settingsAuditSwitches leaves the AI filter to the AI spam page.
func settingsAuditSwitches(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	reports, err := settingsSwReportsRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	ping, err := settingsSwPingRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	approve, err := settingsSwApproveRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	return []settingsAuditLine{
		settingsAuditSwitch(v, "reports", "settings_btn_sw_reports", reports),
		settingsAuditNamed(v, "ping", "log_w_ping", strconv.Itoa(ping)),
		settingsAuditSwitch(v, "approve", "settings_btn_sw_approve", approve),
	}, nil
}

// settingsAuditModDefaults never shows the appeal link, which can be a private invite.
func settingsAuditModDefaults(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	defs, err := settingsModDefaultsRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	appeal := settingsAuditRow(v, "appeal", "settings_moddef_line_appeal", "value", settingsAuditSet(v, defs.AppealURL != ""))
	appeal.Mark = settingsAuditMark(defs.AppealURL)
	return []settingsAuditLine{
		settingsAuditRow(v, "ban", "settings_moddef_line_ban", "value", settingsModDefDurationLabel(v.Tr, defs.DefaultBanSecs)),
		settingsAuditRow(v, "mute", "settings_moddef_line_mute", "value", settingsModDefDurationLabel(v.Tr, defs.DefaultMuteSecs)),
		settingsAuditSwitch(v, "reason", "settings_moddef_line_reason", defs.ReasonRequired),
		appeal,
	}, nil
}

func settingsAuditNewcomers(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	s, err := settingsNCRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	lines := make([]settingsAuditLine, 0, len(settingsNCGrid)+3)
	for _, rule := range settingsNCGrid {
		lines = append(lines, settingsAuditNamed(v, rule.control, rule.nameKey, v.onOff(*rule.field(&s))))
	}
	repeat := settingsNCRepeatWords[newcomers.RepeatOff]
	if s.RepeatAction >= 0 && s.RepeatAction < len(settingsNCRepeatWords) {
		repeat = settingsNCRepeatWords[s.RepeatAction]
	}
	return append(lines,
		settingsAuditRow(v, "repeat", "settings_btn_nc_repeat", "mode", settingsText(v.Tr, repeat)),
		settingsAuditNamed(v, "ai", "settings_btn_nc_ai", v.onOff(s.AIOnlyRisky), i18n.TranslationParams{"state": ""}),
		settingsAuditNamed(v, "reaction", "settings_btn_nc_reaction", v.onOff(s.ReactionGuard), i18n.TranslationParams{"state": ""}),
	), nil
}

func settingsAuditAdminGuard(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	s, err := adminguard.GetFresh(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	return []settingsAuditLine{
		settingsAuditNamed(v, "on", "settings_btn_ag", v.onOff(s.Enabled), i18n.TranslationParams{"state": ""}),
	}, nil
}

func settingsAuditAdvanced(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	th, err := settingsAdvRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	lines := make([]settingsAuditLine, 0, len(settingsAdvItems))
	for _, item := range settingsAdvItems {
		spec, _ := advthresholds.SpecFor(item.Field)
		lines = append(lines, settingsAuditNamed(v, string(item.Field), item.NameKey,
			settingsAdvFormatValue(v.Tr, item.Unit, settingsAdvEffectiveValue(th, item, spec))))
	}
	return lines, nil
}
