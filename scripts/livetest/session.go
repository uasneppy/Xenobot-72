package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

var (
	errStopped = errors.New("stopped")
	errNothing = errors.New("nothing arrived from Telegram in time")
)

// session is one run of one test.
type session struct {
	cfg   config
	bot   *gotgbot.Bot
	guard *guardClient
	group int64

	lines    <-chan string
	steps    int
	offset   int64
	seen     []gotgbot.Update // updates of the group that nothing was waiting for
	cleanups []*cleanupStep

	entries []entry
	names   map[string]bool
}

type cleanupStep struct {
	done bool
	do   func(context.Context)
}

func newSession(token string, group int64, cfg config) (*session, error) {
	if cfg.waitLimit == 0 {
		cfg.waitLimit = 5 * time.Minute
	}
	guard := newGuard(token, group, cfg.apiURL)
	bot, err := gotgbot.NewBot(token, &gotgbot.BotOpts{BotClient: guard, DisableTokenCheck: true})
	if err != nil {
		return nil, errors.New(hideToken(err.Error(), token))
	}
	s := &session{cfg: cfg, bot: bot, guard: guard, group: group, names: map[string]bool{}}
	guard.record = s.answered
	return s, nil
}

// start checks the bot and the group before any test.
func (s *session) start(ctx context.Context) error {
	me, err := s.bot.GetMeWithContext(ctx, nil)
	if err != nil {
		return fmt.Errorf("could not reach the bot: %w", err)
	}
	s.bot.User = *me
	s.learn(*me)
	hook, err := s.bot.GetWebhookInfoWithContext(ctx, nil)
	if err != nil {
		return err
	}
	if hook.Url != "" {
		return errors.New("this bot has a web hook set, so something else is using it. It does not look like a throwaway bot. Nothing was changed")
	}
	chat, err := s.bot.GetChatWithContext(ctx, s.group, nil)
	if err != nil {
		return fmt.Errorf("the bot cannot see the test group (is it added there, is the -group number right?): %w", err)
	}
	s.learnName(chat.Title)
	if chat.Type != "supergroup" {
		return errors.New("the test group must be a supergroup (see README.md)")
	}
	rights, err := s.member(ctx, me.Id)
	if err != nil {
		return err
	}
	s.note("Bot ID %d, test group ID %d.", me.Id, s.group)
	s.note("Bot status in the group: %s; invite users: %t; manage tags: %t.", rights.Status, rights.CanInviteUsers, rights.CanManageTags)
	guardBot := int64(0)
	if chat.GuardBot != nil {
		guardBot = chat.GuardBot.Id
	}
	s.note("getMe supports_join_request_queries: %t. getChat guard_bot is this bot: %t.", me.SupportsJoinRequestQueries, guardBot == me.Id)
	if rights.Status != "administrator" {
		s.say("The bot is not an admin of the group. Make it an admin (see README.md), or most answers will be errors.")
	}
	return nil
}

func (s *session) member(ctx context.Context, userID int64) (gotgbot.MergedChatMember, error) {
	m, err := s.bot.GetChatMemberWithContext(ctx, s.group, userID, nil)
	if err != nil {
		return gotgbot.MergedChatMember{}, err
	}
	merged := m.MergeChatMember()
	s.learn(merged.User)
	return merged, nil
}

func (s *session) learn(u gotgbot.User) {
	for _, n := range []string{u.FirstName, u.LastName, u.Username} {
		s.learnName(n)
	}
}

func (s *session) learnName(name string) {
	if utf8.RuneCountInString(name) >= 2 {
		s.names[name] = true
	}
}

// --- the person ---

func (s *session) say(format string, args ...any) {
	_, _ = fmt.Fprintln(s.cfg.out, hideToken(fmt.Sprintf(format, args...), s.guard.token))
}

func (s *session) step(format string, args ...any) {
	s.steps++
	text := fmt.Sprintf(format, args...)
	s.say("\nStep %d. %s", s.steps, text)
	s.note("Step %d. %s", s.steps, text)
}

func (s *session) startInput(ctx context.Context) {
	lines := make(chan string)
	s.lines = lines
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(s.cfg.in)
		for sc.Scan() {
			select {
			case lines <- strings.TrimSpace(sc.Text()):
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (s *session) line(ctx context.Context) (string, error) {
	if ctx.Err() != nil {
		return "", errStopped
	}
	select {
	case <-ctx.Done():
		return "", errStopped
	case text, ok := <-s.lines:
		if !ok {
			return "", errStopped
		}
		return text, nil
	}
}

func (s *session) enter(ctx context.Context) error {
	s.say("Press Enter when you are ready.")
	_, err := s.line(ctx)
	return err
}

func (s *session) askYN(ctx context.Context, question string) error {
	for {
		s.say("%s (y/n)", question)
		text, err := s.line(ctx)
		if err != nil {
			return err
		}
		switch strings.ToLower(text) {
		case "y", "yes", "т", "так", "д", "да":
			s.note("Question: %s Answer: yes", question)
			return nil
		case "n", "no", "н", "ні", "нет":
			s.note("Question: %s Answer: no", question)
			return nil
		}
		s.say("Please type y or n and press Enter.")
	}
}

func (s *session) askText(ctx context.Context, question string) error {
	s.say("%s (a few words, no names; Enter to skip)", question)
	text, err := s.line(ctx)
	if err != nil {
		return err
	}
	s.noteUntrusted("Question: "+question+" Answer: ", text)
	return nil
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return errStopped
	case <-time.After(d):
		return nil
	}
}

// --- updates ---

// updateChat returns the chat an update belongs to, or 0.
func updateChat(u gotgbot.Update) int64 {
	switch {
	case u.Message != nil:
		return u.Message.Chat.Id
	case u.ChatJoinRequest != nil:
		return u.ChatJoinRequest.Chat.Id
	case u.ChatMember != nil:
		return u.ChatMember.Chat.Id
	case u.CallbackQuery != nil && u.CallbackQuery.Message != nil:
		return u.CallbackQuery.Message.GetChat().Id
	}
	return 0
}

// poll reads the next updates and keeps only the test group's.
func (s *session) poll(ctx context.Context, wait bool) (all int, mine []gotgbot.Update, err error) {
	opts := &gotgbot.GetUpdatesOpts{
		Offset:         s.offset,
		AllowedUpdates: []string{"message", "callback_query", "chat_join_request", "chat_member"},
		RequestOpts:    &gotgbot.RequestOpts{Timeout: 15 * time.Second, APIURL: s.cfg.apiURL},
	}
	if wait {
		opts.Timeout = 5
	}
	updates, err := s.bot.GetUpdatesWithContext(ctx, opts)
	if ctx.Err() != nil {
		return 0, nil, errStopped
	}
	if err != nil {
		return 0, nil, err
	}
	for _, u := range updates {
		s.offset = u.UpdateId + 1
		if updateChat(u) == s.group {
			mine = append(mine, u)
		}
	}
	return len(updates), mine, nil
}

// drain forgets what arrived before an instruction was given.
func (s *session) drain(ctx context.Context) error {
	for range 50 {
		n, _, err := s.poll(ctx, false)
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
	}
	s.seen = nil
	return nil
}

// await waits for the first update of the group that match accepts.
func (s *session) await(ctx context.Context, match func(gotgbot.Update) bool) (gotgbot.Update, error) {
	s.say("Waiting... (Ctrl+C stops the test)")
	deadline := time.Now().Add(s.cfg.waitLimit)
	warned := false
	for time.Now().Before(deadline) {
		n, mine, err := s.poll(ctx, true)
		var tg *gotgbot.TelegramError
		switch {
		case errors.Is(err, errStopped):
			return gotgbot.Update{}, err
		case errors.As(err, &tg) && (tg.Code == 401 || tg.Code == 409):
			return gotgbot.Update{}, fmt.Errorf("another program is using this bot, or the token is wrong: %w", err)
		case err != nil && !warned:
			warned = true
			s.say("Telegram did not answer, trying again: %v", err)
			s.noteUntrusted("getUpdates error: ", err.Error())
		}
		for i, u := range mine {
			if match(u) {
				s.seen = append(s.seen, mine[i+1:]...)
				return u, nil
			}
			s.seen = append(s.seen, u)
		}
		if n == 0 {
			wait := 50 * time.Millisecond
			if err != nil {
				wait = time.Second
			}
			if err := pause(ctx, wait); err != nil {
				return gotgbot.Update{}, err
			}
		}
	}
	return gotgbot.Update{}, errNothing
}

// collect adds whatever else has arrived to seen.
func (s *session) collect(ctx context.Context) error {
	for range 20 {
		n, mine, err := s.poll(ctx, true)
		if err != nil {
			return err
		}
		s.seen = append(s.seen, mine...)
		if n == 0 {
			break
		}
	}
	return nil
}

// awaitCommand waits for a person in the group to send /name.
func (s *session) awaitCommand(ctx context.Context, name string) (*gotgbot.Message, error) {
	u, err := s.await(ctx, func(u gotgbot.Update) bool {
		m := u.Message
		if m == nil || m.From == nil || m.From.IsBot {
			return false
		}
		words := strings.Fields(m.Text)
		return len(words) > 0 && slices.Contains([]string{"/" + name, "/" + name + "@" + s.bot.Username}, words[0])
	})
	if err != nil {
		return nil, err
	}
	s.learn(*u.Message.From)
	return u.Message, nil
}

// --- cleaning up ---

// onExit registers an undo that runs at the end unless it is marked done.
func (s *session) onExit(do func(context.Context)) *cleanupStep {
	c := &cleanupStep{do: do}
	s.cleanups = append(s.cleanups, c)
	return c
}

func (s *session) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, c := range slices.Backward(s.cleanups) {
		if !c.done {
			c.done = true
			c.do(ctx)
		}
	}
}
