package modules

import (
	"context"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// The front door of the admin guard: a command and a button of a paused admin end the update before
// anything serves them, and say why. The authority checks behind it (chat_status.IsPaused) hold the
// doors this one does not stand before: the bot's private chat, log channels and Staff Groups. It
// shares the callback gate's group, after the gate.

var adminGuardModule = moduleStruct{moduleName: "AdminGuard"}

// guardNotice is how often one paused admin is told: once a minute, and at most 30 lines a minute
// in a group.
var guardNotice = commandBudget{"guard", func() (time.Duration, int) { return time.Minute, 30 }}

// LoadAdminGuard registers the door and the alert's buttons.
func LoadAdminGuard(dispatcher *ext.Dispatcher) {
	dispatcher.AddHandlerToGroup(guardDoorHandler{}, callbackGateGroup)
	dispatcher.AddHandlerToGroup(handlers.NewCallback(nil, guardDoorButton).SetAllowChannel(true), callbackGateGroup)
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix(guardCallbackNamespace+"|"), guardCallback).
		SetAllowChannel(true))
}

func init() {
	RegisterLegacyModule(adminGuardModule.moduleName, 2, LoadAdminGuard)
}

// guardSender is who a message is judged as: the anonymous admin account for a group speaking as
// itself, nobody for a message sent as another chat.
func guardSender(msg *gotgbot.Message) (int64, bool) {
	if msg.SenderChat != nil {
		return lockdownGroupAnonymousBot, msg.SenderChat.Id == msg.Chat.Id
	}
	if msg.From == nil {
		return 0, false
	}
	return msg.From.Id, true
}

func guardGroupType(chatType string) bool {
	return chatType == gotgbot.ChatTypeGroup || chatType == gotgbot.ChatTypeSupergroup
}

type guardDoorHandler struct{}

func (guardDoorHandler) Name() string { return "admin_guard_door" }

// CheckUpdate takes a group command of this bot.
func (guardDoorHandler) CheckUpdate(b *gotgbot.Bot, ctx *ext.Context) bool {
	msg := ctx.Message
	return msg != nil && guardGroupType(msg.Chat.Type) && !helpers.IsAutomaticForward(msg) && ownBotCommand(b, msg)
}

// HandleUpdate ends a paused admin's command.
func (guardDoorHandler) HandleUpdate(b *gotgbot.Bot, ctx *ext.Context) (err error) {
	err = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("guardDoor", "AdminGuard")

	msg := ctx.Message
	userID, ok := guardSender(msg)
	if !ok || !chat_status.IsPaused(msg.Chat.Id, userID) {
		return err
	}
	if guardNotice.allow(context.Background(), msg.Chat.Id, userID) {
		_, sendErr := msg.Reply(b, settingsText(ctxTr(ctx), "guard_blocked"), &gotgbot.SendMessageOpts{
			ParseMode:       formatting.HTML,
			ReplyParameters: &gotgbot.ReplyParameters{MessageId: msg.MessageId, AllowSendingWithoutReply: true},
		})
		if sendErr != nil {
			log.Warnf("[AdminGuard] a paused admin of chat %d was not answered: %s", msg.Chat.Id, forwardBlockErrClass(sendErr))
		}
	}
	return ext.EndGroups
}

// guardDoorButton ends a paused admin's press in a group.
func guardDoorButton(b *gotgbot.Bot, ctx *ext.Context) (err error) {
	err = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("guardDoorButton", "AdminGuard")

	query, ok := callbackQueryFromContext(ctx)
	if !ok || query.Message == nil {
		return err
	}
	chat := query.Message.GetChat()
	if !guardGroupType(chat.Type) || !chat_status.IsPaused(chat.Id, query.From.Id) {
		return err
	}
	if _, sendErr := query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{
		Text: settingsText(ctxTr(ctx), "guard_blocked"), ShowAlert: true,
	}); sendErr != nil {
		log.Debugf("[AdminGuard] a paused admin's press in chat %d was not answered: %s", chat.Id, forwardBlockErrClass(sendErr))
	}
	return ext.EndGroups
}
