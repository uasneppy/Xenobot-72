package models

import "time"

// The states of a chat_reminders row.
const (
	// ChatReminderPending is a reminder waiting for its due time.
	ChatReminderPending = "pending"
	// ChatReminderActing is a reminder a worker claimed and is delivering.
	ChatReminderActing = "acting"
)

// ChatReminder is one member's request to be reminded about one message (chat_reminders, Phase 39): the
// member reacted to MessageID with the remind emoji, and a worker forwards that message to the member's
// private chat once, at DueAt. It holds IDs and times only, never text, and is unique on (chat, member,
// message). A worker claims a due row (state acting, ClaimToken, ClaimedAt) and takes or releases it by
// that token. The table is read only through fresh queries, never cached, and never exported, imported or
// copied; a presence reset deletes a group's rows.
//
// No field carries a gorm default tag: Attempts and ThreadID must be writable as a Go 0, and the
// defaults live in the migration.
type ChatReminder struct {
	ID         int64      `gorm:"column:id;primaryKey;autoIncrement"`
	ChatID     int64      `gorm:"column:chat_id;not null;uniqueIndex:uk_chat_reminders_member_msg,priority:1"`
	UserID     int64      `gorm:"column:user_id;not null;uniqueIndex:uk_chat_reminders_member_msg,priority:2"`
	MessageID  int64      `gorm:"column:message_id;not null;uniqueIndex:uk_chat_reminders_member_msg,priority:3"`
	ThreadID   int64      `gorm:"column:thread_id;not null"`
	DueAt      time.Time  `gorm:"column:due_at;not null;index:idx_chat_reminders_due,where:state = 'pending'"`
	State      string     `gorm:"column:state;size:8;not null;check:chk_chat_reminders_state,state IN ('pending','acting')"`
	ClaimToken string     `gorm:"column:claim_token;size:32;not null"`
	ClaimedAt  *time.Time `gorm:"column:claimed_at;index:idx_chat_reminders_acting,where:state = 'acting'"`
	Attempts   int16      `gorm:"column:attempts;not null;check:chk_chat_reminders_attempts,attempts >= 0"`
	CreatedAt  time.Time  `gorm:"column:created_at;not null"`
}

// TableName returns the migration's table name.
func (ChatReminder) TableName() string {
	return "chat_reminders"
}
