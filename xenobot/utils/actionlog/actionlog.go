// Package actionlog finds the log channel a post about a chat goes to. The posts themselves are
// written and sent in xenobot/modules.
package actionlog

import (
	"context"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

const readTimeout = 2 * time.Second

// Channel is the log channel a post of category about chat goes to. ok is false when there is no post
// to make: chat is nil, private or a channel, it has no log channel, or the category is off.
func Channel(chat *gotgbot.Chat, category string) (channelID int64, ok bool) {
	if chat == nil || chat.Type == "private" || chat.Type == "channel" {
		return 0, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	row := logchannels.GetContext(ctx, chat.Id)
	if row == nil || row.LogChannelID == 0 || !logchannels.CategoryEnabled(row, category) {
		return 0, false
	}
	return row.LogChannelID, true
}
