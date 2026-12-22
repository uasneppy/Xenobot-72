package models

import "time"

// ChatFilterOptions is a group's switches for what its word filters catch. A missing row means
// every switch is off. It is read through the cache key filter_options:<chat> (see
// xenobot/db/filteropts). The boolean has no default tag, so a Go false is written.
type ChatFilterOptions struct {
	ChatID         int64     `gorm:"column:chat_id;primaryKey;autoIncrement:false" json:"chat_id,omitempty"`
	CatchDisguised bool      `gorm:"column:catch_disguised;not null" json:"catch_disguised,omitempty"`
	UpdatedBy      int64     `gorm:"column:updated_by;not null" json:"updated_by,omitempty"`
	UpdatedAt      time.Time `gorm:"column:updated_at" json:"updated_at,omitempty"`
}

func (ChatFilterOptions) TableName() string {
	return "chat_filter_options"
}
