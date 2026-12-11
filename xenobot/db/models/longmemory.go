package models

import "time"

// ChatTopicSummary holds one topic's rolling summary (chat_topic_summaries) written from the
// group's message log. Read fresh, never cached, never exported or copied.
//
// No field carries a gorm default tag so zero values (thread_id 0, last_log_id 0, empty summary)
// always write explicitly.
type ChatTopicSummary struct {
	ChatID    int64     `gorm:"column:chat_id;primaryKey;autoIncrement:false"`
	ThreadID  int64     `gorm:"column:thread_id;primaryKey;autoIncrement:false"`
	Summary   string    `gorm:"column:summary;not null;type:text;check:chk_chat_topic_summaries_summary,length(summary) <= 1500"`
	LastLogID int64     `gorm:"column:last_log_id;not null"`
	UpdatedAt time.Time `gorm:"column:updated_at;not null"`
}

// TableName returns the migration's table name.
func (ChatTopicSummary) TableName() string {
	return "chat_topic_summaries"
}

// ChatLorebookEntry is one admin-written keyword lorebook entry (chat_lorebook).
// Booleans and numeric columns carry NO GORM default: tag so Go zero values always write explicitly.
type ChatLorebookEntry struct {
	ID            int64     `gorm:"column:id;primaryKey;autoIncrement" json:"-"`
	ChatID        int64     `gorm:"column:chat_id;not null;uniqueIndex:uk_chat_lorebook_title,priority:1" json:"-"`
	Title         string    `gorm:"column:title;size:40;not null;uniqueIndex:uk_chat_lorebook_title,priority:2;check:chk_chat_lorebook_title,length(title) BETWEEN 1 AND 40" json:"title"`
	Keys          string    `gorm:"column:keys;not null;type:text" json:"keys"`
	SecondaryKeys string    `gorm:"column:secondary_keys;not null;type:text" json:"secondary_keys"`
	Logic         int16     `gorm:"column:logic;not null;check:chk_chat_lorebook_logic,logic BETWEEN 0 AND 2" json:"logic"`
	Content       string    `gorm:"column:content;not null;type:text;check:chk_chat_lorebook_content,length(content) BETWEEN 1 AND 1000" json:"content"`
	Always        bool      `gorm:"column:always;not null" json:"always"`
	ChancePct     int16     `gorm:"column:chance_pct;not null;check:chk_chat_lorebook_chance_pct,chance_pct BETWEEN 1 AND 100" json:"chance_pct"`
	Sticky        int16     `gorm:"column:sticky;not null;check:chk_chat_lorebook_sticky,sticky BETWEEN 0 AND 50" json:"sticky"`
	Cooldown      int16     `gorm:"column:cooldown;not null;check:chk_chat_lorebook_cooldown,cooldown BETWEEN 0 AND 50" json:"cooldown"`
	Delay         int16     `gorm:"column:delay;not null;check:chk_chat_lorebook_delay,delay BETWEEN 0 AND 50" json:"delay"`
	Enabled       bool      `gorm:"column:enabled;not null" json:"enabled"`
	CreatedBy     int64     `gorm:"column:created_by;not null" json:"-"`
	UpdatedAt     time.Time `gorm:"column:updated_at;not null" json:"-"`
}

// TableName returns the migration's table name.
func (ChatLorebookEntry) TableName() string {
	return "chat_lorebook"
}
