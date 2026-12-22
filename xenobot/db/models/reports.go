package models

import "time"

type ReportChatSettings struct {
	ID          uint       `gorm:"primaryKey;autoIncrement" json:"-"`
	ChatId      int64      `gorm:"column:chat_id;uniqueIndex;not null" json:"chat_id,omitempty"`
	Enabled     bool       `gorm:"column:enabled;default:true" json:"enabled,omitempty"`
	Status      bool       `gorm:"column:status;default:true" json:"status,omitempty"`
	BlockedList Int64Array `gorm:"column:blocked_list;type:jsonb" json:"blocked_list,omitempty"`
	// PingAfter is how many different people must report a message before the admins are mentioned.
	PingAfter int       `gorm:"column:ping_after;type:smallint;not null;default:1;check:chk_report_chat_settings_ping_after,ping_after BETWEEN 1 AND 5" json:"ping_after,omitempty"`
	CreatedAt time.Time `gorm:"column:created_at" json:"created_at,omitempty"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updated_at,omitempty"`
}

func (ReportChatSettings) TableName() string {
	return "report_chat_settings"
}

type ReportUserSettings struct {
	ID        uint      `gorm:"primaryKey;autoIncrement" json:"-"`
	UserId    int64     `gorm:"column:user_id;uniqueIndex;not null" json:"user_id,omitempty"`
	Enabled   bool      `gorm:"column:enabled;default:true" json:"enabled,omitempty"`
	Status    bool      `gorm:"column:status;default:true" json:"status,omitempty"`
	CreatedAt time.Time `gorm:"column:created_at" json:"created_at,omitempty"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updated_at,omitempty"`
}

func (ReportUserSettings) TableName() string {
	return "report_user_settings"
}
