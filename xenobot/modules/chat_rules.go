package modules

import (
	"context"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/rules"
)

// chatRulesRead reads a chat's rules text for a conversation reply, creating no row; a variable so a test
// can make it fail.
var chatRulesRead = rules.LoadRulesContext

// chatRulesFor returns the group's stored rules for a conversation reply, "" when it has none or they
// cannot be read. Only the conversation reply carries them.
func chatRulesFor(ctx context.Context, chatID int64) string {
	readCtx, cancel := context.WithTimeout(ctx, chatLoreReadTimeout)
	defer cancel()
	text, err := chatRulesRead(readCtx, chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the group rules could not be read")
		return ""
	}
	return text
}
