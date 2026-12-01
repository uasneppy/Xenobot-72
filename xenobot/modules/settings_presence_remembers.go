package modules

import (
	"context"
	"strconv"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Remembers sub-page (page pr, sub-page pm, Phase 38) is where a group's admins switch on the two things
// the bot may remember about the group: its shared lore and dated follow-ups. Like the Personality and
// Speaking up sub-pages it is an action of the Presence page (private only, hidden in a Staff Group), so it
// adds no page, Main cell or row to Presence; it opens from one full-width row of the Personality page.
// The two switches are controls that send the absolute target (tg only, v 0 or 1). Clear lore is a
// two-tap card: pq asks, pj confirms, and both need the private owner field c in step 1.
//
// Turning lore on needs the owner's Conversations and Message log switches, turning follow-ups on the
// owner's Conversations and Memory switches (the owner x admin double gate of the other presence
// features); turning either off, and Clear, always work. Turning a switch on clears leftovers first (the
// apply functions do that), so data written by a run that outlived an earlier Off never resurfaces.

const (
	// settingsActPresenceRemembers opens the Remembers sub-page on pr (private only).
	settingsActPresenceRemembers = "pm"
	// settingsActPresenceLoreClearAsk draws the Clear lore card.
	settingsActPresenceLoreClearAsk = "pq"
	// settingsActPresenceLoreClearYes is the card's Yes (field e, the expiry minute).
	settingsActPresenceLoreClearYes = "pj"

	// settingsPresenceControlLore and settingsPresenceControlFollowups are the two switches (tg only).
	settingsPresenceControlLore      = "lo"
	settingsPresenceControlFollowups = "fu"
)

// settingsRemembersLoreRead and settingsRemembersFollowupCount are the page's reads of the stored data,
// both fresh and creating nothing; variables only so a test can count or fail them.
var (
	settingsRemembersLoreRead      = grouplore.Get
	settingsRemembersFollowupCount = followup.CountChat
)

// settingsRemembersState is what the page draws beside the stored switches: how much it holds and whether
// each switch can act at all (the owner's switches it depends on).
type settingsRemembersState struct {
	LoreItems         int
	Followups         int64
	LoreUnlocked      bool
	FollowupsUnlocked bool
}

// settingsPresenceRemembersActions is the page action set the Presence page registers for the sub-page.
func settingsPresenceRemembersActions() map[string]settingsPageAction {
	private := func(f map[string]string) bool { return f["c"] != "" }
	return map[string]settingsPageAction{
		settingsActPresenceRemembers: {
			Right: settingsRightAdmin, Validate: private, Run: settingsPresenceRunRemembers,
		},
		settingsActPresenceLoreClearAsk: {
			Right: settingsRightChangeInfo, Validate: private, Run: settingsPresenceRunLoreClearAsk,
		},
		settingsActPresenceLoreClearYes: {
			Fields: []string{"e"}, Right: settingsRightChangeInfo,
			Validate: func(f map[string]string) bool {
				_, ok := settingsCardNumber(f["e"])
				return private(f) && ok
			},
			Run: settingsPresenceRunLoreClearYes,
		},
	}
}

// settingsPresenceRemembersControls are the lore and follow-ups switches.
func settingsPresenceRemembersControls() map[string]settingsControl {
	return map[string]settingsControl{
		settingsPresenceControlLore: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetLore,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
		settingsPresenceControlFollowups: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetFollowups,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
	}
}

// renderSettingsPresenceRemembers draws the sub-page purely from the stored settings and the state.
func renderSettingsPresenceRemembers(v settingsView, stored presence.Settings, st settingsRemembersState, notice string) settingsScreen {
	loreState := settingsStateWord(v.Tr, stored.LoreEnabled)
	followState := settingsStateWord(v.Tr, stored.FollowupsEnabled)
	body := []string{
		settingsText(v.Tr, "settings_pm_intro"),
		"",
		settingsText(v.Tr, "settings_pm_lore_line", i18n.TranslationParams{"state": loreState}),
		settingsText(v.Tr, "settings_pm_followups_line", i18n.TranslationParams{"state": followState}),
		settingsText(v.Tr, "settings_pm_counts", i18n.TranslationParams{
			"lore": strconv.Itoa(st.LoreItems), "followups": strconv.FormatInt(st.Followups, 10),
		}),
	}
	// Say so when a switch cannot act (an owner switch it needs is off), so a setting is never stored and
	// silently ignored.
	if (stored.LoreEnabled && !st.LoreUnlocked) || (stored.FollowupsEnabled && !st.FollowupsUnlocked) ||
		(!st.LoreUnlocked && !st.FollowupsUnlocked) {
		body = append(body, "", settingsText(v.Tr, "settings_pm_inactive_note"))
	}
	body = append(body, "", settingsText(v.Tr, "settings_pm_notice"), "", settingsText(v.Tr, "settings_pm_hint"))

	k := newSettingsKeyboard(v)
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlLore,
		settingsText(v.Tr, "settings_btn_pm_lore", i18n.TranslationParams{"state": loreState}), stored.LoreEnabled)...)
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlFollowups,
		settingsText(v.Tr, "settings_btn_pm_followups", i18n.TranslationParams{"state": followState}), stored.FollowupsEnabled)...)
	if st.LoreItems > 0 {
		if clear, ok := k.button(settingsText(v.Tr, "settings_btn_pm_clear"), map[string]string{"a": settingsActPresenceLoreClearAsk}); ok {
			k.row(clear)
		}
	}
	var nav []gotgbot.InlineKeyboardButton
	if back, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{"a": settingsActPresencePersonality}); ok {
		nav = append(nav, back)
	}
	if closeBtn, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{"a": settingsActClose}); ok {
		nav = append(nav, closeBtn)
	}
	k.row(nav...)
	return k.screen(settingsCompose(v, "settings_pm_title", body, notice, false))
}

// renderSettingsPresenceLoreClearCard draws the Clear lore card: the question, Yes carrying the expiry and
// No back to the sub-page, then the navigation row.
func renderSettingsPresenceLoreClearCard(v settingsView) settingsScreen {
	k := newSettingsKeyboard(v)
	settingsCardRowsTo(k, map[string]string{"a": settingsActPresenceLoreClearYes}, map[string]string{"a": settingsActPresenceRemembers})
	return k.screen(settingsCompose(v, "settings_pm_title", []string{settingsText(v.Tr, "settings_pm_clear_ask")}, "", false))
}

// settingsRemembersViewLocks reports whether each switch can act: lore needs the owner's Conversations and
// Message log, follow-ups Conversations and Memory, each with a configured provider. A transient read error
// degrades to false, false (the page then shows its inactive note); enabling still fails closed.
func settingsRemembersViewLocks(chatID int64) (loreUnlocked, followupsUnlocked bool) {
	if !chatAnyProviderConfigured() {
		return false, false
	}
	conv, err := settingsPresenceReadChat(chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Warn("[Settings] reading conversation state for the Remembers page failed")
		return false, false
	}
	providerOK := chatProviderConfigured(conv.Provider)
	return conv.Enabled && conv.LogEnabled && providerOK, conv.Enabled && conv.MemoriesEnabled && providerOK
}

// settingsRemembersDraw reads the lore and the follow-up count and draws the page. A read error is the
// cannot-open edit and returns nil. stored is the row to draw, or nil to read it.
func settingsRemembersDraw(p *settingsPress, stored *presence.Settings, notice string) *settingsScreen {
	var row presence.Settings
	if stored != nil {
		row = *stored
	} else {
		read, err := settingsPresenceReadSettings(p.group.Id)
		if err != nil {
			log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
			p.cannotOpen()
			return nil
		}
		row = read
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	lore, err := settingsRemembersLoreRead(ctx, p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] the group lore could not be read for the Remembers page")
		p.cannotOpen()
		return nil
	}
	waiting, err := settingsRemembersFollowupCount(ctx, p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] the follow-ups could not be counted for the Remembers page")
		p.cannotOpen()
		return nil
	}
	loreUnlocked, followupsUnlocked := settingsRemembersViewLocks(p.group.Id)
	screen := renderSettingsPresenceRemembers(p.view(), row, settingsRemembersState{
		LoreItems: len(lore.Items), Followups: waiting,
		LoreUnlocked: loreUnlocked, FollowupsUnlocked: followupsUnlocked,
	}, notice)
	return &screen
}

// settingsPresenceRunRemembers opens the sub-page (a private menu, outside a Staff Group).
func settingsPresenceRunRemembers(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	return settingsRemembersDraw(p, nil, "")
}

// settingsRemembersLoreGate judges the owner x admin gate of turning lore on: Conversations first, then the
// Message log. A refusal answers its plain alert; owner switches that cannot be read fail closed.
func settingsRemembersLoreGate(p *settingsPress) bool {
	convUnlocked, logUnlocked, err := settingsPresenceChatLocks(p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] conversation lookup failed when enabling lore")
		p.cannotOpen()
		return false
	}
	switch {
	case !convUnlocked:
		p.answer(settingsText(p.tr, "settings_ps_need_owner"), true)
		return false
	case !logUnlocked:
		p.answer(settingsText(p.tr, "settings_ps_need_log"), true)
		return false
	}
	return true
}

// settingsRemembersFollowupsGate judges the gate of turning follow-ups on: Conversations first, then Memory.
func settingsRemembersFollowupsGate(p *settingsPress) bool {
	if !chatAnyProviderConfigured() {
		p.answer(settingsText(p.tr, "settings_ps_need_owner"), true)
		return false
	}
	conv, err := settingsPresenceReadChat(p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] conversation lookup failed when enabling follow-ups")
		p.cannotOpen()
		return false
	}
	switch {
	case !conv.Enabled || !chatProviderConfigured(conv.Provider):
		p.answer(settingsText(p.tr, "settings_ps_need_owner"), true)
		return false
	case !conv.MemoriesEnabled:
		p.answer(settingsText(p.tr, "settings_pm_need_memories"), true)
		return false
	}
	return true
}

// settingsRemembersSet is the shared body of the two switches: refuse a group menu and a Staff Group, judge
// the owner gate when enabling, then write only a value that differs from the stored one.
func settingsRemembersSet(
	p *settingsPress,
	enabling bool,
	gate func(*settingsPress) bool,
	same func(presence.Settings) bool,
	apply func(context.Context) presenceApplyResult,
) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	if enabling && !gate(p) {
		return nil
	}
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	if same(stored) {
		return settingsRemembersDraw(p, &stored, "")
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	result := apply(ctx)
	if result.Outcome != presenceApplied {
		return settingsRemembersDraw(p, nil, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	return settingsRemembersDraw(p, result.Settings, "")
}

func settingsPresenceSetLore(p *settingsPress, value string) *settingsScreen {
	on := value == "1"
	return settingsRemembersSet(p, on, settingsRemembersLoreGate,
		func(s presence.Settings) bool { return s.LoreEnabled == on },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceLoreEnabled(ctx, p.group.Id, on, p.query.From.Id)
		})
}

func settingsPresenceSetFollowups(p *settingsPress, value string) *settingsScreen {
	on := value == "1"
	return settingsRemembersSet(p, on, settingsRemembersFollowupsGate,
		func(s presence.Settings) bool { return s.FollowupsEnabled == on },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceFollowupsEnabled(ctx, p.group.Id, on, p.query.From.Id)
		})
}

// settingsRemembersStoredLoreCount reads the group's stored lore for the card steps; a read error is the
// cannot-open edit (ok false, already answered).
func settingsRemembersStoredLoreCount(p *settingsPress) (items int, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	lore, err := settingsRemembersLoreRead(ctx, p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] the group lore could not be read for the Clear card")
		p.cannotOpen()
		return 0, false
	}
	return len(lore.Items), true
}

// settingsPresenceRunLoreClearAsk draws the Clear lore card. With no lore stored (a stale press) it draws
// the page and writes nothing.
func settingsPresenceRunLoreClearAsk(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	items, ok := settingsRemembersStoredLoreCount(p)
	if !ok {
		return nil
	}
	if items == 0 {
		return settingsRemembersDraw(p, nil, "")
	}
	screen := renderSettingsPresenceLoreClearCard(p.view())
	return &screen
}

// settingsPresenceRunLoreClearYes clears the lore after the expiry check. An expired Yes clears nothing and
// redraws the page; with no lore stored nothing is written either.
func settingsPresenceRunLoreClearYes(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	expired, valid := settingsCardExpired(p.fields)
	if !valid {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	if expired {
		return settingsRemembersDraw(p, nil, settingsNoticeWarn(settingsText(p.tr, "settings_card_expired")))
	}
	items, ok := settingsRemembersStoredLoreCount(p)
	if !ok {
		return nil
	}
	if items == 0 {
		return settingsRemembersDraw(p, nil, "")
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	if err := chatLoreClearChat(ctx, p.group.Id); err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] clearing the group lore failed")
		return settingsRemembersDraw(p, nil, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	log.Infof("[Settings] user %d cleared the lore of chat %d", p.query.From.Id, p.group.Id)
	return settingsRemembersDraw(p, nil, settingsNoticeOK(settingsText(p.tr, "settings_pm_cleared")))
}
