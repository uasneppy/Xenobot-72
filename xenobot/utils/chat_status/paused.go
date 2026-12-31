package chat_status

import (
	"context"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/adminguard"
)

// pausedReadTimeout bounds the read of a pause where an admin's authority is judged.
const pausedReadTimeout = 2 * time.Second

// IsPaused reports an admin the admin guard has stopped obeying in the chat. Every door that judges
// an admin's authority asks it; the checks that spare an admin from moderation do not. A pause that
// cannot be read is none.
func IsPaused(chatID, userID int64) bool {
	ctx, cancel := context.WithTimeout(context.Background(), pausedReadTimeout)
	defer cancel()
	return adminguard.IsPaused(ctx, chatID, userID)
}
