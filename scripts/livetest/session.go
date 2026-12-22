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
	errSkipped = errors.New("skipped by the person")
	errNothing = errors.New("nothing arrived from Telegram in time")
)

// session is one run of one test.
type session struct {
	cfg   config
	bot   *gotgbot.Bot
	guard *guardClient
	group int64
	lang  string

	lines    <-chan string
	steps    int
	offset   int64
	seen     []gotgbot.Update // updates of the group that nothing was waiting for
	cleanups []*cleanupStep

	second  int64 // the second account, once it has been seen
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
		return failBecause(err, "no_bot")
	}
	s.bot.User = *me
	s.learn(*me)
	// Asked before anything is read: reading updates takes them away from whoever else reads them.
	mine, err := s.yesNo(ctx, render(s.lang, "confirm_bot", me.Username))
	if err != nil {
		return err
	}
	if !mine {
		return fail("not_my_bot")
	}
	s.note("The person confirmed that bot %d is the throwaway bot.", me.Id)
	hook, err := s.bot.GetWebhookInfoWithContext(ctx, nil)
	if err != nil {
		return err
	}
	if hook.Url != "" {
		return fail("webhook")
	}
	chat, err := s.bot.GetChatWithContext(ctx, s.group, nil)
	if err != nil {
		return failBecause(err, "no_chat")
	}
	s.learnName(chat.Title)
	if chat.Type != "supergroup" {
		return fail("not_supergroup")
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
		s.say("not_admin")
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

// show prints a line, without the token.
func (s *session) show(line string) {
	_, _ = fmt.Fprintln(s.cfg.out, hideToken(line, s.guard.token))
}

func (s *session) say(key string, args ...any) { s.show(render(s.lang, key, args...)) }

// step says what to do, in the chosen language, and records it in English.
func (s *session) step(key string, args func(lang string) []any) {
	s.steps++
	words := func(lang string) string {
		var a []any
		if args != nil {
			a = args(lang)
		}
		return render(lang, key, a...)
	}
	s.show("\n" + render(s.lang, "step", s.steps, words(s.lang)))
	s.note("Step %d. %s", s.steps, words("en"))
}

func (s *session) startInput(ctx context.Context) {
	lines := make(chan string, 64)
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

// prompt puts a question on the screen. Lines typed before it are thrown away,
// so that an impatient Enter does not answer it.
func (s *session) prompt(line string, waiting bool) {
	for typed := true; typed; {
		select {
		case _, typed = <-s.lines:
		default:
			typed = false
		}
	}
	s.show(line)
	if s.cfg.prompted != nil {
		s.cfg.prompted(waiting)
	}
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

func isSkip(line string) bool {
	switch strings.ToLower(line) {
	case "s", "і", "п": // "і" is the s key of a Ukrainian keyboard
		return true
	}
	return false
}

// skipTyped reports whether the person asked to skip the step being waited for.
func (s *session) skipTyped() bool {
	for {
		select {
		case line, ok := <-s.lines:
			if !ok {
				return false
			}
			if isSkip(line) {
				return true
			}
		default:
			return false
		}
	}
}

// pressEnter waits for Enter and returns what was typed before it.
func (s *session) pressEnter(ctx context.Context) (string, error) {
	s.prompt(render(s.lang, "enter"), false)
	return s.line(ctx)
}

func (s *session) enter(ctx context.Context) error {
	_, err := s.pressEnter(ctx)
	return err
}

func (s *session) yesNo(ctx context.Context, question string) (bool, error) {
	for {
		s.prompt(render(s.lang, "yn", question), false)
		text, err := s.line(ctx)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(text) {
		// Whole words only: on a Ukrainian keyboard the y key types "н" and n types "т".
		case "y", "yes", "так", "да":
			return true, nil
		case "n", "no", "ні", "нет":
			return false, nil
		}
		s.say("yn_again")
	}
}

func (s *session) askYN(ctx context.Context, key string, args ...any) error {
	yes, err := s.yesNo(ctx, render(s.lang, key, args...))
	if err != nil {
		return err
	}
	answer := "no"
	if yes {
		answer = "yes"
	}
	s.note("Question: %s Answer: %s", render("en", key, args...), answer)
	return nil
}

func (s *session) askText(ctx context.Context, key string) error {
	s.prompt(render(s.lang, "free", render(s.lang, key)), false)
	text, err := s.line(ctx)
	if err != nil {
		return err
	}
	s.noteUntrusted("Question: "+render("en", key)+" Answer: ", text)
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
	var none gotgbot.Update
	s.prompt(render(s.lang, "waiting"), true)
	deadline := time.Now().Add(s.cfg.waitLimit)
	failing := false
	for time.Now().Before(deadline) {
		if s.skipTyped() {
			s.say("skipped")
			return none, errSkipped
		}
		n, mine, err := s.poll(ctx, true)
		if err := s.pollFailure(err, &failing); err != nil {
			return none, err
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
			if failing {
				wait = time.Second
			}
			if err := pause(ctx, wait); err != nil {
				return none, err
			}
		}
	}
	if failing {
		return none, fail("lost")
	}
	return none, errNothing
}

// pollFailure returns the errors that end a wait. Others are retried, and said
// once until the connection is back.
func (s *session) pollFailure(err error, failing *bool) error {
	var tg *gotgbot.TelegramError
	switch {
	case err == nil:
		if *failing {
			*failing = false
			s.say("back")
			s.note("The connection is back.")
		}
	case errors.Is(err, errStopped):
		return err
	case errors.As(err, &tg) && (tg.Code == 401 || tg.Code == 409):
		return failBecause(err, "in_use")
	case !*failing:
		*failing = true
		s.show(render(s.lang, "retrying") + ": " + err.Error())
		s.noteUntrusted("getUpdates error: ", err.Error())
	}
	return nil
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

// --- the second account ---

func inGroup(m gotgbot.MergedChatMember) bool {
	switch m.Status {
	case "member", "administrator", "creator":
		return true
	}
	return m.Status == "restricted" && m.IsMember
}

// secondAccount waits for /command from an ordinary member of the group.
func (s *session) secondAccount(ctx context.Context, command string) (*gotgbot.Message, gotgbot.MergedChatMember, error) {
	for {
		msg, err := s.awaitCommand(ctx, command)
		if errors.Is(err, errNothing) {
			s.say("no_command_seen")
		}
		if err != nil {
			return nil, gotgbot.MergedChatMember{}, err
		}
		m, err := s.member(ctx, msg.From.Id)
		if err != nil {
			return nil, m, err
		}
		switch {
		case !inGroup(m):
			s.say("not_in_group")
		case m.Status == "administrator" || m.Status == "creator":
			s.say("is_admin")
		default:
			s.second = msg.From.Id
			return msg, m, nil
		}
		s.say("send_again")
	}
}

// ensureInGroup asks for the second account to be put back, until it is there or
// the person types s.
func (s *session) ensureInGroup(ctx context.Context, userID int64) error {
	for {
		m, err := s.member(ctx, userID)
		switch {
		case err != nil:
			s.say("check_failed")
		case inGroup(m):
			s.say("in_group")
			s.note("The second account is in the group.")
			return nil
		default:
			s.say("not_in_group")
		}
		s.say("go_without")
		typed, err := s.pressEnter(ctx)
		if err != nil || isSkip(typed) {
			s.note("The second account was not put back into the group.")
			return err
		}
	}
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
