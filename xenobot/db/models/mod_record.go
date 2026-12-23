package models

import "time"

// ChatModRecord is one moderation decision (chat_mod_records, Phase 51). Read fresh, never
// cached, never exported or copied. Written and read through package modrecords, which
// validates the actor kind, action and source.
type ChatModRecord struct {
	ID           int64      `gorm:"column:id;primaryKey;autoIncrement" json:"-"`
	ChatID       int64      `gorm:"column:chat_id;not null" json:"-"`
	TargetID     int64      `gorm:"column:target_id;not null" json:"-"`
	TargetIsChat bool       `gorm:"column:target_is_chat;not null" json:"target_is_chat"`
	ActorKind    string     `gorm:"column:actor_kind;size:16;not null" json:"actor_kind"`
	ActorID      int64      `gorm:"column:actor_id;not null" json:"-"`
	Action       string     `gorm:"column:action;size:16;not null" json:"action"`
	Source       string     `gorm:"column:source;size:16;not null" json:"source"`
	Practice     bool       `gorm:"column:practice;not null" json:"practice"`
	Reason       string     `gorm:"column:reason;size:500;not null" json:"reason"`
	UntilAt      *time.Time `gorm:"column:until_at" json:"until_at"`
	MessageID    int64      `gorm:"column:message_id;not null" json:"message_id"`
	CorrectedBy  int64      `gorm:"column:corrected_by;not null" json:"-"`
	CorrectedAt  *time.Time `gorm:"column:corrected_at" json:"corrected_at"`
	CreatedAt    time.Time  `gorm:"column:created_at;not null" json:"created_at"`
	// Overturned is set by "Not spam": the filter was wrong.
	Overturned bool `gorm:"column:overturned;not null" json:"-"`
	// AICategory and AICertainty are what the AI spam filter thought, in words and never a number.
	AICategory  string `gorm:"column:ai_category;size:16;not null" json:"-"`
	AICertainty string `gorm:"column:ai_certainty;size:8;not null" json:"-"`
}

// TableName returns the migration's table name.
func (ChatModRecord) TableName() string {
	return "chat_mod_records"
}
