package modules

import (
	"context"
	"html"
	"strconv"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Remembers sub-page (page pr, sub-page pm, Phase 38) is where a group's admins switch on the things
// the bot may remember about the group: its shared lore, dated follow-ups and (Phase 46, MEM-03) room-life
// memory of what members say in the room. Like the Personality and
// Speaking up sub-pages it is an action of the Presence page (private only, hidden in a Staff Group), so it
// adds no page, Main cell or row to Presence; it opens from one full-width row of the Personality page.
// The three switches are controls that send the absolute target (tg only, v 0 or 1). Clear lore is a
// two-tap card: pq asks, pj confirms, and both need the private owner field c in step 1.
//
// Turning lore on needs the owner's Conversations and Message log switches, turning follow-ups on the
// owner's Conversations and Memory switches, turning room memory on all three (the owner x admin double
// gate of the other presence features); turning any off, and Clear, always work. Turning room memory off
// only stops new captures: the notes already kept stay until the member (or the owner's Memories switch)
// removes them. Turning a switch on clears leftovers first (the
// apply functions do that), so data written by a run that outlived an earlier Off never resurfaces.

const (
	// settingsActPresenceRemembers opens the Remembers sub-page on pr (private only).
	settingsActPresenceRemembers = "pm"
	// settingsActPresenceLoreClearAsk draws the Clear lore card.
	settingsActPresenceLoreClearAsk = "pq"
	// settingsActPresenceLoreClearYes is the card's Yes (field e, the expiry minute).
	settingsActPresenceLoreClearYes = "pj"
	// settingsActPresenceLoreView is the read-only lore list (P38-07, field v, the page); it writes nothing.
	settingsActPresenceLoreView = "pl"

	// settingsPresenceControlLore, settingsPresenceControlSummaries, settingsPresenceControlFollowups,
	// and settingsPresenceControlRoomMemory are the four switches (tg only).
	settingsPresenceControlLore       = "lo"
	settingsPresenceControlSummaries  = "su"
	settingsPresenceControlFollowups  = "fu"
	settingsPresenceControlRoomMemory = "rm"
	// settingsPresenceControlSlang is the Group slang switch (Phase 56, tg only).
	settingsPresenceControlSlang = "gz"

	// settingsLoreViewPerPage is how many lore items the read-only view draws a page.
	settingsLoreViewPerPage = 6
	// settingsLoreViewItemRunes is the longest an item is drawn, in runes; a longer one is cut and ends in an ellipsis.
	settingsLoreViewItemRunes = 100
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
	RoomUnlocked      bool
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
		settingsActPresenceLoreView: {
			Fields: []string{"v"}, Right: settingsRightAdmin,
			Validate: func(f map[string]string) bool {
				_, ok := settingsParseNumber(f["v"], 1)
				return private(f) && ok
			},
			Run: settingsPresenceRunLoreView,
		},
	}
}

// settingsPresenceRemembersControls are the lore, summaries, follow-ups and room memory switches.
func settingsPresenceRemembersControls() map[string]settingsControl {
	return map[string]settingsControl{
		settingsPresenceControlLore: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetLore,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
		settingsPresenceControlSlang: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetSlang,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
		settingsPresenceControlSummaries: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetSummaries,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
		settingsPresenceControlFollowups: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetFollowups,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
		settingsPresenceControlRoomMemory: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetRoomMemory,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
	}
}

// renderSettingsPresenceRemembers draws the sub-page purely from the stored settings and the state.
func renderSettingsPresenceRemembers(v settingsView, stored presence.Settings, st settingsRemembersState, notice string) settingsScreen {
	loreState := settingsStateWord(v.Tr, stored.LoreEnabled)
	summariesState := settingsStateWord(v.Tr, stored.SummariesEnabled)
	followState := settingsStateWord(v.Tr, stored.FollowupsEnabled)
	roomState := settingsStateWord(v.Tr, stored.RoomMemoryEnabled)
	slangState := settingsStateWord(v.Tr, stored.SlangEnabled)
	body := []string{
		settingsText(v.Tr, "settings_pm_intro"),
		"",
		settingsText(v.Tr, "settings_pm_lore_line", i18n.TranslationParams{"state": loreState}),
		settingsText(v.Tr, "settings_pm_line_slang", i18n.TranslationParams{"state": slangState}),
		settingsText(v.Tr, "settings_pm_line_summaries", i18n.TranslationParams{"state": summariesState}),
		settingsText(v.Tr, "settings_pm_followups_line", i18n.TranslationParams{"state": followState}),
		settingsText(v.Tr, "settings_pm_room_line", i18n.TranslationParams{"state": roomState}),
		settingsText(v.Tr, "settings_pm_counts", i18n.TranslationParams{
			"lore": strconv.Itoa(st.LoreItems), "followups": strconv.FormatInt(st.Followups, 10),
		}),
	}
	// Say so when a switch cannot act (an owner switch it needs is off, or Lore under Group slang), so a setting
	// is never stored and silently ignored.
	if (stored.LoreEnabled && !st.LoreUnlocked) || (stored.SummariesEnabled && !st.LoreUnlocked) ||
		(stored.SlangEnabled && (!stored.LoreEnabled || !st.LoreUnlocked)) || (stored.FollowupsEnabled && !st.FollowupsUnlocked) || (stored.RoomMemoryEnabled && !st.RoomUnlocked) ||
		(!st.LoreUnlocked && !st.FollowupsUnlocked) {
		body = append(body, "", settingsText(v.Tr, "settings_pm_inactive_note"))
	}
	body = append(body, "", settingsText(v.Tr, "settings_pm_notice")+" "+settingsText(v.Tr, "settings_pm_notice_slang"), "",
		settingsText(v.Tr, "settings_pm_hint")+" "+settingsText(v.Tr, "settings_pm_hint_summaries")+" "+settingsText(v.Tr, "settings_pm_hint_slang"))

	k := newSettingsKeyboard(v)
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlLore,
		settingsText(v.Tr, "settings_btn_pm_lore", i18n.TranslationParams{"state": loreState}), stored.LoreEnabled)...)
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlSlang,
		settingsText(v.Tr, "settings_btn_pm_slang", i18n.TranslationParams{"state": slangState}), stored.SlangEnabled)...)
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlSummaries,
		settingsText(v.Tr, "settings_btn_pm_summaries", i18n.TranslationParams{"state": summariesState}), stored.SummariesEnabled)...)
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlFollowups,
		settingsText(v.Tr, "settings_btn_pm_followups", i18n.TranslationParams{"state": followState}), stored.FollowupsEnabled)...)
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlRoomMemory,
		settingsText(v.Tr, "settings_btn_pm_room", i18n.TranslationParams{"state": roomState}), stored.RoomMemoryEnabled)...)
	if st.LoreItems > 0 {
		if clear, ok := k.button(settingsText(v.Tr, "settings_btn_pm_clear"), map[string]string{"a": settingsActPresenceLoreClearAsk}); ok {
			k.row(clear)
		}
		// P38-07: the read-only list sits under Clear, only while lore holds items.
		if view, ok := k.button(settingsText(v.Tr, "settings_btn_pm_view"), map[string]string{"a": settingsActPresenceLoreView, "v": "1"}); ok {
			k.row(view)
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

// settingsLoreViewPages is the number of pages of n items (at least one).
func settingsLoreViewPages(n int) int {
	return max(1, (n+settingsLoreViewPerPage-1)/settingsLoreViewPerPage)
}

// settingsLoreViewItem draws one item: cut at settingsLoreViewItemRunes with an ellipsis, and only then
// HTML-escaped, because the text is written by a model from the group's messages.
func settingsLoreViewItem(item string) string {
	if runes := []rune(item); len(runes) > settingsLoreViewItemRunes {
		return html.EscapeString(string(runes[:settingsLoreViewItemRunes])) + "…"
	}
	return html.EscapeString(item)
}

// renderSettingsPresenceLoreView draws one page of the read-only lore list: the intro, the numbered items of
// the page, the page line when there are several pages, Prev and Next, then Back to the sub-page and Close.
// The page is clamped to 1..pages. It is pure and writes nothing.
func renderSettingsPresenceLoreView(v settingsView, items []string, page int) settingsScreen {
	pages := settingsLoreViewPages(len(items))
	page = min(max(page, 1), pages)
	body := []string{settingsText(v.Tr, "settings_pm_view_intro"), ""}
	first := (page - 1) * settingsLoreViewPerPage
	for i := first; i < min(first+settingsLoreViewPerPage, len(items)); i++ {
		body = append(body, strconv.Itoa(i+1)+". "+settingsLoreViewItem(items[i]))
	}
	if pages > 1 {
		body = append(body, "", settingsText(v.Tr, "staff_panel_page", i18n.TranslationParams{"page": page, "pages": pages}))
	}

	k := newSettingsKeyboard(v)
	var pager []gotgbot.InlineKeyboardButton
	if page > 1 {
		if prev, ok := k.button(settingsText(v.Tr, "staff_panel_prev"), map[string]string{"a": settingsActPresenceLoreView, "v": strconv.Itoa(page - 1)}); ok {
			pager = append(pager, prev)
		}
	}
	if page < pages {
		if next, ok := k.button(settingsText(v.Tr, "staff_panel_next"), map[string]string{"a": settingsActPresenceLoreView, "v": strconv.Itoa(page + 1)}); ok {
			pager = append(pager, next)
		}
	}
	k.row(pager...)
	var nav []gotgbot.InlineKeyboardButton
	if back, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{"a": settingsActPresenceRemembers}); ok {
		nav = append(nav, back)
	}
	if closeBtn, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{"a": settingsActClose}); ok {
		nav = append(nav, closeBtn)
	}
	k.row(nav...)
	return k.screen(settingsCompose(v, "settings_pm_title", body, "", false))
}

// renderSettingsPresenceLoreClearCard draws the Clear lore card: the question, Yes carrying the expiry and
// No back to the sub-page, then the navigation row.
func renderSettingsPresenceLoreClearCard(v settingsView) settingsScreen {
	k := newSettingsKeyboard(v)
	settingsCardRowsTo(k, map[string]string{"a": settingsActPresenceLoreClearYes}, map[string]string{"a": settingsActPresenceRemembers})
	return k.screen(settingsCompose(v, "settings_pm_title", []string{settingsText(v.Tr, "settings_pm_clear_ask")}, "", false))
}

// settingsRemembersViewLocks reports whether each switch can act: lore needs the owner's Conversations and
// Message log, follow-ups Conversations and Memory, room memory all three, each with a configured provider. A
// transient read error degrades to false (the page then shows its inactive note); enabling still fails closed.
func settingsRemembersViewLocks(chatID int64) (loreUnlocked, followupsUnlocked, roomUnlocked bool) {
	if !chatAnyProviderConfigured() {
		return false, false, false
	}
	conv, err := settingsPresenceReadChat(chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Warn("[Settings] reading conversation state for the Remembers page failed")
		return false, false, false
	}
	providerOK := chatProviderConfigured(conv.Provider)
	return conv.Enabled && conv.LogEnabled && providerOK, conv.Enabled && conv.MemoriesEnabled && providerOK,
		conv.Enabled && conv.LogEnabled && conv.MemoriesEnabled && providerOK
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
	loreUnlocked, followupsUnlocked, roomUnlocked := settingsRemembersViewLocks(p.group.Id)
	screen := renderSettingsPresenceRemembers(p.view(), row, settingsRemembersState{
		LoreItems: len(lore.Items), Followups: waiting,
		LoreUnlocked: loreUnlocked, FollowupsUnlocked: followupsUnlocked, RoomUnlocked: roomUnlocked,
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

// settingsRemembersRoomGate judges the owner x admin gate of turning room memory on (MEM-03): Conversations
// first, then the Message log, then Memory. A refusal answers its plain alert; owner switches that cannot be
// read fail closed.
func settingsRemembersRoomGate(p *settingsPress) bool {
	if !chatAnyProviderConfigured() {
		p.answer(settingsText(p.tr, "settings_ps_need_owner"), true)
		return false
	}
	conv, err := settingsPresenceReadChat(p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] conversation lookup failed when enabling room memory")
		p.cannotOpen()
		return false
	}
	switch {
	case !conv.Enabled || !chatProviderConfigured(conv.Provider):
		p.answer(settingsText(p.tr, "settings_ps_need_owner"), true)
		return false
	case !conv.LogEnabled:
		p.answer(settingsText(p.tr, "settings_ps_need_log"), true)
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

// settingsRemembersSlangGate judges turning Group slang on: what Lore needs, then Lore itself.
func settingsRemembersSlangGate(p *settingsPress) bool {
	if !settingsRemembersLoreGate(p) {
		return false
	}
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return false
	}
	if !stored.LoreEnabled {
		p.answer(settingsText(p.tr, "settings_pm_need_lore"), true)
		return false
	}
	return true
}

// settingsPresenceSetSlang is the Group slang switch. Off deletes the waiting suggestions.
func settingsPresenceSetSlang(p *settingsPress, value string) *settingsScreen {
	on := value == "1"
	return settingsRemembersSet(p, on, settingsRemembersSlangGate,
		func(s presence.Settings) bool { return s.SlangEnabled == on },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceSlangEnabled(ctx, p.group.Id, on, p.query.From.Id)
		})
}

func settingsPresenceSetSummaries(p *settingsPress, value string) *settingsScreen {
	on := value == "1"
	return settingsRemembersSet(p, on, settingsRemembersLoreGate,
		func(s presence.Settings) bool { return s.SummariesEnabled == on },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceSummariesEnabled(ctx, p.group.Id, on, p.query.From.Id)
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

// settingsPresenceSetRoomMemory is the room memory switch. Off only stops new captures: it deletes no note.
func settingsPresenceSetRoomMemory(p *settingsPress, value string) *settingsScreen {
	on := value == "1"
	return settingsRemembersSet(p, on, settingsRemembersRoomGate,
		func(s presence.Settings) bool { return s.RoomMemoryEnabled == on },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceRoomMemoryEnabled(ctx, p.group.Id, on, p.query.From.Id)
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

// settingsPresenceRunLoreView draws one page of the read-only lore list. The page is clamped, so a press past
// the end shows the last page; with no lore stored (a stale press) it draws the sub-page. It writes nothing.
func settingsPresenceRunLoreView(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	page, _ := settingsParseNumber(p.fields["v"], 1)
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	lore, err := settingsRemembersLoreRead(ctx, p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] the group lore could not be read for the lore list")
		p.cannotOpen()
		return nil
	}
	if len(lore.Items) == 0 {
		return settingsRemembersDraw(p, nil, "")
	}
	screen := renderSettingsPresenceLoreView(p.view(), lore.Items, page)
	return &screen
}
