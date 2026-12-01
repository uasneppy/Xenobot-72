//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/followup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// The Phase 38 safety sweeps (SAFE-01). Every failure path of the lore job, the follow-up writer, the
// follow-up worker and the leave cleanup is driven with a sentinel in everything a member wrote, and no log
// line may hold a sentinel while each names its chat; the real provider adapter's lore and follow-up request
// bodies carry no identifier.

const (
	remembersSentinelName  = "SENTINEL-NAME"
	remembersSentinelMsg   = "SENTINEL-MSG"
	remembersSentinelLore  = "SENTINEL-LORE"
	remembersSentinelWhat  = "SENTINEL-WHAT"
	remembersSentinelNote  = "SENTINEL-NOTE"
	remembersSentinelError = "SENTINEL-ERR"
)

// remembersLogHook records every line at every level, safe for the pool's goroutines.
type remembersLogHook struct {
	mu    sync.Mutex
	lines []string
	off   bool
}

func (h *remembersLogHook) Levels() []logrus.Level { return logrus.AllLevels }

func (h *remembersLogHook) Fire(e *logrus.Entry) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.off {
		return nil
	}
	s, _ := e.String()
	h.lines = append(h.lines, s)
	return nil
}

func (h *remembersLogHook) mark() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.lines)
}

func (h *remembersLogHook) since(mark int) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.lines[mark:]...)
}

func (h *remembersLogHook) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.off = true
}

// remembersWantLine asserts that at least one of the lines holds fragment and that every such line names
// the chat.
func remembersWantLine(t *testing.T, lines []string, chatID int64, fragment string) {
	t.Helper()
	found := 0
	for _, line := range lines {
		if !strings.Contains(line, fragment) {
			continue
		}
		found++
		if !strings.Contains(line, strconv.FormatInt(chatID, 10)) {
			t.Errorf("the failure line %q does not name the chat: %s", fragment, line)
		}
	}
	if found == 0 {
		t.Errorf("no log line holds %q; got:\n%s", fragment, strings.Join(lines, "\n"))
	}
}

// remembersFailTable makes every query (kind "query") or delete (kind "delete") of one table fail with an
// error that carries a sentinel, while the returned switch is on. The callback is removed at the end of the
// test.
func remembersFailTable(t *testing.T, kind, table string) *atomic.Bool {
	t.Helper()
	failing := &atomic.Bool{}
	name := "remembers:fail:" + kind + ":" + table
	fail := func(tx *gorm.DB) {
		if failing.Load() && tx.Statement.Table == table {
			_ = tx.AddError(errors.New(remembersSentinelError + " database"))
		}
	}
	var err error
	switch kind {
	case "query":
		err = db.DB.Callback().Query().Before("gorm:query").Register(name, fail)
	case "delete":
		err = db.DB.Callback().Delete().Before("gorm:delete").Register(name, fail)
	default:
		t.Fatalf("unknown kind %q", kind)
	}
	if err != nil {
		t.Fatalf("register %s: %v", name, err)
	}
	t.Cleanup(func() {
		failing.Store(false)
		switch kind {
		case "query":
			_ = db.DB.Callback().Query().Remove(name)
		case "delete":
			_ = db.DB.Callback().Delete().Remove(name)
		}
	})
	return failing
}

// TestRemembersLogsCarryIDsOnly: no line of any Phase 38 failure path holds a member's message, a lore item,
// a note, a follow-up's text, a first name or an error's own words, and every failure line names its chat.
func TestRemembersLogsCarryIDsOnly(t *testing.T) {
	hook := &remembersLogHook{}
	logrus.AddHook(hook)
	previous := logrus.GetLevel()
	logrus.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() { logrus.SetLevel(previous); hook.stop() })

	t.Run("lore job", func(t *testing.T) {
		env := newChatLoreEnv(t)
		chatSwap(t, &chatLoreChatHourlyBudget, int64(100))
		alice := env.member(remembersSentinelName)
		chatLoreSeed(t, env, 11, alice.Id, remembersSentinelName, remembersSentinelMsg+" one: Friday quiz night again")
		chatLoreSeed(t, env, 12, alice.Id, remembersSentinelName, remembersSentinelMsg+" two: the coffee machine broke")
		chatLoreSeed(t, env, 13, alice.Id, remembersSentinelName, remembersSentinelMsg+" three: see you at the usual place")
		task := chatLoreTask{chatID: env.chatID, provider: "anthropic"}

		mark := hook.mark()
		env.provider.script(chatAnswerErr(errors.New(remembersSentinelError + " provider")))
		chatLoreProcess(task)
		remembersWantLine(t, hook.since(mark), env.chatID, "the lore update failed")

		mark = hook.mark()
		env.provider.script(chatAnswerText(remembersSentinelLore + " is not a lore object"))
		chatLoreProcess(task)
		remembersWantLine(t, hook.since(mark), env.chatID, "was not a lore object")

		mark = hook.mark()
		failing := remembersFailTable(t, "query", "chat_group_lore")
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
			failing.Store(true)
			return chatAnswer{Text: `{"lore":["` + remembersSentinelLore + ` joke"]}`}, nil
		})
		chatLoreProcess(task)
		failing.Store(false)
		remembersWantLine(t, hook.since(mark), env.chatID, "the group lore could not be written")

		mark = hook.mark()
		chatSwap(t, &chatLoreRead, chatLoreReadFailing)
		chatLoreProcess(task)
		_ = chatLoreFor(context.Background(), env.chatID)
		remembersWantLine(t, hook.since(mark), env.chatID, "the group lore could not be read")
	})

	t.Run("writer follow-ups", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		chatSwap(t, &chatMemoryCooldown, time.Millisecond)
		chatSwap(t, &chatMemoryUserHourlyBudget, int64(100))
		chatSwap(t, &chatMemoryChatHourlyBudget, int64(100))
		alice := env.member(remembersSentinelName)
		talk := remembersSentinelMsg + " I have a law exam on Friday and I study law at the university"
		writer := `{"notes":["Studies law"],"followups":[{"what":"` + remembersSentinelWhat + ` has an exam","date":"2026-12-04"}]}`

		mark := hook.mark()
		chatSwap(t, &chatFollowupAdd, func(context.Context, followup.Entry) (followup.AddResult, error) {
			return followup.Added, errors.New(remembersSentinelError + " add")
		})
		env.provider.script(chatAnswerText("Noted. "+remembersSentinelMsg), chatAnswerText(writer))
		env.deliver(env.mention(alice, talk))
		remembersWantLine(t, hook.since(mark), env.chatID, "a follow-up could not be stored")

		env.mr.FastForward(time.Second)
		mark = hook.mark()
		chatSwap(t, &chatFollowupAdd, func(context.Context, followup.Entry) (followup.AddResult, error) {
			return followup.Duplicate, nil
		})
		env.provider.script(chatAnswerText("Noted again. "+remembersSentinelMsg), chatAnswerText(writer))
		env.deliver(env.mention(alice, talk+" again"))
		remembersWantLine(t, hook.since(mark), env.chatID, "a follow-up was not stored")
	})

	t.Run("worker cycle", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice := env.member(remembersSentinelName)
		seed := func(t *testing.T, msgID int64) {
			t.Helper()
			env.reset()
			result, err := followup.Add(context.Background(), followup.Entry{
				ChatID: env.chatID, UserID: alice.Id, MessageID: msgID, ThreadID: followupTestThread,
				What: remembersSentinelWhat + " has an exam", EventOn: "2026-11-30", DueAt: env.clock().Add(-time.Hour),
			})
			if err != nil || result != followup.Added {
				t.Fatalf("followup.Add = %v, %v", result, err)
			}
			env.fake.setStatus(alice.Id, "member")
		}

		t.Run("provider error", func(t *testing.T) {
			seed(t, 801)
			mark := hook.mark()
			env.script(chatAnswerErr(errors.New(remembersSentinelError + " provider")))
			env.cycle()
			remembersWantLine(t, hook.since(mark), env.chatID, "the provider failed")
		})
		t.Run("member check 500", func(t *testing.T) {
			seed(t, 802)
			mark := hook.mark()
			env.wrap.set(&gotgbot.TelegramError{Method: "getChatMember", Code: 500, Description: remembersSentinelError + " member"}, nil)
			env.cycle()
			remembersWantLine(t, hook.since(mark), env.chatID, "member unreadable")
		})
		t.Run("send 500", func(t *testing.T) {
			seed(t, 803)
			mark := hook.mark()
			env.script(chatAnswerText(followupTestReply))
			env.wrap.set(nil, &gotgbot.TelegramError{Method: "sendMessage", Code: 500, Description: remembersSentinelError + " send"})
			env.cycle()
			remembersWantLine(t, hook.since(mark), env.chatID, "the send failed")
		})
		t.Run("claim lost", func(t *testing.T) {
			seed(t, 804)
			mark := hook.mark()
			started, release := make(chan struct{}), make(chan struct{})
			env.script(followupGated(started, release, followupTestReply))
			done := make(chan struct{})
			go func() {
				defer close(done)
				env.cycle()
			}()
			<-started
			if _, err := followup.DeleteMember(context.Background(), env.chatID, alice.Id); err != nil {
				t.Fatal(err)
			}
			close(release)
			<-done
			remembersWantLine(t, hook.since(mark), env.chatID, "no longer held")
		})
		t.Run("the take fails before the send", func(t *testing.T) {
			chatSwap(t, &followupTake, func(context.Context, int64, string) (bool, error) {
				return false, errors.New(remembersSentinelError + " take")
			})
			seed(t, 805)
			mark := hook.mark()
			env.script(chatAnswerText(followupTestReply))
			env.cycle()
			remembersWantLine(t, hook.since(mark), env.chatID, "could not be taken for the send")
		})
		t.Run("complete fails on a drop", func(t *testing.T) {
			chatSwap(t, &followupComplete, func(context.Context, int64, string) error {
				return errors.New(remembersSentinelError + " complete")
			})
			seed(t, 806)
			mark := hook.mark()
			env.script(chatAnswerText("<reply></reply>"))
			env.cycle()
			remembersWantLine(t, hook.since(mark), env.chatID, "the row could not be updated")
		})
	})

	t.Run("forget member", func(t *testing.T) {
		env := newChatMemoryEnv(t)
		alice := env.member(remembersSentinelName)
		chatMemorySeed(t, env.chatID, alice.Id, remembersSentinelNote+" likes law")
		failing := remembersFailTable(t, "delete", "chat_member_memories")
		failing.Store(true)
		chatSwap(t, &chatFollowupsDeleteMember, func(context.Context, int64, int64) (int64, error) {
			return 0, errors.New(remembersSentinelError + " followups")
		})
		mark := hook.mark()
		chatForgetMember(context.Background(), env.chatID, alice.Id)
		failing.Store(false)
		lines := hook.since(mark)
		remembersWantLine(t, lines, env.chatID, "the notes of a leaving member could not be deleted")
		remembersWantLine(t, lines, env.chatID, "the follow-ups of a leaving member could not be deleted")
	})

	hook.stop()
	for _, line := range hook.since(0) {
		if strings.Contains(line, "SENTINEL") {
			t.Errorf("a log line holds a sentinel: %s", line)
		}
	}
}

// TestChatFollowupsOn calls chatFollowupsOn itself, because the writer job also gates on the owner's
// Memories switch before and after its provider call and so cannot show whether this function checks it:
// follow-ups are extracted only with the owner's Memories switch and the admins' Follow-ups switch both on,
// and an unreadable setting is off.
func TestChatFollowupsOn(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name               string
		memories, followup bool
		want               bool
	}{
		{"Memories ON and Follow-ups ON", true, true, true},
		{"Memories OFF and Follow-ups ON", false, true, false},
		{"Memories ON and Follow-ups OFF", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, _ := newChatFollowupEnv(t, tc.followup)
			if err := chatconv.SetMemoriesEnabled(ctx, env.chatID, tc.memories, 1); err != nil {
				t.Fatalf("SetMemoriesEnabled: %v", err)
			}
			if got := chatFollowupsOn(ctx, env.chatID); got != tc.want {
				t.Errorf("chatFollowupsOn = %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("an unreadable setting is off", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		chatSwap(t, &presenceSettingsGet, func(context.Context, int64) (presence.Settings, error) {
			return presence.Settings{}, errors.New("unreadable")
		})
		if chatFollowupsOn(ctx, env.chatID) {
			t.Error("chatFollowupsOn = true with an unreadable presence read")
		}
	})
}

// chatLoreReadFailing is a lore read that fails with a sentinel in its error.
func chatLoreReadFailing(context.Context, int64) (grouplore.Lore, error) {
	return grouplore.Lore{}, errors.New(remembersSentinelError + " read")
}

// remembersStandIn is the httptest server of TestChatProvidersRequest, reduced to the Anthropic answer: it
// records every body it receives and answers with the text set for the case.
type remembersStandIn struct {
	mu     sync.Mutex
	bodies []string
	text   string
}

func (s *remembersStandIn) handler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.bodies = append(s.bodies, string(body))
	text := s.text
	s.mu.Unlock()
	answer, _ := json.Marshal(map[string]any{
		"model": "test-model", "stop_reason": "end_turn",
		"content": []map[string]string{{"type": "text", "text": text}},
		"usage":   map[string]int{"input_tokens": 10, "output_tokens": 4},
	})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(answer)
}

func (s *remembersStandIn) set(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.text, s.bodies = text, nil
}

func (s *remembersStandIn) received() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.bodies...)
}

// withRemembersAdapter points the real Anthropic adapter at a stand-in server.
func withRemembersAdapter(t *testing.T) *remembersStandIn {
	t.Helper()
	standIn := &remembersStandIn{}
	server := httptest.NewServer(http.HandlerFunc(standIn.handler))
	t.Cleanup(server.Close)
	chatSwap(t, &chatProviderOf, chatProviderFor)
	chatSwap(t, &chatAnthropicEndpoint, server.URL)
	chatSwap(t, &chatProviderHTTP, server.Client())
	cfg := config.AppConfig
	chatSwap(t, &cfg.ChatAnthropicModel, "test-model")
	return standIn
}

func remembersWantNoIdentifier(t *testing.T, what, body string, forbidden []string) {
	t.Helper()
	for _, value := range forbidden {
		if strings.Contains(body, value) {
			t.Errorf("the %s request carries %q", what, value)
		}
	}
}

// TestRemembersRequestIsMinimal: through the real Anthropic adapter, the lore request and the follow-up
// request carry no user ID, username, chat ID or message ID.
func TestRemembersRequestIsMinimal(t *testing.T) {
	t.Run("lore", func(t *testing.T) {
		env := newChatLoreEnv(t)
		standIn := withRemembersAdapter(t)
		standIn.set(`{"lore":["Fridays are quiz night"]}`)
		alice, bob := env.member("Alice"), env.member("Bob")
		alice.Username, bob.Username = "alice_handle", "bob_handle"
		chatLoreSeed(t, env, 987650011, alice.Id, "Alice", "Friday again, quiz night at the usual place")
		chatLoreSeed(t, env, 987650012, bob.Id, "Bob", "I will bring the questions")
		chatLoreSeed(t, env, 987650013, alice.Id, "Alice", "Last time the coffee machine broke again")

		chatLoreProcess(chatLoreTask{chatID: env.chatID, provider: "anthropic"})
		bodies := standIn.received()
		if len(bodies) != 1 {
			t.Fatalf("provider bodies = %d, want 1", len(bodies))
		}
		if !strings.Contains(bodies[0], "Friday again") {
			t.Fatalf("the lore request does not carry the transcript: %s", bodies[0])
		}
		remembersWantNoIdentifier(t, "lore", bodies[0], []string{
			strconv.FormatInt(alice.Id, 10), strconv.FormatInt(bob.Id, 10), strconv.FormatInt(env.chatID, 10),
			"alice_handle", "bob_handle", "@" + env.bot.Username,
			"987650011", "987650012", "987650013",
		})
		if got := chatLoreStored(t, env.chatID); len(got.Items) != 1 {
			t.Errorf("the lore was not written through the real adapter: %+v", got)
		}
	})

	t.Run("follow-up", func(t *testing.T) {
		env := newFollowupEnv(t)
		standIn := withRemembersAdapter(t)
		standIn.set(followupTestReply)
		alice := env.member("Alice")
		alice.Username = "alice_handle"
		const messageID = 987654321
		result, err := followup.Add(context.Background(), followup.Entry{
			ChatID: env.chatID, UserID: alice.Id, MessageID: messageID, ThreadID: followupTestThread,
			What: "has an exam", EventOn: "2026-11-30", DueAt: env.clock().Add(-time.Hour),
		})
		if err != nil || result != followup.Added {
			t.Fatalf("followup.Add = %v, %v", result, err)
		}
		env.fake.setStatus(alice.Id, "member")

		if claimed := env.cycle(); claimed != 1 {
			t.Fatalf("claimed = %d, want 1", claimed)
		}
		bodies := standIn.received()
		if len(bodies) != 1 {
			t.Fatalf("provider bodies = %d, want 1", len(bodies))
		}
		if !strings.Contains(bodies[0], "has an exam") {
			t.Fatalf("the follow-up request does not carry the plan: %s", bodies[0])
		}
		remembersWantNoIdentifier(t, "follow-up", bodies[0], []string{
			strconv.FormatInt(alice.Id, 10), strconv.FormatInt(env.chatID, 10), "alice_handle", "Alice",
			"@" + env.bot.Username, strconv.Itoa(messageID),
		})
		if sends := env.sends(); len(sends) != 1 {
			t.Errorf("sends = %d, want the one line", len(sends))
		}
	})
}
