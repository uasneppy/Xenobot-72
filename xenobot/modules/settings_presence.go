package modules

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Presence page (page pr, Phase 31/32, PRES-03/PRES-04/REACT-01) configures admin-controlled
// Interactive Presence reactions (zero-AI Emoji Consensus and 👎 Retraction, plus Owner×Admin
// double-gated Contextual AI Emoji Reactions) strictly separately from Owner-only AI Conversations
// (page p). It is PrivateOnly (a group menu shows settings_pr_group_note with zero DB reads),
// hidden in Staff Groups with fail-closed defense-in-depth on every callback, and all controls
// require live settingsRightChangeInfo.

const (
	// settingsPagePresence is the p value of the Presence page.
	settingsPagePresence = "pr"
	// settingsPresenceControlConsensus is the Emoji Consensus toggle (tg only, v 0 or 1).
	settingsPresenceControlConsensus = "c"
	// settingsPresenceControlThreshold is the Emoji Consensus threshold stepper (st only, v 2..20).
	settingsPresenceControlThreshold = "ct"
	// settingsPresenceControlRetract is the 👎 Retraction toggle (tg only, v 0 or 1).
	settingsPresenceControlRetract = "r"
	// settingsPresenceControlAIReact is the Contextual AI Reactions mode selector (st only, v o/l/m).
	settingsPresenceControlAIReact = "ai"
	// settingsPresenceControlCatSticker is the Cat-Sticker Micro-Triggers toggle (tg only, v 0 or 1).
	settingsPresenceControlCatSticker = "cs"
	// settingsPresenceControlArchiveEnabled is the Highlights Archive enable toggle (tg only, v 0 or 1).
	settingsPresenceControlArchiveEnabled = "ae"
	// settingsPresenceControlArchiveThreshold is the Highlights Archive threshold stepper (st only, v 2..50).
	settingsPresenceControlArchiveThreshold = "ah"
	// settingsPresenceControlArchiveEmoji is the Highlights Archive emoji filter selector (st only, v p/a).
	settingsPresenceControlArchiveEmoji = "ap"
	// settingsPresenceControlArchiveDelivery is the Highlights Archive delivery mode selector (st only, v c/f).
	settingsPresenceControlArchiveDelivery = "ad"
	// settingsPresenceControlAmbient is the Ambient Room Context toggle (tg only, v 0 or 1).
	settingsPresenceControlAmbient = "ax"
	// settingsPresenceControlVocative is the Name Addressing toggle (tg only, v 0 or 1).
	settingsPresenceControlVocative = "ve"
	// settingsPresenceControlPMBrief is the ✍ reaction PM brief toggle (tg only, v 0 or 1).
	settingsPresenceControlPMBrief = "pb"
	// settingsPresenceControlReferendum is the /referendum polls toggle (tg only, v 0 or 1).
	settingsPresenceControlReferendum = "rf"
	// settingsPresenceControlInspect is the /inspect verdicts toggle (tg only, v 0 or 1).
	settingsPresenceControlInspect = "in"
	// settingsPresenceControlActiveFloor is the Active floor detector toggle on sub-page pc (tg only, v 0 or 1).
	settingsPresenceControlActiveFloor = "af"

	// settingsActPresenceHighlights opens the Highlights Archive sub-page on pr (private only).
	settingsActPresenceHighlights = "ph"
	// settingsActPresenceArchiveUnlink unlinks the Highlights Archive destination on ph (private only).
	settingsActPresenceArchiveUnlink = "pu"
	// settingsActPresenceRoom opens the Room & Catch-Up sub-page on pr (private only).
	settingsActPresenceRoom = "pc"
)

// settingsPresenceAIReactCodes maps a segmented button's v code to the stored AI reaction mode.
var settingsPresenceAIReactCodes = map[string]string{
	"o": presence.AIReactModeOff,
	"l": presence.AIReactModeLow,
	"m": presence.AIReactModeMedium,
}

// settingsPresenceAIReactKeys maps each stored AI reaction mode to its short localized label key.
var settingsPresenceAIReactKeys = map[string]string{
	presence.AIReactModeOff:    "settings_btn_pr_ai_off",
	presence.AIReactModeLow:    "settings_btn_pr_ai_low",
	presence.AIReactModeMedium: "settings_btn_pr_ai_medium",
}

// settingsPresenceArchiveEmojiCodes maps a button's v code to the stored Highlights emoji filter.
var settingsPresenceArchiveEmojiCodes = map[string]string{
	"p": presence.ArchiveEmojiModePositive,
	"a": presence.ArchiveEmojiModeAll,
}

// settingsPresenceArchiveEmojiKeys maps each stored Highlights emoji filter to its localized label key.
var settingsPresenceArchiveEmojiKeys = map[string]string{
	presence.ArchiveEmojiModePositive: "settings_btn_ph_filter_pos",
	presence.ArchiveEmojiModeAll:      "settings_btn_ph_filter_all",
}

// settingsPresenceArchiveDeliveryCodes maps a button's v code to the stored Highlights delivery mode.
var settingsPresenceArchiveDeliveryCodes = map[string]string{
	"c": presence.ArchiveDeliveryCopy,
	"f": presence.ArchiveDeliveryForward,
}

// settingsPresenceArchiveDeliveryKeys maps each stored Highlights delivery mode to its localized label key.
var settingsPresenceArchiveDeliveryKeys = map[string]string{
	presence.ArchiveDeliveryCopy:    "settings_btn_ph_del_copy",
	presence.ArchiveDeliveryForward: "settings_btn_ph_del_fwd",
}

func settingsPresenceNormalizeAIReactMode(mode string) string {
	if presence.ValidAIReactMode(mode) {
		return mode
	}
	return presence.AIReactModeOff
}

func settingsPresenceAIReactKey(mode string) string {
	if key, ok := settingsPresenceAIReactKeys[mode]; ok {
		return key
	}
	return settingsPresenceAIReactKeys[presence.AIReactModeOff]
}

func settingsPresenceNormalizeArchiveThreshold(n int) int {
	if presence.ValidArchiveThreshold(n) {
		return n
	}
	return presence.DefaultArchiveThreshold
}

func settingsPresenceNormalizeArchiveEmojiMode(mode string) string {
	if presence.ValidArchiveEmojiMode(mode) {
		return mode
	}
	return presence.ArchiveEmojiModePositive
}

func settingsPresenceArchiveEmojiCode(mode string) string {
	if mode == presence.ArchiveEmojiModeAll {
		return "a"
	}
	return "p"
}

func settingsPresenceArchiveEmojiKey(mode string) string {
	if key, ok := settingsPresenceArchiveEmojiKeys[mode]; ok {
		return key
	}
	return settingsPresenceArchiveEmojiKeys[presence.ArchiveEmojiModePositive]
}

func settingsPresenceNormalizeArchiveDelivery(delivery string) string {
	if presence.ValidArchiveDelivery(delivery) {
		return delivery
	}
	return presence.ArchiveDeliveryCopy
}

func settingsPresenceArchiveDeliveryCode(delivery string) string {
	if delivery == presence.ArchiveDeliveryForward {
		return "f"
	}
	return "c"
}

func settingsPresenceArchiveDeliveryKey(delivery string) string {
	if key, ok := settingsPresenceArchiveDeliveryKeys[delivery]; ok {
		return key
	}
	return settingsPresenceArchiveDeliveryKeys[presence.ArchiveDeliveryCopy]
}

// Test seams for Staff Group checks and fresh Presence/Conversations reads.
var (
	settingsPresenceStaffLookup = staff.GetStaffGroupFresh
	settingsPresenceRead        = presence.GetFresh
	settingsPresenceChatRead    = chatconv.GetFresh
)

var errSettingsPresenceBlocked = errors.New("presence settings page is unavailable for this chat")

func init() {
	private := func(fields map[string]string) bool { return fields["c"] != "" }
	registerSettingsPage(settingsPage{
		Key:            settingsPagePresence,
		Order:          91,
		Icon:           "✨",
		TitleKey:       "settings_page_presence",
		OwnerOnly:      false,
		PrivateOnly:    true,
		PrivateNoteKey: "settings_pr_group_note",
		Hidden:         settingsPresenceHidden,
		MainState:      settingsPresenceMainState,
		Open:           settingsPresenceOpen,
		Controls: settingsPresenceMergeControls(map[string]settingsControl{
			settingsPresenceControlConsensus: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetConsensus,
				Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
			},
			settingsPresenceControlThreshold: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetThreshold,
				Actions: []string{settingsActSet}, Validate: settingsPresenceValidThreshold,
			},
			settingsPresenceControlRetract: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetRetract,
				Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
			},
			settingsPresenceControlAIReact: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetAIReact,
				Actions:  []string{settingsActSet},
				Validate: func(v string) bool { _, ok := settingsPresenceAIReactCodes[v]; return ok },
			},
			settingsPresenceControlCatSticker: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetCatSticker,
				Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
			},
			settingsPresenceControlArchiveEnabled: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetArchiveEnabled,
				Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
			},
			settingsPresenceControlArchiveThreshold: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetArchiveThreshold,
				Actions: []string{settingsActSet}, Validate: settingsPresenceValidArchiveThreshold,
			},
			settingsPresenceControlArchiveEmoji: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetArchiveEmoji,
				Actions:  []string{settingsActSet},
				Validate: func(v string) bool { _, ok := settingsPresenceArchiveEmojiCodes[v]; return ok },
			},
			settingsPresenceControlArchiveDelivery: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetArchiveDelivery,
				Actions:  []string{settingsActSet},
				Validate: func(v string) bool { _, ok := settingsPresenceArchiveDeliveryCodes[v]; return ok },
			},
			settingsPresenceControlAmbient: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetAmbient,
				Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
			},
			settingsPresenceControlVocative: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetVocative,
				Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
			},
			settingsPresenceControlPMBrief: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetPMBrief,
				Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
			},
			settingsPresenceControlReferendum: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetReferendum,
				Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
			},
			settingsPresenceControlInspect: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetInspect,
				Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
			},
			settingsPresenceControlActiveFloor: {
				Right: settingsRightChangeInfo, Set: settingsPresenceSetActiveFloor,
				Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
			},
		}),
		Actions: settingsPresenceMergeActions(map[string]settingsPageAction{
			settingsActPresenceHighlights: {
				Right: settingsRightAdmin, Validate: private, Run: settingsPresenceRunHighlights,
			},
			settingsActPresenceArchiveUnlink: {
				Right: settingsRightChangeInfo, Validate: private, Run: settingsPresenceRunArchiveUnlink,
			},
			settingsActPresenceRoom: {
				Right: settingsRightAdmin, Validate: private, Run: settingsPresenceRunRoom,
			},
		}),
	})
}

// settingsPresenceMergeControls adds the Personality, Speaking up, Remembers, Gestures, Media, Rituals,
// Community & Birthdays and Holidays sub-pages' controls to the page's own.
func settingsPresenceMergeControls(own map[string]settingsControl) map[string]settingsControl {
	maps.Copy(own, settingsPresencePersonalityControls())
	maps.Copy(own, settingsPresenceSpeakingControls())
	maps.Copy(own, settingsPresenceRemembersControls())
	maps.Copy(own, settingsPresenceGesturesControls())
	maps.Copy(own, settingsPresenceMediaControls())
	maps.Copy(own, settingsPresenceRitualsControls())
	maps.Copy(own, settingsPresenceCommunityControls())
	maps.Copy(own, settingsPresenceHolidaysControls())
	return own
}

// settingsPresenceMergeActions adds the Personality, Speaking up, Remembers, Gestures, Rituals, Community &
// Birthdays and Holidays sub-pages' actions to the page's own.
func settingsPresenceMergeActions(own map[string]settingsPageAction) map[string]settingsPageAction {
	maps.Copy(own, settingsPresencePersonalityActions())
	maps.Copy(own, settingsPresenceSpeakingActions())
	maps.Copy(own, settingsPresenceAvoidActions())
	maps.Copy(own, settingsPresenceRemembersActions())
	maps.Copy(own, settingsPresenceGesturesActions())
	maps.Copy(own, settingsPresenceRitualsActions())
	maps.Copy(own, settingsPresenceCommunityActions())
	maps.Copy(own, settingsPresenceHolidaysActions())
	return own
}

// settingsPresenceValidThreshold accepts only canonical base-10 integers in 2..20 (rejecting
// leading zeros, signs, and out-of-range values before any I/O).
func settingsPresenceValidThreshold(v string) bool {
	n, ok := settingsParseNumber(v, 2)
	return ok && strconv.Itoa(n) == v && presence.ValidConsensusThreshold(n)
}

func settingsPresenceClamp(n int) int {
	if n < presence.MinConsensusThreshold {
		return presence.MinConsensusThreshold
	}
	if n > presence.MaxConsensusThreshold {
		return presence.MaxConsensusThreshold
	}
	return n
}

// settingsPresenceValidArchiveThreshold accepts only canonical base-10 integers in 2..50
// (rejecting leading zeros, signs, and out-of-range values before any I/O).
func settingsPresenceValidArchiveThreshold(v string) bool {
	n, ok := settingsParseNumber(v, 2)
	return ok && strconv.Itoa(n) == v && presence.ValidArchiveThreshold(n)
}

func settingsPresenceClampArchive(n int) int {
	if n < presence.MinArchiveThreshold {
		return presence.MinArchiveThreshold
	}
	if n > presence.MaxArchiveThreshold {
		return presence.MaxArchiveThreshold
	}
	return n
}

func settingsPresenceReadSettings(chatID int64) (presence.Settings, error) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	return settingsPresenceRead(ctx, chatID)
}

func settingsPresenceReadChat(chatID int64) (chatconv.Settings, error) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	return settingsPresenceChatRead(ctx, chatID)
}

// settingsPresenceChatLocks reports whether Owner-controlled Conversations (convUnlocked) and
// Message log (logUnlocked) are enabled with a server-configured AI provider for chatID. When the
// server has no AI provider configured it returns false, false, nil with zero database reads.
func settingsPresenceChatLocks(chatID int64) (convUnlocked, logUnlocked bool, err error) {
	if !chatAnyProviderConfigured() {
		return false, false, nil
	}
	conv, err := settingsPresenceReadChat(chatID)
	if err != nil {
		return false, false, err
	}
	providerOK := chatProviderConfigured(conv.Provider)
	return conv.Enabled && providerOK, conv.LogEnabled && providerOK, nil
}

// settingsPresenceChatLocksForView degrades a transient Conversations read error to false, false
// (showing the locked note) when rendering page pr or sub-page pc; enabling AI-backed controls
// still fails closed.
func settingsPresenceChatLocksForView(chatID int64) (bool, bool) {
	convUnlocked, logUnlocked, err := settingsPresenceChatLocks(chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Warn("[Settings] reading conversation state for presence page failed")
		return false, false
	}
	return convUnlocked, logUnlocked
}

// settingsPresenceConvUnlocked reports whether Owner-controlled Conversations is enabled with a
// server-configured AI provider for chatID.
func settingsPresenceConvUnlocked(chatID int64) (bool, error) {
	convUnlocked, _, err := settingsPresenceChatLocks(chatID)
	return convUnlocked, err
}

// settingsPresenceConvUnlockedForView degrades a transient Conversations read error to false
// (showing the locked note) when rendering page pr; enabling AI reactions still fails closed.
func settingsPresenceConvUnlockedForView(chatID int64) bool {
	convUnlocked, _ := settingsPresenceChatLocksForView(chatID)
	return convUnlocked
}

// settingsPresenceHidden is true only for a definite Staff Group row. An unreadable row hides
// nothing here; MainState, Open, and every control fail closed instead.
func settingsPresenceHidden(group *gotgbot.Chat) bool {
	row, err := settingsPresenceStaffLookup(group.Id)
	return err == nil && row != nil
}

type settingsPresenceGate int

const (
	settingsPresenceFree settingsPresenceGate = iota
	settingsPresenceStaff
	settingsPresenceUnreadable
)

func settingsPresenceStaffCheck(chatID int64) settingsPresenceGate {
	row, err := settingsPresenceStaffLookup(chatID)
	switch {
	case err != nil:
		log.Warnf("[Settings] the Staff Group row of chat %d could not be read for the presence page: %v", chatID, err)
		return settingsPresenceUnreadable
	case row != nil:
		return settingsPresenceStaff
	}
	return settingsPresenceFree
}

// settingsPresenceGroupRefused refuses a press from a group menu before any DB read or write.
func settingsPresenceGroupRefused(p *settingsPress) bool {
	if p.private {
		return false
	}
	p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
	return true
}

// settingsPresenceStaffGate enforces fail-closed Staff Group refusal before any read or write.
// A Staff Group receives the generic invalid-request alert (never naming Staff Group); a lookup
// failure edits to cannot-open. Both return blocked=true with nothing written.
func settingsPresenceStaffGate(p *settingsPress) bool {
	switch settingsPresenceStaffCheck(p.group.Id) {
	case settingsPresenceStaff:
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return true
	case settingsPresenceUnreadable:
		p.cannotOpen()
		return true
	case settingsPresenceFree:
	}
	return false
}

// settingsPresenceMainState reports the Main status block summary: Off when all active Presence
// features are off, or "{n} on" when 1..11 features are active (counting AI-backed features only
// when their Owner-controlled Conversations / Message log gates are enabled and configured, and
// Highlights Archive only when enabled with a linked target chat).
func settingsPresenceMainState(_ *gotgbot.Bot, tr *i18n.Translator, group *gotgbot.Chat) (string, bool) {
	if settingsPresenceStaffCheck(group.Id) != settingsPresenceFree {
		return "", false
	}
	stored, err := settingsPresenceReadSettings(group.Id)
	if err != nil {
		return "", false
	}
	active := settingsPresenceCountActive(group.Id, stored)
	if active == 0 {
		return settingsText(tr, "settings_state_off_plain"), true
	}
	return settingsText(tr, "settings_state_presence_on", i18n.TranslationParams{"n": active}), true
}

func settingsPresenceCountFlags(flags ...bool) int {
	n := 0
	for _, on := range flags {
		if on {
			n++
		}
	}
	return n
}

func settingsPresenceActiveLocks(groupID int64, stored presence.Settings, aiReactOn bool) (bool, bool) {
	needsLocks := slices.Contains([]bool{
		aiReactOn,
		stored.AmbientContext,
		stored.ActiveFloor,
		stored.VocativeEnabled,
		stored.PMBriefReact,
		stored.ReferendumEnabled,
		stored.InspectEnabled,
		stored.ChimeMode != presence.ChimeModeOff,
	}, true)
	if !needsLocks {
		return false, false
	}
	convUnlocked, logUnlocked, err := settingsPresenceChatLocks(groupID)
	if err != nil {
		return false, false
	}
	return convUnlocked, logUnlocked
}

func settingsPresenceCountActive(groupID int64, stored presence.Settings) int {
	aiReactOn := settingsPresenceNormalizeAIReactMode(stored.AIReactMode) != presence.AIReactModeOff
	convUnlocked, logUnlocked := settingsPresenceActiveLocks(groupID, stored, aiReactOn)
	active := settingsPresenceCountFlags(
		stored.ConsensusEnabled,
		stored.RetractEnabled,
		stored.CatStickerEnabled,
		stored.ArchiveEnabled && stored.ArchiveChatID != 0,
	)
	if convUnlocked {
		active += settingsPresenceCountFlags(
			aiReactOn,
			stored.ActiveFloor,
			stored.VocativeEnabled,
			stored.ReferendumEnabled,
			stored.InspectEnabled,
		)
	}
	if logUnlocked {
		active += settingsPresenceCountFlags(stored.PMBriefReact)
	}
	if convUnlocked && logUnlocked {
		active += settingsPresenceCountFlags(
			stored.AmbientContext,
			stored.ChimeMode != presence.ChimeModeOff,
		)
	}
	return active
}

// settingsPresenceOpen loads and renders the Presence page in private chats for non-Staff groups.
func settingsPresenceOpen(p *settingsPress, notice string) (settingsScreen, error) {
	if !p.private || settingsPresenceStaffCheck(p.group.Id) != settingsPresenceFree {
		return settingsScreen{}, errSettingsPresenceBlocked
	}
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		return settingsScreen{}, err
	}
	return renderSettingsPresence(p.view(), stored, settingsPresenceConvUnlockedForView(p.group.Id), notice), nil
}

// settingsPresenceAIReactRow renders the 3-button segmented [Off | Low | Medium] selector row,
// prefixing settingsSelectedPrefix onto the currently stored mode.
func settingsPresenceAIReactRow(k *settingsKeyboard, stored string) []gotgbot.InlineKeyboardButton {
	var row []gotgbot.InlineKeyboardButton
	for _, code := range []string{"o", "l", "m"} {
		mode := settingsPresenceAIReactCodes[code]
		label := settingsText(k.view.Tr, settingsPresenceAIReactKeys[mode])
		if mode == stored {
			label = settingsSelectedPrefix + label
		}
		if button, ok := k.button(label, map[string]string{
			"a": settingsActSet, "p": settingsPagePresence, "t": settingsPresenceControlAIReact, "v": code,
		}); ok {
			row = append(row, button)
		}
	}
	return row
}

// settingsPresenceRoomActiveCount counts the stored Room & Catch-Up switches that are enabled.
func settingsPresenceRoomActiveCount(stored presence.Settings) int {
	roomActive := 0
	if stored.AmbientContext {
		roomActive++
	}
	if stored.ActiveFloor {
		roomActive++
	}
	if stored.VocativeEnabled {
		roomActive++
	}
	if stored.PMBriefReact {
		roomActive++
	}
	if stored.ReferendumEnabled {
		roomActive++
	}
	if stored.InspectEnabled {
		roomActive++
	}
	return roomActive
}

// renderSettingsPresence draws the Presence page purely from stored settings with zero DB reads.
func renderSettingsPresence(v settingsView, stored presence.Settings, convUnlocked bool, notice string) settingsScreen {
	consensusState := settingsStateWord(v.Tr, stored.ConsensusEnabled)
	retractState := settingsStateWord(v.Tr, stored.RetractEnabled)
	catState := settingsStateWord(v.Tr, stored.CatStickerEnabled)
	archiveActive := stored.ArchiveEnabled && stored.ArchiveChatID != 0
	archiveState := settingsStateWord(v.Tr, archiveActive)
	threshold := settingsPresenceClamp(stored.ConsensusThreshold)
	aiMode := settingsPresenceNormalizeAIReactMode(stored.AIReactMode)
	aiModeLabel := settingsText(v.Tr, settingsPresenceAIReactKey(aiMode))
	roomActive := settingsPresenceRoomActiveCount(stored)
	roomState := settingsText(v.Tr, "settings_state_off_plain")
	if roomActive > 0 {
		roomState = settingsText(v.Tr, "settings_state_presence_on", i18n.TranslationParams{"n": roomActive})
	}

	body := []string{
		settingsText(v.Tr, "settings_pr_intro"),
		"",
		settingsText(v.Tr, "settings_pr_consensus_line", i18n.TranslationParams{"state": consensusState}),
		settingsText(v.Tr, "settings_pr_threshold_line", i18n.TranslationParams{"count": threshold}),
		settingsText(v.Tr, "settings_pr_retract_line", i18n.TranslationParams{"state": retractState}),
		settingsText(v.Tr, "settings_pr_ai_line", i18n.TranslationParams{"mode": aiModeLabel}),
	}
	if !convUnlocked {
		body = append(body, settingsText(v.Tr, "settings_pr_ai_locked_note"))
	}
	body = append(body,
		settingsText(v.Tr, "settings_pr_cat_line", i18n.TranslationParams{"state": catState}),
		settingsText(v.Tr, "settings_pr_archive_line", i18n.TranslationParams{"state": archiveState}),
		settingsText(v.Tr, "settings_pr_room_line", i18n.TranslationParams{"state": roomState}),
		"",
		settingsText(v.Tr, "settings_pr_hint"),
	)

	k := newSettingsKeyboard(v)
	consensusLabel := settingsText(v.Tr, "settings_btn_pr_consensus", i18n.TranslationParams{"state": consensusState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlConsensus, consensusLabel, stored.ConsensusEnabled)...)
	k.row(settingsStepperRow(
		k,
		settingsPagePresence,
		settingsPresenceControlThreshold,
		threshold,
		[]int{-5, -1, 1, 5},
		settingsPresenceClamp,
		strconv.Itoa(threshold),
	)...)
	retractLabel := settingsText(v.Tr, "settings_btn_pr_retract", i18n.TranslationParams{"state": retractState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlRetract, retractLabel, stored.RetractEnabled)...)
	k.row(settingsPresenceAIReactRow(k, aiMode)...)
	catLabel := settingsText(v.Tr, "settings_btn_pr_cat", i18n.TranslationParams{"state": catState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlCatSticker, catLabel, stored.CatStickerEnabled)...)
	// The archive row is two half-width cells (Phase 39): the Highlights Archive and the Gestures sub-page, so
	// the page keeps its eight rows.
	var archiveRow []gotgbot.InlineKeyboardButton
	if archBtn, ok := k.button(settingsText(v.Tr, "settings_btn_pr_archive"), map[string]string{"a": settingsActPresenceHighlights}); ok {
		archiveRow = append(archiveRow, archBtn)
	}
	if gesturesBtn, ok := k.button(settingsText(v.Tr, "settings_btn_pr_gestures"), map[string]string{"a": settingsActPresenceGestures}); ok {
		archiveRow = append(archiveRow, gesturesBtn)
	}
	k.row(archiveRow...)
	var roomRow []gotgbot.InlineKeyboardButton
	if roomBtn, ok := k.button(settingsText(v.Tr, "settings_btn_pr_room"), map[string]string{"a": settingsActPresenceRoom}); ok {
		roomRow = append(roomRow, roomBtn)
	}
	if personalityBtn, ok := k.button(settingsText(v.Tr, "settings_btn_pr_personality"), map[string]string{"a": settingsActPresencePersonality}); ok {
		roomRow = append(roomRow, personalityBtn)
	}
	k.row(roomRow...)
	k.navRow(false)

	return k.screen(settingsCompose(v, "settings_page_presence", body, notice, false))
}

func settingsPresenceArchiveTargetDisplay(stored presence.Settings) string {
	id := strconv.FormatInt(stored.ArchiveChatID, 10)
	if stored.ArchiveThreadID > 0 {
		return id + "/" + strconv.FormatInt(stored.ArchiveThreadID, 10)
	}
	return id
}

// renderSettingsPresenceArchive draws the Highlights Archive sub-page (action ph on page pr)
// purely from stored settings with zero DB reads.
func renderSettingsPresenceArchive(v settingsView, stored presence.Settings, notice string) settingsScreen {
	archiveActive := stored.ArchiveEnabled && stored.ArchiveChatID != 0
	statusWord := settingsStateWord(v.Tr, archiveActive)
	threshold := settingsPresenceNormalizeArchiveThreshold(stored.ArchiveThreshold)
	emojiMode := settingsPresenceNormalizeArchiveEmojiMode(stored.ArchiveEmojiMode)
	delivery := settingsPresenceNormalizeArchiveDelivery(stored.ArchiveDelivery)

	targetLine := settingsText(v.Tr, "settings_ph_target_none")
	if stored.ArchiveChatID != 0 {
		targetLine = settingsText(v.Tr, "settings_ph_target_linked", i18n.TranslationParams{
			"id": settingsPresenceArchiveTargetDisplay(stored),
		})
	}

	body := []string{
		settingsText(v.Tr, "settings_ph_intro"),
		"",
		settingsText(v.Tr, "settings_ph_status_line", i18n.TranslationParams{"state": statusWord}),
		targetLine,
		settingsText(v.Tr, "settings_ph_threshold_line", i18n.TranslationParams{"count": threshold}),
		settingsText(v.Tr, "settings_ph_filter_line", i18n.TranslationParams{
			"mode": settingsText(v.Tr, settingsPresenceArchiveEmojiKey(emojiMode)),
		}),
		settingsText(v.Tr, "settings_ph_delivery_line", i18n.TranslationParams{
			"mode": settingsText(v.Tr, settingsPresenceArchiveDeliveryKey(delivery)),
		}),
		"",
		settingsText(v.Tr, "settings_ph_hint"),
	}

	k := newSettingsKeyboard(v)
	enabledLabel := settingsText(v.Tr, "settings_btn_ph_enabled", i18n.TranslationParams{"state": statusWord})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlArchiveEnabled, enabledLabel, archiveActive)...)

	archStepper := settingsStepperRow(
		k,
		settingsPagePresence,
		settingsPresenceControlArchiveThreshold,
		threshold,
		[]int{-5, -1, 1, 5},
		settingsPresenceClampArchive,
		strconv.Itoa(threshold),
	)
	if len(archStepper) == 5 {
		if refreshBtn, ok := k.button(strconv.Itoa(threshold), map[string]string{"a": settingsActPresenceHighlights}); ok {
			archStepper[2] = refreshBtn
		}
	}
	k.row(archStepper...)

	k.row(settingsChoiceRow(k, settingsPagePresence, settingsPresenceControlArchiveEmoji, []settingsOption{
		{Value: "p", Label: settingsText(v.Tr, "settings_btn_ph_filter_pos")},
		{Value: "a", Label: settingsText(v.Tr, "settings_btn_ph_filter_all")},
	}, settingsPresenceArchiveEmojiCode(emojiMode))...)

	k.row(settingsChoiceRow(k, settingsPagePresence, settingsPresenceControlArchiveDelivery, []settingsOption{
		{Value: "c", Label: settingsText(v.Tr, "settings_btn_ph_del_copy")},
		{Value: "f", Label: settingsText(v.Tr, "settings_btn_ph_del_fwd")},
	}, settingsPresenceArchiveDeliveryCode(delivery))...)

	if stored.ArchiveChatID != 0 {
		if unlinkBtn, ok := k.button(settingsText(v.Tr, "settings_btn_ph_unlink"), map[string]string{
			"a": settingsActPresenceArchiveUnlink,
		}); ok {
			k.row(unlinkBtn)
		}
	}

	var nav []gotgbot.InlineKeyboardButton
	if backBtn, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{
		"a": settingsActOpen, "p": settingsPagePresence,
	}); ok {
		nav = append(nav, backBtn)
	}
	if closeBtn, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{
		"a": settingsActClose,
	}); ok {
		nav = append(nav, closeBtn)
	}
	k.row(nav...)

	return k.screen(settingsCompose(v, "settings_ph_title", body, notice, false))
}

func settingsPresenceRedraw(p *settingsPress, notice string) *settingsScreen {
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	screen := renderSettingsPresence(p.view(), stored, settingsPresenceConvUnlockedForView(p.group.Id), notice)
	return &screen
}

func settingsPresenceFromResult(p *settingsPress, result presenceApplyResult) *settingsScreen {
	if result.Outcome != presenceApplied {
		return settingsPresenceRedraw(p, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	if result.Settings == nil {
		return settingsPresenceRedraw(p, "")
	}
	screen := renderSettingsPresence(p.view(), *result.Settings, settingsPresenceConvUnlockedForView(p.group.Id), "")
	return &screen
}

func settingsPresenceSetStored(
	p *settingsPress,
	same func(presence.Settings) bool,
	apply func(context.Context) presenceApplyResult,
) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	return settingsPresenceApplyStored(p, same, apply)
}

func settingsPresenceApplyStored(
	p *settingsPress,
	same func(presence.Settings) bool,
	apply func(context.Context) presenceApplyResult,
) *settingsScreen {
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	if same(stored) {
		screen := renderSettingsPresence(p.view(), stored, settingsPresenceConvUnlockedForView(p.group.Id), "")
		return &screen
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	return settingsPresenceFromResult(p, apply(ctx))
}

func settingsPresenceSetConsensus(p *settingsPress, value string) *settingsScreen {
	enabled := value == "1"
	return settingsPresenceSetStored(
		p,
		func(stored presence.Settings) bool { return stored.ConsensusEnabled == enabled },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceConsensusEnabled(ctx, p.group.Id, enabled, p.query.From.Id)
		},
	)
}

func settingsPresenceSetThreshold(p *settingsPress, value string) *settingsScreen {
	if !settingsPresenceValidThreshold(value) {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	threshold, _ := strconv.Atoi(value)
	return settingsPresenceSetStored(
		p,
		func(stored presence.Settings) bool { return stored.ConsensusThreshold == threshold },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceConsensusThreshold(ctx, p.group.Id, threshold, p.query.From.Id)
		},
	)
}

func settingsPresenceSetRetract(p *settingsPress, value string) *settingsScreen {
	enabled := value == "1"
	return settingsPresenceSetStored(
		p,
		func(stored presence.Settings) bool { return stored.RetractEnabled == enabled },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceRetractEnabled(ctx, p.group.Id, enabled, p.query.From.Id)
		},
	)
}

// settingsPresenceSetAIReact enforces Owner×Admin double-gating (PRES-04): enabling Low or Medium
// requires Owner-enabled Conversations with a configured provider (failing closed on DB read error
// and alerting settings_pr_ai_need_owner when locked), whereas setting Off always succeeds so an
// admin can turn AI reactions off even after Conversations is disabled.
func settingsPresenceSetAIReact(p *settingsPress, value string) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	mode, ok := settingsPresenceAIReactCodes[value]
	if !ok {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	if mode != presence.AIReactModeOff {
		unlocked, err := settingsPresenceConvUnlocked(p.group.Id)
		if err != nil {
			log.WithField("chat_id", p.group.Id).Warn("[Settings] conversation lookup failed when enabling presence AI reactions")
			p.cannotOpen()
			return nil
		}
		if !unlocked {
			p.answer(settingsText(p.tr, "settings_pr_ai_need_owner"), true)
			return nil
		}
	}
	return settingsPresenceApplyStored(
		p,
		func(stored presence.Settings) bool {
			return settingsPresenceNormalizeAIReactMode(stored.AIReactMode) == mode
		},
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceAIReactMode(ctx, p.group.Id, mode, p.query.From.Id)
		},
	)
}

func settingsPresenceSetCatSticker(p *settingsPress, value string) *settingsScreen {
	enabled := value == "1"
	return settingsPresenceSetStored(
		p,
		func(stored presence.Settings) bool { return stored.CatStickerEnabled == enabled },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceCatStickerEnabled(ctx, p.group.Id, enabled, p.query.From.Id)
		},
	)
}

func settingsPresenceArchiveRedraw(p *settingsPress, notice string) *settingsScreen {
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	screen := renderSettingsPresenceArchive(p.view(), stored, notice)
	return &screen
}

func settingsPresenceArchiveFromResult(p *settingsPress, result presenceApplyResult, okNotice string) *settingsScreen {
	if result.Outcome != presenceApplied {
		return settingsPresenceArchiveRedraw(p, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	if result.Settings == nil {
		return settingsPresenceArchiveRedraw(p, okNotice)
	}
	screen := renderSettingsPresenceArchive(p.view(), *result.Settings, okNotice)
	return &screen
}

func settingsPresenceSetArchiveStored(
	p *settingsPress,
	same func(presence.Settings) bool,
	apply func(context.Context) presenceApplyResult,
	okNotice string,
) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	return settingsPresenceApplyArchiveStored(p, same, apply, okNotice)
}

func settingsPresenceApplyArchiveStored(
	p *settingsPress,
	same func(presence.Settings) bool,
	apply func(context.Context) presenceApplyResult,
	okNotice string,
) *settingsScreen {
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	if same(stored) {
		screen := renderSettingsPresenceArchive(p.view(), stored, "")
		return &screen
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	return settingsPresenceArchiveFromResult(p, apply(ctx), okNotice)
}

func settingsPresenceRunHighlights(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	return settingsPresenceArchiveRedraw(p, "")
}

func settingsPresenceSetArchiveEnabled(p *settingsPress, value string) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	enabled := value == "1"
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	if enabled && stored.ArchiveChatID == 0 {
		p.answer(settingsText(p.tr, "settings_ph_need_target"), true)
		return nil
	}
	if stored.ArchiveEnabled == enabled {
		screen := renderSettingsPresenceArchive(p.view(), stored, "")
		return &screen
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	res := applyPresenceArchiveEnabled(ctx, p.group.Id, enabled, p.query.From.Id)
	if res.Outcome == presenceInvalidValue {
		p.answer(settingsText(p.tr, "settings_ph_need_target"), true)
		return nil
	}
	return settingsPresenceArchiveFromResult(p, res, "")
}

func settingsPresenceSetArchiveThreshold(p *settingsPress, value string) *settingsScreen {
	if !settingsPresenceValidArchiveThreshold(value) {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	threshold, _ := strconv.Atoi(value)
	return settingsPresenceSetArchiveStored(
		p,
		func(stored presence.Settings) bool {
			return settingsPresenceNormalizeArchiveThreshold(stored.ArchiveThreshold) == threshold
		},
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceArchiveThreshold(ctx, p.group.Id, threshold, p.query.From.Id)
		},
		"",
	)
}

func settingsPresenceSetArchiveCode(
	p *settingsPress,
	value string,
	codes map[string]string,
	current func(presence.Settings) string,
	apply func(context.Context, int64, string, int64) presenceApplyResult,
) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	selected, ok := codes[value]
	if !ok {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	return settingsPresenceApplyArchiveStored(
		p,
		func(stored presence.Settings) bool { return current(stored) == selected },
		func(ctx context.Context) presenceApplyResult {
			return apply(ctx, p.group.Id, selected, p.query.From.Id)
		},
		"",
	)
}

func settingsPresenceSetArchiveEmoji(p *settingsPress, value string) *settingsScreen {
	return settingsPresenceSetArchiveCode(
		p,
		value,
		settingsPresenceArchiveEmojiCodes,
		func(stored presence.Settings) string {
			return settingsPresenceNormalizeArchiveEmojiMode(stored.ArchiveEmojiMode)
		},
		applyPresenceArchiveEmojiMode,
	)
}

func settingsPresenceSetArchiveDelivery(p *settingsPress, value string) *settingsScreen {
	return settingsPresenceSetArchiveCode(
		p,
		value,
		settingsPresenceArchiveDeliveryCodes,
		func(stored presence.Settings) string {
			return settingsPresenceNormalizeArchiveDelivery(stored.ArchiveDelivery)
		},
		applyPresenceArchiveDelivery,
	)
}

func settingsPresenceRunArchiveUnlink(p *settingsPress) *settingsScreen {
	return settingsPresenceSetArchiveStored(
		p,
		func(stored presence.Settings) bool { return stored.ArchiveChatID == 0 },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceClearArchiveTarget(ctx, p.group.Id, p.query.From.Id)
		},
		settingsNoticeOK(settingsText(p.tr, "settings_ph_unlinked")),
	)
}

// renderSettingsPresenceRoomCatchup draws the Room & Catch-Up sub-page (action pc on page pr)
// purely from stored settings with zero DB reads.
func renderSettingsPresenceRoomCatchup(v settingsView, stored presence.Settings, convUnlocked, logUnlocked bool, notice string) settingsScreen {
	ambientState := settingsStateWord(v.Tr, stored.AmbientContext)
	floorState := settingsStateWord(v.Tr, stored.ActiveFloor)
	vocativeState := settingsStateWord(v.Tr, stored.VocativeEnabled)
	pmBriefState := settingsStateWord(v.Tr, stored.PMBriefReact)
	referendumState := settingsStateWord(v.Tr, stored.ReferendumEnabled)
	inspectState := settingsStateWord(v.Tr, stored.InspectEnabled)

	body := []string{
		settingsText(v.Tr, "settings_pc_intro"),
		"",
		settingsText(v.Tr, "settings_pc_ambient_line", i18n.TranslationParams{"state": ambientState}),
		settingsText(v.Tr, "settings_pc_floor_line", i18n.TranslationParams{"state": floorState}),
		settingsText(v.Tr, "settings_pc_vocative_line", i18n.TranslationParams{"state": vocativeState}),
		settingsText(v.Tr, "settings_pc_pmbrief_line", i18n.TranslationParams{"state": pmBriefState}),
		settingsText(v.Tr, "settings_pc_referendum_line", i18n.TranslationParams{"state": referendumState}),
		settingsText(v.Tr, "settings_pc_inspect_line", i18n.TranslationParams{"state": inspectState}),
	}
	if !convUnlocked || !logUnlocked {
		body = append(body, settingsText(v.Tr, "settings_pc_locked_note"))
	}
	body = append(body, "", settingsText(v.Tr, "settings_pc_hint"), "", settingsText(v.Tr, "settings_pc_notice"))

	k := newSettingsKeyboard(v)
	ambientLabel := settingsText(v.Tr, "settings_btn_pc_ambient", i18n.TranslationParams{"state": ambientState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlAmbient, ambientLabel, stored.AmbientContext)...)
	floorLabel := settingsText(v.Tr, "settings_btn_pc_floor", i18n.TranslationParams{"state": floorState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlActiveFloor, floorLabel, stored.ActiveFloor)...)
	vocativeLabel := settingsText(v.Tr, "settings_btn_pc_vocative", i18n.TranslationParams{"state": vocativeState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlVocative, vocativeLabel, stored.VocativeEnabled)...)
	pmBriefLabel := settingsText(v.Tr, "settings_btn_pc_pmbrief", i18n.TranslationParams{"state": pmBriefState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlPMBrief, pmBriefLabel, stored.PMBriefReact)...)
	referendumLabel := settingsText(v.Tr, "settings_btn_pc_referendum", i18n.TranslationParams{"state": referendumState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlReferendum, referendumLabel, stored.ReferendumEnabled)...)
	inspectLabel := settingsText(v.Tr, "settings_btn_pc_inspect", i18n.TranslationParams{"state": inspectState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlInspect, inspectLabel, stored.InspectEnabled)...)
	if communityBtn, ok := k.button(settingsText(v.Tr, "settings_btn_pc_community"), map[string]string{"a": settingsActPresenceCommunity}); ok {
		k.row(communityBtn)
	}

	var nav []gotgbot.InlineKeyboardButton
	if backBtn, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{
		"a": settingsActOpen, "p": settingsPagePresence,
	}); ok {
		nav = append(nav, backBtn)
	}
	if closeBtn, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{
		"a": settingsActClose,
	}); ok {
		nav = append(nav, closeBtn)
	}
	k.row(nav...)

	return k.screen(settingsCompose(v, "settings_pc_title", body, notice, false))
}

func settingsPresenceRoomRedraw(p *settingsPress, notice string) *settingsScreen {
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	convUnlocked, logUnlocked := settingsPresenceChatLocksForView(p.group.Id)
	screen := renderSettingsPresenceRoomCatchup(p.view(), stored, convUnlocked, logUnlocked, notice)
	return &screen
}

func settingsPresenceRoomFromResult(p *settingsPress, result presenceApplyResult) *settingsScreen {
	if result.Outcome != presenceApplied {
		return settingsPresenceRoomRedraw(p, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	if result.Settings == nil {
		return settingsPresenceRoomRedraw(p, "")
	}
	convUnlocked, logUnlocked := settingsPresenceChatLocksForView(p.group.Id)
	screen := renderSettingsPresenceRoomCatchup(p.view(), *result.Settings, convUnlocked, logUnlocked, "")
	return &screen
}

func settingsPresenceRunRoom(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	return settingsPresenceRoomRedraw(p, "")
}

type settingsPresenceRoomGate int

const (
	settingsPresenceNeedConv settingsPresenceRoomGate = iota
	settingsPresenceNeedLog
	settingsPresenceNeedConvAndLog
)

func settingsPresenceSetRoomToggle(
	p *settingsPress,
	value string,
	gate settingsPresenceRoomGate,
	current func(presence.Settings) bool,
	apply func(context.Context, bool) presenceApplyResult,
) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	enabled := value == "1"
	if enabled {
		convUnlocked, logUnlocked, err := settingsPresenceChatLocks(p.group.Id)
		if err != nil {
			log.WithField("chat_id", p.group.Id).Warn("[Settings] conversation lookup failed when enabling presence room setting")
			p.cannotOpen()
			return nil
		}
		switch gate {
		case settingsPresenceNeedConvAndLog:
			if !convUnlocked || !logUnlocked {
				p.answer(settingsText(p.tr, "settings_pc_need_owner_conv_log"), true)
				return nil
			}
		case settingsPresenceNeedConv:
			if !convUnlocked {
				p.answer(settingsText(p.tr, "settings_pr_ai_need_owner"), true)
				return nil
			}
		case settingsPresenceNeedLog:
			if !logUnlocked {
				p.answer(settingsText(p.tr, "settings_pc_need_owner_log"), true)
				return nil
			}
		}
	}
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	if current(stored) == enabled {
		convUnlocked, logUnlocked := settingsPresenceChatLocksForView(p.group.Id)
		screen := renderSettingsPresenceRoomCatchup(p.view(), stored, convUnlocked, logUnlocked, "")
		return &screen
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	return settingsPresenceRoomFromResult(p, apply(ctx, enabled))
}

func settingsPresenceSetAmbient(p *settingsPress, value string) *settingsScreen {
	return settingsPresenceSetRoomToggle(
		p, value, settingsPresenceNeedConvAndLog,
		func(s presence.Settings) bool { return s.AmbientContext },
		func(ctx context.Context, enabled bool) presenceApplyResult {
			return applyPresenceAmbientContext(ctx, p.group.Id, enabled, p.query.From.Id)
		},
	)
}

func settingsPresenceSetActiveFloor(p *settingsPress, value string) *settingsScreen {
	return settingsPresenceSetRoomToggle(
		p, value, settingsPresenceNeedConv,
		func(s presence.Settings) bool { return s.ActiveFloor },
		func(ctx context.Context, enabled bool) presenceApplyResult {
			return applyPresenceActiveFloor(ctx, p.group.Id, enabled, p.query.From.Id)
		},
	)
}

func settingsPresenceSetVocative(p *settingsPress, value string) *settingsScreen {
	return settingsPresenceSetRoomToggle(
		p, value, settingsPresenceNeedConv,
		func(s presence.Settings) bool { return s.VocativeEnabled },
		func(ctx context.Context, enabled bool) presenceApplyResult {
			return applyPresenceVocativeEnabled(ctx, p.group.Id, enabled, p.query.From.Id)
		},
	)
}

func settingsPresenceSetPMBrief(p *settingsPress, value string) *settingsScreen {
	return settingsPresenceSetRoomToggle(
		p, value, settingsPresenceNeedLog,
		func(s presence.Settings) bool { return s.PMBriefReact },
		func(ctx context.Context, enabled bool) presenceApplyResult {
			return applyPresencePMBriefReact(ctx, p.group.Id, enabled, p.query.From.Id)
		},
	)
}

func settingsPresenceSetReferendum(p *settingsPress, value string) *settingsScreen {
	return settingsPresenceSetRoomToggle(
		p, value, settingsPresenceNeedConv,
		func(s presence.Settings) bool { return s.ReferendumEnabled },
		func(ctx context.Context, enabled bool) presenceApplyResult {
			return applyPresenceReferendumEnabled(ctx, p.group.Id, enabled, p.query.From.Id)
		},
	)
}

func settingsPresenceSetInspect(p *settingsPress, value string) *settingsScreen {
	return settingsPresenceSetRoomToggle(
		p, value, settingsPresenceNeedConv,
		func(s presence.Settings) bool { return s.InspectEnabled },
		func(ctx context.Context, enabled bool) presenceApplyResult {
			return applyPresenceInspectEnabled(ctx, p.group.Id, enabled, p.query.From.Id)
		},
	)
}
