package helpers

import (
	"context"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/errors"
)

func DeleteMessageWithErrorHandling(bot *gotgbot.Bot, chatId, messageId int64) error {
	_, _, err := DeleteMessageReporting(bot, chatId, messageId)
	return err
}

// IsMessageGone reports a failed delete of a message that is no longer there.
func IsMessageGone(err error) bool {
	return err != nil && strings.Contains(err.Error(), "message to delete not found")
}

// DeleteMessageReporting is DeleteMessageWithErrorHandling that also says what became of the message.
// deleted: Telegram deleted it now. gone: it is not in the chat any more, whoever deleted it. A message
// that cannot be deleted is neither, with no error.
func DeleteMessageReporting(bot *gotgbot.Bot, chatId, messageId int64) (deleted, gone bool, err error) {
	_, err = bot.DeleteMessage(chatId, messageId, nil)
	if err != nil {
		errStr := err.Error()
		gone = IsMessageGone(err)
		if gone || strings.Contains(errStr, "message can't be deleted") {
			log.WithFields(log.Fields{
				"chat_id":    chatId,
				"message_id": messageId,
				"error":      errStr,
			}).Debug("Message already deleted or can't be deleted")
			return false, gone, nil
		}
		return false, false, errors.Wrapf(err, "failed to delete message %d in chat %d", messageId, chatId)
	}
	return true, true, nil
}

func IsPermissionError(errStr string) bool {
	return strings.Contains(errStr, "not enough rights to send text messages") ||
		strings.Contains(errStr, "have no rights to send a message") ||
		strings.Contains(errStr, "CHAT_WRITE_FORBIDDEN") ||
		strings.Contains(errStr, "CHAT_RESTRICTED") ||
		strings.Contains(errStr, "need administrator rights in the channel chat")
}
func SendMessageWithErrorHandling(bot *gotgbot.Bot, chatId int64, text string, opts *gotgbot.SendMessageOpts) (*gotgbot.Message, error) {
	return SendMessageWithErrorHandlingContext(context.Background(), bot, chatId, text, opts)
}

func SendMessageWithErrorHandlingContext(ctx context.Context, bot *gotgbot.Bot, chatId int64, text string, opts *gotgbot.SendMessageOpts) (*gotgbot.Message, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cache.IsChatRestricted(chatId) {
		log.WithField("chat_id", chatId).Debug("[Helpers] Skipping send to restricted chat")
		return nil, nil
	}
	sentAt := time.Now()
	msg, err := bot.SendMessageWithContext(ctx, chatId, text, opts)
	if err != nil {
		errStr := err.Error()
		if IsPermissionError(errStr) {
			cache.MarkChatRestricted(chatId)
			log.WithFields(log.Fields{
				"chat_id": chatId,
				"error":   errStr,
			}).Debug("Bot lacks permission to send messages in this chat")
			return nil, nil
		}
		return nil, errors.Wrapf(err, "failed to send message to chat %d", chatId)
	}
	cache.MarkChatNotRestrictedIfOlder(chatId, sentAt)
	return msg, nil
}

func IsExpectedTelegramError(err error) bool {
	if err == nil {
		return false
	}

	errStr := err.Error()

	expectedErrors := []string{
		"CHAT_RESTRICTED",
		"bot was kicked from the",
		"bot was blocked by the user",
		"Forbidden: bot was kicked",
		"Forbidden: bot is not a member",

		"message thread not found",
		"thread not found",

		"group chat was deactivated",
		"chat not found",
		"group chat was upgraded to a supergroup",

		"timeout awaiting response headers",
		"http2: timeout",
		"context deadline exceeded",

		"not enough rights to restrict/unrestrict chat member",
		"not enough rights to send text messages",
		"not enough rights to",
		"bot lacks permission",

		"message can't be deleted",
		"message to delete not found",

		"TOPIC_CLOSED",
	}

	for _, expectedErr := range expectedErrors {
		if strings.Contains(errStr, expectedErr) {
			return true
		}
	}

	return false
}
