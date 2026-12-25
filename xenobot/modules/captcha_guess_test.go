//go:build testtools

package modules

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
)

// press answers the current question of the env's attempt with answer, from a button of refresh.
func (e *captchaReviewTimeoutEnv) press(t *testing.T, answer string, refresh int) {
	t.Helper()
	data := encodeCallbackData("captcha_verify", map[string]string{
		"a": fmt.Sprint(e.id), "u": fmt.Sprint(e.userID), "s": answer, "r": strconv.Itoa(refresh),
	})
	chat := gotgbot.Chat{Id: e.chatID, Type: "supergroup", Title: "Captcha Chat"}
	if err := captchaModule.captchaVerifyCallback(e.bot, newModuleCallbackContext(e.bot, chat, gotgbot.User{Id: e.userID, FirstName: "Member"}, data)); err != nil {
		t.Fatalf("captchaVerifyCallback() error = %v", err)
	}
}

// buttons returns the answers of the keyboard of a call, and their refresh counts.
func captchaCallAnswers(t *testing.T, call moduleBotCall) (answers []string, refresh string) {
	t.Helper()
	markup, ok := call.Params["reply_markup"].(gotgbot.InlineKeyboardMarkup)
	if !ok {
		t.Fatalf("reply_markup = %T", call.Params["reply_markup"])
	}
	for _, row := range markup.InlineKeyboard {
		for _, button := range row {
			if decoded, ok := decodeCallbackData(button.CallbackData, "captcha_verify"); ok {
				answer, _ := decoded.Field("s")
				refresh, _ = decoded.Field("r")
				answers = append(answers, answer)
			}
		}
	}
	return answers, refresh
}

// A wrong answer replaces the question in the challenge message, so the buttons of the old one,
// the right one included, are worth nothing afterwards.
func TestCaptchaWrongAnswerReplacesTheQuestion(t *testing.T) {
	for _, mode := range []string{"math", "text"} {
		t.Run(mode, func(t *testing.T) {
			env := newCaptchaReviewTimeoutEnv(t)
			if err := captcha.SetCaptchaMode(env.chatID, mode); err != nil {
				t.Fatal(err)
			}
			if err := captcha.UpdateCaptchaAttemptMessageID(env.id, 123); err != nil {
				t.Fatal(err)
			}
			env.press(t, "wrong", 0)
			next := env.attempt(t)
			if next.Attempts != 1 || next.RefreshCount != 1 || next.MessageID != 123 {
				t.Fatalf("attempt = %+v, want one wrong answer and a new question in the same message", next)
			}
			edits := env.client.callsFor("editMessageMedia")
			if len(edits) != 1 || staffParamInt(edits[0].Params, "message_id") != 123 {
				t.Fatalf("editMessageMedia calls = %+v, want one on the challenge", edits)
			}
			answers, refresh := captchaCallAnswers(t, edits[0])
			if len(answers) != captchaOptionCount || !slices.Contains(answers, next.Answer) || refresh != "1" {
				t.Fatalf("buttons = %v (refresh %s), want %d with %q", answers, refresh, captchaOptionCount, next.Answer)
			}

			env.press(t, "7", 0) // the first question's right answer, from its old button
			if after := env.attempt(t); after.Attempts != 1 || after.RefreshCount != 1 {
				t.Fatalf("attempt after an old button = %+v, want it refused and not counted", after)
			}
			if n := unmutesOf(t, env.client, env.userID); n != 0 {
				t.Fatalf("unmutes = %d, want none", n)
			}
			env.press(t, next.Answer, 1)
			if n := unmutesOf(t, env.client, env.userID); n != 1 {
				t.Fatalf("unmutes after the right answer = %d, want 1", n)
			}
		})
	}
}

// A challenge message that cannot be edited is replaced; a refusal for now is retried.
func TestCaptchaNextQuestionIsAlwaysShown(t *testing.T) {
	t.Run("message gone", func(t *testing.T) {
		env := newCaptchaReviewTimeoutEnv(t)
		if err := captcha.UpdateCaptchaAttemptMessageID(env.id, 123); err != nil {
			t.Fatal(err)
		}
		env.client.errors["editMessageMedia"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message to edit not found"}
		env.press(t, "wrong", 0)
		if got := env.attempt(t).MessageID; got != 9003 {
			t.Fatalf("message = %d, want the newly sent 9003", got)
		}
		if n := len(callsWithMessageID(env.client, "deleteMessage", 123)); n != 1 {
			t.Fatalf("deletes of the old challenge = %d, want 1", n)
		}
	})
	t.Run("retried", func(t *testing.T) {
		env := captchaDeliverySetup(t, map[string][]error{"editMessageMedia": {errors.New("timeout"), errors.New("timeout")}})
		attempt, err := captcha.CreateCaptchaAttemptPreMessage(env.userID, env.chatID, "7", 2)
		if err != nil {
			t.Fatal(err)
		}
		env.id = attempt.ID
		if err := captcha.UpdateCaptchaAttemptMessageID(env.id, 123); err != nil {
			t.Fatal(err)
		}
		env.press(t, "wrong", 0)
		deadline := time.Now().Add(5 * time.Second)
		for len(env.client.callsFor("editMessageMedia")) < 3 {
			if time.Now().After(deadline) {
				t.Fatal("the next question was not tried again")
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
}

// When the action after the last wrong answer has to wait, a right answer no longer passes.
func TestCaptchaNoAnswerAfterTheLastTry(t *testing.T) {
	env := newCaptchaReviewTimeoutEnv(t)
	if err := captcha.SetCaptchaMaxAttempts(env.chatID, 1); err != nil {
		t.Fatal(err)
	}
	env.client.errors["getChatMember"] = &gotgbot.TelegramError{Code: 502, Description: "Bad Gateway"}
	chat := gotgbot.Chat{Id: env.chatID, Type: "supergroup", Title: "Captcha Chat"}
	answer := func(text string, refresh int) {
		data := encodeCallbackData("captcha_verify", map[string]string{
			"a": fmt.Sprint(env.id), "u": fmt.Sprint(env.userID), "s": text, "r": strconv.Itoa(refresh),
		})
		_ = captchaModule.captchaVerifyCallback(env.bot, newModuleCallbackContext(env.bot, chat, gotgbot.User{Id: env.userID}, data))
	}
	answer("wrong", 0)
	attempt := env.attempt(t)
	delete(env.client.errors, "getChatMember")
	answer(attempt.Answer, 1)
	if n := unmutesOf(t, env.client, env.userID); n != 0 {
		t.Fatalf("unmutes = %d, want none", n)
	}
	if n := kicksOf(env.client, env.userID); n != 1 {
		t.Fatalf("kicks = %d, want the group's action", n)
	}
}

// The right number is not recognisable by its place among the options.
func TestMathCaptchaAnswerRankSaysNothing(t *testing.T) {
	const rounds = 4000
	ranks := make([]int, captchaOptionCount)
	for range rounds {
		_, answer, options, err := generateMathCaptcha()
		if err != nil {
			t.Fatal(err)
		}
		slices.SortFunc(options, func(a, b string) int {
			x, _ := strconv.Atoi(a)
			y, _ := strconv.Atoi(b)
			return x - y
		})
		ranks[slices.Index(options, answer)]++
	}
	for rank, n := range ranks {
		if n > rounds/5 {
			t.Errorf("the answer is option %d by size in %d of %d questions: %v", rank+1, n, rounds, ranks)
		}
	}
	t.Log(ranks)
}
