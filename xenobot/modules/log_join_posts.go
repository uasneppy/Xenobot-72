package modules

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

// A join post is edited once when the member's captcha is decided: a mark after its tag and the
// outcome on its last line. Its place is kept for logJoinPostTTL, Redis only; without Redis, or for a
// join that was only counted, there is nothing to edit. A captcha can be decided while the post is
// still waiting out a rate limit, so the outcome is left under a second key: each side stores its own
// key and then takes the other's, and only the one that takes the place edits.

const (
	logJoinPostTTL = 2 * time.Hour

	logCaptchaButton = "log_t_captcha_button"
	logCaptchaWeb    = "log_t_captcha_web"
	logCaptchaText   = "log_t_captcha_text"
)

type logJoinPlace struct {
	Channel int64
	Message int64
	Text    string
}

func logJoinPostKey(chatID, userID int64) string {
	return "xenobot:log:joinpost:{" + strconv.FormatInt(chatID, 10) + "}:" + strconv.FormatInt(userID, 10)
}

type logJoinResult struct {
	Solved bool
	Way    string
	Wrong  int
}

func logJoinResultKey(chatID, userID int64) string {
	return "xenobot:log:joinresult:{" + strconv.FormatInt(chatID, 10) + "}:" + strconv.FormatInt(userID, 10)
}

// logForgetJoinPost drops the post of an earlier join, which a new join must never edit, and for
// /forgetme. It reports how many posts went.
func logForgetJoinPost(ctx context.Context, chatID, userID int64) (int64, error) {
	client := modLogRedis()
	if client == nil {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
	defer cancel()
	posts, err := client.Del(ctx, logJoinPostKey(chatID, userID)).Result()
	return posts, errors.Join(err, client.Del(ctx, logJoinResultKey(chatID, userID)).Err())
}

// logStoreJoinPost keeps the place of a join post just sent, and writes into it an outcome that was
// decided while it was being sent. ctx is that of the post's goroutine.
func logStoreJoinPost(ctx context.Context, b *gotgbot.Bot, chatID, userID int64, sent *gotgbot.Message, text string) {
	client := modLogRedis()
	if client == nil {
		return
	}
	stepCtx, cancel := context.WithTimeout(ctx, logStepTimeout)
	defer cancel()
	channelID, ok := logChannelOf(stepCtx, chatID, logchannels.CategoryUser)
	if !ok {
		return
	}
	data, err := json.Marshal(logJoinPlace{Channel: channelID, Message: sent.MessageId, Text: text})
	if err == nil {
		err = client.Set(stepCtx, logJoinPostKey(chatID, userID), data, logJoinPostTTL).Err()
	}
	if err != nil {
		log.Debugf("[LogChannel] the join post of chat %d was not kept: %s", chatID, escalationErrClass(err))
		return
	}
	stored, err := client.GetDel(stepCtx, logJoinResultKey(chatID, userID)).Bytes()
	if err != nil {
		return
	}
	var out logJoinResult
	if json.Unmarshal(stored, &out) == nil {
		logWriteJoinOutcome(ctx, b, client, chatID, userID, out)
	}
}

// logJoinCaptcha edits the member's join post with the outcome of their captcha, in the background.
// wrong is the number of wrong answers they gave; way is how they solved it.
func logJoinCaptcha(b *gotgbot.Bot, chatID, userID int64, solved bool, way string, wrong int) {
	if b == nil {
		return
	}
	slot := logSlotTake(chatID)
	if slot == nil {
		return
	}
	logGoSlot(slot, func(ctx context.Context) {
		client := modLogRedis()
		if client == nil {
			return
		}
		out := logJoinResult{Solved: solved, Way: way, Wrong: wrong}
		data, err := json.Marshal(out)
		if err == nil {
			err = client.Set(ctx, logJoinResultKey(chatID, userID), data, logPostTimeout).Err()
		}
		if err != nil {
			log.Debugf("[LogChannel] a captcha outcome of chat %d was not kept: %s", chatID, escalationErrClass(err))
		}
		logWriteJoinOutcome(ctx, b, client, chatID, userID, out)
	})
}

// logWriteJoinOutcome takes the place of the member's join post, once, and writes the outcome into it.
// With no place yet the outcome key stays for logStoreJoinPost.
func logWriteJoinOutcome(ctx context.Context, b *gotgbot.Bot, client *redis.Client, chatID, userID int64, out logJoinResult) {
	stored, err := client.GetDel(ctx, logJoinPostKey(chatID, userID)).Bytes()
	if err != nil {
		return
	}
	if err := client.Del(ctx, logJoinResultKey(chatID, userID)).Err(); err != nil {
		log.Debugf("[LogChannel] a captcha outcome of chat %d was not dropped: %s", chatID, escalationErrClass(err))
	}
	var place logJoinPlace
	if json.Unmarshal(stored, &place) != nil {
		return
	}
	if channelID, ok := logChannelOf(ctx, chatID, logchannels.CategoryUser); !ok || channelID != place.Channel {
		return
	}
	logEditJoinPost(ctx, b, chatID, place, logJoinOutcome(logViewOf(ctx, chatID), place.Text, out.Solved, out.Way, out.Wrong))
}

// logJoinOutcome is the join post with the captcha's outcome written into it.
func logJoinOutcome(v logView, text string, solved bool, way string, wrong int) string {
	mark, tags, tries := "🔴", []string{"log_t_captcha_failed"}, wrong
	if solved {
		mark, tags, tries = "🟢", []string{"log_t_captcha_solved", way}, wrong+1
	}
	lines := strings.Split(text, "\n")
	lines[0] += " " + mark
	last := lines[len(lines)-1]
	for _, tag := range tags {
		last += " #" + v.word(tag)
	}
	lines = lines[:len(lines)-1]
	if tries > 1 {
		lines = append(lines, v.line("log_l_attempts", html.EscapeString(strconv.Itoa(tries))))
	}
	return strings.Join(append(lines, last), "\n")
}

func logEditJoinPost(ctx context.Context, b *gotgbot.Bot, chatID int64, place logJoinPlace, text string) {
	send := func() error {
		ctx, cancel := context.WithTimeout(ctx, logStepTimeout)
		defer cancel()
		_, _, err := b.EditMessageTextWithContext(ctx, &gotgbot.EditMessageTextOpts{
			ChatId: place.Channel, MessageId: place.Message, Text: text, ParseMode: formatting.HTML,
			LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		})
		return err
	}
	err := send()
	if wait, ok := logRetryAfter(ctx, err); ok && logRetryWait(ctx, wait) == nil {
		err = send()
	}
	if err != nil {
		log.Warnf("[LogChannel] a post of chat %d failed: %s", chatID, escalationErrClass(err))
	}
}
