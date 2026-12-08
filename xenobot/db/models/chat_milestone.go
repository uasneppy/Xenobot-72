package models

// ChatMilestone is one chat's member-count milestone high-water mark (chat_milestones, Phase 47): the
// largest milestone the bot already celebrated or recorded as a silent baseline, and the unix second it
// last moved. The mark only ever rises (milestones.Observe), so a milestone is announced once. The table
// holds IDs, a count and a unix second only, is read only through fresh queries, never cached, and never
// exported, imported or copied.
//
// No field carries a gorm default tag.
type ChatMilestone struct {
	ChatID      int64 `gorm:"column:chat_id;primaryKey;autoIncrement:false"`
	HighWater   int64 `gorm:"column:high_water;not null;check:chk_chat_milestones_high_water,high_water >= 0"`
	UpdatedUnix int64 `gorm:"column:updated_unix;not null"`
}

// TableName returns the migration's table name.
func (ChatMilestone) TableName() string {
	return "chat_milestones"
}
