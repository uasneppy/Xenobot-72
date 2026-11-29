//go:build testtools

package modules

import (
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
)

// TestReleaseIncompleteCaptchaAttemptSchedulesRetry pins what review item MAL-03 doubted: the
// release deletes the attempt first, so when the unmute then fails for a reason that may pass (a
// getChat 5xx), the durable fallback row must be left for the 5-minute worker, or nothing would
// ever unmute the member. ReleaseCaptchaAttemptAtomic writes that row in the deleting transaction.
func TestReleaseIncompleteCaptchaAttemptSchedulesRetry(t *testing.T) {
	env := newCaptchaReviewTimeoutEnv(t)
	env.client.errors["getChat"] = &gotgbot.TelegramError{Code: 502, Description: "Bad Gateway"}
	attempt, err := captcha.GetCaptchaAttemptByID(env.id)
	if err != nil || attempt == nil {
		t.Fatalf("GetCaptchaAttemptByID() = %v, %v", attempt, err)
	}

	released, err := releaseIncompleteCaptchaAttempt(env.bot, attempt)
	if !released || err == nil {
		t.Fatalf("releaseIncompleteCaptchaAttempt() = %v, %v; want released with the unmute error", released, err)
	}
	row, err := captcha.GetMutedUser(env.userID, env.chatID)
	if err != nil {
		t.Fatalf("GetMutedUser() error = %v", err)
	}
	if row == nil {
		t.Fatal("no fallback unmute row after a failed release; the member would stay muted forever")
	}
}
