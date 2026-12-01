package models

import "time"

// The states of a chat_followups row.
const (
	// ChatFollowupPending is a follow-up waiting for its due time.
	ChatFollowupPending = "pending"
	// ChatFollowupActing is a follow-up a worker claimed and is delivering.
	ChatFollowupActing = "acting"
)

// ChatFollowup is one dated follow-up (chat_followups): something a member said is coming up on
// EventOn (a local calendar day, YYYY-MM-DD in the group's zone), to be asked about once at DueAt. It is
// unique on (chat, member, day). A worker claims a due row (state acting, ClaimToken, ClaimedAt) and
// completes or releases it by that token. The table is read only through fresh queries, never cached,
// and never part of backup, export, import or reset.
//
// No field carries a gorm default tag: Attempts and ThreadID must be writable as a Go 0, and the
// defaults live in the migration.
type ChatFollowup struct {
	ID         int64      `gorm:"column:id;primaryKey;autoIncrement"`
	ChatID     int64      `gorm:"column:chat_id;not null;uniqueIndex:uk_chat_followups_member_day,priority:1"`
	UserID     int64      `gorm:"column:user_id;not null;uniqueIndex:uk_chat_followups_member_day,priority:2"`
	MessageID  int64      `gorm:"column:message_id;not null"`
	ThreadID   int64      `gorm:"column:thread_id;not null"`
	What       string     `gorm:"column:what;not null;type:text;check:chk_chat_followups_what,length(what) BETWEEN 1 AND 200"`
	EventOn    string     `gorm:"column:event_on;size:10;not null;uniqueIndex:uk_chat_followups_member_day,priority:3;check:chk_chat_followups_event_on,length(event_on) = 10"`
	DueAt      time.Time  `gorm:"column:due_at;not null;index:idx_chat_followups_due,where:state = 'pending'"`
	State      string     `gorm:"column:state;size:8;not null;check:chk_chat_followups_state,state IN ('pending','acting')"`
	ClaimToken string     `gorm:"column:claim_token;size:32;not null"`
	ClaimedAt  *time.Time `gorm:"column:claimed_at;index:idx_chat_followups_acting,where:state = 'acting'"`
	Attempts   int16      `gorm:"column:attempts;not null;check:chk_chat_followups_attempts,attempts >= 0"`
	CreatedAt  time.Time  `gorm:"column:created_at;not null"`
}

// TableName returns the migration's table name.
func (ChatFollowup) TableName() string {
	return "chat_followups"
}
