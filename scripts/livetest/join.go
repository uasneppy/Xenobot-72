package main

import (
	"context"
	"errors"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// joinCase is one way of answering a join request.
type joinCase struct {
	title  string // a key of texts
	answer string // approve, decline or queue
	webApp bool
	late   bool
}

var joinCases = []joinCase{
	{title: "case_page", answer: "approve", webApp: true},
	{title: "case_approve", answer: "approve"},
	{title: "case_decline", answer: "decline"},
	{title: "case_queue", answer: "queue"},
	{title: "case_late", answer: "approve", late: true},
}

var errNoQueryID = errors.New("the join request had no query_id")

func (s *session) join(ctx context.Context, webURL string) error {
	s.say("join_need")
	for _, c := range joinCases {
		err := s.joinOnce(ctx, c, webURL)
		switch {
		case errors.Is(err, errNoQueryID):
			s.note("The request had no query_id. The other join cases were skipped.")
			// The next run needs the account outside the group, so it is not asked back.
			return nil
		case errors.Is(err, errNothing):
			s.say("no_request")
			s.note("No join request arrived.")
		case errors.Is(err, errSkipped):
			s.note("Skipped by the person.")
		case err != nil:
			return err
		}
	}
	if s.second == 0 {
		return nil
	}
	// tag and ephemeral need the second account inside.
	return s.ensureInGroup(ctx, s.second)
}

func (s *session) joinOnce(ctx context.Context, c joinCase, webURL string) error {
	if err := s.drain(ctx); err != nil {
		return err
	}
	s.step("join_step", func(lang string) []any { return []any{render(lang, c.title)} })
	u, err := s.await(ctx, func(u gotgbot.Update) bool { return u.ChatJoinRequest != nil })
	if err != nil {
		return err
	}
	req, arrived := u.ChatJoinRequest, time.Now()
	s.learn(req.From)
	s.second = req.From.Id
	s.note("Join request from user %d; request time %d s before it arrived (by this computer's clock).",
		req.From.Id, arrived.Unix()-req.Date)
	if req.QueryId == "" {
		s.say("no_query")
		if err := s.byHand(ctx); err != nil {
			return err
		}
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
		s.say("late_wait", int(s.cfg.lateDelay/time.Second))
		if err := pause(ctx, s.cfg.lateDelay); err != nil {
			return err
		}
	}
	_, answerErr := s.bot.AnswerChatJoinRequestQueryWithContext(ctx, req.QueryId, c.answer, nil)
	s.note("Answered %q %d ms after the request arrived (%s).", c.answer, time.Since(arrived).Milliseconds(), render("en", c.title))
	pending.done = answerErr == nil
	if m, err := s.member(ctx, req.From.Id); err == nil {
		s.note("The account's status in the group now: %s.", m.Status)
	}
	if err := s.afterJoin(ctx, c); err != nil {
		return err
	}
	// A request left waiting would stop the account from asking again.
	if answerErr != nil || c.answer == "queue" {
		if err := s.byHand(ctx); err != nil {
			return err
		}
		pending.done = true
	}
	return nil
}

func (s *session) byHand(ctx context.Context) error {
	s.say("by_hand")
	return s.enter(ctx)
}

func (s *session) showPage(ctx context.Context, queryID, webURL string, arrived time.Time) error {
	// The answer is in the report either way, so the error is not needed here.
	_, _ = s.bot.SendChatJoinRequestWebAppWithContext(ctx, queryID, webURL, nil)
	s.note("Asked to show the page %d ms after the request arrived.", time.Since(arrived).Milliseconds())
	if err := s.askYN(ctx, "q_opened"); err != nil {
		return err
	}
	if err := s.askText(ctx, "q_how"); err != nil {
		return err
	}
	s.say("close_page")
	return s.enter(ctx)
}

func (s *session) afterJoin(ctx context.Context, c joinCase) error {
	if err := s.askYN(ctx, "q_member"); err != nil {
		return err
	}
	if err := s.askText(ctx, "q_saw"); err != nil {
		return err
	}
	if c.answer != "queue" {
		return nil
	}
	return s.askYN(ctx, "q_waiting")
}
