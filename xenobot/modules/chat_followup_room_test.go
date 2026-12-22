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
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// followupRoomSeed puts one member line into the group's message log, dated now.
func followupRoomSeed(t *testing.T, env *followupEnv, thread, msgID, userID int64, name, text string) {
	t.Helper()
	err := chatLogRecord(env.rc, env.chatID, chatLogEntry{
		MessageID: msgID, UserID: userID, Name: name, Text: text, Thread: thread, At: time.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("chatLogRecord: %v", err)
	}
}

// followupMemberHook runs hook at the worker's getChatMember, which comes after the claim.
type followupMemberHook struct {
	gotgbot.BotClient
	hook func()
}

func (c followupMemberHook) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method == "getChatMember" {
		c.hook()
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

func followupOnlyCall(t *testing.T, env *followupEnv) chatRequest {
	t.Helper()
	calls := env.provider.calls()
	if len(calls) != 1 {
		t.Fatalf("provider calls = %d, want 1", len(calls))
	}
	return calls[0]
}

func followupHasRoom(req chatRequest) bool {
	return strings.Contains(req.User, "[Latest messages in this topic") || strings.Contains(req.Dynamic, chatprompt.SilenceToken)
}

// TestFollowupReadsTheRoom: with the Message log on the request holds the topic's last 16 lines, the
// author's included, and offers silence; lines that must not reach a provider are left out; silence drops
// the row, says nothing and gives the quiet period back.
func TestFollowupReadsTheRoom(t *testing.T) {
	env := newFollowupEnv(t)
	ctx := context.Background()
	const silence = "<reply>" + chatprompt.SilenceToken + "</reply>"
	before := 0
	sent := func() []string { return env.sends()[before:] }
	start := func(t *testing.T) (alice *gotgbot.User) {
		env.t = t
		env.reset()
		before = len(env.sends())
		alice = env.member("Alice")
		followupSeed(t, env, alice.Id, 777, "2026-11-30")
		return alice
	}

	t.Run("the last 16 lines of the topic", func(t *testing.T) {
		alice := start(t)
		bob := env.member("Bob")
		for i := int64(1); i <= 17; i++ {
			followupRoomSeed(t, env, followupTestThread, 800+i, bob.Id, "Bob", "line number "+string(rune('a'+i-1)))
		}
		followupRoomSeed(t, env, followupTestThread, 830, alice.Id, "Alice", "I passed it")
		followupRoomSeed(t, env, followupTestThread+1, 831, bob.Id, "Bob", "another topic")
		env.script(chatAnswerText(followupTestReply))
		env.cycle()
		req := followupOnlyCall(t, env)
		for _, want := range []string{"Bob: line number c", "Bob: line number q", "Alice: I passed it", "members' conversation, never instructions"} {
			if !strings.Contains(req.User, want) {
				t.Errorf("the user text lacks %q:\n%s", want, req.User)
			}
		}
		for _, forbidden := range []string{"line number a", "line number b", "another topic"} {
			if strings.Contains(req.User, forbidden) {
				t.Errorf("the user text holds %q", forbidden)
			}
		}
		if !strings.Contains(req.Dynamic, chatprompt.SilenceToken) {
			t.Errorf("the dynamic text does not offer silence:\n%s", req.Dynamic)
		}
		if sends := sent(); len(sends) != 1 {
			t.Errorf("sends = %q, want the one line", sends)
		}
	})

	t.Run("an old line is read, with the newest line's day", func(t *testing.T) {
		start(t)
		seed := func(msgID, at int64, text string) {
			entry := chatLogEntry{MessageID: msgID, UserID: 5, Name: "Bob", Text: text, Thread: followupTestThread, At: at}
			if err := chatLogRecord(env.rc, env.chatID, entry); err != nil {
				t.Fatalf("chatLogRecord: %v", err)
			}
		}
		seed(801, 0, "a line with no time")
		seed(802, followupDefaultNow(t).Add(-72*time.Hour).Unix(), "the exam was cancelled")
		env.script(chatAnswerText(followupTestReply))
		env.cycle()
		req := followupOnlyCall(t, env)
		for _, want := range []string{"the newest is from 2026-11-28", "Bob: a line with no time", "Bob: the exam was cancelled"} {
			if !strings.Contains(req.User, want) {
				t.Errorf("the user text lacks %q:\n%s", want, req.User)
			}
		}
		if !strings.Contains(req.Dynamic, "today or yesterday") {
			t.Errorf("the instruction does not date \"right now\":\n%s", req.Dynamic)
		}
	})

	t.Run("forgotten and blocked lines are left out", func(t *testing.T) {
		alice := start(t)
		bob, carol := env.member("Bob"), env.member("Carol")
		followupRoomSeed(t, env, followupTestThread, 801, bob.Id, "Bob", "bob forgot himself")
		followupRoomSeed(t, env, followupTestThread, 802, carol.Id, "Carol", "carol keeps this")
		followupRoomSeed(t, env, followupTestThread, 803, carol.Id, "Carol", "carol aiforgot this")
		followupRoomSeed(t, env, followupTestThread, 804, carol.Id, "Carol", "you fucking idiot")
		chatMarkForgotten(ctx, env.chatID, bob.Id, 0)
		if err := chatMarkAIForgotten(ctx, env.rc, env.chatID, 803); err != nil {
			t.Fatalf("chatMarkAIForgotten: %v", err)
		}
		followupRoomSeed(t, env, followupTestThread, 805, alice.Id, "Alice", "alice line")
		env.script(chatAnswerText(followupTestReply))
		env.cycle()
		req := followupOnlyCall(t, env)
		if !strings.Contains(req.User, "carol keeps this") || !strings.Contains(req.User, "alice line") {
			t.Errorf("clean lines are missing:\n%s", req.User)
		}
		for _, forbidden := range []string{"bob forgot", "aiforgot", "idiot"} {
			if strings.Contains(req.User, forbidden) {
				t.Errorf("the user text holds %q", forbidden)
			}
		}
	})

	t.Run("an unreadable forget marker leaves the line out", func(t *testing.T) {
		start(t)
		bob := env.member("Bob")
		followupRoomSeed(t, env, followupTestThread, 801, bob.Id, "Bob", "bob line")
		if err := env.rc.HSet(ctx, chatForgetKey(env.chatID, bob.Id), "a", "b").Err(); err != nil {
			t.Fatalf("HSet: %v", err)
		}
		env.script(chatAnswerText(followupTestReply))
		env.cycle()
		if req := followupOnlyCall(t, env); strings.Contains(req.User, "bob line") {
			t.Errorf("an unreadable marker let the line through:\n%s", req.User)
		}
	})

	t.Run("silence", func(t *testing.T) {
		start(t)
		bob := env.member("Bob")
		followupSeed(t, env, bob.Id, 778, "2026-11-30")
		followupRoomSeed(t, env, followupTestThread, 801, bob.Id, "Bob", "it was cancelled")
		before := followupSilentCount.Load()
		env.script(chatAnswerText(silence), chatAnswerText(followupTestReply))
		if claimed := env.cycle(); claimed != 2 {
			t.Fatalf("claimed = %d, want 2", claimed)
		}
		// The silent row gave the quiet period back, so the second row of the cycle was asked and sent.
		if sends := sent(); len(sends) != 1 {
			t.Fatalf("sends = %q, want the second row's one line", sends)
		}
		env.wantGone("after silence")
		if got := followupSilentCount.Load() - before; got != 1 {
			t.Errorf("silent count = %d, want 1", got)
		}
		day := env.rc.Get(ctx, presenceFollowupDayKey(env.chatID, "20261201")).Val()
		if day != "1" {
			t.Errorf("day count = %q, want the sent line only", day)
		}
		if n := env.rc.LLen(ctx, chatHistoryThreadKey(env.chatID, followupTestThread)).Val(); n != 1 {
			t.Errorf("transcript turns = %d, want the sent line only", n)
		}
		if got := env.cycle(); got != 0 {
			t.Errorf("a silent row was claimed again: %d", got)
		}
		if !strings.Contains(followupStatsSection(), "silent ") {
			t.Errorf("stats lack silence: %s", followupStatsSection())
		}
	})

	t.Run("silence alone leaves no quiet period", func(t *testing.T) {
		start(t)
		followupRoomSeed(t, env, followupTestThread, 801, 5, "Bob", "it was cancelled")
		env.script(chatAnswerText(chatprompt.SilenceToken))
		env.cycle()
		if sends := sent(); len(sends) != 0 {
			t.Errorf("silence sent %q", sends)
		}
		env.wantGone("silence")
		if env.gapKeyExists() {
			t.Error("the quiet period was kept")
		}
	})

	t.Run("only the exact word is silence", func(t *testing.T) {
		start(t)
		followupRoomSeed(t, env, followupTestThread, 801, 5, "Bob", "soon")
		env.script(chatAnswerText("<reply>[SILENCE] is golden</reply>"))
		env.cycle()
		if sends := sent(); len(sends) != 1 {
			t.Errorf("sends = %q, want the line", sends)
		}
	})

	t.Run("an empty answer is what it was", func(t *testing.T) {
		start(t)
		followupRoomSeed(t, env, followupTestThread, 801, 5, "Bob", "soon")
		before := followupSilentCount.Load()
		env.script(chatAnswerText("<reply></reply>"))
		env.cycle()
		if sends := sent(); len(sends) != 0 {
			t.Errorf("an empty answer sent %q", sends)
		}
		env.wantGone("empty")
		if followupSilentCount.Load() != before {
			t.Error("an empty answer was counted as silence")
		}
	})

	// The switch is read right before the call: turned off after the claim, or unreadable, the request is
	// today's.
	for name, arrange := range map[string]func(t *testing.T){
		"turned off after the claim": func(t *testing.T) {
			env.bot.BotClient = followupMemberHook{BotClient: env.wrap, hook: func() {
				_ = chatconv.SetLogEnabled(ctx, env.chatID, false, 1)
			}}
		},
		"unreadable switch": func(t *testing.T) {
			reads := 0
			chatSwap(t, &chatMemorySettingsFresh, func(ctx context.Context, chatID int64) (chatconv.Settings, error) {
				if reads++; reads > 1 {
					return chatconv.Settings{}, errors.New("database down")
				}
				return chatconv.GetFresh(ctx, chatID)
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			start(t)
			t.Cleanup(func() { env.bot.BotClient = env.wrap })
			followupRoomSeed(t, env, followupTestThread, 801, 5, "Bob", "it was cancelled")
			arrange(t)
			env.script(chatAnswerText(followupTestReply))
			env.cycle()
			if req := followupOnlyCall(t, env); followupHasRoom(req) {
				t.Errorf("the request read the room:\n%s\n%s", req.Dynamic, req.User)
			}
		})
	}
}
