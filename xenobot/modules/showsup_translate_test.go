//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// showsUpZeroWidthSpace is U+200B, the character the output filter puts after an @ that starts a handle.
var showsUpZeroWidthSpace = string(rune(0x200b))

type showsUpTranslateFailClient struct {
	gotgbot.BotClient
	sendErr func() error
}

func (c *showsUpTranslateFailClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method == "sendMessage" && c.sendErr != nil {
		if err := c.sendErr(); err != nil {
			return nil, err
		}
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// newShowsUpTranslateEnv is the AI reaction environment with the reaction handler loaded, the owner's Conversations
// and Message log on, the admins' Translate switch on and every other reaction feature off.
func newShowsUpTranslateEnv(t *testing.T) *chatReactEnv {
	t.Helper()
	env := newChatReactEnv(t)
	LoadPresence(env.dispatcher)
	env.mu.Lock()
	env.convSettings.LogEnabled = true
	env.presSettings.ConsensusEnabled = false
	env.presSettings.RetractEnabled = false
	env.presSettings.ReactTranslate = true
	env.mu.Unlock()
	chatSwap(t, &chatLiveMemberRole, func(context.Context, *gotgbot.Bot, int64, int64) (chatMemberRole, error) { return chatRoleMember, nil })
	return env
}

// showsUpTranslateSeed logs one message of the group, as the message log watcher would.
func showsUpTranslateSeed(t *testing.T, env *chatReactEnv, msgID int64, text string) {
	t.Helper()
	if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{MessageID: msgID, UserID: 4242, Name: "Author", Text: text, Thread: 7}); err != nil {
		t.Fatalf("chatLogRecord: %v", err)
	}
}

// showsUpTranslateReact delivers one reaction update by user (nil: an anonymous admin of the group) and waits for the
// jobs it started.
func showsUpTranslateReact(t *testing.T, env *chatReactEnv, msgID int64, user *gotgbot.User, oldEmojis, newEmojis []string) {
	t.Helper()
	env.mu.Lock()
	env.nextUpdateID++
	id := env.nextUpdateID
	env.mu.Unlock()
	mru := &gotgbot.MessageReactionUpdated{
		Chat:        gotgbot.Chat{Id: env.chatID, Type: "supergroup", Title: "Facility 7"},
		MessageId:   msgID,
		User:        user,
		OldReaction: emojiReactions(oldEmojis...),
		NewReaction: emojiReactions(newEmojis...),
	}
	if user == nil {
		mru.ActorChat = &gotgbot.Chat{Id: env.chatID, Type: "supergroup"}
	}
	if err := env.dispatcher.ProcessUpdate(env.bot, &gotgbot.Update{UpdateId: id, MessageReaction: mru}, nil); err != nil {
		t.Fatalf("ProcessUpdate: %v", err)
	}
	chatJobs.wait()
}

// showsUpTranslateHeader is the header the group's language gives the translation.
func showsUpTranslateHeader(t *testing.T, env *chatReactEnv, key string) string {
	t.Helper()
	code, name := chatLanguageName(context.Background(), env.chatID)
	text, err := i18n.MustNewTranslator(code).GetString(key, i18n.TranslationParams{"language": name})
	if err != nil || strings.TrimSpace(text) == "" {
		t.Fatalf("%s: %q, %v", key, text, err)
	}
	return strings.TrimSpace(text)
}

func TestShowsUpTranslate(t *testing.T) {
	member := func(id int64) *gotgbot.User { return &gotgbot.User{Id: id, FirstName: "Member"} }
	tap := []string{showsUpCmdTranslate}

	t.Run("one framed reply to the logged message, and a second tap is nothing", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		showsUpTranslateSeed(t, env, 501, "Guten Morgen, wie geht es euch? https://example.com")
		env.provider.script(chatAnswerText("<reply>Good morning, how are you all? https://example.com @someone</reply>"))

		showsUpTranslateReact(t, env, 501, member(11), nil, tap)
		calls := env.provider.calls()
		if len(calls) != 1 {
			t.Fatalf("provider calls = %d, want 1", len(calls))
		}
		_, name := chatLanguageName(context.Background(), env.chatID)
		if calls[0].Static != chatprompt.TranslateStatic() || calls[0].Dynamic != chatprompt.TranslateDynamic(name) ||
			calls[0].User != chatprompt.TranslateUser("Guten Morgen, wie geht es euch? https://example.com") ||
			calls[0].MaxTokens != chatprompt.TranslateMaxTokens {
			t.Fatalf("request = %+v, want the translation prompts", calls[0])
		}
		sends := env.callsFor("sendMessage")
		if len(sends) != 1 {
			t.Fatalf("sendMessage = %d, want 1", len(sends))
		}
		want := showsUpTranslateHeader(t, env, "showsup_translate_header") + "\nGood morning, how are you all? [link removed] @" + showsUpZeroWidthSpace + "someone"
		if got := sends[0].Params["text"]; got != want {
			t.Fatalf("text = %q, want %q", got, want)
		}
		var reply gotgbot.ReplyParameters
		if err := json.Unmarshal([]byte(sends[0].Params["reply_parameters"]), &reply); err != nil || reply.MessageId != 501 || reply.AllowSendingWithoutReply {
			t.Fatalf("reply_parameters = %+v (%v), want a reply to 501 never sent without it", reply, err)
		}
		if sends[0].Params["message_thread_id"] != "7" {
			t.Fatalf("message_thread_id = %q, want the logged thread 7", sends[0].Params["message_thread_id"])
		}
		if _, set := sends[0].Params["parse_mode"]; set {
			t.Fatal("the translation was sent with a parse mode")
		}
		if _, err := env.rc.ZScore(context.Background(), chatMineKey(env.chatID), "9001").Result(); err != nil {
			t.Fatalf("the translation is not one of the feature's messages: %v", err)
		}
		if _, err := env.rc.ZScore(context.Background(), chatRelayKey(env.chatID), "9001").Result(); err != nil {
			t.Fatalf("the translation is not marked as relayed member text: %v", err)
		}

		showsUpTranslateReact(t, env, 501, member(12), nil, tap)
		showsUpTranslateReact(t, env, 501, member(11), tap, nil)
		showsUpTranslateReact(t, env, 501, member(11), nil, tap)
		if got := len(env.provider.calls()); got != 1 {
			t.Fatalf("a second tap asked the provider again: %d calls", got)
		}
	})

	t.Run("SAME, a refusal and a blank answer post nothing and keep the latch", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		for i, step := range []func(context.Context, chatRequest) (chatAnswer, error){
			chatAnswerText("<reply>SAME.</reply>"),
			func(context.Context, chatRequest) (chatAnswer, error) { return chatAnswer{Outcome: chatRefused}, nil },
			chatAnswerText("<reply>" + showsUpZeroWidthSpace + "</reply>"),
		} {
			msgID := int64(510 + i)
			showsUpTranslateSeed(t, env, msgID, "Привіт усім, як справи?")
			env.provider.script(step)
			showsUpTranslateReact(t, env, msgID, member(int64(20+i)), nil, tap)
			if !env.mr.Exists(showsUpTranslateLatchKey(env.chatID, msgID)) {
				t.Fatalf("answer %d gave the latch back", i)
			}
		}
		if got := len(env.callsFor("sendMessage")); got != 0 {
			t.Fatalf("sendMessage = %d, want 0", got)
		}
	})

	t.Run("a provider error gives the latch back and is never a breaker failure", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		showsUpTranslateSeed(t, env, 520, "Bonjour tout le monde")
		for i := range 6 {
			env.provider.script(chatAnswerErr(errors.New("provider down")))
			showsUpTranslateReact(t, env, 520, member(int64(30+i)), nil, tap)
			if env.mr.Exists(showsUpTranslateLatchKey(env.chatID, 520)) {
				t.Fatalf("error %d kept the latch", i)
			}
		}
		if got := len(env.provider.calls()); got != 6 {
			t.Fatalf("provider calls = %d, want 6 (each error gave the latch back)", got)
		}
		if chatBreaker(chatconv.ProviderAnthropic).isPaused(env.chatID, raidNow()) {
			t.Fatal("translate errors paused the group's breaker")
		}
		env.provider.script(chatAnswerText("<reply>Hello everyone</reply>"))
		showsUpTranslateReact(t, env, 520, member(40), nil, tap)
		if got := len(env.callsFor("sendMessage")); got != 1 {
			t.Fatalf("after the errors the next tap translates: %d sends", got)
		}
	})

	t.Run("a paused breaker asks nothing and gives the latch back", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		showsUpTranslateSeed(t, env, 530, "Hola a todos")
		chatBreaker(chatconv.ProviderAnthropic).pauseProvider(raidNow(), 5*time.Minute)
		showsUpTranslateReact(t, env, 530, member(50), nil, tap)
		if len(env.provider.calls()) != 0 || env.mr.Exists(showsUpTranslateLatchKey(env.chatID, 530)) {
			t.Fatal("a paused breaker asked the provider or kept the latch")
		}
	})

	t.Run("a used-up budget asks nothing and gives the latch back", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		showsUpTranslateSeed(t, env, 532, "Hola a todos")
		showsUpTranslateSeed(t, env, 533, "Buenas noches a todos")
		chatSwap(t, &chatTranslateUserHourlyBudget, int64(1))
		env.provider.script(chatAnswerText("<reply>Hello everyone</reply>"))
		showsUpTranslateReact(t, env, 532, member(51), nil, tap)
		env.mr.FastForward(showsUpTranslateCooldown + time.Second)
		showsUpTranslateReact(t, env, 533, member(51), nil, tap)
		if got := len(env.provider.calls()); got != 1 {
			t.Fatalf("the member's second translation in the hour asked the provider: %d calls", got)
		}
		if env.mr.Exists(showsUpTranslateLatchKey(env.chatID, 533)) {
			t.Fatal("a used-up budget kept the latch")
		}
	})

	t.Run("a 400-rune entry gets the cut header", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		showsUpTranslateSeed(t, env, 540, strings.Repeat("ä", chatprompt.TranslateMaxInputRunes))
		env.provider.script(chatAnswerText("<reply>translated</reply>"))
		showsUpTranslateReact(t, env, 540, member(60), nil, tap)
		sends := env.callsFor("sendMessage")
		if len(sends) != 1 || !strings.HasPrefix(sends[0].Params["text"], showsUpTranslateHeader(t, env, "showsup_translate_header_cut")+"\n") {
			t.Fatalf("sends = %+v, want the cut header", sends)
		}
	})

	t.Run("an issued unknown send outcome keeps the latch, while a never-issued pacer deadline gives it back", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		var sendErr error
		origClient := env.bot.BotClient
		env.bot.BotClient = &showsUpTranslateFailClient{BotClient: origClient, sendErr: func() error { return sendErr }}
		t.Cleanup(func() { env.bot.BotClient = origClient })

		showsUpTranslateSeed(t, env, 545, "Bonjour mes amis")
		env.provider.script(chatAnswerText("<reply>Hello friends</reply>"))
		sendErr = &gotgbot.TelegramError{Method: "sendMessage", Code: 500, Description: "Internal Server Error"}
		showsUpTranslateReact(t, env, 545, member(61), nil, tap)
		if !env.mr.Exists(showsUpTranslateLatchKey(env.chatID, 545)) {
			t.Fatal("an issued 500 send error released the latch")
		}

		sendErr = nil
		_ = env.mr.Set(showsUpTranslateLatchKey(env.chatID, 546), "1")
		showsUpBlockPacerOnce(t)
		ctx, cancel := context.WithTimeout(chatContext(), 150*time.Millisecond)
		defer cancel()
		chatTranslateSend(ctx, env.rc, chatTranslateTask{bot: env.bot, chatID: env.chatID, userID: 62, messageID: 546, text: "Guten Abend zusammen"}, "English", "Good evening all")
		if env.mr.Exists(showsUpTranslateLatchKey(env.chatID, 546)) {
			t.Fatal("a never-issued pacer deadline kept the latch")
		}
	})

	t.Run("nothing is asked without every switch, a logged text, the audience or a free chat", func(t *testing.T) {
		env := newShowsUpTranslateEnv(t)
		showsUpTranslateSeed(t, env, 550, "Dobry wieczór wszystkim")
		showsUpTranslateSeed(t, env, 551, "👍 1")
		set := func(change func()) {
			env.mu.Lock()
			change()
			env.mu.Unlock()
		}
		cases := []struct {
			name   string
			msgID  int64
			user   *gotgbot.User
			old    []string
			new    []string
			before func()
			after  func()
		}{
			{name: "unlogged", msgID: 599, user: member(70), new: tap},
			{name: "no letters", msgID: 551, user: member(71), new: tap},
			{name: "an anonymous admin", msgID: 550, new: tap},
			{name: "a removal", msgID: 550, user: member(72), old: tap},
			{name: "Translate off", msgID: 550, user: member(73), new: tap,
				before: func() { set(func() { env.presSettings.ReactTranslate = false }) },
				after:  func() { set(func() { env.presSettings.ReactTranslate = true }) }},
			{name: "Conversations off", msgID: 550, user: member(74), new: tap,
				before: func() { set(func() { env.convSettings.Enabled = false }) },
				after:  func() { set(func() { env.convSettings.Enabled = true }) }},
			{name: "Message log off", msgID: 550, user: member(75), new: tap,
				before: func() { set(func() { env.convSettings.LogEnabled = false }) },
				after:  func() { set(func() { env.convSettings.LogEnabled = true }) }},
			{name: "the audience", msgID: 550, user: member(76), new: tap,
				before: func() { set(func() { env.convSettings.Audience = chatconv.AudienceAdminsApproved }) },
				after:  func() { set(func() { env.convSettings.Audience = chatconv.AudienceEveryone }) }},
			{name: "a lockdown", msgID: 550, user: member(77), new: tap,
				before: func() {
					chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, errors.New("unreadable") })
				},
				after: func() {
					chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) { return nil, nil })
				}},
			{name: "a Staff Group", msgID: 550, user: member(78), new: tap,
				before: func() {
					chatSwap(t, &presenceStaffLookup, func(id int64) *models.StaffGroup { return &models.StaffGroup{ChatID: id} })
				},
				after: func() { chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil }) }},
		}
		for _, tc := range cases {
			if tc.before != nil {
				tc.before()
			}
			showsUpTranslateReact(t, env, tc.msgID, tc.user, tc.old, tc.new)
			if tc.after != nil {
				tc.after()
			}
			if got := len(env.provider.calls()); got != 0 {
				t.Fatalf("%s: provider calls = %d, want 0", tc.name, got)
			}
		}
		if env.mr.Exists(showsUpTranslateLatchKey(env.chatID, 550)) {
			t.Fatal("a refused tap took the latch")
		}
		// The unlogged and the letterless taps took no cooldown: the same members translate a logged message now.
		env.provider.script(chatAnswerText("<reply>Good evening everyone</reply>"))
		showsUpTranslateReact(t, env, 550, member(70), nil, tap)
		if got := len(env.callsFor("sendMessage")); got != 1 {
			t.Fatalf("after a miss the member's tap translates: %d sends", got)
		}
	})
}

// TestShutdownEndsChatTranslate: StopChat ends a translation inside a hung provider call; it posts nothing, gives the
// message's latch back, and a later job is refused while the pool drains.
func TestShutdownEndsChatTranslate(t *testing.T) {
	env := newShowsUpTranslateEnv(t)
	chatSwap(t, &chatStopWait, 2*time.Second)
	started := make(chan struct{})
	env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
		close(started)
		<-ctx.Done()
		return chatAnswer{}, ctx.Err()
	})
	restoreChatPool(t)
	task := chatTranslateTask{bot: env.bot, chatID: env.chatID, userID: 81, messageID: 560, provider: chatconv.ProviderAnthropic, text: "Guten Abend"}
	if err := env.rc.Set(context.Background(), showsUpTranslateLatchKey(env.chatID, 560), "1", time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	if !chatTranslateEnqueue(task) {
		t.Fatal("the translate job was not queued")
	}
	<-started
	if !StopChat() {
		t.Fatal("StopChat timed out")
	}
	if got := len(env.callsFor("sendMessage")); got != 0 {
		t.Fatalf("a cut-off translation sent %d messages", got)
	}
	if env.mr.Exists(showsUpTranslateLatchKey(env.chatID, 560)) {
		t.Fatal("a cut-off translation kept the latch")
	}
	shed := chatTranslateShedCount.Load()
	if chatTranslateEnqueue(task) {
		t.Fatal("a translate job was queued while draining")
	}
	if chatTranslateShedCount.Load() != shed+1 {
		t.Fatal("the late job was not counted as shed")
	}
}
