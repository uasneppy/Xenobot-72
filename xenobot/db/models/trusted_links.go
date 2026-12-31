package models

import "time"

// ChatTrustedLink is one website or Telegram chat a group's admins trust: a host, or t.me/<name>
// (see xenobot/utils/trustedlink).
type ChatTrustedLink struct {
	ID        int64     `gorm:"column:id;primaryKey" json:"id,omitempty"`
	ChatID    int64     `gorm:"column:chat_id;not null;uniqueIndex:uk_chat_trusted_links_entry,priority:1" json:"chat_id,omitempty"`
	Entry     string    `gorm:"column:entry;size:255;not null;uniqueIndex:uk_chat_trusted_links_entry,priority:2" json:"entry,omitempty"`
	CreatedBy int64     `gorm:"column:created_by;not null" json:"created_by,omitempty"`
	CreatedAt time.Time `gorm:"column:created_at" json:"created_at,omitempty"`
}

// TableName is the table of the migration.
func (ChatTrustedLink) TableName() string {
	return "chat_trusted_links"
}
