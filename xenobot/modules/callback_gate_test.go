//go:build testtools

package modules

import (
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// Data that is not on the message's own keyboard never reaches a handler, whatever module it names.
func TestCallbackGate(t *testing.T) {
	withRealLocales(t)
	withFreshHelpRegistry(t)
	previousDisable := append([]string(nil), helpers.DisableCmds...)
	t.Cleanup(func() { helpers.DisableCmds = previousDisable })
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadAllModules(dispatcher)
	LoadHelp(dispatcher)

	const helpData = "helpq|v1|m=BackStart"
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Facility"}
	member := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Member"}
	message := func(rows ...[]gotgbot.InlineKeyboardButton) *gotgbot.Message {
		m := &gotgbot.Message{MessageId: 10, Date: 1, Chat: chat, Text: "Report card"}
		if rows != nil {
			m.ReplyMarkup = &gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
		}
		return m
	}
	other := []gotgbot.InlineKeyboardButton{{Text: "Resolve", CallbackData: "report|v1|a=x"}, {Text: "Link", Url: "https://example.com"}}

	for name, tc := range map[string]struct {
		data    string
		message gotgbot.MaybeInaccessibleMessage
		edits   int
	}{
		"help over a report card": {helpData, message(other), 0},
		"about":                   {"about|v1|a=main", message(other), 0},
		"configuration":           {"configuration|v1|s=x", message(other), 0},
		"formatting":              {"formatting|v1|m=random", message(other), 0},
		"reactions help":          {"reactions_help|v1|action=add", message(other), 0},
		"connection buttons":      {"connbtns|v1|t=User", message(other), 0},
		"no keyboard":             {helpData, message(), 0},
		"inaccessible message":    {helpData, &gotgbot.InaccessibleMessage{Chat: chat, MessageId: 10}, 0},
		"no message":              {helpData, nil, 0},
		"its own button":          {helpData, message(other, []gotgbot.InlineKeyboardButton{{Text: "Back", CallbackData: helpData}}), 1},
	} {
		t.Run(name, func(t *testing.T) {
			client := newModuleBotClient()
			err := dispatcher.ProcessUpdate(newModuleTestBot(client), &gotgbot.Update{UpdateId: 1, CallbackQuery: &gotgbot.CallbackQuery{
				Id: "press", From: member, Message: tc.message, Data: tc.data,
			}}, nil)
			if err != nil {
				t.Fatalf("ProcessUpdate: %v", err)
			}
			if got := len(client.callsFor("editMessageText")); got != tc.edits {
				t.Errorf("editMessageText calls = %d, want %d", got, tc.edits)
			}
			answers := client.callsFor("answerCallbackQuery")
			if len(answers) != 1 {
				t.Fatalf("answers = %d, want 1", len(answers))
			}
			if tc.edits == 0 && answers[0].Params["text"] != "Ця кнопка застаріла." {
				t.Errorf("answer = %v", answers[0].Params["text"])
			}
		})
	}
}
