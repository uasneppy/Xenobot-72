package modules

import (
	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/connections"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// canUserConnectToChat judges the person before anything about the chat is stored, and accepts only
// a chat the bot is in: a public group can be read without being in it.
func canUserConnectToChat(b *gotgbot.Bot, chatID, userID int64) (bool, string) {
	chat := &gotgbot.Chat{Id: chatID}
	allowed := chat_status.IsUserAdmin(b, chatID, userID) ||
		(connections.GetChatConnectionSetting(chatID).AllowConnect && chat_status.IsUserInChat(b, chat, userID))
	if allowed && chat_status.IsUserInChat(b, chat, b.Id) {
		return true, ""
	}

	log.WithFields(log.Fields{
		"chatId":      chatID,
		"userId":      userID,
		"userAllowed": allowed,
	}).Warn("[Connections] Connection request denied")
	if allowed {
		return false, "extraction_chat_not_found"
	}
	return false, "connections_connect_connection_disabled"
}

// connectLookupAllowed takes the person's pause between two chat lookups in private, and tells them
// when it is too early: each lookup is a getChat call for a chat they chose, and lookups by username
// share the limit /ban @name needs.
func connectLookupAllowed(b *gotgbot.Bot, ctx *ext.Context, userID int64) bool {
	if ok, _ := ratelimit.GetBackupRateLimiter().AcquireConnectLookup(userID); ok {
		return true
	}
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	text, _ := tr.GetString("connections_connect_wait")
	_, _ = ctx.EffectiveMessage.Reply(b, text, formatting.Shtml())
	return false
}
