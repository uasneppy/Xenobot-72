package modules

import (
	"context"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// The AI spam filter without the right to delete messages (Phase 58). A deletion Telegram refuses for that
// reason is told once a day, and the group's AI checks stop, because every one of them would cost money and
// change nothing. The pause is this replica's own: it ends with the bot's my_chat_member update, or when a
// later message finds the right back.

const (
	// aispamRightEvery is how often the right is looked at again while the checks are paused.
	aispamRightEvery = 10 * time.Minute
	// botAlarmAISpam is the kind of the alarm.
	botAlarmAISpam = "aispam"
)

// aispamRightless holds, per group whose spam cannot be deleted, when to look at the right again.
var aispamRightless = struct {
	mu   sync.Mutex
	next map[int64]time.Time
}{next: map[int64]time.Time{}}

// aispamDeleteRefused looks at the right to delete after a failed deletion of the filter's own, and pauses
// the group's checks when it is missing. Any other reason changes nothing, a bot that was removed from the
// group included.
func aispamDeleteRefused(ctx context.Context, task aispamTask, err error) {
	if !isTelegramClientError(err) || helpers.IsMessageGone(err) || chat_status.IsBotMissingError(err) ||
		deletionReadBotRight(ctx, task.bot, task.chatID, deletionCallTimeout, deletionTrustAdminFlag(task.chatID)) != deletionRightCannot {
		return
	}
	aispamRightless.mu.Lock()
	if _, known := aispamRightless.next[task.chatID]; known || len(aispamRightless.next) < aispamBreakerMaxChats {
		aispamRightless.next[task.chatID] = raidNow().Add(aispamRightEvery)
	}
	aispamRightless.mu.Unlock()
	log.Warnf("[AISpam] no right to delete messages in chat %d: its AI checks are paused", task.chatID)
	raidPostAsync("aispamDeleteRefused", func() {
		postBotAlarmOnce(task.bot, &task.chat, botAlarmAISpam, "bot_alarm_aispam", nil)
	})
}

// aispamRightMissing reports whether the group's checks are paused for the missing right. Every
// aispamRightEvery one message has the right looked at again, off the update's path.
func aispamRightMissing(b *gotgbot.Bot, chatID int64) bool {
	aispamRightless.mu.Lock()
	next, paused := aispamRightless.next[chatID]
	look := paused && !raidNow().Before(next)
	if look {
		aispamRightless.next[chatID] = raidNow().Add(aispamRightEvery)
	}
	aispamRightless.mu.Unlock()
	if look {
		raidPostAsync("aispamRightMissing", func() {
			if deletionReadBotRight(context.Background(), b, chatID, deletionCallTimeout, deletionTrustAdminFlag(chatID)) == deletionRightCan {
				aispamRightBack(chatID)
			}
		})
	}
	return paused
}

// aispamPausedForRight reports the same and starts nothing: the settings menu asks it.
func aispamPausedForRight(chatID int64) bool {
	aispamRightless.mu.Lock()
	defer aispamRightless.mu.Unlock()
	_, paused := aispamRightless.next[chatID]
	return paused
}

// aispamRightLine is what a status of the filter that is on adds while the bot cannot delete, "" otherwise. A
// right that is back ends the pause at once, so the status is true.
func aispamRightLine(c *helpers.CommandContext) string {
	right := deletionReadBotRight(context.Background(), c.Bot, c.Chat.Id, settingsDelHereTimeout, c.Chat.Type != "group")
	switch {
	case right == deletionRightCan:
		aispamRightBack(c.Chat.Id)
	case aispamPausedForRight(c.Chat.Id):
		return "\n\n🚫 " + settingsText(c.Tr, "settings_prot_ai_paused")
	case right == deletionRightCannot:
		return "\n\n" + settingsText(c.Tr, "aispam_no_right")
	}
	return ""
}

// aispamRightBack ends the pause.
func aispamRightBack(chatID int64) {
	aispamRightless.mu.Lock()
	defer aispamRightless.mu.Unlock()
	delete(aispamRightless.next, chatID)
}
