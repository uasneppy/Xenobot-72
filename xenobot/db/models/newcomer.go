package models

import "time"

// ChatNewcomer is a member the bot saw join while a newcomer rule was on. A member without a row
// counts as trusted. The boolean has no default tag, so a Go false is written.
type ChatNewcomer struct {
	ChatID        int64      `gorm:"column:chat_id;primaryKey;autoIncrement:false"`
	UserID        int64      `gorm:"column:user_id;primaryKey;autoIncrement:false"`
	JoinedAt      time.Time  `gorm:"column:joined_at;not null;index:idx_chat_newcomers_joined"`
	CleanMessages int        `gorm:"column:clean_messages;not null"`
	LastMessageID int64      `gorm:"column:last_message_id;not null"`
	Wrote         bool       `gorm:"column:wrote;not null"`
	TrustedAt     *time.Time `gorm:"column:trusted_at"`
}

func (ChatNewcomer) TableName() string {
	return "chat_newcomers"
}

// ChatNewcomerSettings is a group's newcomer, repeat and reaction rules. A missing row means every
// rule is off. No boolean has a default tag, so a Go false is written.
type ChatNewcomerSettings struct {
	ChatID        int64     `gorm:"column:chat_id;primaryKey;autoIncrement:false" json:"chat_id,omitempty"`
	NoLinks       bool      `gorm:"column:no_links;not null" json:"no_links,omitempty"`
	NoForwards    bool      `gorm:"column:no_forwards;not null" json:"no_forwards,omitempty"`
	NoMedia       bool      `gorm:"column:no_media;not null" json:"no_media,omitempty"`
	NoMentions    bool      `gorm:"column:no_mentions;not null" json:"no_mentions,omitempty"`
	AIOnlyRisky   bool      `gorm:"column:ai_only_risky;not null" json:"ai_only_risky,omitempty"`
	ReactionGuard bool      `gorm:"column:reaction_guard;not null" json:"reaction_guard,omitempty"`
	RepeatAction  int       `gorm:"column:repeat_action;type:smallint;not null;check:chk_chat_newcomer_settings_repeat,repeat_action BETWEEN 0 AND 2" json:"repeat_action,omitempty"`
	UpdatedBy     int64     `gorm:"column:updated_by;not null" json:"updated_by,omitempty"`
	UpdatedAt     time.Time `gorm:"column:updated_at" json:"updated_at,omitempty"`
}

func (ChatNewcomerSettings) TableName() string {
	return "chat_newcomer_settings"
}
