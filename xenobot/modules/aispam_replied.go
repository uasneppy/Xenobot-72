package modules

import (
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
)

// aispamReplied is what the AI spam filter keeps of the message a judged one replies to: the text, and what
// it takes to ask later whether it was taken back. Its author's ID is never sent.
type aispamReplied struct {
	messageID, userID, sentAt int64
	text                      string
}

// aispamRepliedTo is the message of the same chat that msg replies to, with its text or caption; the zero
// value for none, for a reply to another chat and for a reply to this bot, whose own messages name members.
func aispamRepliedTo(b *gotgbot.Bot, msg *gotgbot.Message) aispamReplied {
	target := extraction.ReplyTarget(msg)
	if target == nil || msg.ExternalReply != nil || target.Chat.Id != msg.Chat.Id {
		return aispamReplied{}
	}
	replied := aispamReplied{messageID: target.MessageId, sentAt: target.Date, text: target.Text}
	if replied.text == "" {
		replied.text = target.Caption
	}
	if target.From != nil {
		if target.From.Id == b.Id {
			return aispamReplied{}
		}
		replied.userID = target.From.Id
	}
	if strings.TrimSpace(replied.text) == "" {
		return aispamReplied{}
	}
	return replied
}

// repliedText is the replied-to text to send, read when the check runs: "" once that message was taken back
// (/aiforget, its author's /forgetme) or removed by moderation, and also when the marks cannot be read.
func (t aispamTask) repliedText() string {
	r := t.replied
	if r.text == "" || chatTakenBack(aispamContext(), chatRedisClient(), t.chatID, r.userID, r.sentAt, r.messageID) {
		return ""
	}
	return r.text
}
