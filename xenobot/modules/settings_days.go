package modules

import (
	"context"
	"html"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Days page (page wm, Phase 61) holds the daily memory: its switches, what it has remembered and how to
// delete it. It is opened from the Personality page, only in the bot's private chat, and does not exist in a
// Staff Group. Daily memory and Delete everything are the owner's; Group plans, the morning option and
// deleting a point or a day need can_change_info; reading needs an admin.

const (
	settingsPageDays = "wm"

	settingsDaysActMemory    = "wn"
	settingsDaysActPlans     = "wt"
	settingsDaysActMorning   = "wz"
	settingsDaysActList      = "wl"
	settingsDaysActWipe      = "wk"
	settingsDaysActOnYes     = "wa"
	settingsDaysActWipeYes   = "we"
	settingsDaysActOpenDay   = "wo"
	settingsDaysActPoint     = "wp"
	settingsDaysActDelete    = "wq"
	settingsDaysActDeleteYes = "wu"

	// settingsDaysKindOff and settingsDaysKindAll are what the t of the card's Yes deletes for.
	settingsDaysKindOff = "n"
	settingsDaysKindAll = "k"

	settingsDaysPerPage   = 8
	settingsDaysPointPage = 6
)

// The reads and deletes of the page; variables so a test can make one fail.
var (
	settingsDaysShown       = daymem.Shown
	settingsDaysCount       = daymem.Count
	settingsDaysGet         = daymem.Get
	settingsDaysPointDay    = daymem.PointDay
	settingsDaysDeletePoint = daymem.DeletePoint
	settingsDaysDeleteDay   = daymem.DeleteDay
	settingsDaysStaffLookup = staff.GetStaffGroupFresh
)

func settingsDaysHidden(group *gotgbot.Chat) bool {
	if group == nil {
		return true
	}
	row, err := settingsDaysStaffLookup(group.Id)
	return err != nil || row != nil
}

func init() {
	private := func(f map[string]string) bool { return f["c"] != "" }
	toggle := func(f map[string]string) bool { return private(f) && (f["v"] == "0" || f["v"] == "1") }
	number := func(key string) func(map[string]string) bool {
		return func(f map[string]string) bool {
			_, ok := settingsListParseID(f[key])
			return private(f) && ok
		}
	}
	registerSettingsPage(settingsPage{
		Key: settingsPageDays, Order: 94, Icon: "📅", TitleKey: "settings_page_days",
		OffMain: true, PrivateOnly: true, Hidden: settingsDaysHidden,
		Open: func(p *settingsPress, notice string) (settingsScreen, error) { return settingsDaysDraw(p, notice) },
		Actions: map[string]settingsPageAction{
			settingsDaysActMemory:  {Fields: []string{"v"}, Right: settingsRightOwner, Validate: toggle, Run: settingsDaysSetMemory},
			settingsDaysActPlans:   {Fields: []string{"v"}, Right: settingsRightChangeInfo, Validate: toggle, Run: settingsDaysSetPlans},
			settingsDaysActMorning: {Fields: []string{"v"}, Right: settingsRightChangeInfo, Validate: toggle, Run: settingsDaysSetMorning},
			settingsDaysActList:    {Fields: []string{"v"}, Right: settingsRightAdmin, Validate: number("v"), Run: settingsDaysRunList},
			settingsDaysActWipe:    {Right: settingsRightOwner, Validate: private, Run: settingsDaysAskWipe},
			settingsDaysActOnYes: {
				Fields: []string{"e", "w"}, Right: settingsRightOwner,
				Validate: func(f map[string]string) bool { return number("e")(f) && settingsChatProviderCodes[f["w"]] != "" },
				Run:      settingsDaysOnYes,
			},
			settingsDaysActWipeYes: {
				Fields: []string{"e", "t"}, Right: settingsRightOwner,
				Validate: func(f map[string]string) bool {
					return number("e")(f) && (f["t"] == settingsDaysKindOff || f["t"] == settingsDaysKindAll)
				},
				Run: settingsDaysWipeYes,
			},
			settingsDaysActOpenDay: {
				Fields: []string{"r", "v"}, Right: settingsRightAdmin,
				Validate: func(f map[string]string) bool { return number("r")(f) && number("v")(f) },
				Run:      settingsDaysRunOpen,
			},
			settingsDaysActPoint:  {Fields: []string{"r"}, Right: settingsRightChangeInfo, Validate: number("r"), Run: settingsDaysRunPoint},
			settingsDaysActDelete: {Fields: []string{"r"}, Right: settingsRightChangeInfo, Validate: number("r"), Run: settingsDaysAskDelete},
			settingsDaysActDeleteYes: {
				Fields: []string{"r", "e"}, Right: settingsRightChangeInfo,
				Validate: func(f map[string]string) bool { return number("r")(f) && number("e")(f) },
				Run:      settingsDaysDeleteYes,
			},
		},
	})
}

// settingsDaysHeld says what a switch-off would delete: whether anything is stored (notes included) and how
// many days the closed days and months stand for, 0 when that cannot be read.
func settingsDaysHeld(chatID int64) (days int, stored bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	_, total, err := settingsDaysShown(ctx, chatID, 0, 1)
	if err != nil {
		log.Warnf("[Settings] the daily memory of chat %d could not be counted: %s", chatID, escalationErrClass(err))
		return 0, false, err
	}
	if total == 0 {
		return 0, false, nil
	}
	days, _, countErr := settingsDaysCount(ctx, chatID)
	if countErr != nil {
		log.Warnf("[Settings] the daily memory of chat %d could not be counted: %s", chatID, escalationErrClass(countErr))
		days = 0
	}
	return days, true, nil
}

// settingsDaysCardCount adds the line with the number of days a question is about, when it is known.
func settingsDaysCardCount(tr *i18n.Translator, body []string, days int) []string {
	if days <= 0 {
		return body
	}
	return append(body, "", settingsText(tr, "settings_days_card_count", i18n.TranslationParams{"count": days}))
}

// settingsDaysState is what the page draws.
type settingsDaysState struct {
	conv  chatconv.Settings
	pres  presence.Settings
	days  int
	first string
	// stored counts every row kept, today's notes included.
	stored       int
	selfDestruct bool
}

// kept is what the page says is stored: the days the closed memories stand for, or else the rows.
func (s settingsDaysState) kept() int {
	if s.days > 0 {
		return s.days
	}
	return s.stored
}

// writer is who would write the memory on this server for this group, "" when nobody can.
func (s settingsDaysState) writer(chatID int64) string {
	writer, _, ok := dayWriterOf(s.conv)
	if !ok || !chatGroupAllowed(chatID) {
		return ""
	}
	return writer
}

// paused reports whether writing waits for the owner to agree to another company.
func (s settingsDaysState) paused(chatID int64) bool {
	writer := s.writer(chatID)
	return s.conv.DaysEnabled && writer != "" && writer != s.conv.DaysWriter
}

func settingsDaysReadState(chatID int64) (s settingsDaysState, err error) {
	if s.conv, err = settingsChatReadSettings(chatID); err != nil {
		return s, err
	}
	if s.pres, err = settingsPresenceReadSettings(chatID); err != nil {
		return s, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	if s.days, s.first, err = settingsDaysCount(ctx, chatID); err != nil {
		return s, err
	}
	if _, s.stored, err = settingsDaysShown(ctx, chatID, 0, 1); err != nil {
		return s, err
	}
	s.selfDestruct, err = chatDaysSelfDestruct(ctx, chatID)
	return s, err
}

func settingsDaysDraw(p *settingsPress, notice string) (settingsScreen, error) {
	s, err := settingsDaysReadState(p.group.Id)
	if err != nil {
		return settingsScreen{}, err
	}
	return renderSettingsDays(p.view(), s, notice), nil
}

// settingsDaysRedraw draws the page again; a failed read is the cannot-open edit.
func settingsDaysRedraw(p *settingsPress, notice string) *settingsScreen {
	screen, err := settingsDaysDraw(p, notice)
	if err != nil {
		log.Warnf("[Settings] the Days page of chat %d could not be read: %s", p.group.Id, escalationErrClass(err))
		p.cannotOpen()
		return nil
	}
	return &screen
}

func settingsDaysFailed(p *settingsPress, what string, err error) *settingsScreen {
	log.Warnf("[Settings] %s of chat %d failed: %s", what, p.group.Id, escalationErrClass(err))
	p.cannotOpen()
	return nil
}

func renderSettingsDays(v settingsView, s settingsDaysState, notice string) settingsScreen {
	writer := s.writer(v.GroupID)
	paused := s.paused(v.GroupID)
	company := writer
	if company == "" {
		company = s.conv.Provider
	}
	status := func(key string, on bool) string {
		return settingsText(v.Tr, key, i18n.TranslationParams{"state": settingsStateWord(v.Tr, on)})
	}
	body := []string{
		settingsText(v.Tr, "settings_days_intro"),
		"",
		status("settings_days_status_memory", s.conv.DaysEnabled),
		status("settings_days_status_plans", s.pres.PlansEnabled),
		status("settings_days_status_morning", s.pres.RitualMemory),
	}
	switch {
	case !s.conv.DaysEnabled && s.kept() > 0:
		// A moved group, or a deletion that failed after the switch went off.
		body = append(body, settingsText(v.Tr, "settings_days_off_stored", i18n.TranslationParams{"count": s.kept()}))
	case s.days > 0:
		body = append(body, settingsText(v.Tr, "settings_days_count", i18n.TranslationParams{
			"count": s.days, "date": settingsDaysDate(v.Tr, s.first, ""),
		}))
	default:
		body = append(body, settingsText(v.Tr, "settings_days_none"))
	}
	switch {
	case writer == "":
		body = append(body, settingsText(v.Tr, "settings_days_no_writer"))
	case paused:
		body = append(body, settingsText(v.Tr, "settings_days_paused", i18n.TranslationParams{"provider": chatProviderName(writer)}))
	}
	if s.selfDestruct {
		body = append(body, settingsText(v.Tr, "settings_days_self_destruct"))
	}
	body = append(body, "", settingsText(v.Tr, "settings_days_notice", i18n.TranslationParams{
		"provider": chatProviderName(company), "conversations": chatProviderName(s.conv.Provider),
	}))

	k := newSettingsKeyboard(v)
	button := func(key, action, target string, state bool) []gotgbot.InlineKeyboardButton {
		label := settingsText(v.Tr, key, i18n.TranslationParams{"state": settingsStateIcon(state)})
		fields := map[string]string{"a": action}
		if target != "" {
			fields["v"] = target
		}
		if b, ok := k.button(label, fields); ok {
			return []gotgbot.InlineKeyboardButton{b}
		}
		return nil
	}
	flip := func(on bool) string {
		if on {
			return "0"
		}
		return "1"
	}
	target := flip(s.conv.DaysEnabled)
	if paused {
		target = "1" // asks the owner again
	}
	k.row(button("settings_btn_days_memory", settingsDaysActMemory, target, s.conv.DaysEnabled)...)
	if paused {
		k.row(button("settings_btn_days_off", settingsDaysActMemory, "0", false)...)
	}
	k.row(button("settings_btn_days_plans", settingsDaysActPlans, flip(s.pres.PlansEnabled), s.pres.PlansEnabled)...)
	k.row(button("settings_btn_days_morning", settingsDaysActMorning, flip(s.pres.RitualMemory), s.pres.RitualMemory)...)
	k.row(button("settings_btn_days_show", settingsDaysActList, "1", false)...)
	k.row(button("settings_btn_days_wipe", settingsDaysActWipe, "", false)...)
	k.navRowBack(false, map[string]string{"a": settingsActPresencePersonality})
	return k.screen(settingsCompose(v, "settings_page_days", body, notice, false))
}

// settingsDaysRefuse answers why a switch cannot go on and repairs the screen it was pressed on.
func settingsDaysRefuse(p *settingsPress, key string) *settingsScreen {
	p.answer(settingsText(p.tr, key), true)
	if screen := settingsDaysRedraw(p, ""); screen != nil {
		p.edit(*screen)
	}
	return nil
}

// settingsDaysNeeds is the first thing missing for Daily memory to be turned on, "" for nothing.
func settingsDaysNeeds(chatID int64, s settingsDaysState) string {
	switch {
	case s.writer(chatID) == "":
		return "settings_days_need_provider"
	case !s.conv.Enabled:
		return "settings_chat_need_conversations"
	case !s.conv.LogEnabled:
		return "settings_chat_need_log"
	case !s.conv.MemoriesEnabled:
		return "settings_days_need_memories"
	}
	return ""
}

func settingsDaysSetMemory(p *settingsPress) *settingsScreen {
	// Off reads nothing but what it would delete, so that it always works.
	if p.fields["v"] == "0" {
		days, stored, err := settingsDaysHeld(p.group.Id)
		if err == nil && !stored {
			return settingsDaysApplyMemory(p, false)
		}
		return settingsDaysDeleteCard(p, settingsDaysKindOff, []string{settingsText(p.tr, "settings_days_card_off")}, days)
	}
	s, err := settingsDaysReadState(p.group.Id)
	if err != nil {
		return settingsDaysFailed(p, "reading the Days page", err)
	}
	if key := settingsDaysNeeds(p.group.Id, s); key != "" {
		return settingsDaysRefuse(p, key)
	}
	if s.conv.DaysEnabled && s.conv.DaysWriter == s.writer(p.group.Id) {
		return settingsDaysRedraw(p, "")
	}
	return settingsDaysAskOn(p, s)
}

// settingsDaysAskOn draws the question before Daily memory goes on. Its Yes names the company the card did.
func settingsDaysAskOn(p *settingsPress, s settingsDaysState) *settingsScreen {
	writer := s.writer(p.group.Id)
	body := []string{settingsText(p.tr, "settings_days_card", i18n.TranslationParams{"provider": chatProviderName(writer)})}
	if writer != s.conv.Provider {
		body = append(body, "", settingsText(p.tr, "settings_days_card_also", i18n.TranslationParams{
			"conversations": chatProviderName(s.conv.Provider), "provider": chatProviderName(writer),
		}))
	}
	if !s.conv.DaysEnabled && s.kept() > 0 {
		body = append(body, "", settingsText(p.tr, "settings_days_card_back", i18n.TranslationParams{"count": s.kept()}))
	}
	k := newSettingsKeyboard(p.view())
	settingsCardRows(k, map[string]string{"a": settingsDaysActOnYes, "w": settingsDaysProviderCode(writer)}, settingsPageDays)
	screen := k.screen(settingsCompose(p.view(), "settings_page_days", body, "", false))
	return &screen
}

// settingsDaysProviderCode is the button letter of a company.
func settingsDaysProviderCode(provider string) string {
	for code, name := range settingsChatProviderCodes {
		if name == provider {
			return code
		}
	}
	return ""
}

// settingsDaysApplyMemory runs the switch's apply function and says what came of it.
func settingsDaysApplyMemory(p *settingsPress, on bool) *settingsScreen {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	switch result := applyChatDays(ctx, p.group.Id, on, p.query.From.Id); result.Outcome {
	case chatApplied:
		return settingsDaysRedraw(p, "")
	case chatNoWriter:
		return settingsDaysRedraw(p, settingsNoticeWarn(settingsText(p.tr, "settings_days_need_provider")))
	default:
		return settingsDaysRedraw(p, settingsNoticeWarn(settingsText(p.tr, settingsDaysFailKey(p.group.Id, on))))
	}
}

// settingsDaysFailKey tells an Off whose switch was stored and whose deletion failed from a save that failed.
func settingsDaysFailKey(chatID int64, on bool) string {
	if conv, err := settingsChatReadSettings(chatID); !on && err == nil && !conv.DaysEnabled {
		return "settings_days_delete_failed"
	}
	return "common_settings_save_failed"
}

// settingsDaysExpired checks a card's Yes. It returns true when the press is already answered or the card
// has expired, with the screen to draw.
func settingsDaysExpired(p *settingsPress) (*settingsScreen, bool) {
	expired, ok := settingsCardExpired(p.fields)
	if !ok {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil, true
	}
	if expired {
		return settingsDaysRedraw(p, settingsNoticeWarn(settingsText(p.tr, "settings_card_expired"))), true
	}
	return nil, false
}

func settingsDaysOnYes(p *settingsPress) *settingsScreen {
	if screen, done := settingsDaysExpired(p); done {
		return screen
	}
	s, err := settingsDaysReadState(p.group.Id)
	if err != nil {
		return settingsDaysFailed(p, "reading the Days page", err)
	}
	if key := settingsDaysNeeds(p.group.Id, s); key != "" {
		return settingsDaysRefuse(p, key)
	}
	// The company changed since the card was drawn: ask again, naming the new one.
	if s.writer(p.group.Id) != settingsChatProviderCodes[p.fields["w"]] {
		return settingsDaysAskOn(p, s)
	}
	return settingsDaysApplyMemory(p, true)
}

func settingsDaysDeleteCard(p *settingsPress, kind string, question []string, days int) *settingsScreen {
	body := settingsDaysCardCount(p.tr, question, days)
	k := newSettingsKeyboard(p.view())
	settingsCardRows(k, map[string]string{"a": settingsDaysActWipeYes, "t": kind}, settingsPageDays)
	screen := k.screen(settingsCompose(p.view(), "settings_page_days", body, "", false))
	return &screen
}

func settingsDaysAskWipe(p *settingsPress) *settingsScreen {
	days, _, err := settingsDaysHeld(p.group.Id)
	if err != nil {
		days = 0
	}
	question := []string{settingsText(p.tr, "settings_days_card_wipe")}
	if conv, err := settingsChatReadSettings(p.group.Id); err == nil && conv.DaysEnabled {
		question = append(question, settingsText(p.tr, "settings_days_card_stays"))
	}
	return settingsDaysDeleteCard(p, settingsDaysKindAll, question, days)
}

func settingsDaysWipeYes(p *settingsPress) *settingsScreen {
	if screen, done := settingsDaysExpired(p); done {
		return screen
	}
	if p.fields["t"] == settingsDaysKindOff {
		return settingsDaysApplyMemory(p, false)
	}
	conv, err := settingsChatReadSettings(p.group.Id)
	if err != nil {
		return settingsDaysFailed(p, "reading the switch", err)
	}
	days, _, err := settingsDaysHeld(p.group.Id)
	if err != nil {
		days = 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	if err := chatDaysDeleteEverything(ctx, p.group.Id, conv.DaysEnabled); err != nil {
		log.Warnf("[Settings] deleting the daily memory of chat %d failed: %s", p.group.Id, escalationErrClass(err))
		return settingsDaysRedraw(p, settingsNoticeWarn(settingsText(p.tr, "settings_days_delete_failed")))
	}
	settingsDaysLog(p, "settings_days_log_all", func(logView) string {
		if days <= 0 {
			return ""
		}
		return strconv.Itoa(days)
	})
	return settingsDaysRedraw(p, settingsNoticeOK(settingsText(p.tr, "settings_days_deleted_all")))
}

// settingsDaysLog posts a deletion to the log channel: what, and a date or a count.
func settingsDaysLog(p *settingsPress, key string, value func(logView) string) {
	by := settingsAuditActor(p.query.From, p.member)
	logAction(p.b, p.group, logchannels.CategorySettings, func(v logView) logPost {
		name := settingsAuditText(v, key)
		if text := logText(value(v), settingsAuditRunes); text != "" {
			return settingsLogPost(v, by, logLine{settingsAuditLabel(name), text})
		}
		// A line with no value is dropped, so the name alone is the line.
		return settingsLogPost(v, by, logLine{"", html.EscapeString(name)})
	})
}

// settingsDaysSetSwitch is the shared body of Group plans and the morning option: off always works, on needs
// what needs names, and a press of the stored value writes nothing.
func settingsDaysSetSwitch(p *settingsPress, isOn func(presence.Settings) bool, needs func(settingsDaysState) string,
	apply func(context.Context, int64, bool, int64) presenceApplyResult,
) *settingsScreen {
	pres, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		return settingsDaysFailed(p, "reading the Days page", err)
	}
	on := p.fields["v"] == "1"
	if isOn(pres) == on {
		return settingsDaysRedraw(p, "")
	}
	if on {
		s, err := settingsDaysReadState(p.group.Id)
		if err != nil {
			return settingsDaysFailed(p, "reading the Days page", err)
		}
		if key := needs(s); key != "" {
			return settingsDaysRefuse(p, key)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	if result := apply(ctx, p.group.Id, on, p.query.From.Id); result.Outcome != presenceApplied {
		return settingsDaysRedraw(p, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	return settingsDaysRedraw(p, "")
}

func settingsDaysSetPlans(p *settingsPress) *settingsScreen {
	return settingsDaysSetSwitch(p, func(s presence.Settings) bool { return s.PlansEnabled },
		func(s settingsDaysState) string {
			if !s.conv.DaysEnabled {
				return "settings_days_need_days"
			}
			return ""
		}, applyPresencePlansEnabled)
}

func settingsDaysSetMorning(p *settingsPress) *settingsScreen {
	return settingsDaysSetSwitch(p, func(s presence.Settings) bool { return s.RitualMemory },
		func(s settingsDaysState) string {
			switch {
			case !s.conv.DaysEnabled:
				return "settings_days_need_days"
			case !s.pres.RitualMorning:
				return "settings_days_need_morning"
			}
			return ""
		}, applyPresenceRitualMemory)
}

// settingsDaysMonth is the month's name for a heading: the nominative where the language has one as the
// second spelling.
func settingsDaysMonth(tr *i18n.Translator, month int) string {
	if code := tr.LangCode(); code == "uk" || code == "ru" {
		if names := strings.Split(settingsText(tr, "birthday_month_"+strconv.Itoa(month)), "|"); len(names) > 1 {
			return names[1]
		}
	}
	return birthdayMonthDisplay(tr, month)
}

// settingsDaysDate writes a stored date in the reader's language; the year is left out when it is the one
// today is in.
func settingsDaysDate(tr *i18n.Translator, date, today string) string {
	year, rest, ok := strings.Cut(date, "-")
	month, day, ok2 := strings.Cut(rest, "-")
	m, errM := strconv.Atoi(month)
	d, errD := strconv.Atoi(day)
	if !ok || !ok2 || errM != nil || errD != nil {
		return date
	}
	text := birthdayDateText(tr, birthdayDate{month: m, day: d})
	if strings.HasPrefix(today, year+"-") {
		return text
	}
	return settingsText(tr, "settings_days_date_year", i18n.TranslationParams{"date": text, "year": year})
}

// settingsDaysLabel names one stored row: today so far, a date, or a month and year.
func settingsDaysLabel(tr *i18n.Translator, day daymem.Day, today string) string {
	switch {
	case day.Kind == models.ChatDayMonth:
		year, rest, _ := strings.Cut(day.Date, "-")
		month, _, _ := strings.Cut(rest, "-")
		m, err := strconv.Atoi(month)
		if err != nil {
			return day.Date
		}
		return settingsText(tr, "settings_days_month", i18n.TranslationParams{"month": settingsDaysMonth(tr, m), "year": year})
	case day.Kind == models.ChatDayNotes && day.Date == today:
		return settingsText(tr, "settings_days_today")
	}
	return settingsDaysDate(tr, day.Date, today)
}

// settingsDaysToday is today's date by the group's zone, "" when the zone cannot be read: nothing is then
// called today.
func settingsDaysToday(ctx context.Context, chatID int64) string {
	loc, err := chatDaysClock(ctx, chatID)
	if err != nil {
		log.Warnf("[Settings] the zone of chat %d could not be read: %s", chatID, escalationErrClass(err))
		return ""
	}
	return dayDateOf(chatDaysNow(), loc)
}

// settingsDaysShow is text the AI or a member wrote, safe for a message: no bidirectional controls, one line.
func settingsDaysShow(text string) string {
	return html.EscapeString(strings.Join(strings.Fields(memberReqStripBidi(text)), " "))
}

// settingsDaysPager adds the previous and next buttons of a paged screen.
func settingsDaysPager(k *settingsKeyboard, page, pages int, fields func(page int) map[string]string) {
	var row []gotgbot.InlineKeyboardButton
	if page > 1 {
		if b, ok := k.button(settingsText(k.view.Tr, "staff_panel_prev"), fields(page-1)); ok {
			row = append(row, b)
		}
	}
	if page < pages {
		if b, ok := k.button(settingsText(k.view.Tr, "staff_panel_next"), fields(page+1)); ok {
			row = append(row, b)
		}
	}
	k.row(row...)
}

func settingsDaysPageLine(tr *i18n.Translator, body []string, page, pages int) []string {
	if pages <= 1 {
		return body
	}
	return append(body, "", settingsText(tr, "staff_panel_page", i18n.TranslationParams{"page": page, "pages": pages}))
}

// settingsDaysList draws one page of the stored days and months, newest first.
func settingsDaysList(p *settingsPress, page int, notice string) *settingsScreen {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	page = max(page, 1)
	rows, total, err := settingsDaysShown(ctx, p.group.Id, (page-1)*settingsDaysPerPage, settingsDaysPerPage)
	pages := max((total+settingsDaysPerPage-1)/settingsDaysPerPage, 1)
	if err == nil && page > pages {
		page = pages
		rows, _, err = settingsDaysShown(ctx, p.group.Id, (page-1)*settingsDaysPerPage, settingsDaysPerPage)
	}
	if err != nil {
		return settingsDaysFailed(p, "listing the days", err)
	}
	body := []string{settingsText(p.tr, "settings_days_list")}
	if total == 0 {
		body = []string{settingsText(p.tr, "settings_days_none")}
	}
	body = settingsDaysPageLine(p.tr, body, page, pages)
	today := settingsDaysToday(ctx, p.group.Id)
	k := newSettingsKeyboard(p.view())
	for chunk := range slices.Chunk(rows, 2) {
		var row []gotgbot.InlineKeyboardButton
		for _, day := range chunk {
			fields := map[string]string{"a": settingsDaysActOpenDay, "r": strconv.FormatInt(day.ID, 10), "v": "1"}
			if b, ok := k.button(settingsDaysLabel(p.tr, day, today), fields); ok {
				row = append(row, b)
			}
		}
		k.row(row...)
	}
	settingsDaysPager(k, page, pages, func(to int) map[string]string {
		return map[string]string{"a": settingsDaysActList, "v": strconv.Itoa(to)}
	})
	k.navRowBack(false, map[string]string{"a": settingsActOpen, "p": settingsPageDays})
	screen := k.screen(settingsCompose(p.view(), "settings_page_days", body, notice, false))
	return &screen
}

func settingsDaysRunList(p *settingsPress) *settingsScreen {
	page, _ := strconv.Atoi(p.fields["v"])
	return settingsDaysList(p, page, "")
}

// settingsDaysGone answers a button whose row or point is no longer there.
func settingsDaysGone(p *settingsPress) *settingsScreen {
	return settingsDaysList(p, 1, settingsNoticeWarn(settingsText(p.tr, "settings_entries_already_removed")))
}

// settingsDaysListPage is the page of the list that shows the row, 1 when that cannot be read.
func settingsDaysListPage(ctx context.Context, chatID, id int64) int {
	rows, _, err := settingsDaysShown(ctx, chatID, 0, math.MaxInt32)
	if err != nil {
		return 1
	}
	return 1 + max(slices.IndexFunc(rows, func(day daymem.Day) bool { return day.ID == id }), 0)/settingsDaysPerPage
}

// settingsDaysRow draws one stored day or month: its mood and a page of its points.
func settingsDaysRow(p *settingsPress, id int64, page int, notice string) *settingsScreen {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	day, found, err := settingsDaysGet(ctx, p.group.Id, id)
	if err != nil {
		return settingsDaysFailed(p, "reading a day", err)
	}
	if !found {
		return settingsDaysGone(p)
	}
	pages := max((len(day.Points)+settingsDaysPointPage-1)/settingsDaysPointPage, 1)
	page = min(max(page, 1), pages)
	first := (page - 1) * settingsDaysPointPage
	points := day.Points[min(first, len(day.Points)):min(first+settingsDaysPointPage, len(day.Points))]

	body := []string{"<b>" + html.EscapeString(settingsDaysLabel(p.tr, day, settingsDaysToday(ctx, p.group.Id))) + "</b>"}
	if day.Mood != "" {
		body = append(body, settingsText(p.tr, "settings_days_mood", i18n.TranslationParams{"mood": settingsDaysShow(day.Mood)}))
	}
	body = append(body, "")
	k := newSettingsKeyboard(p.view())
	var buttons []gotgbot.InlineKeyboardButton
	for i, point := range points {
		n := strconv.Itoa(first + i + 1)
		body = append(body, n+". "+settingsDaysShow(point.Text))
		if b, ok := k.button("🗑 "+n, map[string]string{"a": settingsDaysActPoint, "r": strconv.FormatInt(point.ID, 10)}); ok {
			buttons = append(buttons, b)
		}
	}
	if len(points) == 0 {
		// A quiet day never had points: saying it has none reads as if somebody deleted them.
		key := "settings_days_no_points"
		if day.Kind == models.ChatDayDay && day.Messages < chatDaysQuiet {
			key = "settings_days_quiet"
		}
		body = append(body, settingsText(p.tr, key))
	} else {
		body = append(body, "", settingsText(p.tr, "settings_days_row_hint"))
	}
	body = settingsDaysPageLine(p.tr, body, page, pages)
	for chunk := range slices.Chunk(buttons, 3) {
		k.row(chunk...)
	}
	row := strconv.FormatInt(day.ID, 10)
	settingsDaysPager(k, page, pages, func(to int) map[string]string {
		return map[string]string{"a": settingsDaysActOpenDay, "r": row, "v": strconv.Itoa(to)}
	})
	deleteKey := "settings_btn_days_delete_day"
	if day.Kind == models.ChatDayMonth {
		deleteKey = "settings_btn_days_delete_month"
	}
	if b, ok := k.button(settingsText(p.tr, deleteKey), map[string]string{"a": settingsDaysActDelete, "r": row}); ok {
		k.row(b)
	}
	k.navRowBack(false, map[string]string{"a": settingsDaysActList, "v": strconv.Itoa(settingsDaysListPage(ctx, p.group.Id, day.ID))})
	screen := k.screen(settingsCompose(p.view(), "settings_page_days", body, notice, false))
	return &screen
}

func settingsDaysRunOpen(p *settingsPress) *settingsScreen {
	id, _ := settingsListParseID(p.fields["r"])
	page, _ := strconv.Atoi(p.fields["v"])
	return settingsDaysRow(p, id, page, "")
}

// settingsDaysRunPoint deletes one point with one tap and draws its day again.
func settingsDaysRunPoint(p *settingsPress) *settingsScreen {
	pointID, _ := settingsListParseID(p.fields["r"])
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	dayID, found, err := settingsDaysPointDay(ctx, p.group.Id, pointID)
	if err != nil {
		return settingsDaysFailed(p, "finding a point", err)
	}
	if !found {
		return settingsDaysGone(p)
	}
	day, found, err := settingsDaysGet(ctx, p.group.Id, dayID)
	if err != nil {
		return settingsDaysFailed(p, "reading a day", err)
	}
	if !found {
		return settingsDaysGone(p)
	}
	page := 1 + max(slices.IndexFunc(day.Points, func(point daymem.Point) bool { return point.ID == pointID }), 0)/settingsDaysPointPage
	deleted, err := settingsDaysDeletePoint(ctx, p.group.Id, pointID)
	if err != nil {
		log.Warnf("[Settings] deleting a point of chat %d failed: %s", p.group.Id, escalationErrClass(err))
		return settingsDaysRow(p, dayID, page, settingsNoticeWarn(settingsText(p.tr, "settings_days_delete_failed")))
	}
	if !deleted {
		return settingsDaysRow(p, dayID, page, settingsNoticeWarn(settingsText(p.tr, "settings_entries_already_removed")))
	}
	settingsDaysLog(p, "settings_days_log_point", func(v logView) string { return settingsDaysLabel(v.Tr, day, "") })
	return settingsDaysRow(p, dayID, page, settingsNoticeOK(settingsText(p.tr, "settings_days_point_deleted")))
}

// settingsDaysAskDelete draws the question before a day or a month is deleted.
func settingsDaysAskDelete(p *settingsPress) *settingsScreen {
	id, _ := settingsListParseID(p.fields["r"])
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	day, found, err := settingsDaysGet(ctx, p.group.Id, id)
	if err != nil {
		return settingsDaysFailed(p, "reading a day", err)
	}
	if !found {
		return settingsDaysGone(p)
	}
	today := settingsDaysToday(ctx, p.group.Id)
	question := settingsText(p.tr, "settings_days_card_day", i18n.TranslationParams{"date": settingsDaysLabel(p.tr, day, today)})
	if day.Date == today && day.Kind != models.ChatDayMonth {
		question = settingsText(p.tr, "settings_days_card_today")
	}
	row := strconv.FormatInt(day.ID, 10)
	k := newSettingsKeyboard(p.view())
	settingsCardRowsTo(k, map[string]string{"a": settingsDaysActDeleteYes, "r": row},
		map[string]string{"a": settingsDaysActOpenDay, "r": row, "v": "1"})
	screen := k.screen(settingsCompose(p.view(), "settings_page_days", []string{question}, "", false))
	return &screen
}

func settingsDaysDeleteYes(p *settingsPress) *settingsScreen {
	if screen, done := settingsDaysExpired(p); done {
		return screen
	}
	id, _ := settingsListParseID(p.fields["r"])
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	day, found, err := settingsDaysGet(ctx, p.group.Id, id)
	if err != nil {
		return settingsDaysFailed(p, "reading a day", err)
	}
	if found {
		found, err = settingsDaysDeleteDay(ctx, p.group.Id, id)
	}
	if err != nil {
		log.Warnf("[Settings] deleting a day of chat %d failed: %s", p.group.Id, escalationErrClass(err))
		return settingsDaysRow(p, id, 1, settingsNoticeWarn(settingsText(p.tr, "settings_days_delete_failed")))
	}
	if !found {
		return settingsDaysGone(p)
	}
	settingsDaysLog(p, "settings_days_log_day", func(v logView) string { return settingsDaysLabel(v.Tr, day, "") })
	return settingsDaysList(p, 1, settingsNoticeOK(settingsText(p.tr, "settings_days_day_deleted")))
}
