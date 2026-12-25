//go:build testtools

package modules

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
)

func (e *captchaReviewTimeoutEnv) attempt(t *testing.T) *db.CaptchaAttempts {
	t.Helper()
	attempt, err := captcha.GetCaptchaAttemptByID(e.id)
	if err != nil || attempt == nil {
		t.Fatalf("GetCaptchaAttemptByID() = %v, %v", attempt, err)
	}
	return attempt
}

// A ban or a mute someone else placed while the captcha was pending outlives every way the captcha
// ends. The challenge mute itself is still lifted or acted on.
func TestCaptchaEndNeverUndoesSomeoneElsesRestriction(t *testing.T) {
	lives := []struct {
		name string
		live func(t *testing.T, e *captchaReviewTimeoutEnv)
		own  bool
	}{
		{name: "banned", live: func(_ *testing.T, e *captchaReviewTimeoutEnv) { e.liveStatus("kicked") }},
		{name: "muted for good", live: func(_ *testing.T, e *captchaReviewTimeoutEnv) { e.liveRestricted(0) }},
		{name: "muted for a week", live: func(_ *testing.T, e *captchaReviewTimeoutEnv) {
			e.liveRestricted(time.Now().Add(7 * 24 * time.Hour).Unix())
		}},
		{name: "challenge mute", own: true, live: func(t *testing.T, e *captchaReviewTimeoutEnv) {
			e.liveRestricted(captcha.ChallengeMuteUntil(e.attempt(t).CreatedAt))
		}},
	}
	ends := []struct {
		name string
		do   func(t *testing.T, e *captchaReviewTimeoutEnv)
	}{
		{name: "timeout kick", do: func(t *testing.T, e *captchaReviewTimeoutEnv) {
			handleCaptchaTimeout(e.bot, e.chatID, e.userID, e.id, 0, "kick")
		}},
		{name: "timeout mute", do: func(t *testing.T, e *captchaReviewTimeoutEnv) {
			handleCaptchaTimeout(e.bot, e.chatID, e.userID, e.id, 0, "mute")
		}},
		{name: "timeout ban", do: func(t *testing.T, e *captchaReviewTimeoutEnv) {
			handleCaptchaTimeout(e.bot, e.chatID, e.userID, e.id, 0, "ban")
		}},
		{name: "pass", do: func(t *testing.T, e *captchaReviewTimeoutEnv) {
			_, claimed, err := claimCaptchaPass(captchaPassInput{
				Bot: e.bot, Chat: &gotgbot.Chat{Id: e.chatID, Type: "supergroup"}, Attempt: e.attempt(t), UserID: e.userID,
			})
			if err != nil {
				t.Fatalf("claimCaptchaPass() error = %v", err)
			}
			if live := e.client.responses["getChatMember"]; claimed != (string(live) != "" && ownLive(t, e, live)) {
				t.Fatalf("claimCaptchaPass() claimed = %v for %s", claimed, live)
			}
		}},
		{name: "release", do: func(t *testing.T, e *captchaReviewTimeoutEnv) {
			if _, err := releaseIncompleteCaptchaAttempt(e.bot, e.attempt(t)); err != nil {
				t.Fatalf("releaseIncompleteCaptchaAttempt() error = %v", err)
			}
		}},
		{name: "captcha off", do: func(t *testing.T, e *captchaReviewTimeoutEnv) {
			if err := disableCaptchaForChat(e.bot, e.chatID); err != nil {
				t.Fatalf("disableCaptchaForChat() error = %v", err)
			}
		}},
	}
	for _, end := range ends {
		for _, live := range lives {
			t.Run(end.name+"/"+live.name, func(t *testing.T) {
				env := newCaptchaReviewTimeoutEnv(t)
				live.live(t, env)
				end.do(t, env)
				touched := 0
				for _, method := range []string{"unbanChatMember", "banChatMember", "restrictChatMember"} {
					touched += len(callsForUser(env.client, method, env.userID))
				}
				if (touched > 0) != live.own {
					t.Errorf("calls that change the member = %d, want any: %v", touched, live.own)
				}
				if row, err := captcha.GetCaptchaAttemptByID(env.id); err != nil || row != nil {
					t.Errorf("attempt = %+v, %v; want it gone", row, err)
				}
				if row, err := captcha.GetMutedUser(env.userID, env.chatID); !live.own && (err != nil || row != nil) {
					t.Errorf("scheduled unmute = %+v, %v; want none", row, err)
				}
			})
		}
	}
}

func ownLive(t *testing.T, e *captchaReviewTimeoutEnv, live json.RawMessage) bool {
	t.Helper()
	var m struct {
		Status string `json:"status"`
		Until  int64  `json:"until_date"`
	}
	if err := json.Unmarshal(live, &m); err != nil {
		t.Fatal(err)
	}
	return m.Status == "restricted" && m.Until > time.Now().Add(200*24*time.Hour).Unix()
}

// A kick or a mute waits while the member's record cannot be read, and the scheduled unmute of a
// failed pass carries the challenge mute's marker.
func TestCaptchaEndWaitsForAnUnreadableMember(t *testing.T) {
	for _, action := range []string{"kick", "mute"} {
		t.Run(action, func(t *testing.T) {
			env := newCaptchaReviewTimeoutEnv(t)
			env.client.errors["getChatMember"] = &gotgbot.TelegramError{Code: 502, Description: "Bad Gateway"}
			if claimed, applied := handleCaptchaTimeout(env.bot, env.chatID, env.userID, env.id, 0, action); claimed || applied {
				t.Fatalf("handleCaptchaTimeout() = %v, %v; want nothing decided", claimed, applied)
			}
			env.attempt(t)
			if n := len(env.client.callsFor("unbanChatMember")) + len(env.client.callsFor("restrictChatMember")); n != 0 {
				t.Fatalf("calls that change the member = %d, want none", n)
			}
		})
	}
	t.Run("pass", func(t *testing.T) {
		env := newCaptchaReviewTimeoutEnv(t)
		attempt := env.attempt(t)
		env.client.errors["getChatMember"] = &gotgbot.TelegramError{Code: 502, Description: "Bad Gateway"}
		if _, _, err := claimCaptchaPass(captchaPassInput{Bot: env.bot, Chat: &gotgbot.Chat{Id: env.chatID}, Attempt: attempt, UserID: env.userID}); err == nil {
			t.Fatal("claimCaptchaPass() error = nil, want the failed read")
		}
		row, err := captcha.GetMutedUser(env.userID, env.chatID)
		if err != nil || row == nil || row.MuteUntil != captcha.ChallengeMuteUntil(attempt.CreatedAt) {
			t.Fatalf("scheduled unmute = %+v, %v; want one with the challenge mute's marker", row, err)
		}
	})
}

// A joiner who is already banned again gets no challenge and no mute, which would replace the ban.
func TestSendCaptchaLeavesABannedJoinerBanned(t *testing.T) {
	env := newCaptchaReviewTimeoutEnv(t)
	env.liveStatus("kicked")
	chat := gotgbot.Chat{Id: env.chatID, Type: "supergroup", Title: "Captcha Chat"}
	err := SendCaptcha(env.bot, newModuleMessageContext(env.bot, chat, gotgbot.User{Id: 777000}, "join"), env.userID, "Member")
	if !errors.Is(err, errCaptchaJoinerBanned) {
		t.Fatalf("SendCaptcha() error = %v, want %v", err, errCaptchaJoinerBanned)
	}
	if n := len(env.client.callsFor("restrictChatMember")) + len(env.client.callsFor("sendPhoto")); n != 0 {
		t.Fatalf("mutes and challenges = %d, want none", n)
	}
}

// The challenge mute carries its attempt's marker.
func TestSendCaptchaMuteCarriesMarker(t *testing.T) {
	env := newCaptchaReviewTimeoutEnv(t)
	chat := gotgbot.Chat{Id: env.chatID, Type: "supergroup", Title: "Captcha Chat"}
	if err := SendCaptcha(env.bot, newModuleMessageContext(env.bot, chat, gotgbot.User{Id: 777000}, "join"), env.userID, "Member"); err != nil {
		t.Fatalf("SendCaptcha() error = %v", err)
	}
	attempt, err := captcha.GetCaptchaAttempt(env.userID, env.chatID)
	if err != nil || attempt == nil {
		t.Fatalf("GetCaptchaAttempt() = %v, %v", attempt, err)
	}
	mutes := callsForUser(env.client, "restrictChatMember", env.userID)
	if want := fmt.Sprint(captcha.ChallengeMuteUntil(attempt.CreatedAt)); len(mutes) != 1 || fmt.Sprint(mutes[0].Params["until_date"]) != want {
		t.Fatalf("mutes = %+v, want one until %s", mutes, want)
	}
}
