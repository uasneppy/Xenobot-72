package modules

import (
	"context"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// The unanswered-question trigger (Phase 37): a question nobody seems to have answered for a few minutes
// may get a chime-in. At question time nothing is claimed: the message takes a per-chat latch and starts a
// timer, in the shape of presenceConsensusScheduleRetry (no goroutine while it waits, lost on a restart,
// bounded per replica). At fire time the settings are read again, the chat cooldown is taken (a chime-in
// during the wait drops the question: the bot never says two lines in a row) and the daily cap is checked,
// and only then is a job queued. The model always judges whether the question is still open.

const (
	// chimeQuestionMax bounds the pending timers per replica; a question past it is not scheduled.
	chimeQuestionMax = 256
	// chimeQuestionMinRunes is the least text a question needs.
	chimeQuestionMinRunes = 12
	// chimeQuestionLatchSlack is added to the wait for the latch's own expiry, so a timer lost on a restart
	// frees its chat soon after.
	chimeQuestionLatchSlack = 2 * time.Minute
)

var (
	// chimeQuestionWait is how long a question waits for an answer, a variable only so a test can shorten it.
	chimeQuestionWait = 8 * time.Minute
	// chimeQuestionPending counts the timers waiting on this replica.
	chimeQuestionPending atomic.Int64
)

// chimeIsQuestion reports whether text is a question worth waiting on: at least 12 runes whose last
// sentence ends in a question mark, a trailing "?!" or a closing quote or bracket after it included.
func chimeIsQuestion(text string) bool {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) < chimeQuestionMinRunes {
		return false
	}
	runes := []rune(text)
	end := len(runes)
	for end > 0 && strings.ContainsRune(`"')]}»”’)`, runes[end-1]) {
		end--
	}
	for end > 0 && strings.ContainsRune("?？!！.…", runes[end-1]) {
		if runes[end-1] == '?' || runes[end-1] == '？' {
			return true
		}
		end--
	}
	return false
}

// chimeScheduleQuestion takes the chat's question latch and starts the timer. A draining process, a replica
// at its timer limit and a chat that already has a question waiting schedule nothing. The caller has checked
// that chime-ins are on for the group; this claims no gap, cooldown or cap.
func chimeScheduleQuestion(b *gotgbot.Bot, msg *gotgbot.Message, userID int64) {
	if chatDraining.Load() {
		return
	}
	client := presenceRedisClient()
	if client == nil {
		return
	}
	if chimeQuestionPending.Add(1) > chimeQuestionMax {
		chimeQuestionPending.Add(-1)
		return
	}
	chatID := msg.Chat.Id
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	won, err := client.SetNX(ctx, presenceChimeQuestionKey(chatID), "1", chimeQuestionWait+chimeQuestionLatchSlack).Result()
	cancel()
	if err != nil || !won {
		chimeQuestionPending.Add(-1)
		if err != nil {
			log.WithField("chat_id", chatID).Debugf("[Chime] question latch failed: %s", chatRedisErrClass(err))
		}
		return
	}
	chatChimeQuestionCount.Add(1)
	var threadID int64
	if msg.IsTopicMessage {
		threadID = msg.MessageThreadId
	}
	name, text, title, messageID, asked := "", strings.TrimSpace(msg.Text), msg.Chat.Title, msg.MessageId, chimeNow()
	sentAt := chatChimeSentAt(msg.Date)
	if msg.From != nil {
		name = msg.From.FirstName
	}
	time.AfterFunc(chimeQuestionWait, func() {
		chimeQuestionFire(b, chatID, userID, messageID, threadID, sentAt, text, name, title, asked)
	})
}

// chimeQuestionFire is the timer's second look: it joins StopChat, frees the latch, re-reads the settings,
// drops a question taken back during the wait, takes the chat cooldown, checks the cap and
// queues a question job. Every refusal ends it with nothing held.
func chimeQuestionFire(b *gotgbot.Bot, chatID, userID, messageID, threadID, sentAt int64, text, name, title string, asked time.Time) {
	chatJobs.start()
	defer chatJobs.finish()
	defer error_handling.RecoverFromPanic("chimeQuestionFire", "Chat")
	chimeQuestionPending.Add(-1)
	if chatDraining.Load() {
		return
	}
	client := presenceRedisClient()
	if client == nil {
		return
	}
	chimeReleaseQuestionLatch(client, chatID)
	ctx, cancel := context.WithTimeout(chatContext(), chatWatchTimeout)
	defer cancel()
	pres, err := presenceSettingsGet(ctx, chatID)
	if err != nil || !presence.ValidChimeMode(pres.ChimeMode) || pres.ChimeMode == presence.ChimeModeOff {
		return
	}
	profile, ok := chimeProfiles[pres.ChimeMode]
	if !ok {
		return
	}
	conv, err := chatSettingsLookup(ctx, chatID)
	if err != nil || !conv.Enabled || !conv.LogEnabled || !chatProviderConfigured(conv.Provider) {
		return
	}
	// The question was kept in the timer for the whole wait: one taken back meanwhile is dropped here, before
	// anything is claimed or sent to the provider.
	if chatTakenBack(ctx, client, chatID, userID, sentAt, messageID) {
		return
	}
	if !chimeTakeChatCooldown(ctx, client, chatID, profile) {
		return
	}
	if chimeCapReached(ctx, client, chatID, profile, chimeDayOf(ctx, chatID)) {
		chatChimeCappedCount.Add(1)
		chimeReleaseChatCooldown(client, chatID)
		return
	}
	job := chatChimeJob{
		bot: b, chatID: chatID, chatTitle: title, userID: userID, messageID: messageID, threadID: threadID,
		provider: conv.Provider, mode: pres.ChimeMode, kind: chatprompt.ChimeQuestion,
		turn: chatprompt.Turn{Name: name, Text: text}, askedAt: asked, chatCooldownTaken: true,
		sentAt: sentAt,
	}
	if !chatChimeEnqueue(job) {
		chimeReleaseChatCooldown(client, chatID)
	}
}

// chimeReleaseQuestionLatch frees the chat's question latch. Best effort.
func chimeReleaseQuestionLatch(client *redis.Client, chatID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), chatRedisTimeout)
	defer cancel()
	if err := client.Del(ctx, presenceChimeQuestionKey(chatID)).Err(); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chime] question latch release failed: %s", chatRedisErrClass(err))
	}
}
