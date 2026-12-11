package modules

import (
	"context"
	"errors"
	"html"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Speaking up sub-page (page pr, sub-page ps, Phase 37) is where a group's admins set whether the bot
// may speak up unprompted (the chime-in dial: Off, Rare, Sometimes, Often), in what tone, whether it follows
// the group's own message length and casing, the topics it speaks up about and a short character card. Like
// the Personality sub-page it is an action of the Presence page (private only, hidden in a Staff Group), so
// it adds no page, Main cell or row to Presence. The dial, the tone and voice matching are controls that
// send the absolute target; the two typed values reuse the Personality page's edit, clear and cancel
// actions (pw, px, pv) with their own parts, run by the typed-reply door (settingsTypedParts).
//
// Turning the dial or voice matching on needs the owner's Conversations and Message log switches (the same
// owner x admin double gate the other presence features use); turning either off always works. Tone and the
// card are stored whatever the owner has on, and the page says they are inactive while Conversations are off.

const (
	// settingsPresenceControlChime, ...Tone and ...Voice are the page's controls: the dial and the tone
	// (st only, v one digit 0..3) and voice matching (tg only, v 0 or 1).
	settingsPresenceControlChime      = "cn"
	settingsPresenceControlChimeMedia = "cm"
	settingsPresenceControlTone       = "tn"
	settingsPresenceControlVoice      = "vm"

	// settingsActPresenceSpeaking opens the Speaking up sub-page on pr (private only).
	settingsActPresenceSpeaking = "ps"

	// settingsPresencePartChimeTopics and settingsPresencePartCard are the typed parts of the sub-page.
	settingsPresencePartChimeTopics = "h"
	settingsPresencePartCard        = "d"

	// settingsPresenceCardShownRunes is how much of the stored card the page shows.
	settingsPresenceCardShownRunes = 120
)

var settingsPresenceChimeKeys = map[int]string{
	presence.ChimeModeOff:       "settings_ps_chime_off",
	presence.ChimeModeRare:      "settings_ps_chime_rare",
	presence.ChimeModeSometimes: "settings_ps_chime_sometimes",
	presence.ChimeModeOften:     "settings_ps_chime_often",
}

var settingsPresenceToneKeys = map[int]string{
	presence.ToneDeadpan: "settings_ps_tone_deadpan",
	presence.ToneWarm:    "settings_ps_tone_warm",
	presence.TonePlayful: "settings_ps_tone_playful",
	presence.ToneFormal:  "settings_ps_tone_formal",
}

// settingsPresenceSpeakingPart reports whether part is one of the Speaking up page's typed parts.
func settingsPresenceSpeakingPart(part string) bool {
	return part == settingsPresencePartChimeTopics || part == settingsPresencePartCard
}

// settingsPresenceNextCycle is the value a cycle button of the dial or the tone sends: the stored value plus
// one, wrapping from the last (3) to the first (0). A stored value outside 0..3 steps to 0.
func settingsPresenceNextCycle(current int) int {
	if current < 0 || current > 3 {
		return 0
	}
	return (current + 1) % 4
}

// settingsPresenceSpeakingActions is the page action the Presence page registers for the sub-page.
func settingsPresenceSpeakingActions() map[string]settingsPageAction {
	return map[string]settingsPageAction{
		settingsActPresenceSpeaking: {
			Right: settingsRightAdmin, Validate: func(f map[string]string) bool { return f["c"] != "" },
			Run: settingsPresenceRunSpeaking,
		},
	}
}

// settingsPresenceSpeakingControls are the dials, chime-on-images toggle, and voice matching.
func settingsPresenceSpeakingControls() map[string]settingsControl {
	return map[string]settingsControl{
		settingsPresenceControlChime: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetChime,
			Actions: []string{settingsActSet}, Validate: settingsPresenceValidFreq,
		},
		settingsPresenceControlChimeMedia: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetChimeMedia,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
		settingsPresenceControlTone: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetTone,
			Actions: []string{settingsActSet}, Validate: settingsPresenceValidFreq,
		},
		settingsPresenceControlVoice: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetVoice,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
	}
}

func init() {
	typed := func(part string, handler func(*settingsInputReply)) settingsTypedPage {
		return settingsTypedPage{
			Part: part, CancelCode: settingsActPresencePersonalityCancel, Right: settingsRightChangeInfo,
			Typed: handler, WaitEndedKey: "settings_ps_wait_ended",
		}
	}
	settingsTypedParts[settingsTypedPartKey(settingsPagePresence, settingsPresencePartChimeTopics)] =
		typed(settingsPresencePartChimeTopics, settingsPresenceTypedChimeTopics)
	settingsTypedParts[settingsTypedPartKey(settingsPagePresence, settingsPresencePartCard)] =
		typed(settingsPresencePartCard, settingsPresenceTypedCard)
}

// settingsPresenceCardShown is the stored card as the page shows it: escaped and cut, or "not set".
func settingsPresenceCardShown(tr *i18n.Translator, card string) string {
	card = strings.TrimSpace(card)
	if card == "" {
		return settingsText(tr, "settings_pf_none")
	}
	if utf8.RuneCountInString(card) > settingsPresenceCardShownRunes {
		card = string([]rune(card)[:settingsPresenceCardShownRunes]) + "…"
	}
	return html.EscapeString(card)
}

// renderSettingsPresenceSpeaking draws the sub-page purely from the stored settings.
func renderSettingsPresenceSpeaking(v settingsView, stored presence.Settings, convUnlocked, logUnlocked bool, notice string) settingsScreen {
	mode, tone := stored.ChimeMode, stored.Tone
	modeWord := settingsText(v.Tr, settingsPresenceChimeKeys[mode])
	mediaState := settingsStateWord(v.Tr, stored.ChimeMedia)
	toneWord := settingsText(v.Tr, settingsPresenceToneKeys[tone])
	voiceState := settingsStateWord(v.Tr, stored.VoiceMatch)
	body := []string{
		settingsText(v.Tr, "settings_ps_intro"),
		"",
		settingsText(v.Tr, "settings_ps_chime_line", i18n.TranslationParams{"mode": modeWord}),
		settingsText(v.Tr, "settings_ps_media_line", i18n.TranslationParams{"state": mediaState}),
		settingsText(v.Tr, "settings_ps_tone_line", i18n.TranslationParams{"tone": toneWord}),
		settingsText(v.Tr, "settings_ps_voice_line", i18n.TranslationParams{"state": voiceState}),
		settingsPresenceListLine(v.Tr, "settings_ps_topics_line", "topics", stored.ChimeTopicList()),
		settingsText(v.Tr, "settings_ps_card_line", i18n.TranslationParams{"card": settingsPresenceCardShown(v.Tr, stored.CharacterCard)}),
	}
	// Chime-ins, chime on images, and voice matching need both owner switches; tone and the card shape replies only while
	// Conversations are on. Say so, so a setting is never stored and silently ignored.
	if !convUnlocked || !logUnlocked {
		body = append(body, "", settingsText(v.Tr, "settings_ps_inactive_note"))
	}
	body = append(body, "", settingsText(v.Tr, "settings_ps_hint"))

	k := newSettingsKeyboard(v)
	cycle := func(control, labelKey, param, word string, target int) {
		label := settingsText(v.Tr, labelKey, i18n.TranslationParams{param: word})
		if button, ok := k.button(label, map[string]string{
			"a": settingsActSet, "p": settingsPagePresence, "t": control,
			"v": strconv.Itoa(target),
		}); ok {
			k.row(button)
		}
	}
	// Any step of the dial between two live settings is an enabling step and is refused while an owner switch
	// is off, so with one off and the dial still on, the button leads straight to Off: Off always works.
	dialTarget := settingsPresenceNextCycle(mode)
	if (!convUnlocked || !logUnlocked) && mode != presence.ChimeModeOff {
		dialTarget = presence.ChimeModeOff
	}
	cycle(settingsPresenceControlChime, "settings_btn_ps_chime", "mode", modeWord, dialTarget)
	mediaLabel := settingsText(v.Tr, "settings_btn_ps_media", i18n.TranslationParams{"state": mediaState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlChimeMedia, mediaLabel, stored.ChimeMedia)...)
	cycle(settingsPresenceControlTone, "settings_btn_ps_tone", "tone", toneWord, settingsPresenceNextCycle(tone))
	voiceLabel := settingsText(v.Tr, "settings_btn_ps_voice", i18n.TranslationParams{"state": voiceState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlVoice, voiceLabel, stored.VoiceMatch)...)
	listRow := func(part, setKey string) {
		var row []gotgbot.InlineKeyboardButton
		if set, ok := k.button(settingsText(v.Tr, setKey), map[string]string{
			"a": settingsActPresencePersonalityEdit, "t": part,
		}); ok {
			row = append(row, set)
		}
		if clear, ok := k.button(settingsText(v.Tr, "settings_btn_pf_clear"), map[string]string{
			"a": settingsActPresencePersonalityClear, "t": part,
		}); ok {
			row = append(row, clear)
		}
		k.row(row...)
	}
	listRow(settingsPresencePartChimeTopics, "settings_btn_ps_topics")
	listRow(settingsPresencePartCard, "settings_btn_ps_card")
	if open, ok := k.button(settingsText(v.Tr, "settings_btn_pv_open"), map[string]string{"a": settingsActPresenceAvoid}); ok {
		k.row(open)
	}

	var nav []gotgbot.InlineKeyboardButton
	if back, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{
		"a": settingsActPresencePersonality,
	}); ok {
		nav = append(nav, back)
	}
	if closeBtn, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{"a": settingsActClose}); ok {
		nav = append(nav, closeBtn)
	}
	k.row(nav...)
	return k.screen(settingsCompose(v, "settings_ps_title", body, notice, false))
}

// renderSettingsPresenceSpeakingPrompt is the wait prompt of a typed part: the part's instruction with its
// limit, the wait's end time and one Cancel button.
func renderSettingsPresenceSpeakingPrompt(v settingsView, part string, until time.Time, replaced bool) settingsScreen {
	key, params := "settings_ps_wait_topics", i18n.TranslationParams{"max": presence.MaxReactTopics, "runes": presence.MaxTopicRunes}
	if part == settingsPresencePartCard {
		key, params = "settings_ps_wait_card", i18n.TranslationParams{"max": presence.MaxCardRunes}
	}
	body := []string{
		settingsText(v.Tr, key, params),
		"",
		settingsText(v.Tr, "settings_edit_wait_footer", i18n.TranslationParams{"time": formatChatTime(until, chatClockOf(v.GroupID), "15:04")}),
	}
	if replaced {
		body = append(body, "", settingsText(v.Tr, "settings_edit_replaced_note"))
	}
	k := newSettingsKeyboard(v)
	if cancel, ok := k.button(settingsText(v.Tr, "settings_btn_edit_cancel"), map[string]string{
		"a": settingsActPresencePersonalityCancel, "t": part,
	}); ok {
		k.row(cancel)
	}
	return k.screen(settingsCompose(v, "settings_ps_title", body, "", false))
}

func settingsPresenceSpeakingRedraw(p *settingsPress, notice string) *settingsScreen {
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	convUnlocked, logUnlocked := settingsPresenceChatLocksForView(p.group.Id)
	screen := renderSettingsPresenceSpeaking(p.view(), stored, convUnlocked, logUnlocked, notice)
	return &screen
}

func settingsPresenceSpeakingFromResult(p *settingsPress, result presenceApplyResult, okNotice string) *settingsScreen {
	if result.Outcome != presenceApplied {
		return settingsPresenceSpeakingRedraw(p, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	if result.Settings == nil {
		return settingsPresenceSpeakingRedraw(p, okNotice)
	}
	convUnlocked, logUnlocked := settingsPresenceChatLocksForView(p.group.Id)
	screen := renderSettingsPresenceSpeaking(p.view(), *result.Settings, convUnlocked, logUnlocked, okNotice)
	return &screen
}

// settingsPresenceRunSpeaking opens the sub-page (a private menu, outside a Staff Group).
func settingsPresenceRunSpeaking(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	return settingsPresenceSpeakingRedraw(p, "")
}

// settingsPresenceSpeakingUnlocked judges the owner x admin gate of turning the dial or voice matching on:
// Conversations first, then the Message log. A refusal answers its plain alert and writes nothing; owner
// switches that cannot be read fail closed with the cannot-open edit.
func settingsPresenceSpeakingUnlocked(p *settingsPress) bool {
	convUnlocked, logUnlocked, err := settingsPresenceChatLocks(p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] conversation lookup failed when enabling a speaking up setting")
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

// settingsPresenceSpeakingSet is the shared body of the three controls: refuse a group menu and a Staff
// Group, judge the owner gate when enabling, then write only a value that differs from the stored one.
func settingsPresenceSpeakingSet(
	p *settingsPress,
	enabling bool,
	same func(presence.Settings) bool,
	apply func(context.Context) presenceApplyResult,
) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	if enabling && !settingsPresenceSpeakingUnlocked(p) {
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
		screen := renderSettingsPresenceSpeaking(p.view(), stored, convUnlocked, logUnlocked, "")
		return &screen
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	return settingsPresenceSpeakingFromResult(p, apply(ctx), "")
}

func settingsPresenceSetChime(p *settingsPress, value string) *settingsScreen {
	mode, err := strconv.Atoi(value)
	if err != nil {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	return settingsPresenceSpeakingSet(p, mode != presence.ChimeModeOff,
		func(s presence.Settings) bool { return s.ChimeMode == mode },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceChimeMode(ctx, p.group.Id, mode, p.query.From.Id)
		})
}

func settingsPresenceSetChimeMedia(p *settingsPress, value string) *settingsScreen {
	on := value == "1"
	return settingsPresenceSpeakingSet(p, on,
		func(s presence.Settings) bool { return s.ChimeMedia == on },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceChimeMedia(ctx, p.group.Id, on, p.query.From.Id)
		})
}

func settingsPresenceSetTone(p *settingsPress, value string) *settingsScreen {
	tone, err := strconv.Atoi(value)
	if err != nil {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	return settingsPresenceSpeakingSet(p, false,
		func(s presence.Settings) bool { return s.Tone == tone },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceTone(ctx, p.group.Id, tone, p.query.From.Id)
		})
}

func settingsPresenceSetVoice(p *settingsPress, value string) *settingsScreen {
	on := value == "1"
	return settingsPresenceSpeakingSet(p, on,
		func(s presence.Settings) bool { return s.VoiceMatch == on },
		func(ctx context.Context) presenceApplyResult {
			return applyPresenceVoiceMatch(ctx, p.group.Id, on, p.query.From.Id)
		})
}

// settingsPresenceSpeakingEditPrompt is the prompt of a Speaking up part (the Personality page's edit action
// has written the wait already).
func settingsPresenceSpeakingEditPrompt(p *settingsPress, part string, until time.Time, replaced bool) *settingsScreen {
	screen := renderSettingsPresenceSpeakingPrompt(p.view(), part, until, replaced)
	return &screen
}

// settingsPresenceSpeakingClear clears the topics or the card. An empty value writes nothing.
func settingsPresenceSpeakingClear(p *settingsPress, part string) *settingsScreen {
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	empty := stored.CharacterCard == ""
	if part == settingsPresencePartChimeTopics {
		empty = len(stored.ChimeTopicList()) == 0
	}
	if empty {
		return settingsPresenceSpeakingRedraw(p, "")
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	by := p.query.From.Id
	if part == settingsPresencePartChimeTopics {
		return settingsPresenceSpeakingFromResult(p, applyPresenceChimeTopics(ctx, p.group.Id, "", by),
			settingsNoticeOK(settingsText(p.tr, "settings_pf_cleared_topics")))
	}
	return settingsPresenceSpeakingFromResult(p, applyPresenceCharacterCard(ctx, p.group.Id, "", by),
		settingsNoticeOK(settingsText(p.tr, "settings_ps_cleared_card")))
}

// settingsPresenceTypedChimeTopics is the door's handler of the typed chime topics: text only, checked by
// the repository's own normaliser (the reaction topics' rules), a Staff Group refused, then claimed and
// stored through the apply function.
func settingsPresenceTypedChimeTopics(r *settingsInputReply) {
	text := strings.TrimSpace(r.msg.GetText())
	if text == "" {
		r.refuse(r.text("settings_edit_refuse_need_text"))
		return
	}
	list, err := presence.NormalizeTopics(text)
	if err != nil {
		r.refuse(r.text(settingsPresenceRefusalKey(settingsPresencePartTopics, err),
			i18n.TranslationParams{"max": presence.MaxReactTopics, "runes": presence.MaxTopicRunes}))
		return
	}
	if len(list) == 0 {
		r.refuse(r.text("settings_pf_refuse_blank"))
		return
	}
	settingsPresenceTypedSave(r, "settings_pf_saved_topics", func(ctx context.Context) presenceApplyResult {
		return applyPresenceChimeTopics(ctx, r.wait.GroupID, text, r.user.Id)
	})
}

// settingsPresenceTypedCard is the door's handler of the typed character card.
func settingsPresenceTypedCard(r *settingsInputReply) {
	text := strings.TrimSpace(r.msg.GetText())
	if text == "" {
		r.refuse(r.text("settings_edit_refuse_need_text"))
		return
	}
	card, err := presence.NormalizeCharacterCard(text)
	switch {
	case errors.Is(err, presence.ErrListTooLong):
		r.refuse(r.text("settings_ps_refuse_card_long", i18n.TranslationParams{"max": presence.MaxCardRunes}))
		return
	case errors.Is(err, presence.ErrLexicalViolation):
		r.refuse(r.text("settings_pf_refuse_lexical"))
		return
	case err != nil || card == "":
		r.refuse(r.text("settings_pf_refuse_blank"))
		return
	}
	settingsPresenceTypedSave(r, "settings_ps_saved_card", func(ctx context.Context) presenceApplyResult {
		return applyPresenceCharacterCard(ctx, r.wait.GroupID, text, r.user.Id)
	})
}

// settingsPresenceTypedSave runs the part of a typed reply every Speaking up part shares after its own
// check: a Staff Group ends the wait, the wait is claimed, the value stored through its apply function. A
// failed save releases the claim and keeps the wait; a saved value finishes the wait, sends the Speaking up
// page as a new message and closes the prompt.
func settingsPresenceTypedSave(r *settingsInputReply, savedKey string, apply func(context.Context) presenceApplyResult) {
	if settingsPresenceStaffCheck(r.wait.GroupID) != settingsPresenceFree {
		r.end("common_callback_invalid_request")
		return
	}
	claim, claimed := r.claimWait()
	if !claimed {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	result := apply(ctx)
	if result.Outcome != presenceApplied {
		r.releaseWait(claim)
		r.refuse(r.text("common_settings_save_failed"))
		return
	}
	r.finishWait(claim)
	log.Infof("[Settings] user %d typed the %s value for chat %d", r.user.Id, r.wait.Part, r.wait.GroupID)
	stored := presence.Settings{}
	if result.Settings != nil {
		stored = *result.Settings
	} else if read, readErr := settingsPresenceReadSettings(r.wait.GroupID); readErr == nil {
		stored = read
	}
	convUnlocked, logUnlocked := settingsPresenceChatLocksForView(r.wait.GroupID)
	screen := renderSettingsPresenceSpeaking(r.view(), stored, convUnlocked, logUnlocked, settingsNoticeOK(settingsText(r.tr, savedKey)))
	r.send(screen.Text, &screen.Keyboard, false)
	r.closePrompt()
}
