package models

import "time"

// AISpamSettings is the per-chat opt-in switches of the AI spam filter. DeleteImages also deletes
// new members' spam pictures; Practice judges without deleting (and Enabled is then false); Improve
// lets marked texts be kept longer; AbuseAlerts tells the admins of abuse aimed at a person. The last
// five carry no default tag, so a Go false is written. A missing row means the filter is disabled for
// that chat.
type AISpamSettings struct {
	ID           uint  `gorm:"primaryKey;autoIncrement" json:"-"`
	ChatID       int64 `gorm:"column:chat_id;uniqueIndex;not null" json:"chat_id,omitempty"`
	Enabled      bool  `gorm:"column:enabled;default:false" json:"enabled,omitempty"`
	DeleteImages bool  `gorm:"column:delete_images;not null" json:"delete_images,omitempty"`
	// VoiceChecks has new members' voice messages and the like written down and judged.
	VoiceChecks bool `gorm:"column:voice_checks;not null" json:"voice_checks,omitempty"`
	Practice    bool `gorm:"column:practice;not null" json:"practice,omitempty"`
	Improve     bool `gorm:"column:improve;not null" json:"improve,omitempty"`
	// LearnCorrections sends the admins' earlier decisions along with a checked message.
	LearnCorrections bool      `gorm:"column:learn_corrections;not null" json:"learn_corrections,omitempty"`
	AbuseAlerts      bool      `gorm:"column:abuse_alerts;not null" json:"abuse_alerts,omitempty"`
	CreatedAt        time.Time `gorm:"column:created_at" json:"created_at,omitempty"`
	UpdatedAt        time.Time `gorm:"column:updated_at" json:"updated_at,omitempty"`
}

func (AISpamSettings) TableName() string {
	return "ai_spam_settings"
}
