package main

import (
	"context"
	"errors"
	"strconv"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

const (
	plainCommand  = "plain"  // an ordinary command
	secretCommand = "secret" // registered as a command only the sender sees
	buttonData    = "lt-show"
)

// trigger is what a private message answers.
type trigger struct {
	userID     int64
	reply      *gotgbot.ReplyParameters
	callbackID string
}

type ephemeralCase struct {
	command string // empty means the button
	offline bool
}

var ephemeralCases = []ephemeralCase{
	{command: plainCommand},
	{command: secretCommand},
	{},
	{command: plainCommand, offline: true},
	{offline: true},
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func plural(n int) string {
	if n == 1 {
		return "1 character"
	}
	return strconv.Itoa(n) + " characters"
}

func (s *session) ephemeral(ctx context.Context) error {
	s.say("\nYou need two phones or apps: the first account (you) and the second account, both looking at the test group.")
	scope := gotgbot.BotCommandScopeChat{ChatId: s.group}
	_, err := s.bot.SetMyCommandsWithContext(ctx,
		[]gotgbot.BotCommand{{Command: secretCommand, Description: "Live test", IsEphemeral: true}},
		&gotgbot.SetMyCommandsOpts{Scope: scope})
	if err == nil {
		s.onExit(func(ctx context.Context) {
			_, _ = s.bot.DeleteMyCommandsWithContext(ctx, &gotgbot.DeleteMyCommandsOpts{Scope: scope})
		})
	}
	button := false
	for _, c := range ephemeralCases {
		if c.command == "" && !button {
			if err := s.postButton(ctx); err != nil {
				return err
			}
			button = true
		}
		err := s.ephemeralOnce(ctx, c)
		if errors.Is(err, errNothing) {
			s.say("Nothing arrived. Going on to the next case.")
			s.note("Nothing arrived.")
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *session) postButton(ctx context.Context) error {
	msg, err := s.bot.SendMessageWithContext(ctx, s.group, "Live test: press the button.", &gotgbot.SendMessageOpts{
		ReplyMarkup: gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{{Text: "Show me", CallbackData: buttonData}},
		}},
	})
	if err != nil {
		s.say("The button message could not be sent, so the button cases will find nothing.")
		return nil
	}
	s.onExit(func(ctx context.Context) {
		_, _ = s.bot.DeleteMessageWithContext(ctx, s.group, msg.MessageId, nil)
	})
	return nil
}

func (s *session) awaitTrigger(ctx context.Context, c ephemeralCase) (trigger, error) {
	if err := s.drain(ctx); err != nil {
		return trigger{}, err
	}
	mode := "Keep the second account online."
	if c.offline {
		mode = "This is the offline test: be ready to switch on airplane mode on the second phone right after you do it."
	}
	if c.command != "" {
		s.step("From the second account, send /%s in the test group. %s", c.command, mode)
		msg, err := s.awaitCommand(ctx, c.command)
		if err != nil {
			return trigger{}, err
		}
		reply := &gotgbot.ReplyParameters{MessageId: msg.MessageId}
		if msg.EphemeralMessageId != 0 {
			reply = &gotgbot.ReplyParameters{EphemeralMessageId: msg.EphemeralMessageId}
		}
		s.note("The command came from user %d; it was itself a private (ephemeral) message: %t.",
			msg.From.Id, msg.EphemeralMessageId != 0)
		return trigger{userID: msg.From.Id, reply: reply}, nil
	}
	s.step("From the second account, press the button \"Show me\" under the bot's message. %s", mode)
	u, err := s.await(ctx, func(u gotgbot.Update) bool {
		return u.CallbackQuery != nil && u.CallbackQuery.Data == buttonData
	})
	if err != nil {
		return trigger{}, err
	}
	q := u.CallbackQuery
	s.learn(q.From)
	s.guard.allowID(q.Id)
	s.note("The button was pressed by user %d.", q.From.Id)
	return trigger{userID: q.From.Id, callbackID: q.Id}, nil
}

func (s *session) ephemeralOnce(ctx context.Context, c ephemeralCase) error {
	t, err := s.awaitTrigger(ctx, c)
	if err != nil {
		return err
	}
	if c.offline {
		s.say("Switch on airplane mode on the second phone NOW. The message is sent in %s.", s.cfg.offlineDelay)
		s.note("The second account is offline; sending after %s.", s.cfg.offlineDelay)
		if err := pause(ctx, s.cfg.offlineDelay); err != nil {
			return err
		}
	}
	msg, err := s.bot.SendMessageWithContext(ctx, s.group, "Only you can see this. Live test.", &gotgbot.SendMessageOpts{
		EphemeralMessageParameters: &gotgbot.EphemeralMessageParameters{
			ReceiverUserId: t.userID, CallbackQueryId: t.callbackID,
		},
		ReplyParameters: t.reply,
	})
	if t.callbackID != "" {
		_, _ = s.bot.AnswerCallbackQueryWithContext(ctx, t.callbackID, nil)
	}
	if err != nil {
		return s.askText(ctx, "Telegram refused. What did the second account see?")
	}
	if msg.EphemeralMessageId == 0 {
		s.note("The answer has no ephemeral_message_id, so it cannot be edited or deleted.")
		return s.askText(ctx, "Who can see the message, and what does it look like?")
	}
	return s.followEphemeral(ctx, t.userID, msg.EphemeralMessageId, c.offline)
}

// followEphemeral asks what was seen after the send, after an edit and after a
// delete. Offline, the person is offline while each of the three happens.
func (s *session) followEphemeral(ctx context.Context, userID, id int64, offline bool) error {
	cleanup := s.onExit(func(ctx context.Context) {
		_, _ = s.bot.DeleteEphemeralMessageWithContext(ctx, s.group, userID, id, nil)
	})
	back := ""
	if offline {
		back = "Switch airplane mode off, wait a few seconds, then answer. "
	}
	goOffline := func() error {
		if !offline {
			return nil
		}
		s.say("Switch airplane mode ON again on the second phone.")
		return s.enter(ctx)
	}

	if err := s.askYN(ctx, back+"Does the second account see the message \"Only you can see this\"?"); err != nil {
		return err
	}
	if !offline {
		if err := s.askYN(ctx, "Does the FIRST account (you) see that message?"); err != nil {
			return err
		}
	}

	if err := goOffline(); err != nil {
		return err
	}
	// The answers are in the report either way, so the errors are not needed.
	_, _ = s.bot.EditEphemeralMessageTextWithContext(ctx, s.group, userID, id,
		&gotgbot.EditEphemeralMessageTextOpts{Text: "Changed. Live test."})
	if err := s.askYN(ctx, back+"Does the message now say \"Changed\"?"); err != nil {
		return err
	}

	if err := goOffline(); err != nil {
		return err
	}
	_, err := s.bot.DeleteEphemeralMessageWithContext(ctx, s.group, userID, id, nil)
	cleanup.done = err == nil
	if err := s.askYN(ctx, back+"Is the message gone from the second account?"); err != nil {
		return err
	}
	return s.askText(ctx, "Anything odd here (a second copy, a notification, a late arrival)?")
}
