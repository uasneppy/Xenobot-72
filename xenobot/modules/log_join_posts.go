package modules

import (
	"context"
	"encoding/json"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

// A join post is edited once when the member's captcha is decided: a mark after its tag and the
// outcome on its last line. Its place is kept for logJoinPostTTL, Redis only; without Redis, or for a
// join that was only counted, there is nothing to edit.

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

// logForgetJoinPost drops the post of an earlier join, which a new join must never edit.
func logForgetJoinPost(ctx context.Context, chatID, userID int64) {
	client := modLogRedis()
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, raidRedisTimeout)
	defer cancel()
	if err := client.Del(ctx, logJoinPostKey(chatID, userID)).Err(); err != nil {
		log.Debugf("[LogChannel] the join post of chat %d was not forgotten: %s", chatID, escalationErrClass(err))
	}
}

func logStoreJoinPost(chatID, userID int64, sent *gotgbot.Message, text string) {
	client := modLogRedis()
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), logStepTimeout)
	defer cancel()
	channelID, ok := logChannelOf(ctx, chatID, logchannels.CategoryUser)
	if !ok {
		return
	}
	data, err := json.Marshal(logJoinPlace{Channel: channelID, Message: sent.MessageId, Text: text})
	if err == nil {
		err = client.Set(ctx, logJoinPostKey(chatID, userID), data, logJoinPostTTL).Err()
	}
	if err != nil {
		log.Debugf("[LogChannel] the join post of chat %d was not kept: %s", chatID, escalationErrClass(err))
	}
}

// logJoinCaptcha edits the member's join post with the outcome of their captcha, in the background.
// wrong is the number of wrong answers they gave; way is how they solved it.
func logJoinCaptcha(b *gotgbot.Bot, chatID, userID int64, solved bool, way string, wrong int) {
	if b == nil || !raidPosts.startBelow(logInFlightMax) {
		return
	}
	logGo(func(ctx context.Context) {
		client := modLogRedis()
		if client == nil {
			return
		}
		stored, err := client.GetDel(ctx, logJoinPostKey(chatID, userID)).Bytes()
		if err != nil {
			return
		}
		var place logJoinPlace
		if json.Unmarshal(stored, &place) != nil {
			return
		}
		if channelID, ok := logChannelOf(ctx, chatID, logchannels.CategoryUser); !ok || channelID != place.Channel {
			return
		}
		logEditJoinPost(ctx, b, chatID, place, logJoinOutcome(logViewOf(ctx, chatID), place.Text, solved, way, wrong))
	})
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
