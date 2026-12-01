//go:build testtools

package modules

import (
	"context"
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
