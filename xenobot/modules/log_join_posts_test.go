//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

// edits returns the parameters of the edits made in the log channel.
func (m *memberLog) edits() []map[string]any {
	var out []map[string]any
	for _, c := range m.client.callsFor("editMessageText") {
		if fmt.Sprint(c.Params["chat_id"]) == fmt.Sprint(m.channel) {
			out = append(out, c.Params)
		}
	}
	return out
}

func (m *memberLog) join(u gotgbot.User) {
	m.t.Helper()
	m.change(u, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, nil)
}

// challenge joins u through the log watchers and opens a captcha attempt for them.
func (m *memberLog) challenge(u gotgbot.User) *db.CaptchaAttempts {
	m.t.Helper()
	m.join(u)
	if err := captcha.SetCaptchaEnabled(m.chat.Id, true); err != nil {
		m.t.Fatal(err)
	}
	ctx := newModuleMessageContext(m.bot, m.chat, gotgbot.User{Id: 777000, FirstName: "Telegram"}, "join")
	if err := SendCaptcha(m.bot, ctx, u.Id, u.FirstName); err != nil {
		m.t.Fatalf("SendCaptcha: %v", err)
	}
	attempt, err := captcha.GetCaptchaAttempt(u.Id, m.chat.Id)
	if err != nil || attempt == nil {
		m.t.Fatalf("attempt: %v %v", attempt, err)
	}
	return attempt
}

func (m *memberLog) answer(u gotgbot.User, attempt *db.CaptchaAttempts, selected string) {
	m.t.Helper()
	data := encodeCallbackData("captcha_verify", map[string]string{
		"a": fmt.Sprint(attempt.ID), "u": fmt.Sprint(u.Id), "s": selected, "r": fmt.Sprint(attempt.RefreshCount),
	})
	if err := captchaModule.captchaVerifyCallback(m.bot, newModuleCallbackContext(m.bot, m.chat, u, data)); err != nil {
		m.t.Fatalf("callback: %v", err)
	}
	raidPosts.wait()
}

func TestLogCaptchaMarksTheJoinPost(t *testing.T) {
	m := newMemberLog(t)

	t.Run("solved by a button after a wrong answer", func(t *testing.T) {
		u := logTestUser("Solver")
		attempt := m.challenge(u)
		m.answer(u, attempt, "wrong")
		attempt, err := captcha.GetCaptchaAttempt(u.Id, m.chat.Id)
		if err != nil || attempt == nil {
			t.Fatalf("attempt: %v %v", attempt, err)
		}
		if len(m.edits()) != 0 {
			t.Fatal("edited before the pass")
		}
		m.answer(u, attempt, attempt.Answer)
		edits := m.edits()
		if len(edits) != 1 {
			t.Fatalf("edits = %#v", edits)
		}
		text := fmt.Sprint(edits[0]["text"])
		lines := strings.Split(text, "\n")
		if lines[0] != "➕ #НОВИЙ_УЧАСНИК 🟢" || edits[0]["parse_mode"] != "HTML" ||
			!strings.Contains(text, "<b>• Спроби:</b> 2\n") ||
			!strings.HasSuffix(lines[len(lines)-1], fmt.Sprintf("#id%d #КАПЧУ_ПРОЙДЕНО #КНОПКА", u.Id)) {
			t.Fatalf("edit:\n%s", text)
		}
		// The place is taken once.
		logJoinCaptcha(m.bot, m.chat.Id, u.Id, true, logCaptchaButton, 0)
		raidPosts.wait()
		if len(m.edits()) != 1 {
			t.Fatalf("edited again: %#v", m.edits())
		}
	})

	t.Run("failed", func(t *testing.T) {
		u := logTestUser("Failer")
		attempt := m.challenge(u)
		before := len(m.edits())
		if claimed, applied := handleCaptchaTimeout(m.bot, m.chat.Id, u.Id, attempt.ID, attempt.MessageID, "kick"); !claimed || !applied {
			t.Fatalf("claimed %v applied %v", claimed, applied)
		}
		raidPosts.wait()
		edits := m.edits()[before:]
		if len(edits) != 1 {
			t.Fatalf("edits = %#v", edits)
		}
		text := fmt.Sprint(edits[0]["text"])
		if !strings.HasPrefix(text, "➕ #НОВИЙ_УЧАСНИК 🔴\n") || !strings.HasSuffix(text, "#КАПЧУ_НЕ_ПРОЙДЕНО") ||
			strings.Contains(text, "Спроби") {
			t.Fatalf("edit:\n%s", text)
		}
	})

	t.Run("no stored post, nothing", func(t *testing.T) {
		before := len(m.edits())
		logJoinCaptcha(m.bot, m.chat.Id, uniqueLinkOwnerID(), true, logCaptchaButton, 0)
		raidPosts.wait()
		if len(m.edits()) != before {
			t.Fatal("edited")
		}
	})

	t.Run("a rejoin that is only counted forgets the old post", func(t *testing.T) {
		u := logTestUser("Again")
		m.challenge(u)
		m.mr.FastForward(logClaimTTL + time.Second)
		for range logEventsPerMinute {
			m.join(logTestUser("x"))
		}
		m.join(u)
		before := len(m.edits())
		logJoinCaptcha(m.bot, m.chat.Id, u.Id, true, logCaptchaButton, 0)
		raidPosts.wait()
		if len(m.edits()) != before {
			t.Fatal("edited the old post")
		}
	})

	t.Run("a channel changed since is left alone", func(t *testing.T) {
		u := logTestUser("Moved")
		m.challenge(u)
		if err := logchannels.Set(m.chat.Id, m.chat.Title, uniqueModuleChatID()); err != nil {
			t.Fatal(err)
		}
		before := len(m.edits())
		logJoinCaptcha(m.bot, m.chat.Id, u.Id, true, logCaptchaButton, 0)
		raidPosts.wait()
		if len(m.edits()) != before {
			t.Fatal("edited")
		}
	})
}

// The join post's send waits out a rate limit, and the captcha is decided meanwhile.
func TestLogCaptchaDecidedBeforeTheJoinPostIsSent(t *testing.T) {
	m := newMemberLog(t)
	for name, solved := range map[string]bool{"solved": true, "failed": false} {
		t.Run(name, func(t *testing.T) {
			u := logTestUser("Quick")
			gated := &raidGatedClient{BotClient: m.client, gate: make(chan struct{}), entered: make(chan struct{}, 1)}
			m.bot.BotClient = gated
			t.Cleanup(func() {
				gated.open()
				raidPosts.wait()
				m.bot.BotClient = m.client
			})
			before := len(m.edits())
			m.updateID++
			if err := m.dispatcher.ProcessUpdate(m.bot, &gotgbot.Update{UpdateId: m.updateID, ChatMember: &gotgbot.ChatMemberUpdated{
				Chat: m.chat, From: u, Date: 1,
				OldChatMember: gotgbot.ChatMemberLeft{User: u}, NewChatMember: gotgbot.ChatMemberMember{User: u},
			}}, nil); err != nil {
				t.Fatalf("ProcessUpdate: %v", err)
			}
			<-gated.entered
			logJoinCaptcha(m.bot, m.chat.Id, u.Id, solved, logCaptchaButton, 0)
			// Only the held join post is left in flight once the outcome has been dealt with.
			deadline := time.Now().Add(5 * time.Second)
			for running := 0; running != 1; {
				if time.Now().After(deadline) {
					t.Fatalf("posts in flight = %d", running)
				}
				time.Sleep(time.Millisecond)
				raidPosts.mu.Lock()
				running = raidPosts.running
				raidPosts.mu.Unlock()
			}
			gated.open()
			raidPosts.wait()

			edits := m.edits()[before:]
			if len(edits) != 1 {
				t.Fatalf("edits = %#v", edits)
			}
			mark := "➕ #НОВИЙ_УЧАСНИК 🔴\n"
			if solved {
				mark = "➕ #НОВИЙ_УЧАСНИК 🟢\n"
			}
			if text := fmt.Sprint(edits[0]["text"]); !strings.HasPrefix(text, mark) {
				t.Fatalf("edit:\n%s", text)
			}
		})
	}

	t.Run("a new join does not take the outcome of the one before", func(t *testing.T) {
		u := logTestUser("Back")
		logJoinCaptcha(m.bot, m.chat.Id, u.Id, false, "", 0)
		raidPosts.wait()
		before := len(m.edits())
		m.join(u)
		if len(m.edits()) != before {
			t.Fatalf("edited: %#v", m.edits()[before:])
		}
	})
}

func TestLogCaptchaWebPass(t *testing.T) {
	env := newCaptchaWebEnv(t)
	withRealLocales(t)
	channel := uniqueModuleChatID()
	if err := logchannels.Set(env.chat.Id, env.chat.Title, channel); err != nil {
		t.Fatal(err)
	}
	u := logTestUser("Webber")
	logStoreJoinPost(context.Background(), env.bot, env.chat.Id, u.Id, &gotgbot.Message{MessageId: 77}, "➕ #НОВИЙ_УЧАСНИК\n#id"+fmt.Sprint(u.Id))
	token := env.join(u)
	if code, _ := env.verify(u, token); code != 200 {
		t.Fatalf("verify = %d", code)
	}
	raidPosts.wait()
	edits := env.client.callsFor("editMessageText")
	if len(edits) == 0 {
		t.Fatal("no edit")
	}
	text := fmt.Sprint(edits[len(edits)-1].Params["text"])
	if !strings.Contains(text, "🟢") || !strings.HasSuffix(text, "#КАПЧУ_ПРОЙДЕНО #ВЕБ_ПЕРЕВІРКА") {
		t.Fatalf("edit:\n%s", text)
	}
}
