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

	// settingsPresencePartMedia is the typed part of the media wait on page pr.
	settingsPresencePartMedia = "g"
	// settingsMediaDeletePerRow is how many delete buttons share a row.
	settingsMediaDeletePerRow = 5
)

// settingsMediaAdd and settingsMediaDelete are the screen's writes; variables only so a test can fail them.
var (
	settingsMediaAdd    = presence.AddMedia
	settingsMediaDelete = presence.DeleteMediaByID
)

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
	}
}

func init() {
	settingsTypedParts[settingsTypedPartKey(settingsPagePresence, settingsPresencePartMedia)] = settingsTypedPage{
		Part: settingsPresencePartMedia, CancelCode: settingsActPresenceMediaCancel, Right: settingsRightChangeInfo,
		Typed: settingsPresenceTypedMedia, WaitEndedKey: "settings_pa_wait_ended",
	}
}

// renderSettingsPresenceMedia draws the media screen purely from the stored items: the intro, one numbered line
// per item (a sticker with its emoji, escaped, or a GIF) or the empty line, then Add while the list has room, the
// numbered delete buttons five to a row, and Back to the Gestures sub-page and Close. A row whose ID has more
// digits than a delete button can carry gets no button and is counted in Omitted.
func renderSettingsPresenceMedia(v settingsView, items []models.ChatPresenceMedia, notice string) settingsScreen {
	body := []string{settingsText(v.Tr, "settings_pe_intro", i18n.TranslationParams{"max": presence.MaxMedia}), ""}
	if len(items) == 0 {
		body = append(body, settingsText(v.Tr, "settings_pe_empty"))
	}
	for i, item := range items {
		line := settingsText(v.Tr, "settings_pe_item_gif", i18n.TranslationParams{"n": i + 1})
		if item.Kind == presence.MediaKindSticker {
			line = settingsText(v.Tr, "settings_pe_item_sticker", i18n.TranslationParams{
				"n": i + 1, "emoji": html.EscapeString(item.Label),
			})
		}
		body = append(body, strings.TrimSpace(line))
	}

	k := newSettingsKeyboard(v)
	if len(items) < presence.MaxMedia {
		if add, ok := k.button(settingsText(v.Tr, "settings_btn_pe_add"), map[string]string{"a": settingsActPresenceMediaAdd}); ok {
			k.row(add)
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

// settingsMediaDraw reads the items and draws the media screen with the notice; nil after a read error.
func settingsMediaDraw(p *settingsPress, notice string) *settingsScreen {
	items, ok := settingsMediaRead(p)
	if !ok {
		return nil
	}
	screen := renderSettingsPresenceMedia(p.view(), items, notice)
	return &screen
}

// settingsPresenceRunMedia opens the media screen (a private menu, outside a Staff Group).
func settingsPresenceRunMedia(p *settingsPress) *settingsScreen {
	if settingsPresenceGroupRefused(p) || settingsPresenceStaffGate(p) {
		return nil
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
		screen := renderSettingsPresenceMedia(p.view(), items, settingsNoticeWarn(settingsText(p.tr, "settings_pe_refuse_full",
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

// settingsPresenceRunMediaCancel serves the prompt's Cancel and redraws the media screen.
func settingsPresenceRunMediaCancel(p *settingsPress) *settingsScreen {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	outcome, err := settingsInputCancel(ctx, p.query.From.Id, p.group.Id, settingsPagePresence, settingsPresencePartMedia, p.query.Message.GetMessageId())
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

// settingsMediaItemOf is the item a private message carries: a regular sticker (its emoji as the label) or a GIF
// (an animation, read before the document Telegram also sets for a GIF). A mask or custom emoji sticker, any other
// message and an item whose file IDs are empty or longer than the table holds carry none.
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
			Kind: presence.MediaKindGIF, FileID: msg.Animation.FileId, FileUniqueID: msg.Animation.FileUniqueId, AddedBy: by,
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
	screen := renderSettingsPresenceMedia(r.view(), items, notice)
	r.send(screen.Text, &screen.Keyboard, false)
}
