package main

import (
	"context"
	"strconv"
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

	s.step("tag_set", func(string) []any { return []any{botTag} })
	s.setTag(ctx, userID, botTag, "what the bot set")
	if err := s.askYN(ctx, "q_tag_seen"); err != nil {
		return err
	}
	s.step("tag_remove", nil)
	s.setTag(ctx, userID, "", "empty")
	if err := s.askYN(ctx, "q_tag_gone"); err != nil {
		return err
	}

	s.step("tag_byhand", nil)
	_, _ = s.bot.SetChatMemberTagWithContext(ctx, s.group, userID, &gotgbot.SetChatMemberTagOpts{Tag: botTag})
	if err := s.enter(ctx); err != nil {
		return err
	}
	s.readTag(ctx, userID, botTag, "what the bot set")
	if err := s.askYN(ctx, "q_could"); err != nil {
		return err
	}

	s.step("tag_over", nil)
	s.setTag(ctx, userID, botTagAgain, "what the bot set")
	if err := s.askText(ctx, "q_tag_now"); err != nil {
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
	s.step("tag_step", nil)
	msg, m, err := s.secondAccount(ctx, "tagme")
	if err != nil {
		return 0, "", err
	}
	s.note("The test member is user %d, status %s; had a tag before: %t.", msg.From.Id, m.Status, m.Tag != "")
	return msg.From.Id, m.Tag, nil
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
	match := compareTag(m.Tag, want, expectation)
	s.say("read_back", match.in(s.lang))
	s.note("Read back with getChatMember: the tag is %s.", match.in("en"))
}

// tagMatch is how a tag read back compares with the expected one, in both languages.
type tagMatch struct{ text }

func (m tagMatch) in(lang string) string {
	if lang == "en" {
		return m.en
	}
	return m.uk
}

var expectations = map[string]string{
	"what the bot set":             "той, що поставив бот",
	"empty":                        "порожній",
	"the tag from before the test": "той, що був до тесту",
}

func compareTag(got, want, expectation string) tagMatch {
	uk := expectations[expectation]
	switch got {
	case want:
		return tagMatch{text{"the same as " + expectation, "такий самий, як " + uk}}
	case "":
		return tagMatch{text{"empty, not " + expectation, "порожній, а не " + uk}}
	}
	n := utf8.RuneCountInString(got)
	return tagMatch{text{
		"different from " + expectation + " (" + plural(n) + ")",
		"не " + uk + " (символів: " + strconv.Itoa(n) + ")",
	}}
}

// whichTag names a tag from a chat_member update without repeating its text.
func whichTag(tag string) string {
	switch tag {
	case botTag:
		return "the bot's first tag"
	case botTagAgain:
		return "the bot's second tag"
	case "":
		return "empty"
	}
	return "not a tag the bot set (" + plural(utf8.RuneCountInString(tag)) + ")"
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
		s.note("chat_member update: changed by %s; the new tag is %s.", who, whichTag(c.NewChatMember.MergeChatMember().Tag))
	}
	s.note("chat_member updates about this member during the test: %d.", found)
}
