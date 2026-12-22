package main

import (
	"context"
	"errors"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// joinCase is one way of answering a join request.
type joinCase struct {
	title  string
	answer string // approve, decline or queue
	webApp bool
	late   bool
}

var joinCases = []joinCase{
	{title: "a page is shown to the person first, then they are let in", answer: "approve", webApp: true},
	{title: "let the person in", answer: "approve"},
	{title: "refuse the person", answer: "decline"},
	{title: "leave the decision to the admins", answer: "queue"},
	{title: "let the person in, but answer too late", answer: "approve", late: true},
}

var errNoQueryID = errors.New("the join request had no query_id")

const assignAdvice = "The request arrived, but with no query_id, so the bot cannot screen it. " +
	"The bot must be chosen to process join requests: look in the group settings (join requests or invite links) " +
	"and in the bot's settings in @BotFather. Then run this test again. Decline the waiting request by hand."

func (s *session) join(ctx context.Context, webURL string) error {
	s.say("\nYou need: the second account is NOT in the group, and an invite link with \"Request admin approval\" on.")
	for _, c := range joinCases {
		err := s.joinOnce(ctx, c, webURL)
		switch {
		case errors.Is(err, errNoQueryID):
			s.say(assignAdvice)
			s.note("The request had no query_id. The other join cases were skipped.")
			return nil
		case errors.Is(err, errNothing):
			s.say("No join request arrived. Going on to the next case.")
			s.note("No join request arrived.")
		case err != nil:
			return err
		}
	}
	return nil
}

func (s *session) joinOnce(ctx context.Context, c joinCase, webURL string) error {
	if err := s.drain(ctx); err != nil {
		return err
	}
	s.step("Test: %s. If the second account is in the group, remove it first. "+
		"Then, from the second account, open the invite link and ask to join.", c.title)
	u, err := s.await(ctx, func(u gotgbot.Update) bool { return u.ChatJoinRequest != nil })
	if err != nil {
		return err
	}
	req, arrived := u.ChatJoinRequest, time.Now()
	s.learn(req.From)
	s.note("Join request from user %d; request time %d s before it arrived (by this computer's clock).",
		req.From.Id, arrived.Unix()-req.Date)
	if req.QueryId == "" {
		return errNoQueryID
	}
	s.guard.allowID(req.QueryId)
	// If the test stops here, the request is left to the admins.
	pending := s.onExit(func(ctx context.Context) {
		_, _ = s.bot.AnswerChatJoinRequestQueryWithContext(ctx, req.QueryId, "queue", nil)
	})

	if c.webApp {
		if err := s.showPage(ctx, req.QueryId, webURL, arrived); err != nil {
			return err
		}
	}
	if c.late {
		s.say("Waiting %s before answering, on purpose. Telegram's limit is 10 seconds.", s.cfg.lateDelay)
		if err := pause(ctx, s.cfg.lateDelay); err != nil {
			return err
		}
	}
	_, err = s.bot.AnswerChatJoinRequestQueryWithContext(ctx, req.QueryId, c.answer, nil)
	s.note("Answered %q %d ms after the request arrived (%s).", c.answer, time.Since(arrived).Milliseconds(), c.title)
	pending.done = err == nil
	if m, err := s.member(ctx, req.From.Id); err == nil {
		s.note("The account's status in the group now: %s.", m.Status)
	}
	return s.afterJoin(ctx, c)
}

func (s *session) showPage(ctx context.Context, queryID, webURL string, arrived time.Time) error {
	// The answer is in the report either way, so the error is not needed here.
	_, _ = s.bot.SendChatJoinRequestWebAppWithContext(ctx, queryID, webURL, nil)
	s.note("Asked to show the page %d ms after the request arrived.", time.Since(arrived).Milliseconds())
	if err := s.askYN(ctx, "Did a page open on the second account?"); err != nil {
		return err
	}
	if err := s.askText(ctx, "How did the page appear (by itself, after a button, not at all)?"); err != nil {
		return err
	}
	s.say("Close the page. The program now lets the person in.")
	return s.enter(ctx)
}

func (s *session) afterJoin(ctx context.Context, c joinCase) error {
	if err := s.askYN(ctx, "Is the second account in the group now?"); err != nil {
		return err
	}
	if err := s.askText(ctx, "What did the second account see?"); err != nil {
		return err
	}
	if c.answer != "queue" {
		return nil
	}
	if err := s.askYN(ctx, "Do you, as an admin, see the request waiting for a decision?"); err != nil {
		return err
	}
	s.say("Now decline that request by hand, so the account can ask again.")
	return s.enter(ctx)
}
