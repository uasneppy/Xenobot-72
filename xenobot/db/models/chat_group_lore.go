package models

import "time"

// ChatGroupLore is one group's lore (chat_group_lore): a short list of lasting facts about the group
// written from its message log, one row per chat. Items holds the entries joined by new lines and
// LastLogID is the newest log message ID the writer has read. The row is read fresh, never cached,
// and never part of backup, export, import or reset.
//
// No field carries a gorm default tag: the defaults live in the migration, and a Go zero value must
// always be writable.
type ChatGroupLore struct {
	ChatID    int64     `gorm:"column:chat_id;primaryKey;autoIncrement:false"`
	Items     string    `gorm:"column:items;not null;type:text;check:chk_chat_group_lore_items,length(items) <= 4000"`
	LastLogID int64     `gorm:"column:last_log_id;not null"`
	UpdatedAt time.Time `gorm:"column:updated_at;not null"`
}

// TableName returns the migration's table name.
func (ChatGroupLore) TableName() string {
	return "chat_group_lore"
}
