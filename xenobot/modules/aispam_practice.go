package modules

import (
	"context"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
)

// Practice mode of the AI spam filter (Phase 53): the filter judges and pays as when it is on, and
// its only effect is a record and a "Would have deleted" post in the log channel. Nothing in the
// group changes, and raid protection behaves as with the filter off.

// aispamPracticeKeyPrefix holds the one post of an item (a message, or an album).
const aispamPracticeKeyPrefix = "xenobot:aispam:practice:"

// aispamPracticeLog reports whether a practice verdict has somewhere to go: a log channel with the
// automatic actions category on. A read that fails is no.
func aispamPracticeLog(ctx context.Context, chatID int64) bool {
	settings, err := logchannels.LoadContext(ctx, chatID)
	return err == nil && settings != nil && logchannels.CategoryEnabled(settings, logchannels.CategoryAutomated)
}

// aispamModeNow is what the filter does in the chat right now: a practice with nowhere to post asks
// nobody, and so does a chat whose settings cannot be read.
func aispamModeNow(ctx context.Context, chatID int64) aispam.Mode {
	ctx, cancel := context.WithTimeout(ctx, raidSettingsTimeout)
	defer cancel()
	settings, err := aispamSettingsRead(ctx, chatID)
	if err != nil {
		log.Warnf("[AISpam] settings of chat %d could not be read: %s", chatID, escalationErrClass(err))
		return aispam.ModeOff
	}
	mode := settings.Mode()
	if mode == aispam.ModePractice && !aispamPracticeLog(ctx, chatID) {
		return aispam.ModeOff
	}
	return mode
}

// aispamPractice records what a practice verdict would have deleted and posts it, once per item.
func aispamPractice(task aispamTask) {
	// A message the repeat rule removed gets no "would have deleted" beside it.
	if task.repeatOn && modReported(task.chatID, task.itemKey) {
		return
	}
	if !aispamPracticeFirst(task.chatID, task.itemKey, task.edited) {
		return
	}
	recordModeration(task.bot, modEntry{
		Chat: &task.chat, TargetID: task.userID, TargetName: task.user.FirstName, ActorKind: modrecords.ActorAI,
		Action: modrecords.ActionDelete, Source: modrecords.SourceAISpam, MessageID: task.messageID,
		Practice: true, Evidence: aispamEvidence(task),
	})
}

// aispamPracticeFirst claims the one post of an item. Without Redis a new message is posted and an
// edit is not.
func aispamPracticeFirst(chatID int64, item string, edited bool) bool {
	rdb := modRedisClient()
	if rdb == nil {
		return !edited
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	first, err := rdb.SetNX(ctx, aispamPracticeKeyPrefix+modDoneKey(chatID, item), 1, modStateTTL).Result()
	if err != nil {
		return !edited
	}
	return first
}

// raidCandidateKey marks, in an update's data, a text the raid check accepted and left to the
// practice check of the same update: one request serves both.
const raidCandidateKey = "aispamRaidCandidate"

func setRaidCandidate(ctx *ext.Context, job raidAIJob) {
	if ctx.Data == nil {
		ctx.Data = map[string]any{}
	}
	ctx.Data[raidCandidateKey] = &job
}

func takeRaidCandidate(ctx *ext.Context) *raidAIJob {
	job, _ := ctx.Data[raidCandidateKey].(*raidAIJob)
	delete(ctx.Data, raidCandidateKey)
	return job
}

// aispamCountsSince is the span of the AI spam page's figures.
const aispamCountsSince = 7 * 24 * time.Hour
