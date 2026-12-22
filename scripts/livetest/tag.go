package main

import (
	"context"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

const (
	botTag      = "lt-bot"
	botTagAgain = "lt-again"
)

func (s *session) tag(ctx context.Context) error {
	userID, original, err := s.tagTarget(ctx)
	if err != nil {
		return err
	}
	s.onExit(func(ctx context.Context) {
		s.note("Putting back the tag the member had before.")
		s.setTag(ctx, userID, original, "the tag from before the test")
	})

	s.step("The bot sets the tag %q on the second account.", botTag)
	s.setTag(ctx, userID, botTag, "what the bot set")
	if err := s.askYN(ctx, "Do you see the tag next to the second account's name? (Send a message from it to check.)"); err != nil {
		return err
	}
	s.step("The bot removes the tag.")
	s.setTag(ctx, userID, "", "empty")
	if err := s.askYN(ctx, "Is the tag gone?"); err != nil {
		return err
	}

	s.step("The bot sets its tag again. Then you, as an admin, change that member's tag BY HAND to a different word " +
		"(not a name).")
	_, _ = s.bot.SetChatMemberTagWithContext(ctx, s.group, userID, &gotgbot.SetChatMemberTagOpts{Tag: botTag})
	if err := s.enter(ctx); err != nil {
		return err
	}
	s.readTag(ctx, userID, botTag, "what the bot set")
	if err := s.askYN(ctx, "Did the app let you change the tag by hand?"); err != nil {
		return err
	}

	s.step("The bot now tries to replace the tag you set by hand.")
	s.setTag(ctx, userID, botTagAgain, "what the bot set")
	if err := s.askText(ctx, "What tag does the member have now: yours, the bot's (lt-again), or none?"); err != nil {
		return err
	}
	if err := s.collect(ctx); err != nil {
		return err
	}
	s.tagUpdates(userID)
	return nil
}

// tagTarget finds the ordinary member whose tag is tested.
func (s *session) tagTarget(ctx context.Context) (userID int64, original string, err error) {
	if err := s.drain(ctx); err != nil {
		return 0, "", err
	}
	s.step("From the second account (an ordinary member, NOT an admin), send /tagme in the test group.")
	for {
		msg, err := s.awaitCommand(ctx, "tagme")
		if err != nil {
			return 0, "", err
		}
		m, err := s.member(ctx, msg.From.Id)
		if err != nil {
			return 0, "", err
		}
		if m.Status == "member" || m.Status == "restricted" {
			s.note("The test member is user %d, status %s; had a tag before: %t.", msg.From.Id, m.Status, m.Tag != "")
			return msg.From.Id, m.Tag, nil
		}
		s.say("That account is %q. Tags are for ordinary members: send /tagme from an account that is not an admin.", m.Status)
	}
}

func (s *session) setTag(ctx context.Context, userID int64, tag, expectation string) {
	// The answer is in the report either way, so the error is not needed here.
	_, _ = s.bot.SetChatMemberTagWithContext(ctx, s.group, userID, &gotgbot.SetChatMemberTagOpts{Tag: tag})
	s.readTag(ctx, userID, tag, expectation)
}

// readTag records whether the tag read back is the expected one. The tag's text
// is not recorded: a person may have typed a name.
func (s *session) readTag(ctx context.Context, userID int64, want, expectation string) {
	m, err := s.member(ctx, userID)
	if err != nil {
		return
	}
	result := compareTag(m.Tag, want, expectation)
	s.say("  Read back: the tag is %s.", result)
	s.note("Read back with getChatMember: the tag is %s.", result)
}

func compareTag(got, want, expectation string) string {
	switch got {
	case want:
		return "the same as " + expectation
	case "":
		return "empty, not " + expectation
	}
	return "different from " + expectation + " (" + plural(utf8.RuneCountInString(got)) + ")"
}

// tagUpdates records whether Telegram told the bot who changed the tag.
func (s *session) tagUpdates(userID int64) {
	found := 0
	for _, u := range s.seen {
		c := u.ChatMember
		if c == nil || c.NewChatMember == nil || c.NewChatMember.GetUser().Id != userID {
			continue
		}
		found++
		who := "the bot"
		if c.From.Id != s.bot.Id {
			s.learn(c.From)
			who = "user " + itoa(c.From.Id)
		}
		s.note("chat_member update: changed by %s; the new tag is %s.", who,
			compareTag(c.NewChatMember.MergeChatMember().Tag, botTag, "what the bot set"))
	}
	s.note("chat_member updates about this member during the test: %d.", found)
}
