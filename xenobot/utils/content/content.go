package content

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	tgmd2html "github.com/PaulSonOfLars/gotg_md2html"
	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

var notesDirectiveReplacer = strings.NewReplacer(
	"{private}", "",
	"{admin}", "",
	"{preview}", "",
	"{noprivate}", "",
	"{protect}", "",
	"{nonotif}", "",
)

type ExtractResult struct {
	KeyWord     string
	FileID      string
	Text        string
	DataType    int
	Buttons     []db.Button
	PvtOnly     bool
	GrpOnly     bool
	AdminOnly   bool
	WebPreview  bool
	IsProtected bool
	NoNotif     bool
	ErrorMsg    string
}

type WelcomeResult struct {
	Text     string
	DataType int
	FileID   string
	Buttons  []db.Button
	ErrorMsg string
}

// newExtractResult returns the result a note or filter extraction starts from: no content (DataType -1)
// and the "you need to give it some content" refusal that stays when nothing is extracted.
func newExtractResult(isFilter bool, language string) ExtractResult {
	result := ExtractResult{DataType: -1}
	tr := i18n.MustNewTranslator(language)
	if isFilter {
		result.ErrorMsg, _ = tr.GetString("content_need_filter_content")
		if result.ErrorMsg == "" {
			result.ErrorMsg = "You need to give the filter some content!"
		}
	} else {
		result.ErrorMsg, _ = tr.GetString("content_need_note_content")
		if result.ErrorMsg == "" {
			result.ErrorMsg = "You need to give the note some content!"
		}
	}
	return result
}

// finishExtract applies the length check, the button clean-up and, for a note, the directive parser to an
// extraction, exactly as the commands always did after reading the content.
func finishExtract(result *ExtractResult, buttons []tgmd2html.ButtonV2, isFilter bool, language string) {
	preFixes(buttons, result.KeyWord, &result.Text, &result.DataType, result.FileID, &result.Buttons, &result.ErrorMsg, language)

	if result.DataType != -1 && !isFilter {
		result.PvtOnly, result.GrpOnly, result.AdminOnly, result.WebPreview, result.IsProtected, result.NoNotif, _ = NotesParser(result.Text)
	}
}

// withRealReply returns msg with ReplyToMessage cleared when it is not a real reply: in a forum
// supergroup Telegram sets reply_to_message to the topic's forum_topic_created service message
// (or the thread root) on every topic message that is not an explicit reply. It mirrors
// extraction.ReplyTarget, which this leaf package cannot import (UTL-02).
func withRealReply(msg *gotgbot.Message) *gotgbot.Message {
	if msg == nil || msg.ReplyToMessage == nil {
		return msg
	}
	reply := msg.ReplyToMessage
	if reply.ForumTopicCreated == nil && (!msg.IsTopicMessage || msg.MessageThreadId == 0 || msg.MessageThreadId != reply.MessageId) {
		return msg
	}
	scoped := *msg
	scoped.ReplyToMessage = nil
	return &scoped
}

//nolint:dupl // ExtractNoteAndFilter shares media detection logic with ExtractWelcome
func ExtractNoteAndFilter(msg *gotgbot.Message, isFilter bool, language string) ExtractResult {
	if msg == nil {
		return invalidMessageResult(language)
	}
	msg = withRealReply(msg)

	var (
		rawText string
		args    = commandArgs(msg)
	)
	replyMsg := msg.ReplyToMessage

	setRawText(msg, args, &rawText)

	if replyMsg != nil && len(args) >= 1 {
		return extractReplyContent(replyMsg, rawText, strings.Join(args, " "), isFilter, language)
	}

	result := newExtractResult(isFilter, language)
	_buttons := make([]tgmd2html.ButtonV2, 0)
	if len(args) >= 2 && replyMsg == nil {
		result.KeyWord = args[0]
		result.Text = strings.Join(args[1:], " ")
		result.Text, _buttons = tgmd2html.MD2HTMLButtonsV2(result.Text)
		result.DataType = db.TEXT
	}

	finishExtract(&result, _buttons, isFilter, language)
	return result
}

// invalidMessageResult is the result for a nil message.
func invalidMessageResult(language string) ExtractResult {
	result := ExtractResult{DataType: -1}
	result.ErrorMsg, _ = i18n.MustNewTranslator(language).GetString("content_invalid_message")
	if result.ErrorMsg == "" {
		result.ErrorMsg = "Invalid message: message is nil"
	}
	return result
}

// extractReplyContent is the reply form of the note and filter extraction: the content is the replied-to
// message (its text, or its media with the caption as text), the keyword is the one the caller names and
// rawText is the markdown the text and buttons are read from. A replied-to message that carries an inline
// keyboard gives its link buttons instead of the ones written in the text.
func extractReplyContent(replyMsg *gotgbot.Message, rawText, keyword string, isFilter bool, language string) ExtractResult {
	result := newExtractResult(isFilter, language)
	result.KeyWord = keyword

	var _buttons []tgmd2html.ButtonV2
	if replyMsg.ReplyMarkup == nil {
		result.Text, _buttons = tgmd2html.MD2HTMLButtonsV2(rawText)
	} else {
		result.Text, _ = tgmd2html.MD2HTMLButtonsV2(rawText)
		_buttons = inlineKeyboardToButtonV2(replyMsg.ReplyMarkup)
	}

	if replyMsg.Text != "" {
		result.DataType = db.TEXT
	} else {
		result.FileID, result.DataType = extractMediaFromReply(replyMsg)
	}

	finishExtract(&result, _buttons, isFilter, language)
	return result
}

// ExtractTypedNoteOrFilter extracts the content of a filter or a note from a message that was typed or sent
// on its own, such as the reply the settings menu waits for, exactly as the command extracts it from the
// message it replies to: /filter K or /save K replying to content gives the same result for a one-word
// keyword K. The raw text is the one the reply form uses for a single argument, the caption's markdown when
// the message has a caption and no text and its text's markdown otherwise; the length refusals, the default
// button name, the dropped links and, for a note, the directives are the command's. A keyword of several
// words keeps the content's own text, where the command's reply form with two arguments reads the text from
// the command message instead (a quirk the typed form does not copy). A nil message gives the
// invalid-message refusal.
func ExtractTypedNoteOrFilter(content *gotgbot.Message, keyword string, isFilter bool, language string) ExtractResult {
	if content == nil {
		return invalidMessageResult(language)
	}
	rawText := content.OriginalMDV2()
	if content.Text == "" && content.Caption != "" {
		rawText = content.OriginalCaptionMDV2()
	}
	return extractReplyContent(content, rawText, keyword, isFilter, language)
}

func extractMediaFromReply(replyMsg *gotgbot.Message) (fileid string, dataType int) {
	if replyMsg == nil {
		return "", -1
	}
	if replyMsg.Sticker != nil {
		return replyMsg.Sticker.FileId, db.STICKER
	} else if replyMsg.Document != nil {
		return replyMsg.Document.FileId, db.DOCUMENT
	} else if len(replyMsg.Photo) > 0 {
		return replyMsg.Photo[len(replyMsg.Photo)-1].FileId, db.PHOTO
	} else if replyMsg.Audio != nil {
		return replyMsg.Audio.FileId, db.AUDIO
	} else if replyMsg.Voice != nil {
		return replyMsg.Voice.FileId, db.VOICE
	} else if replyMsg.Video != nil {
		return replyMsg.Video.FileId, db.VIDEO
	} else if replyMsg.Animation != nil {
		return replyMsg.Animation.FileId, db.DOCUMENT
	} else if replyMsg.VideoNote != nil {
		return replyMsg.VideoNote.FileId, db.VIDEO_NOTE
	}
	return "", -1
}

func ExtractWelcome(msg *gotgbot.Message, greetingType string, language string) WelcomeResult {
	msg = withRealReply(msg)
	var result WelcomeResult
	result.DataType = -1
	tr := i18n.MustNewTranslator(language)
	template, _ := tr.GetString("content_need_content")
	if template == "" {
		template = "You need to give me some content to %s users!"
	}
	result.ErrorMsg = fmt.Sprintf(template, greetingType)
	var (
		rawText string
		args    = commandArgs(msg)
	)
	_buttons := make([]tgmd2html.ButtonV2, 0)
	replyMsg := msg.ReplyToMessage

	setRawText(msg, args, &rawText)

	if len(args) >= 1 && msg.ReplyToMessage == nil {
		result.FileID = ""
		result.Text, _buttons = tgmd2html.MD2HTMLButtonsV2(rawText)
		result.DataType = db.TEXT
	} else if msg.ReplyToMessage != nil {
		if replyMsg.ReplyMarkup == nil {
			result.Text, _buttons = tgmd2html.MD2HTMLButtonsV2(rawText)
		} else {
			result.Text, _ = tgmd2html.MD2HTMLButtonsV2(rawText)
			_buttons = inlineKeyboardToButtonV2(replyMsg.ReplyMarkup)
		}
		if len(args) == 0 && replyMsg.Text != "" {
			result.DataType = db.TEXT
		} else {
			result.FileID, result.DataType = extractGreetingMedia(replyMsg)
		}
	}

	preFixes(_buttons, "Greeting", &result.Text, &result.DataType, result.FileID, &result.Buttons, &result.ErrorMsg, language)

	return result
}

func NotesParser(sent string) (pvtOnly, grpOnly, adminOnly, webPrev, protectedContent, noNotif bool, sentBack string) {
	if strings.IndexByte(sent, '{') < 0 {
		return false, false, false, false, false, false, sent
	}

	pvtOnly = strings.Contains(sent, "{private}")
	grpOnly = strings.Contains(sent, "{noprivate}")
	adminOnly = strings.Contains(sent, "{admin}")
	webPrev = strings.Contains(sent, "{preview}")
	protectedContent = strings.Contains(sent, "{protect}")
	noNotif = strings.Contains(sent, "{nonotif}")

	sent = notesDirectiveReplacer.Replace(sent)

	return pvtOnly, grpOnly, adminOnly, webPrev, protectedContent, noNotif, sent
}

// TextLengthRefusal returns the reply the commands send when a stored text is too long for Telegram: a message
// text above 4096 code points, or the caption of any media type above 1024. It returns "" when the length is
// fine. The count is the code points of the stored HTML, exactly as /setwelcome, /save and /filter count them.
// The commands and the settings message editor both call it, so the two cannot drift.
func TextLengthRefusal(text string, dataType int, language string) string {
	textRuneCount := utf8.RuneCountInString(text)

	var key string
	switch {
	case dataType == db.TEXT && textRuneCount > 4096:
		key = "content_text_too_long"
	case dataType != db.TEXT && textRuneCount > 1024:
		key = "content_caption_too_long"
	default:
		return ""
	}

	template, _ := i18n.MustNewTranslator(language).GetString(key)
	return fmt.Sprintf(template, textRuneCount)
}

// ValidButtonURL reports whether a button link may be stored: it must parse as a URL with the scheme http or
// https and a non-empty host. javascript:, file:, tg:, scheme-less and empty links are refused. The commands'
// button filter and the settings message editor both call it.
func ValidButtonURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// ExtractMedia returns the Telegram file ID and the stored media type of a message, with the choices the
// greeting commands make for a replied-to message: an animation first (a GIF is stored as db.ANIMATION with the
// animation's file ID, although Telegram also sets a document on it), then sticker, document, the largest photo,
// audio, voice, video and video note. Anything else, and a nil message, gives ("", -1). Notes, filters and pins
// do not use it and keep storing a GIF as a document. The settings message editor calls it for the message the
// owner sends.
func ExtractMedia(msg *gotgbot.Message) (fileID string, dataType int) {
	return extractGreetingMedia(msg)
}

// extractGreetingMedia is the media extraction of the greeting messages (/setwelcome, /setgoodbye and the
// message editor). It differs from extractMediaFromReply, which notes, filters and pins keep, only for a GIF:
// the animation is tested first and stored as db.ANIMATION, so Telegram can show its caption above it.
func extractGreetingMedia(m *gotgbot.Message) (fileID string, dataType int) {
	if m != nil && m.Animation != nil {
		return m.Animation.FileId, db.ANIMATION
	}
	return extractMediaFromReply(m)
}

func preFixes(buttons []tgmd2html.ButtonV2, defaultNameButton string, text *string, dataType *int, fileid string, dbButtons *[]db.Button, errorMsg *string, language string) {
	if refusal := TextLengthRefusal(*text, *dataType, language); refusal != "" {
		*dataType = -1
		*errorMsg = refusal
	} else {
		for i, button := range buttons {
			if button.Name == "" {
				buttons[i].Name = defaultNameButton
			}
		}

		buttonUrlFixer := func(_buttons *[]tgmd2html.ButtonV2) {
			validButtons := make([]tgmd2html.ButtonV2, 0, len(*_buttons))
			for _, btn := range *_buttons {
				if ValidButtonURL(btn.Content) {
					validButtons = append(validButtons, btn)
				}
			}
			*_buttons = validButtons
		}

		buttonUrlFixer(&buttons)
		*dbButtons = ConvertButtonV2ToDbButton(buttons)

		*text = strings.Trim(*text, "\n\t\r ")
		if *text == "" && fileid == "" {
			*dataType = -1
		}
	}
}

func setRawText(msg *gotgbot.Message, args []string, rawText *string) {
	msg = withRealReply(msg)
	replyMsg := msg.ReplyToMessage
	if replyMsg == nil {
		if msg.Text == "" && msg.Caption != "" {
			if text := CommandText(msg.OriginalCaptionMDV2()); text != "" {
				*rawText = text
			}
		} else if msg.Text != "" && msg.Caption == "" {
			if text := CommandText(msg.OriginalMDV2()); text != "" {
				*rawText = text
			}
		}
	} else {
		if replyMsg.Text == "" && replyMsg.Caption != "" {
			*rawText = replyMsg.OriginalCaptionMDV2()
		} else if replyMsg.Caption == "" && len(args) >= 2 {
			// The text after the command word and the first argument.
			if text := CommandText(CommandText(msg.OriginalMDV2())); text != "" {
				*rawText = text
			}
		} else {
			*rawText = replyMsg.OriginalMDV2()
		}
	}
}

func ConvertButtonV2ToDbButton(buttons []tgmd2html.ButtonV2) (btns []db.Button) {
	btns = make([]db.Button, len(buttons))
	for i, btn := range buttons {
		btns[i] = db.Button{
			Name:     btn.Name,
			Url:      btn.Content,
			SameLine: btn.SameLine,
		}
	}
	return
}

func RevertButtons(buttons []db.Button) string {
	var sb strings.Builder
	for _, btn := range buttons {
		if btn.SameLine {
			fmt.Fprintf(&sb, "\n[%s](buttonurl://%s:same)", btn.Name, btn.Url)
		} else {
			fmt.Fprintf(&sb, "\n[%s](buttonurl://%s)", btn.Name, btn.Url)
		}
	}
	return sb.String()
}

func inlineKeyboardToButtonV2(replyMarkup *gotgbot.InlineKeyboardMarkup) (btns []tgmd2html.ButtonV2) {
	btns = make([]tgmd2html.ButtonV2, 0)
	for _, inlineKeyboard := range replyMarkup.InlineKeyboard {
		if len(inlineKeyboard) > 1 {
			for i, button := range inlineKeyboard {
				if button.Url == "" {
					continue
				}

				sameline := true
				if i == 0 {
					sameline = false
				}
				btns = append(
					btns,
					tgmd2html.ButtonV2{
						Name:     button.Text,
						Content:  button.Url,
						SameLine: sameline,
					},
				)
			}
		} else if len(inlineKeyboard) > 0 && inlineKeyboard[0].Url != "" {
			btns = append(btns,
				tgmd2html.ButtonV2{
					Name:     inlineKeyboard[0].Text,
					Content:  inlineKeyboard[0].Url,
					SameLine: false,
				},
			)
		}
	}
	return
}
