package modules

import (
	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
)

// A setting command asks for more than being an administrator: the creator, or an administrator who
// holds the Telegram right that covers what it changes. chat is the chat being changed (the connected
// one in a private chat). A refusal is answered in the chat the command came from; an anonymous admin
// with AnonAdmin off gets the proof prompt instead, so each such command is registered for re-entry.

func requireRestrictRight(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, userID int64) bool {
	if chat_status.CanUserRestrict(b, ctx, chat, userID) {
		return true
	}
	chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_restrict_cmd_error", "chat_status_restrict_button_error")
	return false
}

func requireChangeInfoRight(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, userID int64) bool {
	if chat_status.CanUserChangeInfo(b, ctx, chat, userID) {
		return true
	}
	chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_change_info_cmd_error", "chat_status_change_info_button_error")
	return false
}
