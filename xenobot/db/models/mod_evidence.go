package models

import "time"

// ChatModEvidence is the kept text of a message a moderation record is about (chat_mod_evidence,
// Phase 53). Read fresh, never cached, never exported or copied. See package modevidence.
type ChatModEvidence struct {
	RecordID  int64     `gorm:"column:record_id;primaryKey;autoIncrement:false" json:"-"`
	ChatID    int64     `gorm:"column:chat_id;not null;index" json:"-"`
	Text      string    `gorm:"column:text;size:1000;not null" json:"-"`
	MediaID   string    `gorm:"column:media_id;size:128;not null" json:"-"`
	ThreadID  int64     `gorm:"column:thread_id;not null" json:"-"`
	Labelled  bool      `gorm:"column:labelled;not null" json:"-"`
	Label     string    `gorm:"column:label;size:4;not null;check:chk_chat_mod_evidence_label,label IN ('', 'good', 'bad')" json:"-"`
	Language  string    `gorm:"column:language;size:16;not null" json:"-"`
	ExpiresAt time.Time `gorm:"column:expires_at;not null;index" json:"-"`
	CreatedAt time.Time `gorm:"column:created_at;not null" json:"-"`
	// Fingerprint is what a mark on the message would be about, "" for none. Repost is "" until
	// "Not spam" offers one, then "offered", then "done".
	Fingerprint string `gorm:"column:fingerprint;size:32;not null" json:"-"`
	Repost      string `gorm:"column:repost;size:8;not null" json:"-"`
	// Links are the link targets the text does not show, one per line.
	Links string `gorm:"column:links;type:text;not null" json:"-"`
	// RepostText is the text as written, for a repost of a text stored with names and numbers removed.
	RepostText string `gorm:"column:repost_text;size:1000;not null" json:"-"`
}

// TableName returns the migration's table name.
func (ChatModEvidence) TableName() string {
	return "chat_mod_evidence"
}
