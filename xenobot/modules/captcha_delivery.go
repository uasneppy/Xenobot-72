package modules

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/captchaweb"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// A raid makes Telegram refuse messages to the group (429), which is exactly when the captcha has to
// hold. A joiner whose mute or challenge got no definite answer therefore keeps their attempt, and the
// challenge is posted from one queue per group. Only a definite refusal lets the joiner in unasked.

// Variables only so a test can shorten them.
var (
	captchaDeliveryBackoff    = 2 * time.Second
	captchaDeliveryBackoffMax = 30 * time.Second
)

// captchaJoinReadTries is how often a joiner whose member record cannot be read is tried again.
const captchaJoinReadTries = 5

var (
	errCaptchaNoMessage = errors.New("telegram returned no captcha message")
	errCaptchaIssue     = errors.New("issue the web challenge")
)

// captchaDelivery is a challenge still to be posted.
type captchaDelivery struct {
	bot     *gotgbot.Bot
	chat    gotgbot.Chat
	attempt *db.CaptchaAttempts
	timeout time.Duration
	muted   bool
	web     bool
	// post sends the challenge of an attempt that ends at expires. A nil message with no error is a
	// group the bot may not write in.
	post func(expires time.Time) (*gotgbot.Message, error)
}

// captchaQueue is what one worker has still to post.
type captchaQueue struct{ waiting []*captchaDelivery }

var captchaDeliveries = struct {
	sync.Mutex
	// queues has an entry exactly while the group's worker runs.
	queues map[int64]*captchaQueue
}{queues: map[int64]*captchaQueue{}}

// closeCaptchaQueue ends queue. A queue that a later joiner started meanwhile stays.
func closeCaptchaQueue(chatID int64, queue *captchaQueue) {
	captchaDeliveries.Lock()
	defer captchaDeliveries.Unlock()
	if captchaDeliveries.queues[chatID] == queue {
		delete(captchaDeliveries.queues, chatID)
	}
}

func captchaDeliveryBusy(chatID int64) bool {
	captchaDeliveries.Lock()
	defer captchaDeliveries.Unlock()
	return captchaDeliveries.queues[chatID] != nil
}

// queueCaptchaDelivery hands d to its group's worker, which first waits for wait when it is new. The
// attempt's own timer runs meanwhile, so a joiner who cannot be asked in time gets the group's failure
// action. False means that the captcha lifecycle is not running: the next start finds the attempt.
func queueCaptchaDelivery(d *captchaDelivery, wait time.Duration) bool {
	chatID := d.chat.Id
	waiting := *d.attempt // the worker changes d.attempt while the timer holds this one
	captchaDeliveries.Lock()
	queue, busy := captchaDeliveries.queues[chatID]
	if !busy {
		queue = &captchaQueue{}
		captchaDeliveries.queues[chatID] = queue
	}
	queue.waiting = append(queue.waiting, d)
	captchaDeliveries.Unlock()
	if !busy && !startCaptchaLifecycleTask(func(ctx context.Context) { runCaptchaDeliveries(ctx, chatID, queue, wait) }) {
		closeCaptchaQueue(chatID, queue)
		return false
	}
	scheduleCaptchaTimeout(d.bot, &waiting)
	return true
}

func runCaptchaDeliveries(ctx context.Context, chatID int64, queue *captchaQueue, wait time.Duration) {
	defer closeCaptchaQueue(chatID, queue)
	failures := 0
	for sleepStaffRetry(ctx, wait) {
		captchaDeliveries.Lock()
		if len(queue.waiting) == 0 {
			delete(captchaDeliveries.queues, chatID) // in the same hold of the lock, so nobody adds to it now
			captchaDeliveries.Unlock()
			return
		}
		next := queue.waiting[0]
		captchaDeliveries.Unlock()

		if err := next.try(); err != nil {
			wait = captchaRetryWait(err, failures)
			failures++
			continue
		}
		wait, failures = 0, 0
		captchaDeliveries.Lock()
		queue.waiting = queue.waiting[1:]
		captchaDeliveries.Unlock()
	}
}

// captchaRetryWait is Telegram's retry_after, or a growing pause when it named none.
func captchaRetryWait(err error, failures int) time.Duration {
	if seconds, ok := ratelimit.RetryAfterSeconds(err); ok && seconds > 0 {
		return time.Duration(min(seconds, staffRetryAfterMaxSeconds)) * time.Second
	}
	return min(captchaDeliveryBackoff<<min(failures, 10), captchaDeliveryBackoffMax)
}

// try mutes the joiner if that is still to do, and posts the challenge. An error means that it is worth
// trying again; nil means that this delivery is over, whichever way.
func (d *captchaDelivery) try() error {
	bot, attempt := d.bot, d.attempt
	fresh, err := captcha.GetCaptchaAttemptByID(attempt.ID)
	if err != nil {
		return err
	}
	if fresh == nil || fresh.MessageID != 0 || !time.Now().Before(fresh.ExpiresAt) {
		return nil
	}
	if !d.muted {
		member, err := bot.GetChatMember(attempt.ChatID, attempt.UserID, nil)
		if err != nil {
			if !isTelegramClientError(err) {
				return err
			}
			log.Warnf("[Captcha] Could not read user %d in chat %d to mute them: %v", attempt.UserID, attempt.ChatID, err)
			return nil
		}
		live := member.MergeChatMember()
		if owner, _ := captchaMuteOwner(live, attempt); owner == captchaMuteForeign {
			dropCaptchaAttempt(bot, attempt, live.Status)
			return nil
		}
		if err := muteForCaptcha(bot, &d.chat, attempt); err != nil {
			if !isTelegramClientError(err) {
				return err
			}
			log.Errorf("[Captcha] Failed to mute user %d in chat %d for the captcha: %v", attempt.UserID, attempt.ChatID, err)
			return nil
		}
		d.muted = true
	}

	// The joiner gets the group's whole time from the moment they see the question.
	expires := time.Now().UTC().Add(d.timeout).Truncate(time.Microsecond)
	sent, err := d.post(expires)
	if captchaChallengeRefused(sent, err) {
		log.Errorf("[Captcha] The challenge of user %d in chat %d was refused, so they are let in: %v", attempt.UserID, attempt.ChatID, err)
		if err := rollbackCaptchaAttempt(bot, attempt); err != nil {
			log.Errorf("[Captcha] Failed to release user %d in chat %d: %v", attempt.UserID, attempt.ChatID, err)
		}
		return nil
	}
	if err != nil {
		return err
	}
	stored, err := captcha.SetCaptchaAttemptDelivered(attempt.ID, sent.MessageId, expires)
	if err != nil || !stored {
		_ = helpers.DeleteMessageWithErrorHandling(bot, attempt.ChatID, sent.MessageId)
		return err
	}
	attempt.ExpiresAt = expires
	d.posted(sent.MessageId)
	return nil
}

// posted ends a delivery whose message the attempt row already names.
func (d *captchaDelivery) posted(messageID int64) {
	d.attempt.MessageID = messageID
	if d.web {
		captchaweb.CountIssued()
	}
	if previous := d.attempt.PreviousMessageID; previous > 0 && previous != messageID {
		_ = helpers.DeleteMessageWithErrorHandling(d.bot, d.chat.Id, previous)
	}
	scheduleCaptchaTimeout(d.bot, d.attempt)
}

// captchaChallengeRefused reports a definite answer that the bot cannot post the challenge here. A
// 429, a 5xx and a lost answer are not one.
func captchaChallengeRefused(sent *gotgbot.Message, err error) bool {
	if err != nil {
		return isTelegramClientError(err)
	}
	return sent == nil || sent.MessageId <= 0
}

// muteForCaptcha places the challenge mute. A definite refusal deletes the attempt: the joiner cannot
// be held, which the group's owner is told when a right is missing.
func muteForCaptcha(bot *gotgbot.Bot, chat *gotgbot.Chat, attempt *db.CaptchaAttempts) error {
	_, err := chat.RestrictMember(bot, attempt.UserID, MutedPermissions,
		&gotgbot.RestrictChatMemberOpts{UntilDate: captcha.ChallengeMuteUntil(attempt.CreatedAt)})
	if isTelegramClientError(err) {
		_, _ = captcha.DeleteCaptchaAttemptByIDAtomic(attempt.ID, attempt.UserID, attempt.ChatID)
		botAlarmCaptchaRefused(bot, chat, err)
	}
	return err
}

// retryCaptchaJoin runs the join's captcha again after a read of the joiner that got no definite
// answer, and reports whether it will.
func retryCaptchaJoin(bot *gotgbot.Bot, ctx *ext.Context, userID int64, userName string, tries int, cause error) bool {
	if tries >= captchaJoinReadTries || isTelegramClientError(cause) {
		return false
	}
	chat := *ctx.EffectiveChat
	again := &ext.Context{EffectiveChat: &chat, EffectiveMessage: ctx.EffectiveMessage}
	return startCaptchaLifecycleTask(func(taskCtx context.Context) {
		if !sleepStaffRetry(taskCtx, captchaRetryWait(cause, tries)) {
			return
		}
		// A rejoin was handled meanwhile.
		if attempt, err := captcha.GetCaptchaAttemptIncludingExpired(userID, chat.Id); err == nil && attempt != nil {
			return
		}
		if err := sendCaptcha(bot, again, userID, userName, tries+1); err != nil {
			log.Errorf("[Captcha] The captcha of joiner %d in chat %d failed: %v", userID, chat.Id, err)
		}
	})
}

// captchaDeliver posts d now, or hands it to the group's queue when the joiner could not be muted yet,
// when the queue is busy, or when the post got no definite answer.
func captchaDeliver(d *captchaDelivery, muteErr error) error {
	bot, attempt := d.bot, d.attempt
	cause := muteErr
	if cause == nil && !captchaDeliveryBusy(d.chat.Id) {
		sent, err := d.post(attempt.ExpiresAt)
		if captchaChallengeRefused(sent, err) || errors.Is(err, errCaptchaIssue) {
			if err == nil {
				err = errCaptchaNoMessage
			}
			log.Errorf("Failed to send captcha: %v", err)
			return errors.Join(err, rollbackCaptchaAttempt(bot, attempt))
		}
		if err == nil {
			if err := captcha.UpdateCaptchaAttemptMessageID(attempt.ID, sent.MessageId); err != nil {
				log.Errorf("Failed to set captcha attempt message ID: %v", err)
				_ = helpers.DeleteMessageWithErrorHandling(bot, d.chat.Id, sent.MessageId)
				return errors.Join(err, rollbackCaptchaAttempt(bot, attempt))
			}
			d.posted(sent.MessageId)
			return nil
		}
		cause = err
	}
	if cause != nil {
		log.Warnf("[Captcha] The captcha of joiner %d in chat %d waits for Telegram: %v", attempt.UserID, d.chat.Id, cause)
	}
	if queueCaptchaDelivery(d, captchaRetryWait(cause, 0)) {
		return nil
	}
	return fmt.Errorf("the captcha of user %d waits for the next start: %w", attempt.UserID, errors.Join(cause, errCaptchaStopped))
}
