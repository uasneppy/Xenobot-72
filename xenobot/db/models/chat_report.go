package models

import "time"

// ChatReport is one report card (chat_reports, Phase 53): one open row per reported message. Read
// fresh, never cached, never exported or copied. See package reportcards.
type ChatReport struct {
	ID            int64      `gorm:"column:id;primaryKey;autoIncrement" json:"-"`
	ChatID        int64      `gorm:"column:chat_id;not null;uniqueIndex:uk_chat_reports_open,where:state = 'open'" json:"-"`
	MessageID     int64      `gorm:"column:message_id;not null;uniqueIndex:uk_chat_reports_open" json:"-"`
	TargetID      int64      `gorm:"column:target_id;not null" json:"-"`
	CardMessageID int64      `gorm:"column:card_message_id;not null" json:"-"`
	State         string     `gorm:"column:state;size:8;not null;check:chk_chat_reports_state,state IN ('open', 'closed')" json:"-"`
	PingedAt      *time.Time `gorm:"column:pinged_at" json:"-"`
	Actions       string     `gorm:"column:actions;not null" json:"-"`
	CreatedAt     time.Time  `gorm:"column:created_at;not null" json:"-"`
	ClosedAt      *time.Time `gorm:"column:closed_at" json:"-"`
}

// TableName returns the migration's table name.
func (ChatReport) TableName() string {
	return "chat_reports"
}

// ChatReportVote is one person who reported (chat_report_votes).
type ChatReportVote struct {
	ReportID  int64     `gorm:"column:report_id;primaryKey;autoIncrement:false" json:"-"`
	UserID    int64     `gorm:"column:user_id;primaryKey;autoIncrement:false" json:"-"`
	CreatedAt time.Time `gorm:"column:created_at;not null" json:"-"`
}

// TableName returns the migration's table name.
func (ChatReportVote) TableName() string {
	return "chat_report_votes"
}
