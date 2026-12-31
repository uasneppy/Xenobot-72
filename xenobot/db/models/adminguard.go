package models

import "time"

// ChatAdminGuard is a group's admin guard switch. A missing row means off. The boolean has no
// default tag, so a Go false is written. See xenobot/db/adminguard.
type ChatAdminGuard struct {
	ChatID    int64     `gorm:"column:chat_id;primaryKey;autoIncrement:false" json:"chat_id,omitempty"`
	Enabled   bool      `gorm:"column:enabled;not null" json:"enabled,omitempty"`
	UpdatedBy int64     `gorm:"column:updated_by;not null" json:"updated_by,omitempty"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updated_at,omitempty"`
}

func (ChatAdminGuard) TableName() string {
	return "chat_admin_guard"
}

// ChatAdminGuardPause is one admin the bot does not obey in one chat until the group's owner
// decides.
type ChatAdminGuardPause struct {
	ChatID    int64     `gorm:"column:chat_id;primaryKey;autoIncrement:false" json:"chat_id,omitempty"`
	UserID    int64     `gorm:"column:user_id;primaryKey;autoIncrement:false" json:"user_id,omitempty"`
	Removed   int       `gorm:"column:removed;not null" json:"removed,omitempty"`
	CreatedAt time.Time `gorm:"column:created_at" json:"created_at,omitempty"`
}

func (ChatAdminGuardPause) TableName() string {
	return "chat_admin_guard_pauses"
}
