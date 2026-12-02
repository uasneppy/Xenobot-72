package models

import "time"

// The kinds of a chat_presence_media row.
const (
	// ChatPresenceMediaSticker is a regular sticker.
	ChatPresenceMediaSticker = "sticker"
	// ChatPresenceMediaGIF is an animation (a GIF or a silent H.264 clip).
	ChatPresenceMediaGIF = "gif"
)

// ChatPresenceMedia is one sticker or GIF a group's admins added (chat_presence_media, Phase 39), which the
// bot may send back when a member answers it with a sticker or a GIF. FileID is the file ID this bot
// received, FileUniqueID the duplicate key (unique per chat), Label the sticker's emoji (empty for a GIF).
// The table is read only through fresh queries, never cached, and never exported, imported or copied; a
// presence reset deletes a group's rows.
//
// No field carries a gorm default tag: the defaults live in the migration, and a Go zero value must
// always be writable.
type ChatPresenceMedia struct {
	ID           int64     `gorm:"column:id;primaryKey;autoIncrement"`
	ChatID       int64     `gorm:"column:chat_id;not null;index:idx_chat_presence_media_chat;uniqueIndex:uk_chat_presence_media_unique,priority:1"`
	Kind         string    `gorm:"column:kind;size:8;not null;check:chk_chat_presence_media_kind,kind IN ('sticker','gif')"`
	FileID       string    `gorm:"column:file_id;not null;type:text;check:chk_chat_presence_media_file_id,length(file_id) BETWEEN 1 AND 255"`
	FileUniqueID string    `gorm:"column:file_unique_id;size:64;not null;uniqueIndex:uk_chat_presence_media_unique,priority:2;check:chk_chat_presence_media_unique,length(file_unique_id) BETWEEN 1 AND 64"`
	Label        string    `gorm:"column:label;size:16;not null"`
	AddedBy      int64     `gorm:"column:added_by;not null"`
	CreatedAt    time.Time `gorm:"column:created_at;not null"`
}

// TableName returns the migration's table name.
func (ChatPresenceMedia) TableName() string {
	return "chat_presence_media"
}
