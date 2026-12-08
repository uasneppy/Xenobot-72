//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/birthdays"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// birthdayForgetMember is a fresh member of the group with a stored birthday on the env's day, saved a day before the
// env's clock, who is live in the group.
func birthdayForgetMember(env *birthdayGreetingEnv, name string) *gotgbot.User {
	env.t.Helper()
	user := env.member(name)
	if err := birthdays.Set(context.Background(), env.chatID, user.Id, 12, 2); err != nil {
		env.t.Fatalf("birthdays.Set: %v", err)
	}
	env.savedAt(user.Id, env.clock().Add(-24*time.Hour).Unix())
	env.fake.setStatus(user.Id, "member")
	return user
}

// birthdayForgetNamed reports whether the greeting the env sent names the member.
func birthdayForgetNamed(env *birthdayGreetingEnv, id int64) bool {
	for _, line := range env.greetings() {
		if strings.Contains(fmt.Sprint(line["text"]), "id="+strconv.FormatInt(id, 10)+`"`) {
			return true
		}
	}
	return false
}

// TestBirthdayGreetingAfterClearAll: the /memories Clear all keeps the birthday, so it must keep the greeting too (P47-07).
// It writes the notes forget marker and no birthday marker, and the greeting still names the member and claims the year.
func TestBirthdayGreetingAfterClearAll(t *testing.T) {
	env := newBirthdayGreetingEnv(t)
	alice := birthdayForgetMember(env, "Alice")
	if err := chatForgetMemberStrict(context.Background(), env.chatID, alice.Id, time.Now().Unix()); err != nil {
		t.Fatalf("chatForgetMemberStrict: %v", err)
	}
	if !env.mr.Exists(chatForgetKey(env.chatID, alice.Id)) || env.mr.Exists(chatBirthdayForgetKey(env.chatID, alice.Id)) {
		t.Fatal("Clear all must write the notes forget marker and no birthday marker")
	}
	env.tick()
	if !birthdayForgetNamed(env, alice.Id) || env.year(alice.Id) != 2026 {
		t.Fatalf("Clear all suspended the greeting: greetings %d, year %d", len(env.greetings()), env.year(alice.Id))
	}
}

// TestBirthdayGreetingAfterForgetMe: a /forgetme whose birthday delete failed holds the greeting back for the date saved
// before it, and a date saved afterwards is greeted.
func TestBirthdayGreetingAfterForgetMe(t *testing.T) {
	env := newBirthdayGreetingEnv(t)
	alice := birthdayForgetMember(env, "Alice")
	chatSwap(t, &chatBirthdaysDeleteMember, func(context.Context, int64, int64) (bool, error) {
		return false, errors.New("db down")
	})
	msg := env.message(alice, "/forgetme")
	msg.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: int64(len("/forgetme"))}}
	env.deliver(msg)
	if !env.mr.Exists(chatBirthdayForgetKey(env.chatID, alice.Id)) {
		t.Fatal("/forgetme wrote no birthday marker")
	}
	env.tick()
	if len(env.greetings()) != 0 || env.year(alice.Id) != 0 {
		t.Fatalf("a member whose birthday delete failed was greeted: %d greetings, year %d", len(env.greetings()), env.year(alice.Id))
	}
	// The member saves the date again after the /forgetme: it is greeted (the run that named nobody kept the day
	// claim, so the claim is dropped here to let the next run of the same day look again).
	env.mr.Del(env.dayClaimKey())
	if err := birthdays.Set(context.Background(), env.chatID, alice.Id, 12, 2); err != nil {
		t.Fatal(err)
	}
	env.savedAt(alice.Id, time.Now().Add(time.Hour).Unix())
	env.tick()
	if !birthdayForgetNamed(env, alice.Id) || env.year(alice.Id) != 2026 {
		t.Fatalf("a date saved after the /forgetme was not greeted: %d greetings, year %d", len(env.greetings()), env.year(alice.Id))
	}
}

// TestBirthdayGreetingAfterLeave: a seen leave whose birthday delete failed writes the birthday marker while the group's
// birthday greetings are on and none while they are off, where the greeting's live member lookup is the only guard.
func TestBirthdayGreetingAfterLeave(t *testing.T) {
	env := newBirthdayGreetingEnv(t)
	alice, bob := birthdayForgetMember(env, "Alice"), birthdayForgetMember(env, "Bob")
	chatSwap(t, &chatBirthdaysDeleteMember, func(context.Context, int64, int64) (bool, error) {
		return false, errors.New("db down")
	})
	chatForgetMemberAt(context.Background(), env.chatID, alice.Id, time.Now().Unix())
	if !env.mr.Exists(chatBirthdayForgetKey(env.chatID, alice.Id)) {
		t.Fatal("a leave in a group with birthday greetings on wrote no birthday marker")
	}
	env.tick()
	if birthdayForgetNamed(env, alice.Id) || !birthdayForgetNamed(env, bob.Id) {
		t.Fatalf("greetings = %+v, want Bob named and Alice (who left, her delete failed) not", env.greetings())
	}
	if err := presence.SetBirthdaysEnabled(context.Background(), env.chatID, false, 1); err != nil {
		t.Fatal(err)
	}
	chatForgetMemberAt(context.Background(), env.chatID, bob.Id, time.Now().Unix())
	if env.mr.Exists(chatBirthdayForgetKey(env.chatID, bob.Id)) {
		t.Fatal("a leave in a group with birthday greetings off wrote a birthday marker")
	}
}
