package models

import "time"

// ChatSpamMark is a group's verdict on one message fingerprint (chat_spam_marks, Phase 53). Read
// fresh, never cached, never exported or copied. See package spammarks.
type ChatSpamMark struct {
	ChatID      int64     `gorm:"column:chat_id;primaryKey;autoIncrement:false" json:"-"`
	Fingerprint string    `gorm:"column:fingerprint;size:32;primaryKey" json:"-"`
	Verdict     string    `gorm:"column:verdict;size:4;not null;check:chk_chat_spam_marks_verdict,verdict IN ('good', 'bad')" json:"-"`
	MarkedBy    int64     `gorm:"column:marked_by;not null" json:"-"`
	CreatedAt   time.Time `gorm:"column:created_at;not null;index" json:"-"`
}

// TableName returns the migration's table name.
func (ChatSpamMark) TableName() string {
	return "chat_spam_marks"
}
