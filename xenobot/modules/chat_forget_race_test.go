//go:build testtools

package modules

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
)

// forgetRaceCommand is a /forgetme of the member with fixed IDs, so a provider step can run it through the
// dispatcher without touching the env's counters (env.deliver would wait for the running writer and hang).
func forgetRaceCommand(env *chatEnv, from *gotgbot.User) *gotgbot.Update {
	return &gotgbot.Update{UpdateId: 990001, Message: &gotgbot.Message{
		MessageId: 990001, Date: time.Now().Unix(), From: from, Text: "/forgetme",
		Entities: []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: int64(len("/forgetme"))}},
		Chat:     gotgbot.Chat{Id: env.chatID, Type: "supergroup", Title: "Facility 7"},
	}}
}

// forgetRaceLeave is a chat_member leave (member to left) of the member, with a fixed update ID.
func forgetRaceLeave(env *chatEnv, member *gotgbot.User) *gotgbot.Update {
	return &gotgbot.Update{UpdateId: 990002, ChatMember: &gotgbot.ChatMemberUpdated{
		Chat:          gotgbot.Chat{Id: env.chatID, Type: "supergroup", Title: "Facility 7"},
		From:          gotgbot.User{Id: 777000, FirstName: "Telegram"},
		Date:          time.Now().Unix(),
		OldChatMember: gotgbot.ChatMemberMember{User: *member},
		NewChatMember: gotgbot.ChatMemberLeft{User: *member},
	}}
}

// forgetRaceStep is a writer answer that first runs update through the dispatcher, as if it arrived while
// the provider was thinking, and then answers text.
func forgetRaceStep(t *testing.T, env *chatEnv, update *gotgbot.Update, text string) func(context.Context, chatRequest) (chatAnswer, error) {
	return func(context.Context, chatRequest) (chatAnswer, error) {
		if err := env.dispatcher.ProcessUpdate(env.bot, update, nil); err != nil {
			t.Errorf("ProcessUpdate during the writer: %v", err)
		}
		return chatAnswer{Text: text}, nil
	}
}

// TestChatMemoryForgetRace: a /forgetme or a leave that lands while a notes writer is queued or running
// leaves no notes and no follow-up behind, whichever writer path ran (review CR-01); a message sent after
// the forget is remembered as usual.
func TestChatMemoryForgetRace(t *testing.T) {
	const withNotes = `{"notes":["Studies law"],"followups":[{"what":"has an exam","date":"2026-12-04"}]}`
	const onlyFollowup = `{"notes":[],"followups":[{"what":"has an exam","date":"2026-12-04"}]}`
	nothingLeft := func(t *testing.T, env *chatEnv, userID int64) {
		t.Helper()
		if got := chatMemoryNotes(t, env.chatID, userID); len(got) != 0 {
			t.Errorf("notes written across the forget: %q", got)
		}
		if rows := chatFollowupRows(t, env.chatID); len(rows) != 0 {
			t.Errorf("follow-ups written across the forget: %+v", rows)
		}
	}

	t.Run("forgetme while the provider thinks, notes and a follow-up", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		alice := env.member("Alice")
		forget := forgetRaceCommand(env, alice)
		env.provider.script(chatAnswerText("Noted."), forgetRaceStep(t, env, forget, withNotes))
		env.deliver(env.mention(alice, chatFollowupTalk))
		nothingLeft(t, env, alice.Id)
	})
	t.Run("forgetme while the provider thinks, a follow-up and no notes", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		alice := env.member("Alice")
		forget := forgetRaceCommand(env, alice)
		env.provider.script(chatAnswerText("Noted."), forgetRaceStep(t, env, forget, onlyFollowup))
		env.deliver(env.mention(alice, chatFollowupTalk))
		nothingLeft(t, env, alice.Id)
	})
	t.Run("forgetme between the check and the write", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		alice := env.member("Alice")
		forget := forgetRaceCommand(env, alice)
		chatSwap(t, &chatMemorySettingsFresh, func(ctx context.Context, chatID int64) (chatconv.Settings, error) {
			if err := env.dispatcher.ProcessUpdate(env.bot, forget, nil); err != nil {
				t.Errorf("ProcessUpdate before the write: %v", err)
			}
			return chatconv.GetFresh(ctx, chatID)
		})
		env.provider.script(chatAnswerText("Noted."), chatAnswerText(withNotes))
		env.deliver(env.mention(alice, chatFollowupTalk))
		nothingLeft(t, env, alice.Id)
	})
	t.Run("a leave while the provider thinks", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		LoadGreetings(env.dispatcher)
		alice := env.member("Alice")
		env.provider.script(chatAnswerText("Noted."), forgetRaceStep(t, env, forgetRaceLeave(env, alice), onlyFollowup))
		env.deliver(env.mention(alice, chatFollowupTalk))
		nothingLeft(t, env, alice.Id)
	})
	t.Run("a message sent after /forgetme is remembered", func(t *testing.T) {
		env, _ := newChatFollowupEnv(t, true)
		alice := env.member("Alice")
		forget := forgetRaceCommand(env, alice)
		if err := env.dispatcher.ProcessUpdate(env.bot, forget, nil); err != nil {
			t.Fatalf("ProcessUpdate: %v", err)
		}
		env.provider.script(chatAnswerText("Noted."), chatAnswerText(withNotes))
		msg := env.mention(alice, chatFollowupTalk)
		msg.Date = forget.Message.Date + 60
		env.deliver(msg)
		if got := chatMemoryNotes(t, env.chatID, alice.Id); strings.Join(got, "|") != "Studies law" {
			t.Errorf("notes after a later message = %q, want the writer's note", got)
		}
		if rows := chatFollowupRows(t, env.chatID); len(rows) != 1 {
			t.Errorf("follow-up rows after a later message = %d, want 1", len(rows))
		}
	})
}

// TestFollowupWorkerForgottenMember: a row created at or before the member's forget marker is never asked
// about, also when the forget's delete failed, whether the forget came before the cycle or during the
// provider call (review CR-01); a row created after the marker is asked. Each subtest has its own env: the
// env's helpers fail through the t the env was built with.
func TestFollowupWorkerForgottenMember(t *testing.T) {
	failDeletes := func(t *testing.T) {
		chatSwap(t, &chatFollowupsDeleteMember, func(context.Context, int64, int64) (int64, error) {
			return 0, errors.New("db down")
		})
	}

	t.Run("a forget whose delete failed, before the cycle", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice := env.member("Alice")
		followupSeed(t, env, alice.Id, 780, "2026-11-30")
		failDeletes(t)
		chatForgetMember(context.Background(), env.chatID, alice.Id)
		env.script(chatAnswerText(followupTestReply))
		env.cycle()
		if calls := env.provider.calls(); len(calls) != 0 {
			t.Errorf("the provider was asked about a forgotten member's plan (%d calls)", len(calls))
		}
		env.wantNoSend("forgotten before the cycle")
		env.wantGone("forgotten before the cycle")
	})
	t.Run("a forget whose delete failed, during the provider call", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice := env.member("Alice")
		followupSeed(t, env, alice.Id, 781, "2026-11-30")
		failDeletes(t)
		started, release := make(chan struct{}), make(chan struct{})
		env.script(followupGated(started, release, followupTestReply))
		done := make(chan struct{})
		go func() {
			defer close(done)
			env.cycle()
		}()
		<-started
		chatForgetMember(context.Background(), env.chatID, alice.Id)
		close(release)
		<-done
		env.wantNoSend("forgotten during the call")
		env.wantGone("forgotten during the call")
	})
	t.Run("a message taken back whose delete failed", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice := env.member("Alice")
		followupSeed(t, env, alice.Id, 783, "2026-11-30")
		if err := chatMarkAIForgotten(context.Background(), env.rc, env.chatID, 783); err != nil {
			t.Fatal(err)
		}
		env.script(chatAnswerText(followupTestReply))
		env.cycle()
		if calls := env.provider.calls(); len(calls) != 0 {
			t.Errorf("the provider was asked about a plan taken back (%d calls)", len(calls))
		}
		env.wantNoSend("taken back")
		env.wantGone("taken back")
	})
	t.Run("a row created after the marker is asked", func(t *testing.T) {
		env := newFollowupEnv(t)
		alice := env.member("Alice")
		if err := env.rc.Set(context.Background(), chatForgetKey(env.chatID, alice.Id), time.Now().Add(-time.Hour).Unix(), time.Hour).Err(); err != nil {
			t.Fatal(err)
		}
		followupSeed(t, env, alice.Id, 782, "2026-11-30")
		env.script(chatAnswerText(followupTestReply))
		env.cycle()
		if sends := env.sends(); len(sends) != 1 {
			t.Fatalf("sends = %q, want the one line", sends)
		}
		env.wantGone("after the line")
	})
}
