package models

import "time"

// The bounds of a flood limit, defined once so /setflood, the Antiflood page, the backup import and the
// flood counter use the same numbers. 0 is off.
const (
	// FloodLimitMin is the lowest flood limit that can be set.
	FloodLimitMin = 3
	// FloodLimitMax is the highest flood limit that can be set.
	FloodLimitMax = 100
)

// FloodLimitValid reports whether limit is a flood limit a group may store: 0 (off) or FloodLimitMin
// to FloodLimitMax inclusive.
func FloodLimitValid(limit int) bool {
	return limit == 0 || (limit >= FloodLimitMin && limit <= FloodLimitMax)
}

// ClampFloodLimit returns limit when FloodLimitValid accepts it, else the nearest value that keeps its
// meaning: 0 (off) for a negative limit, FloodLimitMin for 1 and 2 (antiflood stays on, at its
// strictest) and FloodLimitMax for anything higher.
func ClampFloodLimit(limit int) int {
	switch {
	case limit <= 0:
		return 0
	case limit < FloodLimitMin:
		return FloodLimitMin
	case limit > FloodLimitMax:
		return FloodLimitMax
	}
	return limit
}

// The action of a group that turned antiflood on without ever choosing one: a mute of an hour. The
// column defaults are older and say an endless mute, so every write that creates a row names both.
const (
	FloodDefaultAction = "tmute"
	FloodDefaultSecs   = 3600
)

// UnsetAntiflood is what a chat with no antiflood row has: off, with the default action.
func UnsetAntiflood(chatID int64) *AntifloodSettings {
	return &AntifloodSettings{ChatId: chatID, Action: FloodDefaultAction, ActionSecs: FloodDefaultSecs}
}

// AntifloodSettings is a chat's flood limit and action. ActionSecs is the duration of a timed action
// (tmute, tban) in seconds: 0 for a plain action, and a timed action stored with 0 is inert. It has no
// default tag, so a Go 0 is always written, and omitempty keeps an export with no duration unchanged.
type AntifloodSettings struct {
	ID                     uint      `gorm:"primaryKey;autoIncrement" json:"-"`
	ChatId                 int64     `gorm:"column:chat_id;uniqueIndex;not null" json:"chat_id,omitempty"`
	Limit                  int       `gorm:"column:flood_limit;default:5;check:chk_antiflood_limit,flood_limit >= 0" json:"limit,omitempty"`
	Action                 string    `gorm:"column:action;default:'mute';check:chk_antiflood_action,action IN ('mute','ban','kick','warn','tban','tmute')" json:"action,omitempty"`
	ActionSecs             int       `gorm:"column:action_secs;not null;check:chk_antiflood_action_secs,action_secs BETWEEN 0 AND 31622400" json:"action_secs,omitempty"`
	DeleteAntifloodMessage bool      `gorm:"column:delete_antiflood_message;default:false" json:"delete_antiflood_message,omitempty"`
	CreatedAt              time.Time `gorm:"column:created_at" json:"created_at,omitempty"`
	UpdatedAt              time.Time `gorm:"column:updated_at" json:"updated_at,omitempty"`
}

func (AntifloodSettings) TableName() string {
	return "antiflood_settings"
}
