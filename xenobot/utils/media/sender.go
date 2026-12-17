package media

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/content"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/keyboard"
)

func resolveSendResult[T any](result T, err error, chatID int64, mediaType string, sentAt time.Time) (T, error) {
	if err == nil {
		cache.MarkChatNotRestrictedIfOlder(chatID, sentAt)
		return result, nil
	}

	errStr := err.Error()
	if helpers.IsPermissionError(errStr) {
		cache.MarkChatRestricted(chatID)
		log.WithFields(log.Fields{
			"chat_id":    chatID,
			"media_type": mediaType,
			"error":      errStr,
		}).Debugf("Bot lacks permission to send %s in this chat", mediaType)
		var zero T
		return zero, ErrNoPermission
	}
	return result, errors.Wrapf(err, "failed to send %s to chat %d", mediaType, chatID)
}

var ErrNoPermission = fmt.Errorf("bot lacks permission to send messages")

type Content struct {
	Text    string
	FileID  string
	MsgType int
	Name    string
	// CaptionAbove asks Telegram to show the caption above the media. Only the photo, video and animation
	// senders, whose Telegram methods take show_caption_above_media, read it; every other sender ignores it.
	// The zero value adds no parameter, so a request built without it is unchanged.
	CaptionAbove bool
}

type Options struct {
	ChatID            int64
	ReplyMsgID        int64
	ThreadID          int64
	Keyboard          *gotgbot.InlineKeyboardMarkup
	NoFormat          bool
	NoNotif           bool
	WebPreview        bool
	IsProtected       bool
	AllowWithoutReply bool
}

// replyMarkup is the keyboard as gotgbot's ReplyMarkup. No keyboard has to be the nil interface: a nil
// *InlineKeyboardMarkup inside the interface passes gotgbot's nil check and goes out as
// reply_markup=null, which Telegram refuses (400 "Object expected as reply markup").
func (o Options) replyMarkup() gotgbot.ReplyMarkup {
	if o.Keyboard == nil {
		return nil
	}
	return o.Keyboard
}

func Send(b *gotgbot.Bot, content Content, opts Options) (*gotgbot.Message, error) {
	return SendWithContext(context.Background(), b, content, opts)
}

func SendWithContext(ctx context.Context, b *gotgbot.Bot, content Content, opts Options) (*gotgbot.Message, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cache.IsChatRestricted(opts.ChatID) {
		log.WithField("chat_id", opts.ChatID).Debug("[Media] Skipping send to restricted chat")
		return nil, ErrNoPermission
	}

	parseMode := formatting.HTML
	if opts.NoFormat {
		parseMode = ""
	}

	var replyParams *gotgbot.ReplyParameters
	if opts.ReplyMsgID > 0 {
		replyParams = &gotgbot.ReplyParameters{
			MessageId:                opts.ReplyMsgID,
			AllowSendingWithoutReply: opts.AllowWithoutReply,
		}
	}

	switch content.MsgType {
	case db.TEXT, 0:
		return sendText(ctx, b, content, opts, parseMode, replyParams)
	case db.STICKER:
		return sendUncaptioned(ctx, b, content, opts, replyParams)
	case db.DOCUMENT:
		return sendFile(ctx, b, content, opts, parseMode, replyParams)
	case db.PHOTO:
		return sendCaptioned(ctx, b, content, opts, parseMode, replyParams)
	case db.AUDIO:
		return sendFile(ctx, b, content, opts, parseMode, replyParams)
	case db.VOICE:
		return sendFile(ctx, b, content, opts, parseMode, replyParams)
	case db.VIDEO:
		return sendCaptioned(ctx, b, content, opts, parseMode, replyParams)
	case db.VIDEO_NOTE:
		return sendUncaptioned(ctx, b, content, opts, replyParams)
	case db.ANIMATION:
		return sendCaptioned(ctx, b, content, opts, parseMode, replyParams)
	default:
		log.Warnf("[Media] Unknown message type %d, falling back to text", content.MsgType)
		return sendText(ctx, b, content, opts, parseMode, replyParams)
	}
}

func sendText(ctx context.Context, b *gotgbot.Bot, content Content, opts Options, parseMode string, replyParams *gotgbot.ReplyParameters) (*gotgbot.Message, error) {
	sentAt := time.Now()
	msg, err := b.SendMessageWithContext(ctx, opts.ChatID, content.Text, &gotgbot.SendMessageOpts{
		ParseMode: parseMode,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{
			IsDisabled: !opts.WebPreview,
		},
		ReplyMarkup:         opts.replyMarkup(),
		ReplyParameters:     replyParams,
		ProtectContent:      opts.IsProtected,
		DisableNotification: opts.NoNotif,
		MessageThreadId:     opts.ThreadID,
	})
	return resolveSendResult(msg, err, opts.ChatID, "text", sentAt)
}

// captionedKinds names the media types sendCaptioned sends, in lower case, for its logs and errors.
var captionedKinds = map[int]string{db.PHOTO: "photo", db.VIDEO: "video", db.ANIMATION: "animation"}

// sendCaptioned sends a photo, a video or an animation with its caption. It falls back to the text when the
// file ID is empty and turns the outcome of the one Telegram call into the sender's error values. Only these
// three types have a method that can place the caption above the media.
func sendCaptioned(ctx context.Context, b *gotgbot.Bot, content Content, opts Options, parseMode string, replyParams *gotgbot.ReplyParameters) (*gotgbot.Message, error) {
	kind := captionedKinds[content.MsgType]
	if content.FileID == "" {
		log.Warnf("[Media] Empty FileID for %s '%s' in chat %d, falling back to text", strings.ToUpper(kind), content.Name, opts.ChatID)
		return sendText(ctx, b, content, opts, parseMode, replyParams)
	}
	var (
		msg    *gotgbot.Message
		err    error
		sentAt = time.Now()
		file   = gotgbot.InputFileByID(content.FileID)
	)
	switch content.MsgType {
	case db.PHOTO:
		msg, err = b.SendPhotoWithContext(ctx, opts.ChatID, file, &gotgbot.SendPhotoOpts{ReplyParameters: replyParams, ParseMode: parseMode, ReplyMarkup: opts.replyMarkup(), Caption: content.Text, ShowCaptionAboveMedia: content.CaptionAbove, ProtectContent: opts.IsProtected, DisableNotification: opts.NoNotif, MessageThreadId: opts.ThreadID})
	case db.VIDEO:
		msg, err = b.SendVideoWithContext(ctx, opts.ChatID, file, &gotgbot.SendVideoOpts{ReplyParameters: replyParams, ParseMode: parseMode, ReplyMarkup: opts.replyMarkup(), Caption: content.Text, ShowCaptionAboveMedia: content.CaptionAbove, ProtectContent: opts.IsProtected, DisableNotification: opts.NoNotif, MessageThreadId: opts.ThreadID})
	default:
		msg, err = b.SendAnimationWithContext(ctx, opts.ChatID, file, &gotgbot.SendAnimationOpts{ReplyParameters: replyParams, ParseMode: parseMode, ReplyMarkup: opts.replyMarkup(), Caption: content.Text, ShowCaptionAboveMedia: content.CaptionAbove, ProtectContent: opts.IsProtected, DisableNotification: opts.NoNotif, MessageThreadId: opts.ThreadID})
	}
	return resolveSendResult(msg, err, opts.ChatID, kind, sentAt)
}

// fileKinds names the media types sendFile sends: the name its fallback log uses and the kind of its errors.
var fileKinds = map[int][2]string{db.DOCUMENT: {"DOCUMENT", "document"}, db.AUDIO: {"AUDIO", "audio"}, db.VOICE: {"VOICE", "voice"}}

// sendFile sends a document, an audio or a voice message with its caption, falling back to the text when the
// file ID is empty.
func sendFile(ctx context.Context, b *gotgbot.Bot, content Content, opts Options, parseMode string, replyParams *gotgbot.ReplyParameters) (*gotgbot.Message, error) {
	kind := fileKinds[content.MsgType]
	if content.FileID == "" {
		log.Warnf("[Media] Empty FileID for %s '%s' in chat %d, falling back to text", kind[0], content.Name, opts.ChatID)
		return sendText(ctx, b, content, opts, parseMode, replyParams)
	}
	var (
		msg    *gotgbot.Message
		err    error
		sentAt = time.Now()
		file   = gotgbot.InputFileByID(content.FileID)
	)
	switch content.MsgType {
	case db.DOCUMENT:
		msg, err = b.SendDocumentWithContext(ctx, opts.ChatID, file, &gotgbot.SendDocumentOpts{ReplyParameters: replyParams, ParseMode: parseMode, ReplyMarkup: opts.replyMarkup(), Caption: content.Text, ProtectContent: opts.IsProtected, DisableNotification: opts.NoNotif, MessageThreadId: opts.ThreadID})
	case db.AUDIO:
		msg, err = b.SendAudioWithContext(ctx, opts.ChatID, file, &gotgbot.SendAudioOpts{ReplyParameters: replyParams, ParseMode: parseMode, ReplyMarkup: opts.replyMarkup(), Caption: content.Text, ProtectContent: opts.IsProtected, DisableNotification: opts.NoNotif, MessageThreadId: opts.ThreadID})
	default:
		msg, err = b.SendVoiceWithContext(ctx, opts.ChatID, file, &gotgbot.SendVoiceOpts{ReplyParameters: replyParams, ParseMode: parseMode, ReplyMarkup: opts.replyMarkup(), Caption: content.Text, ProtectContent: opts.IsProtected, DisableNotification: opts.NoNotif, MessageThreadId: opts.ThreadID})
	}
	return resolveSendResult(msg, err, opts.ChatID, kind[1], sentAt)
}

// uncaptionedKinds names the media types sendUncaptioned sends: the name its fallback log uses and the kind of
// its errors.
var uncaptionedKinds = map[int][2]string{db.STICKER: {"STICKER", "sticker"}, db.VIDEO_NOTE: {"VideoNote", "video note"}}

// sendUncaptioned sends a sticker or a video note, which carry no caption, falling back to the text (as HTML)
// when the file ID is empty.
func sendUncaptioned(ctx context.Context, b *gotgbot.Bot, content Content, opts Options, replyParams *gotgbot.ReplyParameters) (*gotgbot.Message, error) {
	kind := uncaptionedKinds[content.MsgType]
	if content.FileID == "" {
		log.Warnf("[Media] Empty FileID for %s '%s' in chat %d, falling back to text", kind[0], content.Name, opts.ChatID)
		return sendText(ctx, b, content, opts, formatting.HTML, replyParams)
	}
	var (
		msg    *gotgbot.Message
		err    error
		sentAt = time.Now()
		file   = gotgbot.InputFileByID(content.FileID)
	)
	if content.MsgType == db.STICKER {
		msg, err = b.SendStickerWithContext(ctx, opts.ChatID, file, &gotgbot.SendStickerOpts{ReplyParameters: replyParams, ReplyMarkup: opts.replyMarkup(), ProtectContent: opts.IsProtected, DisableNotification: opts.NoNotif, MessageThreadId: opts.ThreadID})
	} else {
		msg, err = b.SendVideoNoteWithContext(ctx, opts.ChatID, file, &gotgbot.SendVideoNoteOpts{ReplyParameters: replyParams, ReplyMarkup: opts.replyMarkup(), ProtectContent: opts.IsProtected, DisableNotification: opts.NoNotif, MessageThreadId: opts.ThreadID})
	}
	return resolveSendResult(msg, err, opts.ChatID, kind[1], sentAt)
}

func SendNote(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, note *db.Notes, replyMsgID, threadID int64) (*gotgbot.Message, error) {
	var (
		buttons []db.Button
		sent    string
	)

	buttons = note.Buttons

	rstrings := strings.Split(note.NoteContent, "%%%")
	if len(rstrings) == 1 {
		sent = rstrings[0]
	} else {
		n := rand.Intn(len(rstrings)) // #nosec G404 - Non-cryptographic random is sufficient for selecting messages
		sent = rstrings[n]
	}

	noteCopy := *note
	noteCopy.NoteContent, buttons = formatting.FormattingReplacer(b, chat, ctx.EffectiveUser, sent, buttons)
	_, _, _, _, _, _, noteCopy.NoteContent = content.NotesParser(noteCopy.NoteContent)

	keyb := keyboard.BuildKeyboard(buttons)
	keyboardMarkup := gotgbot.InlineKeyboardMarkup{InlineKeyboard: keyb}

	// The note goes where the request came from: a /get sent in the private chat connected to a group
	// answers in that private chat, never in the group (ctx.EffectiveChat is then the group).
	destination := ctx.EffectiveChat.Id
	if ctx.EffectiveMessage != nil {
		destination = ctx.EffectiveMessage.Chat.Id
	}

	return Send(b, Content{
		Text:    noteCopy.NoteContent,
		FileID:  noteCopy.FileID,
		MsgType: noteCopy.MsgType,
		Name:    noteCopy.NoteName,
	}, Options{
		ChatID:            destination,
		ReplyMsgID:        replyMsgID,
		ThreadID:          threadID,
		Keyboard:          &keyboardMarkup,
		NoFormat:          false,
		NoNotif:           noteCopy.NoNotif,
		WebPreview:        noteCopy.WebPreview,
		IsProtected:       noteCopy.IsProtected,
		AllowWithoutReply: true,
	})
}

func SendFilter(b *gotgbot.Bot, ctx *ext.Context, filter *db.ChatFilters, replyMsgID int64) (*gotgbot.Message, error) {
	if filter == nil {
		return nil, fmt.Errorf("filter data is nil")
	}

	chat := ctx.EffectiveChat

	var (
		buttons       []db.Button
		sent          string
		tmpfilterData db.ChatFilters
	)
	tmpfilterData = *filter
	buttons = tmpfilterData.Buttons

	rstrings := strings.Split(tmpfilterData.FilterReply, "%%%")
	if len(rstrings) == 1 {
		sent = rstrings[0]
	} else {
		n := rand.Intn(len(rstrings)) // #nosec G404 - Non-cryptographic random is sufficient for selecting messages
		sent = rstrings[n]
	}

	tmpfilterData.FilterReply, buttons = formatting.FormattingReplacer(b, chat, ctx.EffectiveUser, sent, buttons)
	keyb := keyboard.BuildKeyboard(buttons)
	keyboardMarkup := gotgbot.InlineKeyboardMarkup{InlineKeyboard: keyb}

	return Send(b, Content{
		Text:    tmpfilterData.FilterReply,
		FileID:  tmpfilterData.FileID,
		MsgType: tmpfilterData.MsgType,
		Name:    tmpfilterData.KeyWord,
	}, Options{
		ChatID:            chat.Id,
		ReplyMsgID:        replyMsgID,
		ThreadID:          ctx.Message.MessageThreadId,
		Keyboard:          &keyboardMarkup,
		NoFormat:          false,
		NoNotif:           tmpfilterData.NoNotif,
		WebPreview:        false,
		IsProtected:       false,
		AllowWithoutReply: true,
	})
}

// CaptionAboveEligible reports whether a stored media type can have its caption shown above it: a photo, a video
// or an animation. It is the one predicate the settings page, the stale-press check and the sender use, so none
// of them can disagree about which media "Media under text" works for.
func CaptionAboveEligible(msgType int) bool {
	switch msgType {
	case db.PHOTO, db.VIDEO, db.ANIMATION:
		return true
	}
	return false
}

// GreetingMessage is one greeting (a welcome, a goodbye or a rules message) ready to send: its rendered text, its
// media and whether the caption goes above the media.
type GreetingMessage struct {
	Text         string
	FileID       string
	MsgType      int
	CaptionAbove bool
	Keyboard     *gotgbot.InlineKeyboardMarkup
	ThreadID     int64
	// ReplyMsgID makes the greeting a reply to that message (the /welcome or /goodbye command
	// that shows it). Zero, the join and the leave, sends a plain message.
	ReplyMsgID int64
}

// SendGreetingMessage sends a greeting to a chat with link previews off, as a reply only when ReplyMsgID is set. CaptionAbove only
// takes effect for a type CaptionAboveEligible accepts, so a stored "on" with any other media sends the request it
// always sent.
func SendGreetingMessage(b *gotgbot.Bot, chatID int64, msg GreetingMessage) (*gotgbot.Message, error) {
	return SendGreetingMessageWithContext(context.Background(), b, chatID, msg)
}

// SendGreetingMessageWithContext is SendGreetingMessage bounded by ctx.
func SendGreetingMessageWithContext(ctx context.Context, b *gotgbot.Bot, chatID int64, msg GreetingMessage) (*gotgbot.Message, error) {
	return SendWithContext(ctx, b, Content{
		Text:         msg.Text,
		FileID:       msg.FileID,
		MsgType:      msg.MsgType,
		Name:         "greeting",
		CaptionAbove: msg.CaptionAbove && CaptionAboveEligible(msg.MsgType),
	}, Options{
		ChatID:            chatID,
		ReplyMsgID:        msg.ReplyMsgID,
		ThreadID:          msg.ThreadID,
		Keyboard:          msg.Keyboard,
		NoFormat:          false,
		NoNotif:           false,
		WebPreview:        false,
		IsProtected:       false,
		AllowWithoutReply: true,
	})
}

// SendGreeting sends a greeting with the caption below the media, as every greeting was sent before Media under
// text existed. It is SendGreetingMessage with CaptionAbove off.
func SendGreeting(b *gotgbot.Bot, chatID int64, text, fileID string, msgType int, keyboard *gotgbot.InlineKeyboardMarkup, threadID int64) (*gotgbot.Message, error) {
	return SendGreetingMessage(b, chatID, GreetingMessage{
		Text:     text,
		FileID:   fileID,
		MsgType:  msgType,
		Keyboard: keyboard,
		ThreadID: threadID,
	})
}
