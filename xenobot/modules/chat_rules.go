package modules

import (
	"context"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/rules"
)

// chatRulesRead reads a chat's rules row for a conversation reply, creating no row; a variable so a test
// can make it fail.
var chatRulesRead = rules.LoadRulesSettingsContext

// chatRulesFor returns the group's stored rules for a conversation reply, "" when it has none, when they
// cannot be read, and when the group sends its rules in private only (the bot would quote them in the
// group). The text and the flag are one read. Only the conversation reply carries them.
func chatRulesFor(ctx context.Context, chatID int64) string {
	readCtx, cancel := context.WithTimeout(ctx, chatLoreReadTimeout)
	defer cancel()
	row, err := chatRulesRead(readCtx, chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the group rules could not be read")
		return ""
	}
	if row.Private {
		return ""
	}
	return row.Rules
}
