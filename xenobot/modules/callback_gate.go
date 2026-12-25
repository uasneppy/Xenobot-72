package modules

import (
	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// Telegram delivers whatever data a modified client sends for a button press, on any message of the
// bot, whether or not that message has such a button. The callback gate runs before every other
// handler and ends each press whose data is not on the keyboard of the message it names, so no
// handler can be pointed at a message it did not make (a help page over a report card, say).
//
// The update carries the keyboard the message has now. What cannot be proved is refused:
//   - a keyboard that was edited since the member's screen was drawn: the press is out of date;
//   - a message with no keyboard at all: none of its buttons exists any more, or none ever did;
//   - an inaccessible message, or none: there is no keyboard to compare with. The bot sends nothing
//     in inline mode, so a press without a message is never one of its own buttons.
//
// Buttons that open a link, a web app or a chat send no callback, and a game press has no data; no
// handler of the bot takes the latter, so the gate leaves it alone.

// callbackGateGroup comes before every other handler group.
const callbackGateGroup = -12

var callbackGateModule = moduleStruct{moduleName: "CallbackGate"}

// LoadCallbackGate registers the gate.
func LoadCallbackGate(dispatcher *ext.Dispatcher) {
	dispatcher.AddHandlerToGroup(handlers.NewCallback(nil, callbackGate).SetAllowChannel(true), callbackGateGroup)
}

func init() {
	RegisterLegacyModule(callbackGateModule.moduleName, 0, LoadCallbackGate)
}

// callbackGate lets a press through when its data is on the message's own keyboard.
func callbackGate(b *gotgbot.Bot, ctx *ext.Context) error {
	query, ok := callbackQueryFromContext(ctx)
	if !ok || query.Data == "" {
		return ext.ContinueGroups
	}
	if callbackDataOnKeyboard(query) {
		return ext.ContinueGroups
	}
	fields := log.Fields{"user_id": query.From.Id}
	if query.Message != nil {
		fields["chat_id"] = query.Message.GetChat().Id
	}
	log.WithFields(fields).Debug("[CallbackGate] Press refused: its data is not on the message's keyboard")
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	text, _ := tr.GetString("common_callback_expired")
	_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: text})
	return ext.EndGroups
}

// callbackDataOnKeyboard reports whether a button of the pressed message carries the press's data.
func callbackDataOnKeyboard(query *gotgbot.CallbackQuery) bool {
	var msg *gotgbot.Message
	switch m := query.Message.(type) {
	case *gotgbot.Message:
		msg = m
	case gotgbot.Message:
		msg = &m
	}
	if msg == nil || msg.ReplyMarkup == nil {
		return false
	}
	for _, row := range msg.ReplyMarkup.InlineKeyboard {
		for _, button := range row {
			if button.CallbackData == query.Data {
				return true
			}
		}
	}
	return false
}
