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

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// The media screen of the Gestures sub-page (page pr, Phase 39, P39-10, P39-20) is where a group's admins keep
// the short list of stickers and GIFs the bot may answer with. Like the sub-page it is private only and hidden
// in a Staff Group. pe opens it, pd starts the typed wait of one sticker or GIF (part g, run by the typed-reply
// door through settingsTypedParts), pz cancels that wait and pn deletes one item by its row ID, scoped to the
// group. The list is read fresh on every draw and never cached; no log line carries a file ID.

const (
	// settingsActPresenceMedia opens the media screen (private only).
	settingsActPresenceMedia = "pe"
	// settingsActPresenceMediaAdd starts the typed wait of one sticker or GIF.
	settingsActPresenceMediaAdd = "pd"
	// settingsActPresenceMediaCancel ends the wait (field t, the part g).
	settingsActPresenceMediaCancel = "pz"
	// settingsActPresenceMediaRemove deletes one item (field r, its row ID).
	settingsActPresenceMediaRemove = "pn"
	// settingsActPresenceMediaMood sets or clears the mood tag on one media item (fields k, v).
	settingsActPresenceMediaMood = "pp"
	// settingsPresenceControlChimeMediaDrop toggles chiming on member sticker/GIF drops (tg only, v 0 or 1).
	settingsPresenceControlChimeMediaDrop = "md"

	// settingsPresencePartMedia is the typed part of the media wait on page pr.
	settingsPresencePartMedia = "g"
	// settingsMediaDeletePerRow is how many delete buttons share a row.
	settingsMediaDeletePerRow = 5
)

type settingsMediaMoodOption struct {
	code  string
	icon  string
	label string
}

var settingsMediaMoodOptions = []settingsMediaMoodOption{
	{code: "l", icon: "😂", label: banterMoodLaugh},
	{code: "o", icon: "❤️", label: banterMoodLove},
	{code: "f", icon: "🔥", label: banterMoodHype},
	{code: "a", icon: "👏", label: banterMoodApplause},
	{code: "s", icon: "😭", label: banterMoodSad},
	{code: "-", icon: "➖", label: ""},
}

func settingsMediaMoodLabel(code string) (string, bool) {
	for _, opt := range settingsMediaMoodOptions {
		if opt.code == code {
			return opt.label, true
		}
	}
	return "", false
}

func settingsMediaMoodDisplay(label string) (string, bool) {
	for _, opt := range settingsMediaMoodOptions {
		if opt.label != "" && opt.label == label {
			return opt.icon + " " + opt.label, true
		}
	}
	return "", false
}

// settingsMediaAdd, settingsMediaDelete and settingsMediaSetLabel are the screen's writes; variables only so a test can fail them.
var (
	settingsMediaAdd      = presence.AddMedia
	settingsMediaDelete   = presence.DeleteMediaByID
	settingsMediaSetLabel = presence.SetMediaLabel
)

// settingsPresenceMediaControls returns the Chime media drops toggle registered on page pr.
func settingsPresenceMediaControls() map[string]settingsControl {
	return map[string]settingsControl{
		settingsPresenceControlChimeMediaDrop: {
			Right: settingsRightChangeInfo, Set: settingsPresenceSetChimeMediaDrop,
			Actions: []string{settingsActToggle}, Validate: settingsEditSwitchValue,
		},
	}
}

// settingsPresenceMediaActions are the page actions the Gestures sub-page registers for the media screen.
func settingsPresenceMediaActions() map[string]settingsPageAction {
	private := func(f map[string]string) bool { return f["c"] != "" }
	return map[string]settingsPageAction{
		settingsActPresenceMedia: {
			Right: settingsRightAdmin, Validate: private, Run: settingsPresenceRunMedia,
		},
		settingsActPresenceMediaAdd: {
			Right: settingsRightChangeInfo, Validate: private, Run: settingsPresenceRunMediaAdd,
		},
		settingsActPresenceMediaCancel: {
			Fields: []string{"t"}, Right: settingsRightAdmin,
			Validate: func(f map[string]string) bool { return private(f) && f["t"] == settingsPresencePartMedia },
			Run:      settingsPresenceRunMediaCancel,
		},
		settingsActPresenceMediaRemove: {
			Fields: []string{"r"}, Right: settingsRightChangeInfo,
			Validate: func(f map[string]string) bool {
				_, ok := settingsListParseID(f["r"])
				return private(f) && ok
			},
			Run: settingsPresenceRunMediaRemove,
		},
		settingsActPresenceMediaMood: {
			Fields: []string{"k", "v"}, Right: settingsRightChangeInfo,
			Validate: func(f map[string]string) bool {
				_, okID := settingsListParseID(f["k"])
				_, okMood := settingsMediaMoodLabel(f["v"])
				return private(f) && okID && okMood
			},
			Run: settingsPresenceRunMediaMood,
		},
	}
}

func init() {
	settingsTypedParts[settingsTypedPartKey(settingsPagePresence, settingsPresencePartMedia)] = settingsTypedPage{
		Part: settingsPresencePartMedia, CancelCode: settingsActPresenceMediaCancel, Right: settingsRightChangeInfo,
		Typed: settingsPresenceTypedMedia, WaitEndedKey: "settings_pa_wait_ended",
	}
}

func settingsMediaItemLine(v settingsView, idx int, item models.ChatPresenceMedia) string {
	n := idx + 1
	moodShown, isMood := settingsMediaMoodDisplay(item.Label)
	if item.Kind == presence.MediaKindSticker {
		if isMood {
			return strings.TrimSpace(settingsText(v.Tr, "settings_pe_item_sticker_mood", i18n.TranslationParams{
				"n": n, "mood": moodShown,
			}))
		}
		return strings.TrimSpace(settingsText(v.Tr, "settings_pe_item_sticker", i18n.TranslationParams{
			"n": n, "emoji": html.EscapeString(item.Label),
		}))
	}
	if isMood {
		return strings.TrimSpace(settingsText(v.Tr, "settings_pe_item_gif_mood", i18n.TranslationParams{
			"n": n, "mood": moodShown,
		}))
	}
	return strings.TrimSpace(settingsText(v.Tr, "settings_pe_item_gif", i18n.TranslationParams{"n": n}))
}

// renderSettingsPresenceMedia draws the media screen purely from the stored items and ChimeMediaDrop setting:
// intro, Chime media drops line, one numbered line per item or empty line, md toggle, Add while room remains,
// one compact mood bar targeting the newest item when items exist, delete buttons 5 to a row, and Back/Close.
func renderSettingsPresenceMedia(v settingsView, items []models.ChatPresenceMedia, chimeMediaDrop bool, notice string) settingsScreen {
	dropState := settingsStateWord(v.Tr, chimeMediaDrop)
	body := []string{
		settingsText(v.Tr, "settings_pe_intro", i18n.TranslationParams{"max": presence.MaxMedia}),
		"",
		settingsText(v.Tr, "settings_pe_drop_line", i18n.TranslationParams{"state": dropState}),
		"",
	}
	if len(items) == 0 {
		body = append(body, settingsText(v.Tr, "settings_pe_empty"))
	}
	for i, item := range items {
		body = append(body, settingsMediaItemLine(v, i, item))
	}

	k := newSettingsKeyboard(v)
	dropLabel := settingsText(v.Tr, "settings_btn_pe_drop", i18n.TranslationParams{"state": dropState})
	k.row(settingsToggleButton(k, settingsPagePresence, settingsPresenceControlChimeMediaDrop, dropLabel, chimeMediaDrop)...)
	if len(items) < presence.MaxMedia {
		if add, ok := k.button(settingsText(v.Tr, "settings_btn_pe_add"), map[string]string{"a": settingsActPresenceMediaAdd}); ok {
			k.row(add)
		}
	}
	if len(items) > 0 {
		latest := items[len(items)-1]
		latestID := strconv.FormatInt(latest.ID, 10)
		if len(latestID) > settingsListIDMaxDigits {
			log.Errorf("[Settings] mood bar skipped: the newest row ID has %d digits", len(latestID))
			k.omitted++
		} else {
			var moodRow []gotgbot.InlineKeyboardButton
			for _, opt := range settingsMediaMoodOptions {
				label := opt.icon
				if opt.label != "" && latest.Label == opt.label {
					label = settingsSelectedPrefix + label
				}
				if btn, ok := k.button(label, map[string]string{
					"a": settingsActPresenceMediaMood, "k": latestID, "v": opt.code,
				}); ok {
					moodRow = append(moodRow, btn)
				}
			}
			k.row(moodRow...)
		}
	}
	var row []gotgbot.InlineKeyboardButton
	for i, item := range items {
		id := strconv.FormatInt(item.ID, 10)
		if len(id) > settingsListIDMaxDigits {
			log.Errorf("[Settings] delete button of a sticker or GIF skipped: the row ID has %d digits", len(id))
			k.omitted++
			continue
		}
		if del, ok := k.button(settingsListDeleteIcon+strconv.Itoa(i+1), map[string]string{"a": settingsActPresenceMediaRemove, "r": id}); ok {
			row = append(row, del)
		}
		if len(row) == settingsMediaDeletePerRow {
			k.row(row...)
			row = nil
		}
	}
	k.row(row...)
	var nav []gotgbot.InlineKeyboardButton
	if back, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{"a": settingsActPresenceGestures}); ok {
		nav = append(nav, back)
	}
	if closeBtn, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{"a": settingsActClose}); ok {
		nav = append(nav, closeBtn)
	}
	k.row(nav...)
	return k.screen(settingsCompose(v, "settings_pe_title", body, notice, false))
}

// renderSettingsPresenceMediaPrompt draws the prompt of the media wait: what to send, when the wait ends (in the
// group's zone), the replaced note when this wait replaced another, and one Cancel button (a=pz, t=g).
func renderSettingsPresenceMediaPrompt(v settingsView, until time.Time, replaced bool) settingsScreen {
	ends := formatChatTime(until, chatClockOf(v.GroupID), "15:04")
	body := []string{settingsText(v.Tr, "settings_pe_wait"), "", settingsText(v.Tr, "settings_edit_wait_footer", i18n.TranslationParams{"time": ends})}
	if replaced {
		body = append(body, "", settingsText(v.Tr, "settings_edit_replaced_note"))
	}
	k := newSettingsKeyboard(v)
	k.row(settingsMediaCancelRow(k, v)...)
	return k.screen(settingsCompose(v, "settings_pe_title", body, "", false))
}

// settingsMediaCancelRow is the prompt's one Cancel button, or no button when its data would not fit.
func settingsMediaCancelRow(k *settingsKeyboard, v settingsView) []gotgbot.InlineKeyboardButton {
	cancel, ok := k.button(settingsText(v.Tr, "settings_btn_edit_cancel"), map[string]string{
		"a": settingsActPresenceMediaCancel, "t": settingsPresencePartMedia,
	})
	if !ok {
		return nil
	}
	return []gotgbot.InlineKeyboardButton{cancel}
}

// settingsMediaRead reads the group's items fresh. A read error is the cannot-open edit (ok false, answered).
func settingsMediaRead(p *settingsPress) ([]models.ChatPresenceMedia, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	items, err := settingsGesturesMediaList(ctx, p.group.Id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] the stickers and GIFs could not be read for the media screen")
		p.cannotOpen()
		return nil, false
	}
	return items, true
}

// settingsMediaDrawWithDrop draws the media screen with a known ChimeMediaDrop flag; nil after a read error.
func settingsMediaDrawWithDrop(p *settingsPress, chimeMediaDrop bool, notice string) *settingsScreen {
	items, ok := settingsMediaRead(p)
	if !ok {
		return nil
	}
	screen := renderSettingsPresenceMedia(p.view(), items, chimeMediaDrop, notice)
	return &screen
}

// settingsMediaDraw reads the items and stored ChimeMediaDrop and draws the media screen; nil after a read error.
func settingsMediaDraw(p *settingsPress, notice string) *settingsScreen {
	items, ok := settingsMediaRead(p)
	if !ok {
		return nil
	}
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	screen := renderSettingsPresenceMedia(p.view(), items, stored.ChimeMediaDrop, notice)
	return &screen
}

// settingsPresenceRunMedia opens the media screen (a private menu, outside a Staff Group).
func settingsPresenceRunMedia(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	return settingsMediaDraw(p, "")
}

// settingsPresenceSetChimeMediaDrop toggles ChimeMediaDrop on pe. Enabling requires Conversations on (settings_ps_need_owner);
// Off is always allowed.
func settingsPresenceSetChimeMediaDrop(p *settingsPress, value string) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	on := value == "1"
	if on {
		convUnlocked, _, err := settingsPresenceChatLocks(p.group.Id)
		if err != nil {
			log.WithField("chat_id", p.group.Id).Warn("[Settings] conversation lookup failed when enabling chime media drops")
			p.cannotOpen()
			return nil
		}
		if !convUnlocked {
			p.answer(settingsText(p.tr, "settings_ps_need_owner"), true)
			return nil
		}
	}
	stored, err := settingsPresenceReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	if stored.ChimeMediaDrop == on {
		return settingsMediaDrawWithDrop(p, stored.ChimeMediaDrop, "")
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	result := applyPresenceChimeMediaDrop(ctx, p.group.Id, on, p.query.From.Id)
	if result.Outcome != presenceApplied {
		return settingsMediaDraw(p, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	if result.Settings != nil {
		return settingsMediaDrawWithDrop(p, result.Settings.ChimeMediaDrop, "")
	}
	return settingsMediaDraw(p, "")
}

// settingsPresenceRunMediaAdd writes the user's one wait for a sticker or GIF and edits the menu message into the
// prompt. A full list (a stale Add) writes no wait and redraws the screen with settings_pe_refuse_full; without
// Redis, or when the wait cannot be written, it answers settings_edit_unavailable and edits nothing.
func settingsPresenceRunMediaAdd(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	items, ok := settingsMediaRead(p)
	if !ok {
		return nil
	}
	if len(items) >= presence.MaxMedia {
		stored, err := settingsPresenceReadSettings(p.group.Id)
		if err != nil {
			log.Warnf("[Settings] the presence setting of chat %d could not be read: %v", p.group.Id, err)
			p.cannotOpen()
			return nil
		}
		screen := renderSettingsPresenceMedia(p.view(), items, stored.ChimeMediaDrop, settingsNoticeWarn(settingsText(p.tr, "settings_pe_refuse_full",
			i18n.TranslationParams{"max": presence.MaxMedia})))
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
		Part:        settingsPresencePartMedia,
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
	replaced := settingsEditWaitReplaced(previous, p.group.Id, settingsPagePresence, settingsPresencePartMedia)
	screen := renderSettingsPresenceMediaPrompt(p.view(), until, replaced)
	return &screen
}

// settingsPresenceCancelWait ends the presser's wait of part on page pr for the prompt's Cancel button and
// returns the notice to redraw with; ok is false when the press was already answered and nothing is redrawn.
func settingsPresenceCancelWait(p *settingsPress, part string) (notice string, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	outcome, err := settingsInputCancel(ctx, p.query.From.Id, p.group.Id, settingsPagePresence, part, p.query.Message.GetMessageId())
	switch {
	case errors.Is(err, errSettingsInputUnavailable):
		p.answer(settingsText(p.tr, "settings_edit_unavailable"), true)
	case err != nil:
		log.Warnf("[Settings] the wait of user %d could not be cancelled: %v", p.query.From.Id, err)
		p.answer(settingsText(p.tr, "settings_edit_unavailable"), true)
		return "", false
	case outcome == settingsInputCancelDeleted:
		notice = settingsNoticeOK(settingsText(p.tr, "settings_edit_cancelled"))
	case outcome == settingsInputCancelExpired:
		p.answer(settingsText(p.tr, "settings_edit_wait_expired"), true)
	default:
		p.answer(settingsText(p.tr, "settings_edit_prompt_stale"), true)
	}
	return notice, true
}

// settingsPresenceRunMediaCancel serves the prompt's Cancel and redraws the media screen.
func settingsPresenceRunMediaCancel(p *settingsPress) *settingsScreen {
	notice, ok := settingsPresenceCancelWait(p, settingsPresencePartMedia)
	if !ok {
		return nil
	}
	return settingsMediaDraw(p, notice)
}

// settingsPresenceRunMediaRemove deletes one item by its row ID, scoped to the group (an ID of another group, or
// one already gone, deletes nothing), and redraws the screen: with settings_pe_removed when a row went, with no
// notice otherwise, and with the save-failed notice when the delete failed.
func settingsPresenceRunMediaRemove(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	id, _ := settingsListParseID(p.fields["r"])
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	removed, err := settingsMediaDelete(ctx, p.group.Id, id)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] deleting a sticker or GIF failed")
		return settingsMediaDraw(p, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	if !removed {
		return settingsMediaDraw(p, "")
	}
	log.Infof("[Settings] user %d removed a sticker or GIF of chat %d", p.query.From.Id, p.group.Id)
	return settingsMediaDraw(p, settingsNoticeOK(settingsText(p.tr, "settings_pe_removed")))
}

// settingsPresenceRunMediaMood sets or clears the canonical mood label on one sticker or GIF row scoped to the group.
func settingsPresenceRunMediaMood(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
	}
	id, _ := settingsListParseID(p.fields["k"])
	label, ok := settingsMediaMoodLabel(p.fields["v"])
	if !ok {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	updated, err := settingsMediaSetLabel(ctx, p.group.Id, id, label)
	if err != nil {
		log.WithField("chat_id", p.group.Id).Warn("[Settings] setting mood tag of a sticker or GIF failed")
		return settingsMediaDraw(p, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	if !updated {
		return settingsMediaDraw(p, "")
	}
	if label == "" {
		log.Infof("[Settings] user %d cleared the mood tag of media row %d in chat %d", p.query.From.Id, id, p.group.Id)
		return settingsMediaDraw(p, settingsNoticeOK(settingsText(p.tr, "settings_pe_mood_cleared")))
	}
	log.Infof("[Settings] user %d tagged media row %d as %s in chat %d", p.query.From.Id, id, label, p.group.Id)
	return settingsMediaDraw(p, settingsNoticeOK(settingsText(p.tr, "settings_pe_mood_saved")))
}

func settingsMediaCaptionMood(caption string) string {
	if caption == "" || lexguard.Check(caption).Blocked {
		return ""
	}
	cleaned := chatprompt.Clean(caption, 128)
	if cleaned == "" || lexguard.Check(cleaned).Blocked {
		return ""
	}
	mood, ok := showsUpCanonicalMood(cleaned)
	if !ok {
		return ""
	}
	return mood
}

// settingsMediaItemOf is the item a private message carries: a regular sticker (its emoji as the label) or a GIF
// (an animation, read before the document Telegram also sets for a GIF, with any canonical mood from its caption).
// A mask or custom emoji sticker, any other message and an item whose file IDs are empty or longer than the table
// holds carry none.
func settingsMediaItemOf(msg *gotgbot.Message, by int64) (presence.MediaItem, bool) {
	var item presence.MediaItem
	switch {
	case msg == nil:
		return item, false
	case msg.Sticker != nil:
		if msg.Sticker.Type != gotgbot.StickerTypeRegular {
			return item, false
		}
		item = presence.MediaItem{
			Kind: presence.MediaKindSticker, FileID: msg.Sticker.FileId, FileUniqueID: msg.Sticker.FileUniqueId,
			Label: msg.Sticker.Emoji, AddedBy: by,
		}
	case msg.Animation != nil:
		item = presence.MediaItem{
			Kind: presence.MediaKindGIF, FileID: msg.Animation.FileId, FileUniqueID: msg.Animation.FileUniqueId,
			Label: settingsMediaCaptionMood(msg.Caption), AddedBy: by,
		}
	default:
		return item, false
	}
	if item.FileID == "" || len(item.FileID) > presence.MaxMediaFileIDLen ||
		item.FileUniqueID == "" || len(item.FileUniqueID) > presence.MaxMediaUniqueIDLen {
		return presence.MediaItem{}, false
	}
	return item, true
}

// settingsPresenceTypedMedia is the door's handler of the media wait. A Staff Group (or one that cannot be told
// apart from one) ends the wait; a message that is not a regular sticker or a GIF is refused with the wait kept;
// otherwise the wait is claimed and the item stored through presence.AddMedia: a duplicate gives the claim back and
// keeps the wait, a full list ends the wait, a failed save gives the claim back and keeps it, and an added item
// finishes the wait, sends the media screen as a new message and closes the prompt. One item per Add.
func settingsPresenceTypedMedia(r *settingsInputReply) {
	if settingsPresenceStaffCheck(r.wait.GroupID) != settingsPresenceFree {
		r.end("common_callback_invalid_request")
		return
	}
	item, ok := settingsMediaItemOf(r.msg, r.user.Id)
	if !ok {
		r.refuse(r.text("settings_pe_refuse_kind"))
		return
	}
	claim, claimed := r.claimWait()
	if !claimed {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	result, err := settingsMediaAdd(ctx, r.wait.GroupID, item)
	switch {
	case err != nil:
		log.WithField("chat_id", r.wait.GroupID).Warn("[Settings] saving a sticker or GIF failed")
		r.releaseWait(claim)
		r.refuse(r.text("common_settings_save_failed"))
	case result == presence.MediaDuplicate:
		r.releaseWait(claim)
		r.refuse(r.text("settings_pe_refuse_exists"))
	case result == presence.MediaFull:
		r.finishWait(claim)
		r.plain(r.endText(r.text("settings_pe_refuse_full", i18n.TranslationParams{"max": presence.MaxMedia})))
		r.closePrompt()
	default:
		r.finishWait(claim)
		log.Infof("[Settings] user %d added a %s to chat %d", r.user.Id, item.Kind, r.wait.GroupID)
		settingsMediaSendSaved(r)
		r.closePrompt()
	}
}

// settingsMediaSendSaved sends the media screen as a new message in the private chat with settings_pe_saved as
// its notice; when the list cannot be read the notice alone is sent.
func settingsMediaSendSaved(r *settingsInputReply) {
	notice := settingsNoticeOK(settingsText(r.tr, "settings_pe_saved"))
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	items, err := settingsGesturesMediaList(ctx, r.wait.GroupID)
	if err != nil {
		log.WithField("chat_id", r.wait.GroupID).Warn("[Settings] the stickers and GIFs could not be read after a save")
		r.send(notice, nil, false)
		return
	}
	chimeMediaDrop := false
	if stored, readErr := settingsPresenceReadSettings(r.wait.GroupID); readErr == nil {
		chimeMediaDrop = stored.ChimeMediaDrop
	}
	screen := renderSettingsPresenceMedia(r.view(), items, chimeMediaDrop, notice)
	r.send(screen.Text, &screen.Keyboard, false)
}
