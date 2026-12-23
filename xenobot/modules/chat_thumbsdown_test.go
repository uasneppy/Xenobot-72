//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// thumbsDownBy delivers one 👎 of user (nil: an anonymous admin of the group) on a message.
func thumbsDownBy(t *testing.T, d *ext.Dispatcher, b *gotgbot.Bot, chatID, msgID int64, user *gotgbot.User) {
	t.Helper()
	mru := &gotgbot.MessageReactionUpdated{
		Chat: gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "Facility 7"}, MessageId: msgID,
		User: user, NewReaction: emojiReactions("👎"),
	}
	if user == nil {
		mru.ActorChat = &gotgbot.Chat{Id: chatID, Type: "supergroup"}
	}
	if err := d.ProcessUpdate(b, &gotgbot.Update{UpdateId: time.Now().UnixNano(), MessageReaction: mru}, nil); err != nil {
		t.Fatalf("ProcessUpdate: %v", err)
	}
	chatJobs.wait()
}

// newThumbsDownEnv is the conversation env with the reaction handler and no Staff Group or lockdown.
func newThumbsDownEnv(t *testing.T) *chatEnv {
	t.Helper()
	env := newChatEnv(t)
	presenceCleanup(t, env.chatID)
	LoadPresence(env.dispatcher)
	return env
}

func (e *chatEnv) thumbsDown(msgID int64, user *gotgbot.User) {
	e.t.Helper()
	thumbsDownBy(e.t, e.dispatcher, e.bot, e.chatID, msgID, user)
}

// deletedIDs is the messages the bot deleted in the group, in order.
func (e *chatEnv) deletedIDs() []string {
	var out []string
	for _, call := range e.client.callsFor("deleteMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == fmt.Sprint(e.chatID) {
			out = append(out, fmt.Sprint(call.Params["message_id"]))
		}
	}
	return out
}

// TestThumbsDownWho: a 👎 deletes one of the bot's own lines only when the person it answered or a live
// administrator put it there, once and without a word.
func TestThumbsDownWho(t *testing.T) {
	const line = "Nominal."
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, env *chatEnv)
		who   func(env *chatEnv, asker *gotgbot.User) *gotgbot.User
		gone  bool
	}{
		{name: "the person it answered", gone: true, who: func(_ *chatEnv, asker *gotgbot.User) *gotgbot.User { return asker }},
		{name: "a live administrator", gone: true, who: func(env *chatEnv, _ *gotgbot.User) *gotgbot.User { return rebootAdmin(env) }},
		{name: "an anonymous administrator", gone: true, who: func(*chatEnv, *gotgbot.User) *gotgbot.User { return nil }},
		{name: "another member", who: func(env *chatEnv, _ *gotgbot.User) *gotgbot.User {
			mo := env.member("Mo")
			env.fake.setStatus(mo.Id, gotgbot.ChatMemberStatusMember)
			return mo
		}},
		{name: "an administrator of yesterday", who: func(env *chatEnv, _ *gotgbot.User) *gotgbot.User {
			eve := env.member("Eve")
			env.fake.setStatus(eve.Id, gotgbot.ChatMemberStatusMember)
			env.fake.listAdmins(eve.Id) // the cached list still names her
			env.t.Cleanup(func() { cache.InvalidateAdminCache(env.chatID) })
			return eve
		}},
		{name: "rights that cannot be checked", who: func(env *chatEnv, _ *gotgbot.User) *gotgbot.User { return env.member("Mo") },
			setup: func(t *testing.T, _ *chatEnv) {
				chatSwap(t, &chatLiveMemberRole, func(context.Context, *gotgbot.Bot, int64, int64) (chatMemberRole, error) {
					return chatRoleNone, errors.New("timeout")
				})
			}},
		{name: "the switch is off", who: func(_ *chatEnv, asker *gotgbot.User) *gotgbot.User { return asker },
			setup: func(t *testing.T, env *chatEnv) {
				if err := presence.SetRetractEnabled(context.Background(), env.chatID, false, 1); err != nil {
					t.Fatal(err)
				}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newThumbsDownEnv(t)
			if tc.setup != nil {
				tc.setup(t, env)
			}
			kate := env.member("Kate")
			env.provider.script(chatAnswerText(line))
			env.deliver(env.mention(kate, "status?"))
			if got := rebootLines(env, 0); !slices.Equal(got, []string{"status?", line}) {
				t.Fatalf("transcript = %q", got)
			}
			who := tc.who(env, kate)
			env.thumbsDown(9001, who)
			env.thumbsDown(9001, who) // the second one finds nothing left to do
			wantDeleted, wantLines := []string{"9001"}, []string{"status?"}
			if !tc.gone {
				wantDeleted, wantLines = nil, []string{"status?", line}
			}
			if got := env.deletedIDs(); !slices.Equal(got, wantDeleted) {
				t.Errorf("deleted = %q, want %q", got, wantDeleted)
			}
			if got := rebootLines(env, 0); !slices.Equal(got, wantLines) {
				t.Errorf("transcript = %q, want %q", got, wantLines)
			}
			if got := env.sends(); len(got) != 1 {
				t.Errorf("the bot commented on the 👎: %q", got)
			}
		})
	}
}

// TestThumbsDownEveryLine: what the companion says in its own voice can be taken back; a line that answers nobody
// only by an administrator.
func TestThumbsDownEveryLine(t *testing.T) {
	for name, say := range map[string]func(t *testing.T) (env *chatEnv, msgID int64, answered *gotgbot.User){
		"a canned refusal": func(t *testing.T) (*chatEnv, int64, *gotgbot.User) {
			env := newThumbsDownEnv(t)
			kate := env.member("Kate")
			env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) { return chatAnswer{Outcome: chatRefused}, nil })
			env.deliver(env.mention(kate, "status?"))
			return env, 9001, kate
		},
		"the answer to a phrase": func(t *testing.T) (*chatEnv, int64, *gotgbot.User) {
			env := newThumbsDownEnv(t)
			kate := env.member("Kate")
			env.deliver(env.mention(kate, "запам'ятай"))
			return env, 9001, kate
		},
		"a chime-in": func(t *testing.T) (*chatEnv, int64, *gotgbot.User) {
			env := newChimeEnv(t, presence.ChimeModeSometimes)
			LoadPresence(env.dispatcher)
			alice := env.member("Alice")
			env.provider.script(chatAnswerText(chimeSayGood))
			env.deliver(env.message(alice, chimeEligibleText))
			return env.chatEnv, 9001, alice
		},
		"a sticker in reply": func(t *testing.T) (*chatEnv, int64, *gotgbot.User) {
			env := newShowsUpBanterEnv(t)
			LoadPresence(env.dispatcher)
			env.pres.RetractEnabled = true
			env.add(showsUpBanterSticker, "st-a")
			alice := env.member("Alice")
			env.deliver(env.replyWith(alice, showsUpBanterSticker))
			return env.chatEnv, 7101, alice
		},
		"a follow-up": func(t *testing.T) (*chatEnv, int64, *gotgbot.User) {
			env := newFollowupEnv(t)
			LoadPresence(env.dispatcher)
			alice := env.member("Alice")
			followupSeed(t, env, alice.Id, 777, "2026-11-30")
			env.script(chatAnswerText(followupTestReply))
			env.cycle()
			return env.chatEnv, 9001, alice
		},
		"a morning line": func(t *testing.T) (*chatEnv, int64, *gotgbot.User) {
			env := newShowsUpRitualEnv(t)
			LoadPresence(env.dispatcher)
			env.heard()
			env.provider.script(chatAnswerText("Good morning. The line is running."))
			env.cycle()
			return env.chatEnv, 9001, nil
		},
		"a birthday greeting": func(t *testing.T) (*chatEnv, int64, *gotgbot.User) {
			env := newBirthdayGreetingEnv(t)
			LoadPresence(env.dispatcher)
			env.celebrant(12, 2)
			runShowsUpBirthdayCycle(chatContext(), env.bot)
			chatJobs.wait()
			return env.chatEnv, 9001, nil
		},
		"a welcome-back": func(t *testing.T) (*chatEnv, int64, *gotgbot.User) {
			env := newCommunityEnv(t)
			LoadPresence(env.dispatcher)
			env.welcomeBackOn(true)
			alice := env.regular("Alice", communityWelcomeBackMinDays+1, communityWelcomeBackGap+24*time.Hour)
			env.say(alice)
			return env.chatEnv, 9001, alice
		},
	} {
		t.Run(name, func(t *testing.T) {
			env, msgID, answered := say(t)
			mo := env.member("Mo")
			env.fake.setStatus(mo.Id, gotgbot.ChatMemberStatusMember)
			env.thumbsDown(msgID, mo)
			if got := env.deletedIDs(); len(got) != 0 {
				t.Fatalf("another member's 👎 deleted %q", got)
			}
			if answered == nil {
				answered = rebootAdmin(env)
			}
			env.thumbsDown(msgID, answered)
			if got := env.deletedIDs(); !slices.Equal(got, []string{fmt.Sprint(msgID)}) {
				t.Errorf("deleted = %q, want %d", got, msgID)
			}
			for _, thread := range []int64{0, followupTestThread} {
				for _, entry := range chatReadHistoryEntriesThread(context.Background(), env.rc, env.chatID, thread) {
					if entry.MessageID == msgID {
						t.Errorf("the transcript of topic %d still holds the line: %+v", thread, entry)
					}
				}
			}
		})
	}
}

// TestThumbsDownNeverDeletes: a brief, a verdict, a poll, a command's answer and a moderation notice are not the
// companion's own lines.
func TestThumbsDownNeverDeletes(t *testing.T) {
	noLine := func(t *testing.T, keys []string) {
		t.Helper()
		for _, key := range keys {
			if strings.Contains(key, ":line:") {
				t.Errorf("remembered as a line of the companion: %s", key)
			}
		}
	}
	t.Run("a brief and a verdict", func(t *testing.T) {
		env := newThumbsDownEnv(t)
		chatLogTurnOn(t, env)
		admin := env.judgeAdmin("Ada")
		msgs := briefTalk(env, env.member("Alice"), env.member("Bob"), env.member("Carol"))
		env.provider.script(chatAnswerText("Bob said the lift is stuck."), chatAnswerText("Bob: 3. Nothing much."))
		env.deliver(env.briefCommand(admin, msgs[1]))
		env.mr.FastForward(chatBriefCooldown + time.Second)
		env.judge(admin, "/judge", msgs[1])
		if got := len(env.sends()); got != 2 {
			t.Fatalf("sends = %d, want a brief and a verdict", got)
		}
		env.thumbsDown(9001, admin)
		noLine(t, env.mr.Keys())
		if got := env.deletedIDs(); len(got) != 0 {
			t.Errorf("deleted = %q", got)
		}
	})
	t.Run("an inspection", func(t *testing.T) {
		env := newChatInspectEnv(t)
		alice := env.member("Alice")
		env.provider.script(chatAnswerText(`{"verdict":"The mug passed inspection.","emoji":"👍"}`))
		env.deliverMessage(env.inspectCmd(alice, 0, env.message(alice, 0, "my new mug")))
		if len(env.provider.calls()) != 1 {
			t.Fatalf("provider calls = %d", len(env.provider.calls()))
		}
		noLine(t, env.mr.Keys())
	})
	t.Run("a poll", func(t *testing.T) {
		env := newChatPollEnv(t)
		env.provider.script(chatAnswerText(`{"question":"Best shift snack?","options":["Tempe","Coffee"]}`))
		env.deliverMessage(env.referendumCmd(env.member("Alice"), 0, "tea or coffee", nil))
		if len(env.callsFor("sendPoll")) != 1 {
			t.Fatal("no poll was posted")
		}
		noLine(t, env.mr.Keys())
	})
	t.Run("a command's answer", func(t *testing.T) {
		env := newThumbsDownEnv(t)
		admin := rebootAdmin(env)
		env.deliver(env.commandMessage(admin, "/quiet off", nil))
		env.deliver(env.commandMessage(admin, "/remember", nil))
		if got := len(env.sends()); got != 2 {
			t.Fatalf("sends = %d", got)
		}
		env.thumbsDown(9001, admin)
		noLine(t, env.mr.Keys())
		if got := env.deletedIDs(); len(got) != 0 {
			t.Errorf("deleted = %q", got)
		}
	})
}

// TestThumbsDownChimeCooldown: a chime-in taken back costs one more chat cooldown, once; another line costs none.
func TestThumbsDownChimeCooldown(t *testing.T) {
	env := newChimeEnv(t, presence.ChimeModeSometimes)
	LoadPresence(env.dispatcher)
	alice := env.member("Alice")
	env.provider.script(chatAnswerText(chimeSayGood))
	env.deliver(env.message(alice, chimeEligibleText))
	key, one := presenceChimeChatCooldownKey(env.chatID), chimeProfiles[presence.ChimeModeSometimes].chatCooldown
	env.mr.FastForward(10 * time.Minute)

	// Telegram does not answer: the line is still there, so nothing is settled and the next 👎 tries again.
	env.client.mu.Lock()
	env.client.errors["deleteMessage"] = errors.New("timeout")
	env.client.mu.Unlock()
	env.thumbsDown(9001, alice)
	if got := env.mr.TTL(key); got != one-10*time.Minute {
		t.Errorf("cooldown after a failed delete = %v, want %v", got, one-10*time.Minute)
	}
	env.client.mu.Lock()
	delete(env.client.errors, "deleteMessage")
	env.client.mu.Unlock()
	for range 2 {
		env.thumbsDown(9001, alice)
	}
	if got := env.mr.TTL(key); got != 2*one-10*time.Minute {
		t.Errorf("cooldown = %v, want %v", got, 2*one-10*time.Minute)
	}
	if got := env.deletedIDs(); len(got) != 2 {
		t.Errorf("delete attempts = %d, want one that failed and one that worked", len(got))
	}

	t.Run("a message Telegram no longer has is settled", func(t *testing.T) {
		env := newThumbsDownEnv(t)
		kate := env.member("Kate")
		env.provider.script(chatAnswerText("Nominal."))
		env.deliver(env.mention(kate, "status?"))
		env.client.mu.Lock()
		env.client.errors["deleteMessage"] = &gotgbot.TelegramError{Method: "deleteMessage", Code: 400, Description: "Bad Request: message to delete not found"}
		env.client.mu.Unlock()
		env.thumbsDown(9001, kate)
		env.thumbsDown(9001, kate)
		if got := env.deletedIDs(); len(got) != 1 {
			t.Errorf("delete attempts = %d, want 1", len(got))
		}
		if env.mr.Exists(presenceChimeChatCooldownKey(env.chatID)) {
			t.Error("a conversation reply cost a chime-in cooldown")
		}
	})
}

// TestThumbsDownForgetsAfterADay: the kind and the person are kept 24 hours.
func TestThumbsDownForgetsAfterADay(t *testing.T) {
	env := newThumbsDownEnv(t)
	kate := env.member("Kate")
	env.provider.script(chatAnswerText("Nominal."))
	env.deliver(env.mention(kate, "status?"))
	if ttl := env.mr.TTL(chatLineKey(env.chatID, 9001)); ttl != 24*time.Hour {
		t.Errorf("TTL = %v", ttl)
	}
	env.mr.FastForward(25 * time.Hour)
	env.thumbsDown(9001, kate)
	if got := env.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted = %q", got)
	}
}

// TestRememberQuietThumbsDownLogs: no log line of the three holds a text or a name.
func TestRememberQuietThumbsDownLogs(t *testing.T) {
	env := newChatMemoryEnv(t)
	LoadPresence(env.dispatcher)
	var lines []string
	hook := &chatMemoryLogHook{lines: &lines}
	logrus.AddHook(hook)
	prev := logrus.GetLevel()
	logrus.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() { logrus.SetLevel(prev); hook.off.Store(true) })

	kate := env.member("Sentinelname")
	env.fake.setStatus(kate.Id, gotgbot.ChatMemberStatusAdministrator)
	env.deliver(env.mention(kate, "запам'ятай, sentinelfact"))
	env.client.mu.Lock()
	env.client.errors["deleteMessage"] = errors.New("boom")
	env.client.mu.Unlock()
	env.thumbsDown(9001, kate)
	env.fake.refuse(env.chatID)
	env.deliver(env.mention(kate, "запам'ятай, sentinelfact two"))
	env.deliver(env.commandMessage(kate, "/remember sentinelfact three", nil))
	env.deliver(env.mention(kate, "помовч"))
	env.deliver(env.commandMessage(kate, "/quiet 1h", nil))
	env.mr.SetError("sentinelerror")
	env.deliver(env.commandMessage(kate, "/quiet 1h", nil))
	env.deliver(env.commandMessage(kate, "/remember sentinelfact four", nil))
	chatIsQuiet(env.chatID)
	env.mr.SetError("")

	hook.off.Store(true)
	if len(lines) == 0 {
		t.Fatal("no log line was collected")
	}
	for _, line := range lines {
		if strings.Contains(strings.ToLower(line), "sentinel") {
			t.Errorf("a log line holds member text: %s", line)
		}
	}
}
