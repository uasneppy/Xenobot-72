//go:build testtools

package modules

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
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

// failFirstCaptchaSettingsRead makes the next read of captcha_settings fail once.
func failFirstCaptchaSettingsRead(t *testing.T, chatID int64) {
	t.Helper()
	dbcache.DeleteCache(dbcache.CacheKey("captcha_settings", chatID))
	dbcache.ResetLocalForTest()
	var failed atomic.Bool
	name := "test:fail_captcha_settings_once_" + t.Name()
	if err := db.DB.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == "captcha_settings" && failed.CompareAndSwap(false, true) {
			_ = tx.AddError(errors.New("database is briefly down"))
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() {
		if err := db.DB.Callback().Query().Remove(name); err != nil {
			t.Errorf("remove callback: %v", err)
		}
	})
}

// TestJoinCaptchaSettingsReadErrorFailsClosed pins MAL-05: when the join handler cannot read the
// captcha settings, the join is not welcomed unchallenged; the challenge's own read decides, and
// in a captcha group the joiner gets the captcha.
func TestJoinCaptchaSettingsReadErrorFailsClosed(t *testing.T) {
	chat, client, bot := greetOnceSetup(t)
	selfDestructCaptchaCleanup(t, chat.Id)
	member := gotgbot.User{Id: 4242, FirstName: "Alice"}
	if err := captcha.SetCaptchaEnabled(chat.Id, true); err != nil {
		t.Fatalf("SetCaptchaEnabled() error = %v", err)
	}
	failFirstCaptchaSettingsRead(t, chat.Id)

	greetOnceJoin(t, bot, chat, member)

	if got := greetOnceWelcomes(client); got != 0 {
		t.Fatalf("welcomes = %d, want 0: a captcha settings read error must not let the joiner in unchallenged", got)
	}
	attempt, err := captcha.GetCaptchaAttempt(member.Id, chat.Id)
	if err != nil || attempt == nil {
		t.Fatalf("captcha attempt = %v, %v; want the joiner challenged", attempt, err)
	}
}
