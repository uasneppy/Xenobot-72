package models

// ChatMemberActivity is one member's passive activity record in one chat (chat_member_activity, Phase 47):
// the first and last unix second the member was seen, how many distinct UTC days they were active on, the
// UTC day number of the latest of them and the unix second of the last welcome-back. It holds IDs, counts
// and unix seconds only, never text or names, is read only through fresh queries, never cached, and never
// exported, imported or copied. A seen leave and /forgetme delete a member's row.
//
// No field carries a gorm default tag.
type ChatMemberActivity struct {
	ChatID           int64 `gorm:"column:chat_id;primaryKey;autoIncrement:false"`
	UserID           int64 `gorm:"column:user_id;primaryKey;autoIncrement:false"`
	FirstSeenUnix    int64 `gorm:"column:first_seen_unix;not null"`
	LastSeenUnix     int64 `gorm:"column:last_seen_unix;not null"`
	ActiveDays       int   `gorm:"column:active_days;not null;check:chk_chat_member_activity_days,active_days >= 0"`
	LastActiveDay    int   `gorm:"column:last_active_day;not null"`
	WelcomedBackUnix int64 `gorm:"column:welcomed_back_unix;not null"`
}

// TableName returns the migration's table name.
func (ChatMemberActivity) TableName() string {
	return "chat_member_activity"
}
