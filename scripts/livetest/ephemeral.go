package main

import (
	"context"
	"errors"
	"strconv"
	"time"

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
	s.say("eph_need")
	if err := s.drain(ctx); err != nil {
		return err
	}
	s.step("here_step", nil)
	if _, _, err := s.secondAccount(ctx, "here"); err != nil {
		return err
	}
	s.registerSecret(ctx)
	button := false
	for _, c := range ephemeralCases {
		if c.command == "" && !button {
			if !s.postButton(ctx) {
				s.say("no_button")
				s.note("The button message could not be sent.")
				continue
			}
			button = true
		}
		if err := s.ephemeralCase(ctx, c); err != nil {
			return err
		}
	}
	return nil
}

// ephemeralCase runs one case; a case nothing happened in is not the end.
func (s *session) ephemeralCase(ctx context.Context, c ephemeralCase) error {
	err := s.ephemeralOnce(ctx, c)
	switch {
	case errors.Is(err, errNothing):
		s.say("nothing")
		s.note("Nothing arrived.")
	case errors.Is(err, errSkipped):
		s.note("Skipped by the person.")
	default:
		return err
	}
	return nil
}

// registerSecret makes /secret a command only its sender sees, in this group,
// until the test ends.
func (s *session) registerSecret(ctx context.Context) {
	scope := gotgbot.BotCommandScopeChat{ChatId: s.group}
	_, err := s.bot.SetMyCommandsWithContext(ctx,
		[]gotgbot.BotCommand{{Command: secretCommand, Description: "Live test", IsEphemeral: true}},
		&gotgbot.SetMyCommandsOpts{Scope: scope})
	if err == nil {
		s.onExit(func(ctx context.Context) {
			_, _ = s.bot.DeleteMyCommandsWithContext(ctx, &gotgbot.DeleteMyCommandsOpts{Scope: scope})
		})
	}
}

func (s *session) postButton(ctx context.Context) bool {
	msg, err := s.bot.SendMessageWithContext(ctx, s.group, render(s.lang, "press_msg"), &gotgbot.SendMessageOpts{
		ReplyMarkup: gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{{Text: render(s.lang, "press_btn"), CallbackData: buttonData}},
		}},
	})
	if err != nil {
		return false
	}
	s.onExit(func(ctx context.Context) {
		_, _ = s.bot.DeleteMessageWithContext(ctx, s.group, msg.MessageId, nil)
	})
	return true
}

func (s *session) awaitTrigger(ctx context.Context, c ephemeralCase) (trigger, error) {
	if err := s.drain(ctx); err != nil {
		return trigger{}, err
	}
	mode := "mode_online"
	if c.offline {
		mode = "mode_offline"
	}
	if c.command != "" {
		s.step("send_step", func(lang string) []any { return []any{c.command, render(lang, mode)} })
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
	s.step("press_step", func(lang string) []any { return []any{render(lang, "press_btn"), render(lang, mode)} })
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
		s.say("go_offline", int(s.cfg.offlineDelay/time.Second))
		s.note("The second account is offline; sending after %s.", s.cfg.offlineDelay)
		if err := pause(ctx, s.cfg.offlineDelay); err != nil {
			return err
		}
	}
	msg, err := s.bot.SendMessageWithContext(ctx, s.group, render(s.lang, "private_msg"), &gotgbot.SendMessageOpts{
		EphemeralMessageParameters: &gotgbot.EphemeralMessageParameters{
			ReceiverUserId: t.userID, CallbackQueryId: t.callbackID,
		},
		ReplyParameters: t.reply,
	})
	if t.callbackID != "" {
		_, _ = s.bot.AnswerCallbackQueryWithContext(ctx, t.callbackID, nil)
	}
	if err != nil {
		return s.unfollowed(ctx, c.offline, "q_refused")
	}
	if msg.EphemeralMessageId == 0 {
		s.note("The answer has no ephemeral_message_id, so it cannot be edited or deleted.")
		return s.unfollowed(ctx, c.offline, "q_who")
	}
	return s.followEphemeral(ctx, t.userID, msg.EphemeralMessageId, c.offline)
}

// unfollowed asks about a message that cannot be edited or deleted.
func (s *session) unfollowed(ctx context.Context, offline bool, question string) error {
	if offline {
		s.say("offline_off")
	}
	return s.askText(ctx, question)
}

// followEphemeral asks what was seen after the send, after an edit and after a
// delete. Offline, the person is offline while each of the three happens.
func (s *session) followEphemeral(ctx context.Context, userID, id int64, offline bool) error {
	cleanup := s.onExit(func(ctx context.Context) {
		_, _ = s.bot.DeleteEphemeralMessageWithContext(ctx, s.group, userID, id, nil)
	})
	online := func() {
		if offline {
			s.say("offline_off")
		}
	}
	goOffline := func() error {
		if !offline {
			return nil
		}
		s.say("offline_on")
		return s.enter(ctx)
	}

	online()
	if err := s.askYN(ctx, "q_sees", render(s.lang, "private_msg")); err != nil {
		return err
	}
	if !offline {
		if err := s.askYN(ctx, "q_first_sees"); err != nil {
			return err
		}
	}

	if err := goOffline(); err != nil {
		return err
	}
	// The answers are in the report either way, so the errors are not needed.
	_, _ = s.bot.EditEphemeralMessageTextWithContext(ctx, s.group, userID, id,
		&gotgbot.EditEphemeralMessageTextOpts{Text: render(s.lang, "changed_msg")})
	online()
	if err := s.askYN(ctx, "q_changed", render(s.lang, "changed_msg")); err != nil {
		return err
	}

	if err := goOffline(); err != nil {
		return err
	}
	_, err := s.bot.DeleteEphemeralMessageWithContext(ctx, s.group, userID, id, nil)
	cleanup.done = err == nil
	online()
	if err := s.askYN(ctx, "q_gone"); err != nil {
		return err
	}
	return s.askText(ctx, "q_odd")
}
