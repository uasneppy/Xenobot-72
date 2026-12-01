package modules

import (
	"context"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/grouplore"
)

// Group lore callbacks (Phase 38). With the owner's Conversations and Message log switches on and the
// admins' Lore switch on, the group's stored lore reaches a conversation reply's and a chime-in's user text
// as untrusted background (chatprompt.UserWithLore), never the static or dynamic system parts. A read that
// fails or runs over its bound adds nothing: the reply goes on without lore.

// chatLoreRead reads a chat's stored lore. A variable only so a test can count or fail the read.
var chatLoreRead = grouplore.Get

// chatLoreReadTimeout bounds one lore read.
const chatLoreReadTimeout = 2 * time.Second

// chatLoreFor returns the group's lore items for a request, or nil when there is none to show: the owner's
// Conversations or Message log switch is off, the chat is a Staff Group, the admins' Lore switch is off, the
// group has no lore or the read failed. It reads the job's own chat only and never blocks a reply for long.
func chatLoreFor(ctx context.Context, chatID int64) []string {
	conv, err := chatSettingsLookup(ctx, chatID)
	if err != nil || !conv.Enabled || !conv.LogEnabled {
		return nil
	}
	if presenceIsStaffGroup(chatID) {
		return nil
	}
	pres, err := presenceSettingsGet(ctx, chatID)
	if err != nil || !pres.LoreEnabled {
		return nil
	}
	readCtx, cancel := context.WithTimeout(ctx, chatLoreReadTimeout)
	defer cancel()
	lore, err := chatLoreRead(readCtx, chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Debug("[Chat] the group lore could not be read")
		return nil
	}
	return lore.Items
}
