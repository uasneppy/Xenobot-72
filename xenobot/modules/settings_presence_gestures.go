package modules

import (
	"context"
	"maps"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Gestures sub-page (page pr, sub-page pa, Phase 39, P39-20) is where a group's admins switch on the Shows
// Up features: the three reaction commands (translate, remind, highlight), the stickers and GIFs the bot may
// answer with, and the morning and night lines. Like the other Presence sub-pages it is an action of the
// Presence page (private only, hidden in a Staff Group), so it adds no page, Main cell or row to Presence: it
// opens from the second half of the archive row. The six switches are controls that send the absolute target
// (tg only, v 0 or 1), driven from one table, and every write goes through an applyPresence* function.
//
// Turning a switch on is gated: translate needs the owner's Conversations then Message log switches, the
// stickers and GIFs and the two daily lines the owner's Conversations switch, highlight a linked archive, and
// remind nothing. Turning a switch off always works; Remind Off deletes the group's waiting reminders (its
// apply function does that).

const (
	// settingsActPresenceGestures opens the Gestures sub-page on pr (private only).
	settingsActPresenceGestures = "pa"

	// The four switches (tg only, v 0 or 1); daily rituals and weekly digest live on sub-page pi.
	settingsPresenceControlTranslate = "tw"
	settingsPresenceControlRemind    = "rq"
	settingsPresenceControlHighlight = "hg"
	settingsPresenceControlMedia     = "mz"
)

// settingsGesturesMediaList is the page's read of the group's stickers and GIFs, fresh and creating nothing; a
// variable only so a test can count or fail it.
var settingsGesturesMediaList = presence.ListMedia

// settingsGesturesGate is what turning a switch on needs.
type settingsGesturesGate int

const (
	// settingsGesturesGateNone: nothing (remind stores IDs only and calls no provider).
	settingsGesturesGateNone settingsGesturesGate = iota
	// settingsGesturesGateConv: the owner's Conversations switch with a configured provider.
	settingsGesturesGateConv
	// settingsGesturesGateConvLog: Conversations, then the Message log.
	settingsGesturesGateConvLog
	// settingsGesturesGateArchive: a linked Highlights Archive destination.
	settingsGesturesGateArchive
)

// settingsGesturesSwitch is one switch of the sub-page: its control, its body line and button keys, the gate of
// turning it on, how to read it and its apply function.
type settingsGesturesSwitch struct {
	control   string
	lineKey   string
	buttonKey string
	gate      settingsGesturesGate
	read      func(presence.Settings) bool
	apply     func(context.Context, int64, bool, int64) presenceApplyResult
}

// settingsGesturesSwitches is the table the page, its controls and its tests are drawn from, in page order.
func settingsGesturesSwitches() []settingsGesturesSwitch {
	return []settingsGesturesSwitch{
		{settingsPresenceControlTranslate, "settings_pa_translate_line", "settings_btn_pa_translate", settingsGesturesGateConvLog,
			func(s presence.Settings) bool { return s.ReactTranslate }, applyPresenceReactTranslate},
		{settingsPresenceControlRemind, "settings_pa_remind_line", "settings_btn_pa_remind", settingsGesturesGateNone,
			func(s presence.Settings) bool { return s.ReactRemind }, applyPresenceReactRemind},
		{settingsPresenceControlHighlight, "settings_pa_highlight_line", "settings_btn_pa_highlight", settingsGesturesGateArchive,
			func(s presence.Settings) bool { return s.ReactHighlight }, applyPresenceReactHighlight},
		{settingsPresenceControlMedia, "settings_pa_media_line", "settings_btn_pa_media", settingsGesturesGateConv,
			func(s presence.Settings) bool { return s.MediaBanter }, applyPresenceMediaBanter},
	}
}

// settingsGesturesState is what the page draws beside the stored switches: how many stickers and GIFs the group
// holds and whether the owner's switches let the AI parts act.
type settingsGesturesState struct {
	MediaItems   int
	ConvUnlocked bool
	LogUnlocked  bool
}

// settingsPresenceGesturesActions is the page action set the Presence page registers for the sub-page and its
// media screen.
func settingsPresenceGesturesActions() map[string]settingsPageAction {
	actions := map[string]settingsPageAction{
		settingsActPresenceGestures: {
			Right: settingsRightAdmin, Validate: func(f map[string]string) bool { return f["c"] != "" },
			Run: settingsPresenceRunGestures,
		},
	}
	maps.Copy(actions, settingsPresenceMediaActions())
	return actions
}

// settingsPresenceGesturesControls are the four switches, built from the table.
func settingsPresenceGesturesControls() map[string]settingsControl {
	controls := make(map[string]settingsControl)
	for _, sw := range settingsGesturesSwitches() {
		controls[sw.control] = settingsControl{
			Right: settingsRightChangeInfo, Set: settingsPresenceSetGesture(sw),
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		}
	}
	return controls
}

// settingsGesturesInactive is the note keys of the switches that are stored on but cannot act: translate
// without the owner's Conversations and Message log, highlight without an enabled and linked archive, and the
// stickers, GIFs and rituals/digest without Conversations. A setting is never stored and silently ignored.
func settingsGesturesInactive(stored presence.Settings, st settingsGesturesState) []string {
	var notes []string
	if stored.ReactTranslate && (!st.ConvUnlocked || !st.LogUnlocked) {
		notes = append(notes, "settings_pa_inactive_translate")
	}
	if stored.ReactHighlight && (!stored.ArchiveEnabled || stored.ArchiveChatID == 0) {
		notes = append(notes, "settings_pa_inactive_highlight")
	}
	if (stored.MediaBanter || stored.RitualMorning || stored.RitualNight || stored.WeeklyDigest) && !st.ConvUnlocked {
		notes = append(notes, "settings_pa_inactive_ai")
	}
	return notes
}

func settingsGesturesRitualsActiveCount(stored presence.Settings) int {
	n := 0
	for _, on := range []bool{stored.RitualMorning, stored.RitualNight, stored.WeeklyDigest} {
		if on {
			n++
		}
	}
	return n
}

// renderSettingsPresenceGestures draws the sub-page purely from the stored settings and the state.
func renderSettingsPresenceGestures(v settingsView, stored presence.Settings, st settingsGesturesState, notice string) settingsScreen {
	switches := settingsGesturesSwitches()
	body := []string{settingsText(v.Tr, "settings_pa_intro"), ""}
	for _, sw := range switches {
		params := i18n.TranslationParams{"state": settingsStateWord(v.Tr, sw.read(stored))}
		if sw.control == settingsPresenceControlMedia {
			params["count"] = st.MediaItems
		}
		body = append(body, settingsText(v.Tr, sw.lineKey, params))
	}
	ritualsState := settingsText(v.Tr, "settings_state_off_plain")
	if ritualsActive := settingsGesturesRitualsActiveCount(stored); ritualsActive > 0 {
		ritualsState = settingsText(v.Tr, "settings_state_presence_on", i18n.TranslationParams{"n": ritualsActive})
	}
	body = append(body, settingsText(v.Tr, "settings_pa_rituals_line", i18n.TranslationParams{"state": ritualsState}))
	if notes := settingsGesturesInactive(stored, st); len(notes) > 0 {
		body = append(body, "")
		for _, key := range notes {
			body = append(body, settingsText(v.Tr, key))
		}
	}
	body = append(body,
		"", settingsText(v.Tr, "settings_pa_admin_note"),
		"", settingsText(v.Tr, "settings_pa_notice"),
		"", settingsText(v.Tr, "settings_pa_hint"),
	)

	k := newSettingsKeyboard(v)
	for _, sw := range switches {
		on := sw.read(stored)
		label := settingsText(v.Tr, sw.buttonKey, i18n.TranslationParams{"state": settingsStateWord(v.Tr, on)})
		k.row(settingsToggleButton(k, settingsPagePresence, sw.control, label, on)...)
	}
	if manage, ok := k.button(settingsText(v.Tr, "settings_btn_pa_media_list"), map[string]string{"a": settingsActPresenceMedia}); ok {
		k.row(manage)
	}
	if rituals, ok := k.button(settingsText(v.Tr, "settings_btn_pa_rituals"), map[string]string{"a": settingsActPresenceRituals}); ok {
		k.row(rituals)
	}
	var nav []gotgbot.InlineKeyboardButton
	if back, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{
		"a": settingsActOpen, "p": settingsPagePresence,
	}); ok {
		nav = append(nav, back)
	}
	if closeBtn, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{"a": settingsActClose}); ok {
		nav = append(nav, closeBtn)
	}
	k.row(nav...)
	return k.screen(settingsCompose(v, "settings_pa_title", body, notice, false))
}

// settingsGesturesRow is the stored row to draw: the given one, or a fresh read. A read error is the
// cannot-open edit (ok false, already answered).
func settingsGesturesRow(p *settingsPress, stored *presence.Settings) (presence.Settings, bool) {
	if stored != nil {
		return *stored, true
	}
	row, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] the presence setting could not be read for the Gestures page")
		p.cannotOpen()
		return presence.Settings{}, false
	}
	return row, true
}

// settingsGesturesDraw reads the group's stickers and GIFs and draws the page. A read error is the cannot-open
// edit and returns nil. stored is the row to draw, or nil to read it.
func settingsGesturesDraw(p *settingsPress, stored *presence.Settings, notice string) *settingsScreen {
	row, ok := settingsGesturesRow(p, stored)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	items, err := settingsGesturesMediaList(ctx, p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] the stickers and GIFs could not be read for the Gestures page")
		p.cannotOpen()
		return nil
	}
	convUnlocked, logUnlocked := settingsPresenceChatLocksForView(p.group.Id)
	screen := renderSettingsPresenceGestures(p.view(), row, settingsGesturesState{
		MediaItems: len(items), ConvUnlocked: convUnlocked, LogUnlocked: logUnlocked,
	}, notice)
	return &screen
}

// settingsPresenceRunGestures opens the sub-page (a private menu, outside a Staff Group).
func settingsPresenceRunGestures(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	return settingsGesturesDraw(p, nil, "")
}

// settingsGesturesGateOpen judges the gate of turning a switch on. A refusal answers its plain alert; owner
// switches that cannot be read are the cannot-open edit. Both return false with nothing written.
func settingsGesturesGateOpen(p *settingsPress, gate settingsGesturesGate, stored presence.Settings) bool {
	switch gate {
	case settingsGesturesGateNone:
		return true
	case settingsGesturesGateArchive:
		if stored.ArchiveChatID == 0 {
			p.answer(settingsText(p.tr, "settings_ph_need_target"), true)
			return false
		}
		return true
	case settingsGesturesGateConv, settingsGesturesGateConvLog:
	}
	convUnlocked, logUnlocked, err := settingsPresenceChatLocks(p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] conversation lookup failed when enabling a gesture")
		p.cannotOpen()
		return false
	}
	switch {
	case !convUnlocked:
		p.answer(settingsText(p.tr, "settings_ps_need_owner"), true)
		return false
	case gate == settingsGesturesGateConvLog && !logUnlocked:
		p.answer(settingsText(p.tr, "settings_ps_need_log"), true)
		return false
	}
	return true
}

// settingsPresenceSetGesture is the Set of one switch: refuse a group menu and a Staff Group, read the stored
// row fresh, judge the gate when turning on, write only a value that differs from the stored one, then redraw
// from the row the apply function read back.
func settingsPresenceSetGesture(sw settingsGesturesSwitch) func(*settingsPress, string) *settingsScreen {
	return func(p *settingsPress, value string) *settingsScreen {
		if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
			return nil
		}
		on := value == "1"
		stored, ok := settingsGesturesRow(p, nil)
		if !ok {
			return nil
		}
		if on && !settingsGesturesGateOpen(p, sw.gate, stored) {
			return nil
		}
		if sw.read(stored) == on {
			return settingsGesturesDraw(p, &stored, "")
		}
		ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
		defer cancel()
		result := sw.apply(ctx, p.group.Id, on, p.query.From.Id)
		if result.Outcome != presenceApplied {
			return settingsGesturesDraw(p, nil, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
		}
		log.Infof("[Settings] user %d set the %s gesture of chat %d", p.query.From.Id, sw.control, p.group.Id)
		return settingsGesturesDraw(p, result.Settings, "")
	}
}
