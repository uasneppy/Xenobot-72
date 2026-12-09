package modules

import (
	"context"
	"errors"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Avoided phrases screens (page pr, sub-page of Speaking up, Phase 48) are where a group's admins keep the
// short list of phrases the bot must not use in its replies, each with the action taken when a reply holds one
// (cut it out, ask again, or stay silent). Like the media screen they are private only and hidden in a Staff
// Group. ya opens the list, yp starts the typed wait of one phrase (part y, run by the typed-reply door through
// settingsTypedParts), yt cancels that wait, ye opens one entry, ys sets its action and yr deletes it. An entry
// is named in callback data by the 8-hex membermem.NoteHash of its phrase, never by text. The list is read fresh
// on every draw and every write stores the whole list through applyPresenceAvoidPhrases. No log line carries a
// phrase.

const (
	// settingsActPresenceAvoid opens the list (private only).
	settingsActPresenceAvoid = "ya"
	// settingsActPresenceAvoidAdd starts the typed wait of one phrase.
	settingsActPresenceAvoidAdd = "yp"
	// settingsActPresenceAvoidCancel ends the wait (field t, the part y).
	settingsActPresenceAvoidCancel = "yt"
	// settingsActPresenceAvoidEntry opens one entry (field h).
	settingsActPresenceAvoidEntry = "ye"
	// settingsActPresenceAvoidSet sets an entry's action (fields h and v).
	settingsActPresenceAvoidSet = "ys"
	// settingsActPresenceAvoidRemove deletes an entry (field h).
	settingsActPresenceAvoidRemove = "yr"

	// settingsPresencePartAvoid is the typed part of the avoided phrase wait on page pr.
	settingsPresencePartAvoid = "y"
	// settingsAvoidEntriesPerRow is how many entry buttons share a row.
	settingsAvoidEntriesPerRow = 5
	// settingsAvoidShownRunes is how much of a phrase the list shows (the entry screen shows all of it): a
	// phrase of 60 characters that all escape to five keeps 20 lines inside one message.
	settingsAvoidShownRunes = 24
)

// settingsAvoidActions maps the one-letter value of a set press to the stored action and its word key.
var settingsAvoidActions = []struct{ code, action, key string }{
	{"c", presence.AvoidCut, "settings_pv_action_cut"},
	{"r", presence.AvoidRetry, "settings_pv_action_retry"},
	{"s", presence.AvoidSilent, "settings_pv_action_silent"},
}

func settingsAvoidActionOf(code string) (string, bool) {
	for _, a := range settingsAvoidActions {
		if a.code == code {
			return a.action, true
		}
	}
	return "", false
}

func settingsAvoidActionKey(action string) string {
	for _, a := range settingsAvoidActions {
		if a.action == action {
			return a.key
		}
	}
	return settingsAvoidActions[0].key
}

// settingsAvoidHash is the callback name of an entry: the 8-hex hash of its phrase.
func settingsAvoidHash(phrase string) string { return membermem.NoteHash(phrase) }

// settingsAvoidHashValid accepts exactly 8 lower-case hex characters.
func settingsAvoidHashValid(h string) bool {
	if len(h) != 8 {
		return false
	}
	for _, c := range h {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// settingsAvoidShown is the phrase as the list shows it: cut at settingsAvoidShownRunes with an ellipsis.
func settingsAvoidShown(phrase string) string {
	if r := []rune(phrase); len(r) > settingsAvoidShownRunes {
		return string(r[:settingsAvoidShownRunes]) + "…"
	}
	return phrase
}

// settingsAvoidFind is the index of the entry named by hash h, or -1.
func settingsAvoidFind(list []presence.AvoidPhrase, h string) int {
	for i, p := range list {
		if settingsAvoidHash(p.Phrase) == h {
			return i
		}
	}
	return -1
}

// settingsAvoidHas reports whether the list already holds phrase, in any letter case.
func settingsAvoidHas(list []presence.AvoidPhrase, phrase string) bool {
	for _, p := range list {
		if strings.EqualFold(p.Phrase, phrase) {
			return true
		}
	}
	return false
}

// settingsPresenceAvoidActions are the page actions the Speaking up sub-page registers for the avoided phrases.
func settingsPresenceAvoidActions() map[string]settingsPageAction {
	private := func(f map[string]string) bool { return f["c"] != "" }
	withHash := func(f map[string]string) bool { return private(f) && settingsAvoidHashValid(f["h"]) }
	return map[string]settingsPageAction{
		settingsActPresenceAvoid: {
			Right: settingsRightAdmin, Validate: private, Run: settingsPresenceRunAvoid,
		},
		settingsActPresenceAvoidAdd: {
			Right: settingsRightChangeInfo, Validate: private, Run: settingsPresenceRunAvoidAdd,
		},
		settingsActPresenceAvoidCancel: {
			Fields: []string{"t"}, Right: settingsRightAdmin,
			Validate: func(f map[string]string) bool { return private(f) && f["t"] == settingsPresencePartAvoid },
			Run:      settingsPresenceRunAvoidCancel,
		},
		settingsActPresenceAvoidEntry: {
			Fields: []string{"h"}, Right: settingsRightAdmin, Validate: withHash, Run: settingsPresenceRunAvoidEntry,
		},
		settingsActPresenceAvoidSet: {
			Fields: []string{"h", "v"}, Right: settingsRightChangeInfo,
			Validate: func(f map[string]string) bool {
				_, ok := settingsAvoidActionOf(f["v"])
				return withHash(f) && ok
			},
			Run: settingsPresenceRunAvoidSet,
		},
		settingsActPresenceAvoidRemove: {
			Fields: []string{"h"}, Right: settingsRightChangeInfo, Validate: withHash, Run: settingsPresenceRunAvoidRemove,
		},
	}
}

func init() {
	settingsTypedParts[settingsTypedPartKey(settingsPagePresence, settingsPresencePartAvoid)] = settingsTypedPage{
		Part: settingsPresencePartAvoid, CancelCode: settingsActPresenceAvoidCancel, Right: settingsRightChangeInfo,
		Typed: settingsPresenceTypedAvoid, WaitEndedKey: "settings_pv_wait_ended",
	}
}

func settingsAvoidNavRow(k *settingsKeyboard, v settingsView, back string) []gotgbot.InlineKeyboardButton {
	var nav []gotgbot.InlineKeyboardButton
	if b, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{"a": back}); ok {
		nav = append(nav, b)
	}
	if c, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{"a": settingsActClose}); ok {
		nav = append(nav, c)
	}
	return nav
}

// renderSettingsPresenceAvoid draws the list purely from the stored phrases.
func renderSettingsPresenceAvoid(v settingsView, list []presence.AvoidPhrase, notice string) settingsScreen {
	body := []string{settingsText(v.Tr, "settings_pv_intro", i18n.TranslationParams{"max": presence.MaxAvoidPhrases}), ""}
	if len(list) == 0 {
		body = append(body, settingsText(v.Tr, "settings_pv_empty"))
	}
	for i, p := range list {
		body = append(body, settingsText(v.Tr, "settings_pv_item", i18n.TranslationParams{
			"n": i + 1, "phrase": html.EscapeString(settingsAvoidShown(p.Phrase)), "action": settingsText(v.Tr, settingsAvoidActionKey(p.Action)),
		}))
	}
	body = append(body, "", settingsText(v.Tr, "settings_pv_hint"))

	k := newSettingsKeyboard(v)
	var row []gotgbot.InlineKeyboardButton
	for i, p := range list {
		h := settingsAvoidHash(p.Phrase)
		if h == "" {
			k.omitted++
			continue
		}
		if b, ok := k.button(strconv.Itoa(i+1), map[string]string{"a": settingsActPresenceAvoidEntry, "h": h}); ok {
			row = append(row, b)
		}
		if len(row) == settingsAvoidEntriesPerRow {
			k.row(row...)
			row = nil
		}
	}
	k.row(row...)
	if len(list) < presence.MaxAvoidPhrases {
		if add, ok := k.button(settingsText(v.Tr, "settings_btn_pv_add"), map[string]string{"a": settingsActPresenceAvoidAdd}); ok {
			k.row(add)
		}
	}
	k.row(settingsAvoidNavRow(k, v, settingsActPresenceSpeaking)...)
	return k.screen(settingsCompose(v, "settings_pv_title", body, notice, false))
}

// renderSettingsPresenceAvoidEntry draws one entry: its phrase, its action, the three action choices with the
// stored one marked, Delete, Back to the list and Close.
func renderSettingsPresenceAvoidEntry(v settingsView, p presence.AvoidPhrase, notice string) settingsScreen {
	body := []string{
		settingsText(v.Tr, "settings_pv_entry", i18n.TranslationParams{
			"phrase": html.EscapeString(p.Phrase), "action": settingsText(v.Tr, settingsAvoidActionKey(p.Action)),
		}),
		"",
		settingsText(v.Tr, "settings_pv_entry_hint"),
	}
	h := settingsAvoidHash(p.Phrase)
	k := newSettingsKeyboard(v)
	var choices []gotgbot.InlineKeyboardButton
	for _, a := range settingsAvoidActions {
		label := settingsText(v.Tr, a.key)
		if a.action == p.Action {
			label = settingsSelectedPrefix + label
		}
		if b, ok := k.button(label, map[string]string{"a": settingsActPresenceAvoidSet, "h": h, "v": a.code}); ok {
			choices = append(choices, b)
		}
	}
	k.row(choices...)
	if del, ok := k.button(settingsText(v.Tr, "settings_btn_pv_delete"), map[string]string{"a": settingsActPresenceAvoidRemove, "h": h}); ok {
		k.row(del)
	}
	k.row(settingsAvoidNavRow(k, v, settingsActPresenceAvoid)...)
	return k.screen(settingsCompose(v, "settings_pv_title", body, notice, false))
}

// renderSettingsPresenceAvoidPrompt draws the wait prompt: the limits, the wait's end time, the replaced note
// and one Cancel button (a=yt, t=y).
func renderSettingsPresenceAvoidPrompt(v settingsView, until time.Time, replaced bool) settingsScreen {
	body := []string{
		settingsText(v.Tr, "settings_pv_wait", i18n.TranslationParams{
			"min": presence.MinAvoidPhraseRunes, "max": presence.MaxAvoidPhraseRunes,
		}),
		"",
		settingsText(v.Tr, "settings_edit_wait_footer", i18n.TranslationParams{"time": formatChatTime(until, chatClockOf(v.GroupID), "15:04")}),
	}
	if replaced {
		body = append(body, "", settingsText(v.Tr, "settings_edit_replaced_note"))
	}
	k := newSettingsKeyboard(v)
	if cancel, ok := k.button(settingsText(v.Tr, "settings_btn_edit_cancel"), map[string]string{
		"a": settingsActPresenceAvoidCancel, "t": settingsPresencePartAvoid,
	}); ok {
		k.row(cancel)
	}
	return k.screen(settingsCompose(v, "settings_pv_title", body, "", false))
}

// settingsAvoidRead reads the stored phrases fresh; a read error is the cannot-open edit (ok false, answered).
func settingsAvoidRead(p *settingsPress) ([]presence.AvoidPhrase, bool) {
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] the avoided phrases could not be read")
		p.cannotOpen()
		return nil, false
	}
	return stored.AvoidPhraseList(), true
}

func settingsAvoidDrawList(p *settingsPress, notice string) *settingsScreen {
	list, ok := settingsAvoidRead(p)
	if !ok {
		return nil
	}
	screen := renderSettingsPresenceAvoid(p.view(), list, notice)
	return &screen
}

func settingsAvoidDrawEntry(p *settingsPress, list []presence.AvoidPhrase, h, notice string) *settingsScreen {
	i := settingsAvoidFind(list, h)
	if i < 0 {
		screen := renderSettingsPresenceAvoid(p.view(), list, settingsNoticeWarn(settingsText(p.tr, "settings_entries_already_removed")))
		return &screen
	}
	screen := renderSettingsPresenceAvoidEntry(p.view(), list[i], notice)
	return &screen
}

// settingsPresenceRunAvoid opens the list (a private menu, outside a Staff Group).
func settingsPresenceRunAvoid(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	return settingsAvoidDrawList(p, "")
}

// settingsPresenceRunAvoidEntry opens one entry; a hash that no longer names one redraws the list.
func settingsPresenceRunAvoidEntry(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	list, ok := settingsAvoidRead(p)
	if !ok {
		return nil
	}
	return settingsAvoidDrawEntry(p, list, p.fields["h"], "")
}

// settingsPresenceRunAvoidAdd writes the user's one wait for a phrase and edits the menu message into the
// prompt. A full list (a stale Add) writes no wait and redraws the list with settings_pv_refuse_full; without
// Redis, or when the wait cannot be written, it answers settings_edit_unavailable and edits nothing.
func settingsPresenceRunAvoidAdd(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	list, ok := settingsAvoidRead(p)
	if !ok {
		return nil
	}
	if len(list) >= presence.MaxAvoidPhrases {
		screen := renderSettingsPresenceAvoid(p.view(), list, settingsNoticeWarn(settingsText(p.tr, "settings_pv_refuse_full",
			i18n.TranslationParams{"max": presence.MaxAvoidPhrases})))
		return &screen
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	nonce, err := newSettingsInputNonce()
	if err != nil {
		log.Errorf("[Settings] no nonce for a wait: %v", err)
		p.answer(settingsText(p.tr, "settings_edit_unavailable"), true)
		return nil
	}
	until := time.Now().Add(settingsInputTTL)
	previous, err := settingsInputSet(ctx, p.query.From.Id, settingsInputWait{
		GroupID:     p.group.Id,
		Page:        settingsPagePresence,
		Part:        settingsPresencePartAvoid,
		PromptMsgID: p.query.Message.GetMessageId(),
		Nonce:       nonce,
		ExpiresAt:   until,
	})
	if err != nil {
		if !errors.Is(err, errSettingsInputUnavailable) {
			log.Warnf("[Settings] the wait of user %d could not be written: %v", p.query.From.Id, err)
		}
		p.answer(settingsText(p.tr, "settings_edit_unavailable"), true)
		return nil
	}
	replaced := settingsEditWaitReplaced(previous, p.group.Id, settingsPagePresence, settingsPresencePartAvoid)
	screen := renderSettingsPresenceAvoidPrompt(p.view(), until, replaced)
	return &screen
}

// settingsPresenceRunAvoidCancel serves the prompt's Cancel and redraws the list.
func settingsPresenceRunAvoidCancel(p *settingsPress) *settingsScreen {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	outcome, err := settingsInputCancel(ctx, p.query.From.Id, p.group.Id, settingsPagePresence, settingsPresencePartAvoid, p.query.Message.GetMessageId())
	notice := ""
	switch {
	case errors.Is(err, errSettingsInputUnavailable):
		p.answer(settingsText(p.tr, "settings_edit_unavailable"), true)
	case err != nil:
		log.Warnf("[Settings] the wait of user %d could not be cancelled: %v", p.query.From.Id, err)
		p.answer(settingsText(p.tr, "settings_edit_unavailable"), true)
		return nil
	case outcome == settingsInputCancelDeleted:
		notice = settingsNoticeOK(settingsText(p.tr, "settings_edit_cancelled"))
	case outcome == settingsInputCancelExpired:
		p.answer(settingsText(p.tr, "settings_edit_wait_expired"), true)
	default:
		p.answer(settingsText(p.tr, "settings_edit_prompt_stale"), true)
	}
	return settingsAvoidDrawList(p, notice)
}

// settingsAvoidWrite stores list through applyPresenceAvoidPhrases and returns the list read back.
func settingsAvoidWrite(p *settingsPress, list []presence.AvoidPhrase) ([]presence.AvoidPhrase, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	result := applyPresenceAvoidPhrases(ctx, p.group.Id, list, p.query.From.Id)
	if result.Outcome != presenceApplied {
		return nil, false
	}
	if result.Settings != nil {
		return result.Settings.AvoidPhraseList(), true
	}
	return list, true
}

// settingsPresenceRunAvoidSet sets one entry's action. A stored action writes nothing.
func settingsPresenceRunAvoidSet(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	list, ok := settingsAvoidRead(p)
	if !ok {
		return nil
	}
	h := p.fields["h"]
	i := settingsAvoidFind(list, h)
	if i < 0 {
		return settingsAvoidDrawEntry(p, list, h, "")
	}
	action, _ := settingsAvoidActionOf(p.fields["v"])
	if list[i].Action == action {
		return settingsAvoidDrawEntry(p, list, h, "")
	}
	next := append([]presence.AvoidPhrase(nil), list...)
	next[i].Action = action
	stored, ok := settingsAvoidWrite(p, next)
	if !ok {
		return settingsAvoidDrawEntry(p, list, h, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	return settingsAvoidDrawEntry(p, stored, h, "")
}

// settingsPresenceRunAvoidRemove deletes one entry in one tap. A hash that no longer names an entry redraws
// the list with settings_entries_already_removed.
func settingsPresenceRunAvoidRemove(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	list, ok := settingsAvoidRead(p)
	if !ok {
		return nil
	}
	i := settingsAvoidFind(list, p.fields["h"])
	if i < 0 {
		screen := renderSettingsPresenceAvoid(p.view(), list, settingsNoticeWarn(settingsText(p.tr, "settings_entries_already_removed")))
		return &screen
	}
	next := append(append([]presence.AvoidPhrase(nil), list[:i]...), list[i+1:]...)
	stored, ok := settingsAvoidWrite(p, next)
	if !ok {
		screen := renderSettingsPresenceAvoid(p.view(), list, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
		return &screen
	}
	log.Infof("[Settings] user %d removed an avoided phrase of chat %d", p.query.From.Id, p.group.Id)
	screen := renderSettingsPresenceAvoid(p.view(), stored, settingsNoticeOK(settingsText(p.tr, "settings_pv_removed")))
	return &screen
}

// settingsPresenceTypedAvoid is the door's handler of the avoided phrase wait. The text is normalised by the
// repository's own rules; a refused phrase and a duplicate keep the wait. A Staff Group ends it. A list filled
// meanwhile ends it; a failed save gives the claim back and keeps it; a stored phrase (action cut) finishes the
// wait, sends the list as a new message and closes the prompt.
func settingsPresenceTypedAvoid(r *settingsInputReply) {
	if settingsPresenceStaffCheck(r.wait.GroupID) != settingsPresenceFree {
		r.end("common_callback_invalid_request")
		return
	}
	text := strings.TrimSpace(r.msg.GetText())
	if text == "" {
		r.refuse(r.text("settings_edit_refuse_need_text"))
		return
	}
	phrase, err := presence.NormalizeAvoidPhrase(text)
	switch {
	case errors.Is(err, presence.ErrLexicalViolation):
		r.refuse(r.text("settings_pv_refuse_lexical"))
		return
	case err != nil:
		r.refuse(r.text("settings_pv_refuse_length", i18n.TranslationParams{
			"min": presence.MinAvoidPhraseRunes, "max": presence.MaxAvoidPhraseRunes,
		}))
		return
	}
	claim, claimed := r.claimWait()
	if !claimed {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	stored, err := settingsPresenceRead(ctx, r.wait.GroupID)
	if err != nil {
		log.WithField("chat_id", r.wait.GroupID).Warn("[Settings] the avoided phrases could not be read for a typed add")
		r.releaseWait(claim)
		r.refuse(r.text("common_settings_save_failed"))
		return
	}
	list := stored.AvoidPhraseList()
	switch {
	case len(list) >= presence.MaxAvoidPhrases:
		r.finishWait(claim)
		r.plain(r.endText(r.text("settings_pv_refuse_full", i18n.TranslationParams{"max": presence.MaxAvoidPhrases})))
		r.closePrompt()
		return
	case settingsAvoidHas(list, phrase):
		r.releaseWait(claim)
		r.refuse(r.text("settings_pv_refuse_exists"))
		return
	}
	next := append(list, presence.AvoidPhrase{Action: presence.AvoidCut, Phrase: phrase})
	result := applyPresenceAvoidPhrases(ctx, r.wait.GroupID, next, r.user.Id)
	if result.Outcome != presenceApplied {
		r.releaseWait(claim)
		r.refuse(r.text("common_settings_save_failed"))
		return
	}
	r.finishWait(claim)
	log.Infof("[Settings] user %d added an avoided phrase to chat %d", r.user.Id, r.wait.GroupID)
	saved := next
	if result.Settings != nil {
		saved = result.Settings.AvoidPhraseList()
	}
	screen := renderSettingsPresenceAvoid(r.view(), saved, settingsNoticeOK(settingsText(r.tr, "settings_pv_saved")))
	r.send(screen.Text, &screen.Keyboard, false)
	r.closePrompt()
}
