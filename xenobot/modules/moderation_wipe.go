package modules

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

// Cleaning up after a ban (Phase 58): a button under the ban's reply, report card or AI spam post that
// deletes the person's last messages in that group. Nothing is ever deleted without the press.

const wipeCallbackNamespace = "wipe"

// wipeTimeout bounds a press's lookups, and its edit of the message on its own: the deletion between them
// can take longer. A variable for tests.
var wipeTimeout = 10 * time.Second

// wipeRow is the button that deletes what a banned person posted in the group until now, nil when no
// message of theirs is remembered. inLog is for a post in the group's log channel, whose button has to
// name the group.
func wipeRow(tr *i18n.Translator, chatID, userID int64, inLog bool) []gotgbot.InlineKeyboardButton {
	now := deletionNow()
	n := lastMessagesCount(chatID, userID, now)
	if n == 0 {
		return nil
	}
	fields := map[string]string{"u": strconv.FormatInt(userID, 10), "t": strconv.FormatInt(now.Unix(), 10)}
	if inLog {
		fields["c"] = strconv.FormatInt(chatID, 10)
	}
	return []gotgbot.InlineKeyboardButton{{
		Text:         settingsText(tr, "bans_wipe_button", i18n.TranslationParams{"n": n}),
		CallbackData: encodeCallbackData(wipeCallbackNamespace, fields),
	}}
}

// withWipeRow adds wipeRow under the reply of a ban command. With no message remembered the options stay
// as they are.
func withWipeRow(c *moderationCtx, opts *gotgbot.SendMessageOpts, userID int64) *gotgbot.SendMessageOpts {
	row := wipeRow(c.Tr, c.Chat.Id, userID, false)
	if row == nil {
		return opts
	}
	out := *opts
	out.ReplyMarkup = gotgbot.InlineKeyboardMarkup{InlineKeyboard: append(slices.Clone(eventBotRows(opts)), row)}
	return &out
}

// wipePress is one press of the button.
type wipePress struct {
	b      *gotgbot.Bot
	ctx    context.Context
	query  *gotgbot.CallbackQuery
	tr     *i18n.Translator // the language of the pressed message: the group's, or the presser's own in private
	chatID int64
	userID int64
	until  time.Time
	inLog  bool
}

// wipeDecode reads a button's data. It is not authenticated and authorizes nothing.
func (p *wipePress) wipeDecode() bool {
	decoded, ok := decodeCallbackData(p.query.Data, wipeCallbackNamespace)
	if !ok || p.query.Message == nil {
		return false
	}
	number := func(field string) int64 {
		raw := decoded.Fields[field]
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || strconv.FormatInt(n, 10) != raw {
			return 0
		}
		return n
	}
	chat := p.query.Message.GetChat()
	p.userID, p.until, p.chatID = number("u"), time.Unix(number("t"), 0), chat.Id
	want := 2
	if _, p.inLog = decoded.Fields["c"]; p.inLog {
		p.chatID, want = number("c"), 3
	} else if chat.Type != "group" && chat.Type != "supergroup" {
		return false
	}
	return len(decoded.Fields) == want && p.userID > 0 && p.until.Unix() > 0 && p.chatID < 0
}

// wipeCallback deletes a banned person's last messages for an admin who may delete messages.
func (moduleStruct) wipeCallback(b *gotgbot.Bot, ctx *ext.Context) error {
	defer error_handling.RecoverFromPanic("wipeCallback", "Bans")
	query := ctx.CallbackQuery
	if query == nil {
		return ext.EndGroups
	}
	callCtx, cancel := context.WithTimeout(context.Background(), wipeTimeout)
	defer cancel()
	p := wipePress{b: b, ctx: callCtx, query: query}
	ok := p.wipeDecode() && (!p.inLog || spamPlace(callCtx, query, p.chatID))
	if query.Message != nil && query.Message.GetChat().Type == "private" {
		p.tr = i18n.MustNewTranslator(lang.GetUserLanguage(callCtx, query.From.Id))
	} else {
		p.tr = modLogTranslator(callCtx, p.chatID)
	}
	text, done := settingsText(p.tr, "common_callback_invalid_request"), false
	if ok {
		text, done = p.apply()
	}
	if _, err := query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: text, ShowAlert: !done}); err != nil {
		log.WithField("user_id", query.From.Id).Debugf("[Bans] a button was not answered: %s", forwardBlockErrClass(err))
	}
	return ext.EndGroups
}

// apply judges the presser and the bot live, takes the messages, deletes them and says what happened.
func (p *wipePress) apply() (answer string, done bool) {
	refuse := func(key string) (string, bool) { return settingsText(p.tr, key), false }
	member, err := lockdownLivePresserContext(p.ctx, p.b, p.chatID, p.query.From.Id)
	if err != nil {
		return refuse("common_member_check_failed")
	}
	if !memberMayDelete(member) {
		return refuse("chat_status_delete_button_error")
	}
	if !chat_status.CanBotDelete(p.b, nil, &gotgbot.Chat{Id: p.chatID, Type: "supergroup"}) {
		return refuse("chat_status_bot_delete_error")
	}
	taken, ok := lastMessagesTake(p.chatID, p.userID, p.until)
	if !ok {
		return refuse("bans_wipe_failed")
	}
	if len(taken) == 0 {
		p.edit("", 0)
		return refuse("bans_wipe_nothing")
	}
	ids := make([]int64, 0, len(taken))
	for _, z := range taken {
		if id := wipeMessageID(z); id > 0 {
			ids = append(ids, id)
		}
	}
	deleted, unanswered := modDeleteMany(p.b, p.chatID, modAlbumExpand(p.chatID, ids))
	left := taken
	if len(deleted) > 0 {
		left = slices.DeleteFunc(slices.Clone(taken), func(z redis.Z) bool { return !slices.Contains(unanswered, wipeMessageID(z)) })
	}
	if len(left) > 0 {
		lastMessagesGiveBack(p.chatID, p.userID, left)
	}
	if len(deleted) == 0 {
		return refuse("bans_wipe_failed")
	}
	chatForgetModerated(p.chatID, deleted...)
	newcomerUnclean(p.chatID, p.userID, deleted[0])
	params := i18n.TranslationParams{"n": len(deleted)}
	line := settingsText(p.tr, "bans_wipe_done", params)
	reason := settingsText(modLogTranslator(p.ctx, p.chatID), "bans_wipe_reason", params) // the record speaks the group's language
	p.edit(line, len(left))
	p.record(member.IsAnonymous, deleted[len(deleted)-1], reason)
	return line, true
}

// wipeMessageID is the message a remembered entry stands for, 0 for one that is no message ID.
func wipeMessageID(z redis.Z) int64 {
	id, _ := strconv.ParseInt(fmt.Sprint(z.Member), 10, 64)
	return id
}

// memberMayDelete reports whether a live member record holds the right to delete messages.
func memberMayDelete(member gotgbot.MergedChatMember) bool {
	return member.Status == gotgbot.ChatMemberStatusCreator ||
		member.Status == gotgbot.ChatMemberStatusAdministrator && member.CanDeleteMessages
}

// record stores the clean-up as one deletion by the presser.
func (p *wipePress) record(anonymous bool, messageID int64, reason string) {
	_, name, _ := extraction.GetUserInfo(p.userID)
	entry := modEntry{
		Chat: modRecordChat(p.chatID), TargetID: p.userID, TargetName: name,
		ActorKind: modrecords.ActorAdmin, Actor: &p.query.From,
		Action: modrecords.ActionDelete, Source: modrecords.SourceCommand, Reason: reason, MessageID: messageID,
	}
	if anonymous {
		entry.ActorKind, entry.Actor = modrecords.ActorAnonAdmin, nil
	}
	recordModeration(p.b, entry)
}

// edit takes the pressed button off its message, or leaves it for the left messages a later press can
// delete, keeps the other buttons and adds line to the text. In a message with no text to add it to, or
// with no room for it, only the buttons change.
func (p *wipePress) edit(line string, left int) {
	var msg gotgbot.Message
	switch m := p.query.Message.(type) {
	case gotgbot.Message:
		msg = m
	case *gotgbot.Message:
		msg = *m
	default:
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), wipeTimeout)
	defer cancel()
	p.ctx = ctx
	// A Details button still on its way must not bring the pressed one back.
	pmCopyMarkGroupActionResolved(msg.Chat.Id, msg.MessageId)
	keyboard := gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{}}
	if msg.ReplyMarkup != nil {
		for _, row := range msg.ReplyMarkup.InlineKeyboard {
			var kept []gotgbot.InlineKeyboardButton
			for _, button := range row {
				if button.CallbackData == p.query.Data {
					if left == 0 {
						continue
					}
					button.Text = settingsText(p.tr, "bans_wipe_button", i18n.TranslationParams{"n": left})
				}
				kept = append(kept, button)
			}
			if len(kept) > 0 {
				keyboard.InlineKeyboard = append(keyboard.InlineKeyboard, kept)
			}
		}
	}
	var err error
	switch {
	case line == "" || msg.Sticker != nil || msg.VideoNote != nil:
		err = p.editButtons(msg, keyboard)
	case msg.Text != "":
		_, _, err = p.b.EditMessageTextWithContext(p.ctx, &gotgbot.EditMessageTextOpts{
			ChatId: msg.Chat.Id, MessageId: msg.MessageId, Text: msg.OriginalHTML() + "\n\n" + line,
			ParseMode: formatting.HTML, LinkPreviewOptions: msg.LinkPreviewOptions, ReplyMarkup: keyboard,
		})
	default:
		caption := line
		if msg.Caption != "" {
			caption = msg.OriginalCaptionHTML() + "\n\n" + line
		}
		_, _, err = p.b.EditMessageCaptionWithContext(p.ctx, &gotgbot.EditMessageCaptionOpts{
			ChatId: msg.Chat.Id, MessageId: msg.MessageId, Caption: caption, ParseMode: formatting.HTML,
			ShowCaptionAboveMedia: msg.ShowCaptionAboveMedia, ReplyMarkup: keyboard,
		})
	}
	if err != nil && line != "" {
		err = p.editButtons(msg, keyboard)
	}
	if err != nil {
		log.WithField("chat_id", p.chatID).Debugf("[Bans] a clean-up button was not changed: %s", forwardBlockErrClass(err))
	}
}

func (p *wipePress) editButtons(msg gotgbot.Message, keyboard gotgbot.InlineKeyboardMarkup) error {
	_, _, err := p.b.EditMessageReplyMarkupWithContext(p.ctx, &gotgbot.EditMessageReplyMarkupOpts{
		ChatId: msg.Chat.Id, MessageId: msg.MessageId, ReplyMarkup: keyboard,
	})
	return err
}
